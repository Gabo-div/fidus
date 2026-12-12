package api

import (
	"net/http"
	"testing"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
)

func TestSourcesCarryTheirSyncInterval(t *testing.T) {
	h := newHarnessWith(t, func(d *Deps) { d.DefaultSync = 10 * time.Minute })
	h.login()
	src := decode[sources.Source](t, h.do("POST", "/api/sources", map[string]any{"name": "Gmail", "kind": "gmail", "sync_minutes": 15}))
	if src.SyncMinutes == nil || *src.SyncMinutes != 15 {
		t.Fatalf("created %+v", src)
	}
	list := decode[SourceList](t, h.do("GET", "/api/sources", nil))
	if list.DefaultSyncMinutes != 10 {
		t.Fatalf("default %+v", list)
	}
	path := "/api/sources/" + itoa(src.ID)
	if got := decode[sources.Source](t, h.do("PATCH", path, map[string]any{"sync_minutes": 60})); *got.SyncMinutes != 60 {
		t.Fatalf("patched %+v", got)
	}
	if got := decode[sources.Source](t, h.do("PATCH", path, map[string]any{"clear_sync_minutes": true})); got.SyncMinutes != nil {
		t.Fatalf("cleared %+v", got)
	}
	for _, bad := range []int{0, 1441} {
		if rec := h.do("PATCH", path, map[string]any{"sync_minutes": bad}); rec.Code != http.StatusUnprocessableEntity {
			t.Errorf("%d: %d", bad, rec.Code)
		}
	}
}
