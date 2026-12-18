package api

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/tasks"
)

func TestTheOwnerMakesATaskRepeat(t *testing.T) {
	h := newHarness(t)
	h.login()
	ctx := context.Background()
	store := tasks.NewStore(h.db, time.Now)
	undated, _ := store.Create(ctx, tasks.New{Title: "Someday", Status: tasks.StatusTodo})
	due := time.Now().Add(24 * time.Hour).UTC().Truncate(time.Second)
	dated, _ := store.Create(ctx, tasks.New{Title: "Pay rent", Status: tasks.StatusTodo, Due: &due})

	if rec := h.do("PATCH", "/api/tasks/"+itoa(undated.ID), map[string]any{"repeat": "weekly"}); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("repeat without a date: %d %s", rec.Code, rec.Body)
	}
	if rec := h.do("PATCH", "/api/tasks/"+itoa(dated.ID), map[string]any{"repeat": "hourly"}); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("unknown repeat: %d", rec.Code)
	}
	rec := h.do("PATCH", "/api/tasks/"+itoa(dated.ID), map[string]any{"repeat": "monthly"})
	if got := decode[tasks.Task](t, rec); rec.Code != http.StatusOK || got.Repeat != tasks.RepeatMonthly {
		t.Fatalf("set: %d %+v", rec.Code, got)
	}
	rec = h.do("PATCH", "/api/tasks/"+itoa(dated.ID), map[string]any{"repeat": "none"})
	if got := decode[tasks.Task](t, rec); rec.Code != http.StatusOK || got.Repeat != tasks.RepeatNone {
		t.Fatalf("stop: %d %+v", rec.Code, got)
	}
}

func TestANewTaskCanRepeat(t *testing.T) {
	h := newHarness(t)
	h.login()
	due := time.Now().Add(24 * time.Hour).UTC().Truncate(time.Second)
	rec := h.do("POST", "/api/tasks", map[string]any{"title": "Gym", "status": "todo", "due": due, "repeat": "weekly"})
	if got := decode[tasks.Task](t, rec); rec.Code != http.StatusCreated || got.Repeat != tasks.RepeatWeekly {
		t.Fatalf("create: %d %+v", rec.Code, got)
	}
	if rec := h.do("POST", "/api/tasks", map[string]any{"title": "x", "repeat": "weekly"}); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("no date: %d %s", rec.Code, rec.Body)
	}
}
