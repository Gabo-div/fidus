package api

import (
	"context"
	"database/sql"
	"net/http"
	"testing"

	"github.com/Gabo-div/n8n-assistant/server/internal/modes"
	"github.com/Gabo-div/n8n-assistant/server/internal/tasks"
	"github.com/Gabo-div/n8n-assistant/server/internal/testutil"
)

func withModes(t *testing.T) *harness {
	return newHarnessWithDB(t, func(d *Deps, conn *sql.DB) { d.Modes = modes.NewStore(conn, testutil.NewClock().Now) })
}

func TestModesLifecycle(t *testing.T) {
	h := withModes(t)
	h.login()
	m := decode[modes.Mode](t, h.do("POST", "/api/modes", map[string]any{"name": "Support rotation", "instructions": "HPC tickets first"}))
	if m.ID == 0 || m.Active {
		t.Fatalf("created %+v", m)
	}
	if rec := h.do("POST", "/api/modes", map[string]any{"name": "support rotation", "instructions": "x"}); rec.Code != http.StatusConflict {
		t.Fatalf("duplicate: %d", rec.Code)
	}
	if rec := h.do("POST", "/api/modes", map[string]any{"name": "", "instructions": "x"}); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("empty name: %d", rec.Code)
	}
	on := decode[modes.Mode](t, h.do("PATCH", "/api/modes/"+itoa(m.ID), map[string]any{"active": true}))
	if !on.Active || on.Name != "Support rotation" {
		t.Fatalf("patched %+v", on)
	}
	list := decode[ModeList](t, h.do("GET", "/api/modes", nil))
	if len(list.Modes) != 1 || !list.Modes[0].Active {
		t.Fatalf("list %+v", list)
	}
	if rec := h.do("PATCH", "/api/modes/"+itoa(m.ID), map[string]any{"provider_id": 999}); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("unknown agent: %d", rec.Code)
	}
	if rec := h.do("DELETE", "/api/modes/"+itoa(m.ID), nil); rec.Code != http.StatusNoContent {
		t.Fatalf("delete: %d", rec.Code)
	}
	if rec := h.do("PATCH", "/api/modes/"+itoa(m.ID), map[string]any{"active": false}); rec.Code != http.StatusNotFound {
		t.Fatalf("patch deleted: %d", rec.Code)
	}
}

func TestProbablyDoneTasksCanBeReopenedAndShowTheirUpdates(t *testing.T) {
	h := newHarness(t)
	h.login()
	store := tasks.NewStore(h.db, h.clock.Now)
	ctx := context.Background()
	task, _ := store.Create(ctx, tasks.New{Title: "Pay rent", Status: tasks.StatusWaiting})
	store.AddUpdate(ctx, task.ID, tasks.Update{Note: "The landlord confirmed it", LikelyDone: true,
		Context: []tasks.Context{{Kind: tasks.ContextMessage, Author: "Landlord", Body: "recibido", SentAt: h.clock.Now()}}})
	detail := decode[TaskDetail](t, h.do("GET", "/api/tasks/"+itoa(task.ID), nil))
	if detail.Task.Status != tasks.StatusLikelyDone || len(detail.Updates) != 1 || detail.Updates[0].Detail != "The landlord confirmed it" {
		t.Fatalf("detail %+v", detail)
	}
	back := decode[tasks.Task](t, h.do("POST", "/api/tasks/"+itoa(task.ID)+"/reopen", nil))
	if back.Status != tasks.StatusWaiting {
		t.Fatalf("reopened %+v", back)
	}
	if rec := h.do("POST", "/api/tasks/"+itoa(task.ID)+"/reopen", nil); rec.Code != http.StatusConflict {
		t.Fatalf("reopen twice: %d", rec.Code)
	}
	if rec := h.do("POST", "/api/tasks/"+itoa(task.ID)+"/move", map[string]any{"status": "likely_done"}); rec.Code != http.StatusOK {
		t.Fatalf("move to likely_done: %d", rec.Code)
	}
}
