// Package mcpserver lets agents outside Fidus read it through MCP. It only reads: it reaches the data through the
// reader interfaces in readers.go and returns its own output types, and every result is filtered by the token's
// view.
package mcpserver

import (
	"strings"

	"github.com/Gabo-div/n8n-assistant/server/internal/activity"
	"github.com/Gabo-div/n8n-assistant/server/internal/auth"
	"github.com/Gabo-div/n8n-assistant/server/internal/ingest"
	"github.com/Gabo-div/n8n-assistant/server/internal/providers"
	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
)

// refusal is an error whose text is safe to show the outside agent.
type refusal string

func (r refusal) Error() string { return string(r) }

var errGoneAgent = refusal("this token's agent no longer exists")

// item is what the lane rule needs from a task or a fact.
type item struct {
	SourceID, AgentID *int64
	Area              string
}

// shared reports a hand-made item with no area, which every agent is shown.
func (i item) shared() bool {
	return i.SourceID == nil && i.AgentID == nil && strings.TrimSpace(i.Area) == ""
}

// view is what one token sees: everything, or one agent's lane worked out from the current sources and areas.
type view struct {
	lane    *providers.Provider
	visible func(sourceID, agentID *int64, area string) bool
	routed  map[int64]bool
}

func newView(tok auth.Token, agents []providers.Provider, list []sources.Source) (view, error) {
	v := view{routed: map[int64]bool{}}
	if tok.ProviderID == nil {
		return v, nil
	}
	for i := range agents {
		if agents[i].ID == *tok.ProviderID {
			v.lane = &agents[i]
		}
	}
	if v.lane == nil {
		return view{}, errGoneAgent
	}
	v.visible = ingest.Visible(list, v.lane.ID, v.lane.Areas)
	for _, s := range list {
		v.routed[s.ID] = s.ProviderID != nil && *s.ProviderID == v.lane.ID
	}
	return v, nil
}

func (v view) everything() bool { return v.lane == nil }

// agent is the lane's agent; nil for a token that sees everything.
func (v view) agent() *providers.Provider { return v.lane }

func (v view) item(i item) bool {
	return v.everything() || v.visible(i.SourceID, i.AgentID, i.Area)
}

// source reports a source routed to the lane's agent; every existing source for a token that sees everything.
func (v view) source(id int64) bool {
	if v.everything() {
		return true
	}
	return v.routed[id]
}

func (v view) agentVisible(id int64) bool {
	return v.everything() || v.lane.ID == id
}

// mode reports a mode for every agent (agentID nil) or for the lane's agent.
func (v view) mode(agentID *int64) bool {
	return v.everything() || agentID == nil || *agentID == v.lane.ID
}

// entry is the rule for a task's messages and for history entries. One with a source belongs to that source's lane.
// One without a source belongs to the lane of what it is about, unless nothing says which lane it came from: the
// item is shared, or the entry is one only a source writes (bySource) on a hand-made item, which more than one lane
// may update, so its source was deleted. Then no lane gets it. One about nothing reaches only a token that sees
// everything.
func (v view) entry(source *int64, about *item, bySource bool) bool {
	switch {
	case v.everything():
		return true
	case source != nil:
		return v.source(*source)
	case about == nil:
		return false
	case bySource && about.SourceID == nil && about.AgentID == nil:
		return false
	default:
		return v.item(*about) && !about.shared()
	}
}

// bySource reports the kinds of history entry that only a source writes; the rest are the owner's.
func bySource(k activity.Kind) bool {
	return k == activity.KindTaskUpdated || k == activity.KindTaskProposed || k == activity.KindFactProposed
}
