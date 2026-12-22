package mcpserver

import (
	"errors"
	"testing"

	"github.com/Gabo-div/n8n-assistant/server/internal/auth"
	"github.com/Gabo-div/n8n-assistant/server/internal/providers"
	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
)

func ptr(v int64) *int64 { return &v }

var (
	viewAgents = []providers.Provider{
		{ID: 1, Name: "Work", Areas: []string{"Work"}},
		{ID: 2, Name: "Personal", Areas: []string{"Home"}},
	}
	viewSources = []sources.Source{
		{ID: 10, ProviderID: ptr(1)},
		{ID: 20, ProviderID: ptr(2)},
		{ID: 30},
	}
)

func views(t *testing.T) (work, personal, everything view) {
	t.Helper()
	mk := func(provider *int64) view {
		v, err := newView(auth.Token{ID: 1, ProviderID: provider}, viewAgents, viewSources)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	return mk(ptr(1)), mk(ptr(2)), mk(nil)
}

func TestItems(t *testing.T) {
	work, personal, everything := views(t)
	cases := []struct {
		name           string
		it             item
		work, personal bool
	}{
		{"from the work source", item{SourceID: ptr(10)}, true, false},
		{"kept for the work agent", item{AgentID: ptr(1)}, true, false},
		{"hand-made in work, other case", item{Area: "work"}, true, false},
		{"hand-made with no area", item{}, true, true},
		{"hand-made in an area no agent owns", item{Area: "Garden"}, false, false},
	}
	for _, c := range cases {
		if got := work.item(c.it); got != c.work {
			t.Errorf("%s: work = %v", c.name, got)
		}
		if got := personal.item(c.it); got != c.personal {
			t.Errorf("%s: personal = %v", c.name, got)
		}
		if !everything.item(c.it) {
			t.Errorf("%s: everything = false", c.name)
		}
	}
	if !everything.everything() || work.everything() {
		t.Error("everything() is wrong")
	}
	if work.agent() == nil || work.agent().Name != "Work" || everything.agent() != nil {
		t.Error("agent() is wrong")
	}
}

func TestShared(t *testing.T) {
	if !(item{}).shared() || !(item{Area: "  "}).shared() {
		t.Error("a hand-made item with no area is shared")
	}
	for _, it := range []item{{Area: "Work"}, {SourceID: ptr(10)}, {AgentID: ptr(1)}} {
		if it.shared() {
			t.Errorf("%+v is not shared", it)
		}
	}
}

func TestSourcesAgentsAndModes(t *testing.T) {
	work, personal, everything := views(t)
	for _, id := range []int64{10, 20, 30} {
		if !everything.source(id) {
			t.Errorf("everything misses source %d", id)
		}
	}
	if !work.source(10) || work.source(20) || work.source(30) || personal.source(10) || !personal.source(20) {
		t.Error("lane sources are wrong")
	}
	if !work.agentVisible(1) || work.agentVisible(2) || personal.agentVisible(1) || !everything.agentVisible(2) {
		t.Error("agentVisible is wrong")
	}
	for _, v := range []view{work, personal, everything} {
		if !v.mode(nil) {
			t.Error("a mode for every agent is visible to all")
		}
	}
	if !work.mode(ptr(1)) || personal.mode(ptr(1)) || !everything.mode(ptr(1)) {
		t.Error("mode for the work agent")
	}
}

func TestEntries(t *testing.T) {
	work, personal, everything := views(t)
	shared := item{}
	inWork := item{Area: "Work"}
	fromWork := item{AgentID: ptr(1)}
	cases := []struct {
		name                       string
		source                     *int64
		about                      *item
		bySource                   bool
		work, personal, everything bool
	}{
		{"work source on a shared task", ptr(10), &shared, true, true, false, true},
		{"personal source on a shared task", ptr(20), &shared, true, false, true, true},
		{"no source on a shared task", nil, &shared, false, false, false, true},
		{"the owner's entry on a hand-made work task", nil, &inWork, false, true, false, true},
		{"a deleted source's message on a hand-made work task", nil, &inWork, true, false, false, true},
		{"a deleted source's message on a task it brought", nil, &fromWork, true, true, false, true},
		{"about nothing", nil, nil, false, false, false, true},
		{"a deleted source", ptr(99), &inWork, true, false, false, true},
	}
	for _, c := range cases {
		if got := work.entry(c.source, c.about, c.bySource); got != c.work {
			t.Errorf("%s: work = %v", c.name, got)
		}
		if got := personal.entry(c.source, c.about, c.bySource); got != c.personal {
			t.Errorf("%s: personal = %v", c.name, got)
		}
		if got := everything.entry(c.source, c.about, c.bySource); got != c.everything {
			t.Errorf("%s: everything = %v", c.name, got)
		}
	}
}

func TestGoneAgent(t *testing.T) {
	_, err := newView(auth.Token{ProviderID: ptr(99)}, viewAgents, viewSources)
	if !errors.Is(err, errGoneAgent) {
		t.Fatalf("err = %v", err)
	}
	if err.Error() != "this token's agent no longer exists" {
		t.Errorf("text %q", err.Error())
	}
}
