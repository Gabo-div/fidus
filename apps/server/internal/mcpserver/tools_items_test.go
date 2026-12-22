package mcpserver

import (
	"context"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/Gabo-div/n8n-assistant/server/internal/activity"
	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
	"github.com/Gabo-div/n8n-assistant/server/internal/tasks"
)

func titles(list []TaskSummary) string {
	out := []string{}
	for _, t := range list {
		out = append(out, t.Title)
	}
	return strings.Join(out, ",")
}

func hasTitle(list []TaskSummary, title string) bool {
	return strings.Contains(","+titles(list)+",", ","+title+",")
}

func TestListTasks(t *testing.T) {
	f := fixture(t)
	all := connect(t, f.server, f.everything)
	if got := result[TaskList](t, all, "list_tasks", nil); got.Page.Total != 4 || len(got.Tasks) != 4 || got.Notice != notice {
		t.Fatalf("everything: %s %+v", titles(got.Tasks), got.Page)
	}
	work := result[TaskList](t, connect(t, f.server, f.work), "list_tasks", nil)
	if len(work.Tasks) != 2 || !hasTitle(work.Tasks, "WORK deploy") || !hasTitle(work.Tasks, "Plan trip") {
		t.Errorf("work: %s", titles(work.Tasks))
	}
	personal := result[TaskList](t, connect(t, f.server, f.personal), "list_tasks", nil)
	if len(personal.Tasks) != 3 || hasTitle(personal.Tasks, "WORK deploy") {
		t.Errorf("personal: %s", titles(personal.Tasks))
	}

	if got := result[TaskList](t, all, "list_tasks", map[string]any{"status": "review"}); titles(got.Tasks) != "WORK deploy" {
		t.Errorf("status review: %s", titles(got.Tasks))
	}
	if text, failed := call(t, all, "list_tasks", map[string]any{"status": "nope"}); !failed || !strings.Contains(text, "unknown status") {
		t.Errorf("unknown status: %v %s", failed, text)
	}
	if got := result[TaskList](t, all, "list_tasks", map[string]any{"query": "DEPLOY"}); titles(got.Tasks) != "WORK deploy" {
		t.Errorf("query: %s", titles(got.Tasks))
	}
	if got := result[TaskList](t, all, "list_tasks", map[string]any{"source_id": f.jira.ID}); titles(got.Tasks) != "WORK deploy" {
		t.Errorf("source_id: %s", titles(got.Tasks))
	}
	if got := result[TaskList](t, all, "list_tasks", map[string]any{"due_before": "2026-12-20"}); titles(got.Tasks) != "PERSONAL milk" {
		t.Errorf("due_before 20: %s", titles(got.Tasks))
	}
	if got := result[TaskList](t, all, "list_tasks", map[string]any{"due_before": "2026-12-18"}); len(got.Tasks) != 0 {
		t.Errorf("due_before 18: %s", titles(got.Tasks))
	}
	if text, failed := call(t, all, "list_tasks", map[string]any{"due_before": "tomorrow"}); !failed || !strings.Contains(text, "due_before must be a date like 2026-12-31") {
		t.Errorf("bad date: %v %s", failed, text)
	}
	milk := result[TaskList](t, all, "list_tasks", map[string]any{"query": "milk"}).Tasks[0]
	if milk.Due == nil || *milk.Due != "2026-12-18T00:00:00-03:00" || milk.SourceID != nil || milk.Area != "Home" {
		t.Errorf("milk: %+v", milk)
	}
}

// TestPaging is Review Focus 4: limits out of range never break a list.
func TestPaging(t *testing.T) {
	f := fixture(t)
	cs := connect(t, f.server, f.everything)
	one := result[TaskList](t, cs, "list_tasks", map[string]any{"limit": 1})
	if len(one.Tasks) != 1 || one.Page.Total != 4 || !one.Page.More {
		t.Errorf("limit 1: %d %+v", len(one.Tasks), one.Page)
	}
	huge := result[TaskList](t, cs, "list_tasks", map[string]any{"limit": 10000})
	if len(huge.Tasks) != 4 || huge.Page.More {
		t.Errorf("limit 10000: %d %+v", len(huge.Tasks), huge.Page)
	}
	past := result[TaskList](t, cs, "list_tasks", map[string]any{"offset": 99})
	if len(past.Tasks) != 0 || past.Page.Total != 4 || past.Page.More || past.Page.Offset != 99 {
		t.Errorf("offset 99: %d %+v", len(past.Tasks), past.Page)
	}
	for _, args := range []map[string]any{{"limit": -1}, {"offset": -1}} {
		if text, failed := call(t, cs, "list_tasks", args); !failed || !strings.Contains(text, "limit and offset cannot be negative") {
			t.Errorf("%v: %v %s", args, failed, text)
		}
	}
	if got := result[ActivityList](t, cs, "list_activity", map[string]any{"limit": 2, "offset": 1}); len(got.Activity) != 2 || !got.Page.More {
		t.Errorf("activity page: %d %+v", len(got.Activity), got.Page)
	}
}

func TestPaginate(t *testing.T) {
	all := make([]int, 250)
	if got, p, _ := paginate(all, 0, 0); len(got) != 50 || p.Total != 250 || !p.More {
		t.Errorf("default: %d %+v", len(got), p)
	}
	if got, p, _ := paginate(all, 500, 100); len(got) != 150 || p.More {
		t.Errorf("capped: %d %+v", len(got), p)
	}
	if got, p, _ := paginate(all, 200, 0); len(got) != 200 || !p.More {
		t.Errorf("200: %d %+v", len(got), p)
	}
}

func bodies(list []Message) string {
	out := []string{}
	for _, m := range list {
		out = append(out, m.Body)
	}
	return strings.Join(out, ",")
}

func details(list []HistoryEntry) string {
	out := []string{}
	for _, e := range list {
		out = append(out, string(e.Kind)+":"+e.Detail)
	}
	return strings.Join(out, ",")
}

func TestGetTask(t *testing.T) {
	f := fixture(t)
	args := map[string]any{"id": f.trip.ID}
	all := result[TaskDetail](t, connect(t, f.server, f.everything), "get_task", args)
	if all.Task.Title != "Plan trip" || all.Task.Status != "doing" || len(all.Messages) != 2 || all.LeftOut != 0 || all.Notice != notice {
		t.Fatalf("everything: %+v", all)
	}
	for _, want := range []string{"WORK note", "PERSONAL note", "task_moved:"} {
		if !strings.Contains(details(all.History), want) {
			t.Errorf("everything history misses %q: %s", want, details(all.History))
		}
	}

	check := func(label string) {
		t.Helper()
		work := result[TaskDetail](t, connect(t, f.server, f.work), "get_task", args)
		if bodies(work.Messages) != "WORK update" {
			t.Errorf("%s: work messages %s", label, bodies(work.Messages))
		}
		for _, e := range work.History {
			if e.SourceID == nil || *e.SourceID != f.jira.ID {
				t.Errorf("%s: work history has %+v", label, e)
			}
		}
		if !strings.Contains(details(work.History), "WORK note") {
			t.Errorf("%s: work history misses its note: %s", label, details(work.History))
		}
		shown := len(work.Messages) + len(work.History)
		if work.LeftOut != len(all.Messages)+len(all.History)-shown || work.LeftOut < 3 {
			t.Errorf("%s: left out %d, shown %d of %d", label, work.LeftOut, shown, len(all.Messages)+len(all.History))
		}
	}
	check("both sources")
	if err := f.sources.Delete(context.Background(), f.whatsapp.ID); err != nil {
		t.Fatal(err)
	}
	check("personal source deleted")

	work := connect(t, f.server, f.work)
	for _, id := range []int64{f.dentist.ID, 99999} {
		if text, failed := call(t, work, "get_task", map[string]any{"id": id}); !failed || !strings.Contains(text, "no task with that id") {
			t.Errorf("task %d: %v %s", id, failed, text)
		}
	}
}

// TestGetTaskCutsLongText is Review Focus 3: a cut never splits a character.
func TestGetTaskCutsLongText(t *testing.T) {
	f := fixture(t)
	ctx := context.Background()
	long := strings.Repeat("ñ", 2500) + "🙂"
	notes := strings.Repeat("n", 5000)
	task, err := f.tasks.Create(ctx, tasks.New{Title: "Long", Status: tasks.StatusTodo, Notes: notes, SourceID: &f.jira.ID,
		Context: []tasks.Context{{Kind: tasks.ContextMessage, Body: long, SentAt: f.clock.Now().Add(-48 * time.Hour)}}})
	if err != nil {
		t.Fatal(err)
	}
	many := []tasks.Context{}
	for i := range 24 {
		many = append(many, tasks.Context{Kind: tasks.ContextMessage, Body: "short", SentAt: f.clock.Now().Add(time.Duration(i) * time.Minute)})
	}
	if _, err := f.tasks.AddUpdate(ctx, task.ID, tasks.Update{SourceID: &f.jira.ID, Context: many}); err != nil {
		t.Fatal(err)
	}
	got := result[TaskDetail](t, connect(t, f.server, f.everything), "get_task", map[string]any{"id": task.ID})
	if len(got.Messages) != 20 || got.MessagesNotShown != 5 {
		t.Fatalf("%d messages, %d not shown", len(got.Messages), got.MessagesNotShown)
	}
	if got.Messages[0].Body != "short" {
		t.Errorf("the newest messages come first: %q", got.Messages[0].Body)
	}
	if n := utf8.RuneCountInString(got.Task.Notes); n != 4000+utf8.RuneCountInString(cutMark) || !strings.HasSuffix(got.Task.Notes, cutMark) {
		t.Errorf("notes have %d characters", n)
	}

	cut := clip(long, 2000)
	if !utf8.ValidString(cut) || utf8.RuneCountInString(cut) != 2000+utf8.RuneCountInString(cutMark) || !strings.HasPrefix(cut, "ññ") {
		t.Errorf("clip: %d characters, valid %v", utf8.RuneCountInString(cut), utf8.ValidString(cut))
	}
	if clip("short", 2000) != "short" {
		t.Error("clip changed a short text")
	}

	oldest := connect(t, f.server, f.everything)
	if _, err := f.tasks.AddUpdate(ctx, f.deploy.ID, tasks.Update{SourceID: &f.jira.ID,
		Context: []tasks.Context{{Kind: tasks.ContextMessage, Body: long, SentAt: f.clock.Now()}}}); err != nil {
		t.Fatal(err)
	}
	deploy := result[TaskDetail](t, oldest, "get_task", map[string]any{"id": f.deploy.ID})
	if body := deploy.Messages[0].Body; utf8.RuneCountInString(body) != 2000+utf8.RuneCountInString(cutMark) || !utf8.ValidString(body) {
		t.Errorf("message body has %d characters", utf8.RuneCountInString(body))
	}
}

func factTexts(list []FactSummary) string {
	out := []string{}
	for _, f := range list {
		out = append(out, f.Text)
	}
	return strings.Join(out, ",")
}

func TestListFacts(t *testing.T) {
	f := fixture(t)
	all := result[FactList](t, connect(t, f.server, f.everything), "list_facts", nil)
	if len(all.Facts) != 3 || all.Notice != notice {
		t.Errorf("everything: %s", factTexts(all.Facts))
	}
	work := result[FactList](t, connect(t, f.server, f.work), "list_facts", nil)
	if got := factTexts(work.Facts); len(work.Facts) != 2 || !strings.Contains(got, "WORK fact") || !strings.Contains(got, "Shared fact") {
		t.Errorf("work: %s", got)
	}
	cs := connect(t, f.server, f.everything)
	if got := result[FactList](t, cs, "list_facts", map[string]any{"status": "proposed"}); factTexts(got.Facts) != "PERSONAL fact" {
		t.Errorf("proposed: %s", factTexts(got.Facts))
	}
	if got := result[FactList](t, cs, "list_facts", map[string]any{"query": "shared"}); factTexts(got.Facts) != "Shared fact" {
		t.Errorf("query: %s", factTexts(got.Facts))
	}
	if text, failed := call(t, cs, "list_facts", map[string]any{"status": "maybe"}); !failed || !strings.Contains(text, "unknown status") {
		t.Errorf("unknown status: %v %s", failed, text)
	}
	for _, fact := range all.Facts {
		if fact.Replaces == nil {
			t.Errorf("%q has a null replaces", fact.Text)
		}
	}
}

func TestListActivity(t *testing.T) {
	f := fixture(t)
	all := result[ActivityList](t, connect(t, f.server, f.everything), "list_activity", map[string]any{"limit": 200})
	stored, err := f.activity.List(context.Background(), 1000)
	if err != nil {
		t.Fatal(err)
	}
	if len(all.Activity) != len(stored) || all.Notice != notice {
		t.Fatalf("everything: %d of %d", len(all.Activity), len(stored))
	}
	work := result[ActivityList](t, connect(t, f.server, f.work), "list_activity", map[string]any{"limit": 200})
	note := false
	for _, e := range work.Activity {
		if strings.Contains(e.Subject+e.Detail, "PERSONAL") {
			t.Errorf("work gets %+v", e)
		}
		if e.TaskID != nil && *e.TaskID == f.trip.ID && e.Kind == activity.KindTaskMoved {
			t.Errorf("work gets the owner's move of a shared task")
		}
		note = note || e.Detail == "WORK note"
	}
	if !note {
		t.Error("work misses its note")
	}
}

// TestReroutingTakesEffectAtOnce is Review Focus 5.
func TestReroutingTakesEffectAtOnce(t *testing.T) {
	f := fixture(t)
	cs := connect(t, f.server, f.work)
	if got := result[TaskList](t, cs, "list_tasks", nil); !hasTitle(got.Tasks, "WORK deploy") {
		t.Fatalf("before: %s", titles(got.Tasks))
	}
	if _, err := f.sources.Update(context.Background(), f.jira.ID, sources.Patch{ProviderID: &f.personalAgent.ID}); err != nil {
		t.Fatal(err)
	}
	if got := result[TaskList](t, cs, "list_tasks", nil); hasTitle(got.Tasks, "WORK deploy") {
		t.Errorf("after: %s", titles(got.Tasks))
	}
	if text, failed := call(t, cs, "get_task", map[string]any{"id": f.deploy.ID}); !failed || !strings.Contains(text, "no task with that id") {
		t.Errorf("get_task after: %v %s", failed, text)
	}
}
