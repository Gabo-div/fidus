package notion

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Gabo-div/n8n-assistant/server/internal/memory"
	"github.com/Gabo-div/n8n-assistant/server/internal/tasks"
	"github.com/Gabo-div/n8n-assistant/server/internal/testutil"
)

func title(name, text string) map[string]any {
	return map[string]any{name: map[string]any{"type": "title", "title": []any{map[string]any{"plain_text": text}}}}
}

func page(id string, props ...map[string]any) map[string]any {
	all := map[string]any{}
	for _, p := range props {
		for k, v := range p {
			all[k] = v
		}
	}
	return map[string]any{"id": id, "properties": all}
}

func sel(name, value string) map[string]any {
	return map[string]any{name: map[string]any{"type": "select", "select": map[string]any{"name": value}}}
}

func date(name, start string) map[string]any {
	return map[string]any{name: map[string]any{"type": "date", "date": map[string]any{"start": start}}}
}

func text(name, value string) map[string]any {
	return map[string]any{name: map[string]any{"type": "rich_text", "rich_text": []any{map[string]any{"plain_text": value}}}}
}

func fakeNotion(t *testing.T) *httptest.Server {
	pages := map[string][][]any{
		"tasks-ds": {
			{page("t1", title("Task", "Pay rent"), sel("Status", "To do"), sel("Area", "Personal"), date("Due", "2026-12-20")),
				page("t2", title("Task", "Review PR 12"), sel("Status", "In progress"), sel("Area", "Work"), date("Due", "2026-12-14T15:00:00.000-04:00"))},
			{page("t3", title("Task", "Contract from Ana"), sel("Status", "Waiting"), text("Counterpart", "Ana")),
				page("t4", title("Task", "Old done"), sel("Status", "Done")),
				page("t5", title("Task", "Maybe"), sel("Status", "To review"))},
		},
		"memory-ds": {
			{page("f1", title("Fact", "Mom's birthday is May 3"), sel("Status", "Confirmed"), sel("Area", "General")),
				page("f2", title("Fact", "Ana is my boss"), sel("Status", "Proposed")),
				page("f3", title("Fact", "Wrong"), sel("Status", "Rejected"))},
		},
	}
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer secret" || r.Header.Get("Notion-Version") != Version {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		ds := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1/data_sources/"), "/query")
		var body struct {
			StartCursor string `json:"start_cursor"`
		}
		json.NewDecoder(r.Body).Decode(&body)
		i := 0
		if body.StartCursor == "next" {
			i = 1
		}
		res := map[string]any{"results": pages[ds][i], "has_more": i+1 < len(pages[ds])}
		if i+1 < len(pages[ds]) {
			res["next_cursor"] = "next"
		}
		json.NewEncoder(w).Encode(res)
	}))
}

func TestImportBringsOpenTasksAndKeptFacts(t *testing.T) {
	srv := fakeNotion(t)
	defer srv.Close()
	conn := testutil.DB(t)
	clock := testutil.NewClock()
	ts, ms := tasks.NewStore(conn, clock.Now), memory.NewStore(conn, clock.Now)
	imp := Importer{Client: Client{HTTP: srv.Client(), Base: srv.URL + "/v1", Token: "secret"}, DB: conn, Tasks: ts, Memory: ms}
	ctx := context.Background()

	res, err := imp.Run(ctx, "tasks-ds", "memory-ds")
	if err != nil {
		t.Fatal(err)
	}
	if res.Tasks != 4 || res.Facts != 2 || res.Skipped != 2 {
		t.Fatalf("result %+v", res)
	}
	list, _ := ts.List(ctx, tasks.Filter{})
	got := map[string]tasks.Task{}
	for _, task := range list {
		got[task.Title] = task
	}
	if g := got["Pay rent"]; g.Status != tasks.StatusTodo || g.Area != "Personal" || g.Due == nil || g.Due.Format("2006-01-02") != "2026-12-20" {
		t.Fatalf("pay rent %+v", g)
	}
	if g := got["Review PR 12"]; g.Status != tasks.StatusDoing || g.Due == nil || g.Due.UTC().Hour() != 19 {
		t.Fatalf("timed task %+v", g)
	}
	if g := got["Contract from Ana"]; g.Status != tasks.StatusWaiting || !strings.Contains(g.Notes, "Ana") {
		t.Fatalf("waiting %+v", g)
	}
	if g := got["Maybe"]; g.Status != tasks.StatusReview {
		t.Fatalf("review %+v", g)
	}
	if _, ok := got["Old done"]; ok {
		t.Fatal("done tasks stay in Notion")
	}
	facts, _ := ms.List(ctx, memory.Filter{})
	if len(facts) != 2 {
		t.Fatalf("facts %+v", facts)
	}

	again, err := imp.Run(ctx, "tasks-ds", "memory-ds")
	if err != nil || again.Tasks != 0 || again.Facts != 0 {
		t.Fatalf("a second run imports nothing twice: %+v %v", again, err)
	}
}

func TestImportReportsABadToken(t *testing.T) {
	srv := fakeNotion(t)
	defer srv.Close()
	conn := testutil.DB(t)
	clock := testutil.NewClock()
	imp := Importer{Client: Client{HTTP: srv.Client(), Base: srv.URL + "/v1", Token: "wrong"}, DB: conn, Tasks: tasks.NewStore(conn, clock.Now), Memory: memory.NewStore(conn, clock.Now)}
	if _, err := imp.Run(context.Background(), "tasks-ds", "memory-ds"); err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatalf("got %v", err)
	}
}
