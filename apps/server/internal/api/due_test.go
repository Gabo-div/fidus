package api

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/tasks"
)

func TestTheOwnerAcceptsOrDismissesAProposedDate(t *testing.T) {
	h := newHarness(t)
	h.login()
	ctx := context.Background()
	store := tasks.NewStore(h.db, time.Now)
	task, _ := store.Create(ctx, tasks.New{Title: "Send the report", Status: tasks.StatusTodo})
	friday := time.Date(2026, 12, 18, 17, 0, 0, 0, time.UTC)
	store.AddUpdate(ctx, task.ID, tasks.Update{Note: "Friday", ProposedDue: &friday})

	rec := h.do("POST", "/api/tasks/"+itoa(task.ID)+"/due/accept", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("accept: %d %s", rec.Code, rec.Body)
	}
	if got := decode[tasks.Task](t, rec); got.Due == nil || !got.Due.Equal(friday) || got.ProposedDue != nil {
		t.Fatalf("accepted %+v", got)
	}
	if code := h.do("POST", "/api/tasks/"+itoa(task.ID)+"/due/accept", nil).Code; code != http.StatusConflict {
		t.Fatalf("nothing to accept: %d", code)
	}
	store.AddUpdate(ctx, task.ID, tasks.Update{Note: "Monday", ProposedDue: ptrOf(friday.AddDate(0, 0, 3))})
	rec = h.do("POST", "/api/tasks/"+itoa(task.ID)+"/due/dismiss", nil)
	if got := decode[tasks.Task](t, rec); rec.Code != http.StatusOK || !got.Due.Equal(friday) || got.ProposedDue != nil {
		t.Fatalf("dismissed %d %+v", rec.Code, got)
	}
}

func ptrOf[T any](v T) *T { return &v }
