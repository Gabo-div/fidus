package api

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/tasks"
)

func TestTheOwnerSnoozesAndWakesATask(t *testing.T) {
	h := newHarness(t)
	h.login()
	ctx := context.Background()
	store := tasks.NewStore(h.db, h.clock.Now)
	task, _ := store.Create(ctx, tasks.New{Title: "Renew passport", Status: tasks.StatusTodo})
	done, _ := store.Create(ctx, tasks.New{Title: "Done", Status: tasks.StatusDone})
	monday := h.clock.Now().Add(72 * time.Hour).UTC().Truncate(time.Second)

	rec := h.do("PUT", "/api/tasks/"+itoa(task.ID)+"/snooze", map[string]any{"until": monday})
	if got := decode[tasks.Task](t, rec); rec.Code != http.StatusOK || got.SnoozedUntil == nil || !got.SnoozedUntil.Equal(monday) {
		t.Fatalf("snooze: %d %+v", rec.Code, got)
	}
	rec = h.do("PUT", "/api/tasks/"+itoa(task.ID)+"/snooze", map[string]any{"until": nil})
	if got := decode[tasks.Task](t, rec); rec.Code != http.StatusOK || got.SnoozedUntil != nil {
		t.Fatalf("wake: %d %+v", rec.Code, got)
	}
	if code := h.do("PUT", "/api/tasks/"+itoa(task.ID)+"/snooze", map[string]any{"until": h.clock.Now().Add(-time.Hour)}).Code; code != http.StatusUnprocessableEntity {
		t.Fatalf("past: %d", code)
	}
	if code := h.do("PUT", "/api/tasks/"+itoa(done.ID)+"/snooze", map[string]any{"until": monday}).Code; code != http.StatusConflict {
		t.Fatalf("done: %d", code)
	}
	if code := h.do("PUT", "/api/tasks/999/snooze", map[string]any{"until": monday}).Code; code != http.StatusNotFound {
		t.Fatalf("missing: %d", code)
	}
}
