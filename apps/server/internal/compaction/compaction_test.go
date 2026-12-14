package compaction

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/agents"
	"github.com/Gabo-div/n8n-assistant/server/internal/memory"
	"github.com/Gabo-div/n8n-assistant/server/internal/providers"
	"github.com/Gabo-div/n8n-assistant/server/internal/secretbox"
	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
	"github.com/Gabo-div/n8n-assistant/server/internal/testutil"
)

type fakeAgent struct {
	seen   [][]agents.FactRef
	merges []agents.Merge
}

func (f *fakeAgent) Propose(context.Context, agents.Request) (agents.Proposal, error) {
	return agents.Proposal{}, nil
}

func (f *fakeAgent) Compact(_ context.Context, facts []agents.FactRef) ([]agents.Merge, error) {
	f.seen = append(f.seen, facts)
	return f.merges, nil
}

type world struct {
	c        *Compactor
	agents   map[string]*fakeAgent
	memory   *memory.Store
	clock    *testutil.Clock
	personal sources.Source
	work     sources.Source
}

func setup(t *testing.T) *world {
	t.Helper()
	conn := testutil.DB(t)
	clock := testutil.NewClock()
	box, _ := secretbox.New(bytes.Repeat([]byte{1}, secretbox.KeySize))
	prov := providers.NewStore(conn, box, clock.Now)
	srcs := sources.NewStore(conn, clock.Now)
	ctx := context.Background()
	open, _ := prov.Create(ctx, providers.New{Name: "openrouter", Kind: providers.KindOpenAI, BaseURL: "https://x/v1", Model: "m", Areas: []string{"personal"}})
	claude, _ := prov.Create(ctx, providers.New{Name: "claude", Kind: providers.KindClaudeCode, BaseURL: "http://claude:8080", Model: "haiku", Areas: []string{"work"}})
	w := &world{agents: map[string]*fakeAgent{"openrouter": {}, "claude": {}}, memory: memory.NewStore(conn, clock.Now), clock: clock}
	w.personal, _ = srcs.Create(ctx, sources.New{Name: "WhatsApp", Kind: sources.KindWhatsApp, Enabled: true, ProviderID: &open.ID})
	w.work, _ = srcs.Create(ctx, sources.New{Name: "Work", Kind: sources.KindGmail, Enabled: true, ProviderID: &claude.ID})
	w.c = New(conn, srcs, w.memory, prov, func(p providers.Provider, _ string) agents.Client { return w.agents[p.Name] }, clock.Now)
	return w
}

func (w *world) fact(t *testing.T, text, area string, src *sources.Source) memory.Fact {
	t.Helper()
	n := memory.New{Text: text, Area: area, Status: memory.StatusConfirmed}
	if src != nil {
		n.SourceID = &src.ID
	}
	f, err := w.memory.Create(context.Background(), n)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func filler(t *testing.T, w *world, n int, area string, src *sources.Source) {
	for i := 0; i < n; i++ {
		w.fact(t, strings.Repeat("padding fact ", 40)+string(rune('a'+i%26)), area, src)
	}
}

func TestNothingHappensWhileMemoryIsSmall(t *testing.T) {
	w := setup(t)
	w.fact(t, "I am in group 1", "personal", &w.personal)
	if err := w.c.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(w.agents["openrouter"].seen) != 0 {
		t.Fatal("a small memory is not compacted")
	}
}

func TestEachAgentOnlyCompactsItsOwnLane(t *testing.T) {
	w := setup(t)
	filler(t, w, 14, "personal", &w.personal)
	w.fact(t, "Boss is Ana", "work", &w.work)
	w.fact(t, "Hand-made work fact", "work", nil)
	if err := w.c.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	seen := w.agents["openrouter"].seen
	if len(seen) != 1 {
		t.Fatalf("personal agent called %d times", len(seen))
	}
	for _, f := range seen[0] {
		if strings.Contains(f.Text, "Ana") || strings.Contains(f.Text, "Hand-made work") {
			t.Fatalf("work fact leaked: %q", f.Text)
		}
	}
	if len(w.agents["claude"].seen) != 0 {
		t.Fatal("the work lane is small and is left alone")
	}
}

func TestGoodMergesBecomeProposalsAndBadOnesAreDropped(t *testing.T) {
	w := setup(t)
	filler(t, w, 14, "personal", &w.personal)
	a := w.fact(t, "I am in group 1 of \"Ing. de Software\"", "uni", &w.personal)
	b := w.fact(t, "My group meets on Tuesdays", "uni", &w.personal)
	c := w.fact(t, "Room 204 is ours", "uni", &w.personal)
	d := w.fact(t, "Laura is my partner in \"Redes\"", "uni", &w.personal)
	w.agents["openrouter"].merges = []agents.Merge{
		{IDs: []int64{a.ID, b.ID}, Text: "I am in group 1 of \"Ing. de Software\", which meets on Tuesdays", Area: "uni"},
		{IDs: []int64{c.ID, d.ID}, Text: "Laura and I share a room", Area: "uni"},
		{IDs: []int64{a.ID, d.ID}, Text: "reuses a fact: group 1, \"Ing. de Software\", Laura, \"Redes\"", Area: "uni"},
		{IDs: []int64{c.ID, 99999}, Text: "unknown id 204", Area: "uni"},
		{IDs: []int64{c.ID}, Text: "Room 204", Area: "uni"},
	}
	if err := w.c.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	proposed, _ := w.memory.List(context.Background(), memory.Filter{Status: memory.StatusProposed})
	if len(proposed) != 1 || len(proposed[0].Replaces) != 2 || proposed[0].Area != "uni" || proposed[0].SourceID == nil || *proposed[0].SourceID != w.personal.ID {
		t.Fatalf("proposals %+v", proposed)
	}
}

func TestCompactionRunsAtMostOnceADayAndSkipsPendingMerges(t *testing.T) {
	w := setup(t)
	filler(t, w, 14, "personal", &w.personal)
	a := w.fact(t, "a 1", "personal", &w.personal)
	b := w.fact(t, "b 1", "personal", &w.personal)
	w.agents["openrouter"].merges = []agents.Merge{{IDs: []int64{a.ID, b.ID}, Text: "a and b 1", Area: "personal"}}
	ctx := context.Background()
	w.c.Run(ctx)
	w.clock.Advance(time.Hour)
	w.c.Run(ctx)
	if n := len(w.agents["openrouter"].seen); n != 1 {
		t.Fatalf("ran %d times in an hour", n)
	}
	w.clock.Advance(24 * time.Hour)
	w.c.Run(ctx)
	seen := w.agents["openrouter"].seen
	if len(seen) != 2 {
		t.Fatalf("ran %d times", len(seen))
	}
	for _, f := range seen[1] {
		if f.ID == a.ID || f.ID == b.ID {
			t.Fatal("facts waiting on a merge are not offered again")
		}
	}
}

func TestAHandMadeFactInAnAreaNoAgentOwnsIsLeftAlone(t *testing.T) {
	w := setup(t)
	filler(t, w, 14, "dolita", nil)
	if err := w.c.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(w.agents["openrouter"].seen)+len(w.agents["claude"].seen) != 0 {
		t.Fatal("facts no agent owns were sent to an agent")
	}
}

func TestAHandMadeFactWithoutAnAreaIsCompactedByTheFirstAgent(t *testing.T) {
	w := setup(t)
	filler(t, w, 14, "", nil)
	if err := w.c.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(w.agents["openrouter"].seen) != 1 || len(w.agents["claude"].seen) != 0 {
		t.Fatalf("openrouter %d, claude %d", len(w.agents["openrouter"].seen), len(w.agents["claude"].seen))
	}
}

func TestAMergeNeverMixesAreasOrLanes(t *testing.T) {
	one, two := int64(1), int64(2)
	merge := agents.Merge{IDs: []int64{1, 2}, Text: "Group A of Software is mine", Area: ""}
	for name, pair := range map[string][2]memory.Fact{
		"areas":   {{ID: 1, Text: "I am in group A", Area: "uni"}, {ID: 2, Text: "Group A of Software"}},
		"sources": {{ID: 1, Text: "I am in group A", SourceID: &one}, {ID: 2, Text: "Group A of Software", SourceID: &two}},
		"agents":  {{ID: 1, Text: "I am in group A", AgentID: &one}, {ID: 2, Text: "Group A of Software"}},
	} {
		byID := map[int64]memory.Fact{1: pair[0], 2: pair[1]}
		if _, ok := guard(merge, byID, map[int64]bool{}); ok {
			t.Errorf("a merge across %s was accepted", name)
		}
	}
	byID := map[int64]memory.Fact{1: {ID: 1, Text: "I am in group A", Area: "uni", AgentID: &two}, 2: {ID: 2, Text: "Group A of Software", Area: "uni", AgentID: &two}}
	got, ok := guard(merge, byID, map[int64]bool{})
	if !ok || got.Area != "uni" || got.AgentID == nil || *got.AgentID != 2 {
		t.Fatalf("a merge in one lane keeps it: %+v %v", got, ok)
	}
}
