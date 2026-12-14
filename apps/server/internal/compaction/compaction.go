// Package compaction keeps the confirmed memory short. When an agent's facts grow past a limit, once a day it
// asks that agent which facts repeat each other; good merges become proposals that replace the originals only
// when the owner confirms them.
package compaction

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"

	"github.com/Gabo-div/n8n-assistant/server/internal/agents"
	"github.com/Gabo-div/n8n-assistant/server/internal/ingest"
	"github.com/Gabo-div/n8n-assistant/server/internal/links"
	"github.com/Gabo-div/n8n-assistant/server/internal/memory"
	"github.com/Gabo-div/n8n-assistant/server/internal/providers"
	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
)

const (
	MaxChars = 6000
	maxFact  = 1500
	every    = 24 * time.Hour
)

type Compactor struct {
	db        *sql.DB
	sources   *sources.Store
	memory    *memory.Store
	providers *providers.Store
	client    ingest.ClientFor
	now       func() time.Time
}

func New(db *sql.DB, s *sources.Store, m *memory.Store, p *providers.Store, client ingest.ClientFor, now func() time.Time) *Compactor {
	return &Compactor{db: db, sources: s, memory: m, providers: p, client: client, now: now}
}

// owners maps each fact to the agent that may compact it: the agent of its source, or for a fact the owner
// wrote, the first agent that owns its area, or the first agent at all when it has no area. A hand-made fact in an
// area no agent owns is compacted by none (0).
func (c *Compactor) owners(ctx context.Context) (func(memory.Fact) int64, []int64, error) {
	list, err := c.sources.List(ctx)
	if err != nil {
		return nil, nil, err
	}
	agentOf := map[int64]int64{}
	var order []int64
	for _, s := range list {
		if s.ProviderID == nil {
			continue
		}
		p := *s.ProviderID
		agentOf[s.ID] = p
		if !slices.Contains(order, p) {
			order = append(order, p)
		}
	}
	if len(order) == 0 {
		return nil, nil, nil
	}
	all, err := c.providers.List(ctx)
	if err != nil {
		return nil, nil, err
	}
	areaOf := map[string]int64{}
	for _, p := range all {
		if !slices.Contains(order, p.ID) {
			continue
		}
		for _, a := range p.Areas {
			key := strings.ToLower(a)
			if owner, ok := areaOf[key]; !ok || p.ID < owner {
				areaOf[key] = p.ID
			}
		}
	}
	return func(f memory.Fact) int64 {
		if f.SourceID != nil {
			return agentOf[*f.SourceID]
		}
		if f.AgentID != nil {
			return *f.AgentID
		}
		area := strings.ToLower(strings.TrimSpace(f.Area))
		if area == "" {
			return slices.Min(order)
		}
		return areaOf[area]
	}, order, nil
}

func (c *Compactor) Run(ctx context.Context) error {
	owner, agents, err := c.owners(ctx)
	if err != nil || owner == nil {
		return err
	}
	facts, err := c.memory.List(ctx, memory.Filter{})
	if err != nil {
		return err
	}
	pending := map[int64]bool{}
	for _, f := range facts {
		for _, r := range f.Replaces {
			pending[r] = true
		}
	}
	for _, p := range agents {
		var mine []memory.Fact
		size := 0
		for _, f := range facts {
			if f.Status == memory.StatusConfirmed && !pending[f.ID] && owner(f) == p {
				mine = append(mine, f)
				size += utf8.RuneCountInString(f.Text) + len(f.Area) + 5
			}
		}
		if size <= MaxChars || !c.due(ctx, p) {
			continue
		}
		if err := c.compact(ctx, p, mine); err != nil {
			slog.Warn("compaction failed", "agent", p, "err", err)
		}
	}
	return nil
}

func (c *Compactor) due(ctx context.Context, provider int64) bool {
	var at int64
	err := c.db.QueryRowContext(ctx, `SELECT ran_at FROM compactions WHERE provider_id = ?`, provider).Scan(&at)
	return err != nil || c.now().Sub(time.Unix(at, 0)) >= every
}

func (c *Compactor) compact(ctx context.Context, providerID int64, facts []memory.Fact) error {
	prov, key, err := c.providers.WithKey(ctx, providerID)
	if err != nil {
		return err
	}
	client, ok := c.client(prov, key).(agents.Compactor)
	if !ok {
		return nil
	}
	refs := make([]agents.FactRef, len(facts))
	for i, f := range facts {
		refs[i] = agents.FactRef{ID: f.ID, Text: f.Text, Area: f.Area}
	}
	merges, err := client.Compact(ctx, refs)
	if err != nil {
		return err
	}
	if _, err := c.db.ExecContext(ctx, `
		INSERT INTO compactions (provider_id, ran_at) VALUES (?, ?) ON CONFLICT (provider_id) DO UPDATE SET ran_at = excluded.ran_at`,
		providerID, c.now().Unix()); err != nil {
		return err
	}
	byID := map[int64]memory.Fact{}
	for _, f := range facts {
		byID[f.ID] = f
	}
	used := map[int64]bool{}
	for _, m := range merges {
		n, ok := guard(m, byID, used)
		if !ok {
			continue
		}
		if _, err := c.memory.Create(ctx, n); err != nil {
			return err
		}
		for _, id := range n.Replaces {
			used[id] = true
		}
	}
	return nil
}

var (
	number = regexp.MustCompile(`\d+`)
	quoted = regexp.MustCompile(`["“”«»]([^"“”«»]+)["“”«»]`)
)

func fold(s string) string {
	var b strings.Builder
	for _, r := range norm.NFD.String(strings.ToLower(s)) {
		if !unicode.Is(unicode.Mn, r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// anchors are the details a model tends to drop when shortening and that routing relies on: numbers and quoted names.
func anchors(text string) []string {
	out := number.FindAllString(text, -1)
	for _, m := range quoted.FindAllStringSubmatch(text, -1) {
		out = append(out, strings.TrimSpace(fold(m[1])))
	}
	return out
}

func guard(m agents.Merge, byID map[int64]memory.Fact, used map[int64]bool) (memory.New, bool) {
	text := strings.TrimSpace(m.Text)
	if text == "" || utf8.RuneCountInString(text) > maxFact {
		return memory.New{}, false
	}
	seen := map[int64]bool{}
	var originals []memory.Fact
	for _, id := range m.IDs {
		f, ok := byID[id]
		if !ok || used[id] {
			return memory.New{}, false
		}
		if !seen[id] {
			seen[id] = true
			originals = append(originals, f)
		}
	}
	if len(originals) < 2 {
		return memory.New{}, false
	}
	facts := make([]string, len(originals))
	for i, f := range originals {
		facts[i] = f.Text
	}
	text = links.Keep(text, facts)
	merged := fold(text)
	first := originals[0]
	var ids []int64
	for _, f := range originals {
		// A merge stays in one area and one lane, so it never shows a fact to an agent that could not see it.
		if !strings.EqualFold(strings.TrimSpace(f.Area), strings.TrimSpace(first.Area)) || !sameID(f.SourceID, first.SourceID) || !sameID(f.AgentID, first.AgentID) {
			return memory.New{}, false
		}
		for _, a := range anchors(f.Text) {
			if !strings.Contains(merged, fold(a)) {
				return memory.New{}, false
			}
		}
		ids = append(ids, f.ID)
	}
	return memory.New{Text: text, Area: first.Area, Status: memory.StatusProposed, Source: fmt.Sprintf("Merged from %d facts", len(ids)), SourceID: first.SourceID, AgentID: first.AgentID, Replaces: ids}, true
}

func sameID(a, b *int64) bool {
	return (a == nil && b == nil) || (a != nil && b != nil && *a == *b)
}
