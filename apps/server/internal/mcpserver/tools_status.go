package mcpserver

import (
	"context"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Gabo-div/n8n-assistant/server/internal/auth"
	"github.com/Gabo-div/n8n-assistant/server/internal/memory"
	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
	"github.com/Gabo-div/n8n-assistant/server/internal/tasks"
)

var (
	taskStatuses = []tasks.Status{tasks.StatusReview, tasks.StatusTodo, tasks.StatusDoing, tasks.StatusWaiting, tasks.StatusLikelyDone, tasks.StatusDone}
	factStatuses = []memory.Status{memory.StatusProposed, memory.StatusConfirmed}
)

type noArgs struct{}

func (s *Server) addStatusTools(srv *mcp.Server, tok auth.Token) {
	add(srv, s, tok, "get_overview",
		"What this connection can see and what is waiting: task counts by status, what waits for the owner, facts, "+
			"sources and their errors, active modes. Call it first."+untrusted,
		s.overview)
}

func (s *Server) overview(ctx context.Context, v view, _ noArgs) (Overview, error) {
	out := Overview{
		Scope:   Scope{Kind: "everything"},
		Tasks:   map[string]int{},
		Facts:   map[string]int{},
		Sources: SourceSummary{ByStatus: map[string]int{}, Errors: []SourceError{}},
		Notice:  notice,
	}
	if a := v.agent(); a != nil {
		out.Scope = Scope{Kind: "lane", AgentID: &a.ID, Agent: a.Name}
	}
	for _, st := range taskStatuses {
		out.Tasks[string(st)] = 0
	}
	list, err := s.d.Tasks.List(ctx, tasks.Filter{})
	if err != nil {
		return Overview{}, err
	}
	for _, t := range list {
		if !v.item(taskItem(t)) {
			continue
		}
		out.Tasks[string(t.Status)]++
		switch t.Status {
		case tasks.StatusReview:
			out.Waiting.Review++
		case tasks.StatusLikelyDone:
			out.Waiting.LikelyDone++
		}
		if t.ProposedDue != nil && t.Status != tasks.StatusDone {
			out.Waiting.ProposedDue++
		}
	}
	for _, st := range factStatuses {
		out.Facts[string(st)] = 0
	}
	facts, err := s.d.Facts.List(ctx, memory.Filter{})
	if err != nil {
		return Overview{}, err
	}
	for _, f := range facts {
		if v.item(factItem(f)) {
			out.Facts[string(f.Status)]++
		}
	}
	srcs, err := s.d.Sources.List(ctx)
	if err != nil {
		return Overview{}, err
	}
	for _, src := range srcs {
		if !v.source(src.ID) {
			continue
		}
		out.Sources.Total++
		out.Sources.ByStatus[string(src.Status)]++
		if src.Status == sources.StatusError {
			out.Sources.Errors = append(out.Sources.Errors, SourceError{ID: src.ID, Name: src.Name, LastError: src.LastError})
		}
	}
	modes, err := s.d.Modes.List(ctx)
	if err != nil {
		return Overview{}, err
	}
	out.ActiveModes = []ModeRef{}
	for _, m := range modes {
		if m.Active && v.mode(m.ProviderID) {
			out.ActiveModes = append(out.ActiveModes, ModeRef{ID: m.ID, Name: m.Name})
		}
	}
	return out, nil
}

func taskItem(t tasks.Task) item { return item{SourceID: t.SourceID, AgentID: t.AgentID, Area: t.Area} }

func factItem(f memory.Fact) item {
	return item{SourceID: f.SourceID, AgentID: f.AgentID, Area: f.Area}
}

// healthCache keeps the last good report for a minute: running the checks calls the agents' providers.
type healthCache struct {
	mu     sync.Mutex
	report HealthReport
	at     time.Time
}

const healthFor = time.Minute

var errDays = refusal("days must be between 1 and 90")

type statsArgs struct {
	Days int `json:"days,omitempty" jsonschema:"how many days back, today included: 14 when left out, at most 90"`
}

// addWholeTools registers the tools that describe the whole installation; only a token that sees everything gets them.
func (s *Server) addWholeTools(srv *mcp.Server, tok auth.Token) {
	add(srv, s, tok, "get_health",
		"What is wrong or could work better in Fidus, as the Health page shows it, with what to do about each. "+
			"Checked at most once a minute."+untrusted,
		s.getHealth)
	add(srv, s, tok, "get_stats",
		"How many tasks and facts the sources proposed per day and per source, as the Overview page shows.",
		s.getStats)
}

func (s *Server) getHealth(ctx context.Context, _ view, _ noArgs) (HealthReport, error) {
	s.health.mu.Lock()
	defer s.health.mu.Unlock()
	now := s.d.Now()
	if !s.health.at.IsZero() && now.Sub(s.health.at) < healthFor {
		return s.health.report, nil
	}
	r, err := s.d.Health(ctx)
	if err != nil {
		return HealthReport{}, err
	}
	out := HealthReport{Issues: []HealthIssue{}, Errors: r.Errors, Warnings: r.Warnings, CheckedAt: s.stamp(r.CheckedAt), Notice: notice}
	for _, i := range r.Issues {
		out.Issues = append(out.Issues, HealthIssue{
			Area: string(i.Area), Severity: string(i.Severity), Subject: i.Subject, Message: i.Message, Fix: i.Fix, Link: i.Link,
		})
	}
	s.health.report, s.health.at = out, now
	return out, nil
}

func (s *Server) getStats(ctx context.Context, _ view, in statsArgs) (Stats, error) {
	if in.Days == 0 {
		in.Days = 14
	}
	if in.Days < 1 || in.Days > 90 {
		return Stats{}, errDays
	}
	p, err := s.d.Activity.Proposals(ctx, in.Days, s.d.Location)
	if err != nil {
		return Stats{}, err
	}
	out := Stats{Days: []StatsDay{}, Sources: []StatsSource{}}
	for _, d := range p.Days {
		out.Days = append(out.Days, StatsDay{Date: d.Date, Count: d.Count})
	}
	for _, c := range p.Sources {
		out.Sources = append(out.Sources, StatsSource{SourceID: c.SourceID, Tasks: c.Tasks, Facts: c.Facts})
	}
	return out, nil
}
