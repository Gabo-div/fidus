package mcpserver

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/health"
)

func modeNames(list []ModeRef) string {
	names := []string{}
	for _, m := range list {
		names = append(names, m.Name)
	}
	return strings.Join(names, ",")
}

func TestOverview(t *testing.T) {
	f := fixture(t)
	all := result[Overview](t, connect(t, f.server, f.everything), "get_overview", nil)
	if all.Scope.Kind != "everything" || all.Scope.AgentID != nil {
		t.Errorf("scope %+v", all.Scope)
	}
	if all.Tasks["review"] != 1 || all.Tasks["todo"] != 2 || all.Tasks["doing"] != 1 || all.Tasks["done"] != 0 {
		t.Errorf("tasks %v", all.Tasks)
	}
	if all.Waiting.Review != 1 || all.Waiting.LikelyDone != 0 || all.Waiting.ProposedDue != 0 {
		t.Errorf("waiting %+v", all.Waiting)
	}
	if all.Facts["proposed"] != 1 || all.Facts["confirmed"] != 2 {
		t.Errorf("facts %v", all.Facts)
	}
	if all.Sources.Total != 2 || all.Sources.ByStatus["error"] != 1 || len(all.Sources.Errors) != 1 ||
		all.Sources.Errors[0].Name != "WORK Jira" || all.Sources.Errors[0].LastError != "WORK boom" {
		t.Errorf("sources %+v", all.Sources)
	}
	if names := modeNames(all.ActiveModes); names != "On call,PERSONAL mode" {
		t.Errorf("active modes %s", names)
	}
	if all.Notice != notice {
		t.Errorf("notice %q", all.Notice)
	}

	work := result[Overview](t, connect(t, f.server, f.work), "get_overview", nil)
	if work.Scope.Kind != "lane" || work.Scope.Agent != "Work" || work.Scope.AgentID == nil || *work.Scope.AgentID != f.workAgent.ID {
		t.Errorf("work scope %+v", work.Scope)
	}
	if work.Sources.Total != 1 || work.Tasks["review"] != 1 || work.Tasks["doing"] != 1 || work.Tasks["todo"] != 0 {
		t.Errorf("work counts: sources %+v tasks %v", work.Sources, work.Tasks)
	}
	if names := modeNames(work.ActiveModes); names != "On call" {
		t.Errorf("work active modes %s", names)
	}
	if work.Facts["confirmed"] != 2 || work.Facts["proposed"] != 0 {
		t.Errorf("work facts %v", work.Facts)
	}

	personal := result[Overview](t, connect(t, f.server, f.personal), "get_overview", nil)
	if personal.Sources.Total != 1 || len(personal.Sources.Errors) != 0 || personal.Tasks["todo"] != 2 || personal.Tasks["review"] != 0 {
		t.Errorf("personal counts: sources %+v tasks %v", personal.Sources, personal.Tasks)
	}
}

func TestHealthIsKeptForAMinute(t *testing.T) {
	f := fixture(t)
	runs, fail := 0, false
	d := f.deps
	d.Health = func(context.Context) (health.Report, error) {
		runs++
		if fail {
			return health.Report{}, errors.New("provider down")
		}
		return health.Report{Issues: []health.Issue{}, CheckedAt: f.clock.Now()}, nil
	}
	cs := connect(t, New(d), f.everything)
	first := result[HealthReport](t, cs, "get_health", nil)
	result[HealthReport](t, cs, "get_health", nil)
	if runs != 1 || first.Notice != notice || first.CheckedAt != "2026-12-11T09:00:00-03:00" {
		t.Fatalf("runs %d, report %+v", runs, first)
	}
	f.clock.Advance(time.Minute)
	result[HealthReport](t, cs, "get_health", nil)
	if runs != 2 {
		t.Fatalf("after a minute: %d runs", runs)
	}
	f.clock.Advance(time.Minute)
	fail = true
	if text, failed := call(t, cs, "get_health", nil); !failed || text != "internal error" {
		t.Errorf("failing check: %v %s", failed, text)
	}
	fail = false
	result[HealthReport](t, cs, "get_health", nil)
	if runs != 4 {
		t.Errorf("a failed check was kept: %d runs", runs)
	}
}

func TestStats(t *testing.T) {
	f := fixture(t)
	cs := connect(t, f.server, f.everything)
	if got := result[Stats](t, cs, "get_stats", nil); len(got.Days) != 14 || len(got.Sources) != 2 {
		t.Errorf("default: %d days, %+v", len(got.Days), got.Sources)
	}
	if got := result[Stats](t, cs, "get_stats", map[string]any{"days": 7}); len(got.Days) != 7 || got.Days[6].Date != "2026-12-11" {
		t.Errorf("7 days: %+v", got.Days)
	}
	for _, days := range []int{91, -1} {
		if text, failed := call(t, cs, "get_stats", map[string]any{"days": days}); !failed || !strings.Contains(text, "days must be between 1 and 90") {
			t.Errorf("days %d: %v %s", days, failed, text)
		}
	}
}

func TestLaneTokensGetNoHealthOrStats(t *testing.T) {
	f := fixture(t)
	cs := connect(t, f.server, f.work)
	for _, name := range toolNames(t, cs) {
		if name == "get_health" || name == "get_stats" {
			t.Errorf("a lane token is offered %s", name)
		}
	}
	for _, name := range []string{"get_health", "get_stats"} {
		if text, failed := call(t, cs, name, nil); !failed {
			t.Errorf("a lane token called %s: %s", name, text)
		}
	}
	if *f.healthRuns != 0 {
		t.Errorf("health ran %d times", *f.healthRuns)
	}
}
