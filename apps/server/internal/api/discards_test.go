package api

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/tasks"
)

func TestTheOwnerSaysWhyADiscardHappenedAndCanForgetIt(t *testing.T) {
	h := newHarness(t)
	h.login()
	ctx := context.Background()
	var agent, src int64
	h.db.QueryRow(`INSERT INTO ai_providers (name, kind, base_url, model, created_at, updated_at) VALUES ('work', 'openai', 'x', 'm', 0, 0) RETURNING id`).Scan(&agent)
	h.db.QueryRow(`INSERT INTO sources (name, kind, enabled, provider_id, created_at, updated_at) VALUES ('Slack', 'slack', 0, ?, 0, 0) RETURNING id`, agent).Scan(&src)
	store := tasks.NewStore(h.db, time.Now)
	p, _ := store.Create(ctx, tasks.New{Title: "Weekly promo", SourceID: &src})
	if rec := h.do("POST", "/api/tasks/"+itoa(p.ID)+"/discard", nil); rec.Code != http.StatusNoContent {
		t.Fatalf("discard: %d", rec.Code)
	}

	why := "/api/tasks/" + itoa(p.ID) + "/discard"
	if code := h.do("PUT", why, map[string]any{"reason": "spam"}).Code; code != http.StatusUnprocessableEntity {
		t.Fatalf("unknown reason: %d", code)
	}
	if code := h.do("PUT", why, map[string]any{"reason": "noise", "extra": 1}).Code; code != http.StatusBadRequest {
		t.Fatalf("unknown field: %d", code)
	}
	if code := h.do("PUT", "/api/tasks/999/discard", map[string]any{"reason": "noise"}).Code; code != http.StatusNotFound {
		t.Fatalf("never discarded: %d", code)
	}
	if rec := h.do("PUT", why, map[string]any{"reason": "noise", "note": "newsletters are never tasks"}); rec.Code != http.StatusNoContent {
		t.Fatalf("explain: %d %s", rec.Code, rec.Body)
	}

	list := decode[DiscardList](t, h.do("GET", "/api/providers/"+itoa(agent)+"/discards", nil))
	if len(list.Discards) != 1 || list.Discards[0].Reason != tasks.ReasonNoise || list.Discards[0].Note != "newsletters are never tasks" {
		t.Fatalf("list %+v", list)
	}
	gone := "/api/discards/" + itoa(list.Discards[0].ID)
	if code := h.do("DELETE", gone, nil).Code; code != http.StatusNoContent {
		t.Fatalf("forget: %d", code)
	}
	if code := h.do("DELETE", gone, nil).Code; code != http.StatusNotFound {
		t.Fatalf("forget twice: %d", code)
	}
	if list := decode[DiscardList](t, h.do("GET", "/api/providers/"+itoa(agent)+"/discards", nil)); len(list.Discards) != 0 {
		t.Fatalf("after forgetting %+v", list)
	}
}
