package api

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/outputs"
)

func botServer(t *testing.T) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/bot1:good/getMe":
			json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": map[string]any{"username": "fidus_bot"}})
		case "/bot1:good/getUpdates":
			json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": []any{}})
		default:
			w.WriteHeader(http.StatusUnauthorized)
			json.NewEncoder(w).Encode(map[string]any{"ok": false, "error_code": 401, "description": "Unauthorized"})
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestOutputsLifecycle(t *testing.T) {
	bot := botServer(t)
	h := newHarnessWithDB(t, func(d *Deps, conn *sql.DB) {
		d.Outputs = outputs.NewService(outputs.NewStore(conn, time.Now), d.Box, outputs.Bot{HTTP: bot.Client(), Base: bot.URL},
			d.Tasks, d.Memory, time.UTC, "", time.Now)
	})
	h.login()

	if rec := h.do("POST", "/api/outputs", map[string]any{"name": "Phone", "token": "1:bad", "times": []string{"08:00"}, "days": []int{1}}); rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "token") {
		t.Fatalf("bad token: %d %s", rec.Code, rec.Body)
	}
	if rec := h.do("POST", "/api/outputs", map[string]any{"name": "Phone", "token": "1:good", "times": []string{"8am"}, "days": []int{1}}); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("bad time: %d", rec.Code)
	}
	rec := h.do("POST", "/api/outputs", map[string]any{"name": "Phone", "token": "1:good", "times": []string{"08:00", "18:00"}, "days": []int{1, 2, 3, 4, 5}})
	if rec.Code != http.StatusCreated || strings.Contains(rec.Body.String(), "1:good") {
		t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}
	out := decode[outputs.Output](t, rec)
	path := "/api/outputs/" + itoa(out.ID)

	list := decode[OutputList](t, h.do("GET", "/api/outputs", nil))
	if len(list.Outputs) != 1 || list.Outputs[0].Account != "@fidus_bot" {
		t.Fatalf("list %+v", list)
	}
	link := decode[outputs.LinkStatus](t, h.do("GET", path+"/link", nil))
	if link.Status != outputs.StatusPending || !strings.HasPrefix(link.URL, "https://t.me/fidus_bot?start=") {
		t.Fatalf("link %+v", link)
	}
	if rec := h.do("PATCH", path, map[string]any{"enabled": true}); rec.Code != http.StatusConflict {
		t.Fatalf("enable before linking: %d", rec.Code)
	}
	if rec := h.do("POST", path+"/send", nil); rec.Code != http.StatusConflict {
		t.Fatalf("send before linking: %d", rec.Code)
	}
	got := decode[outputs.Output](t, h.do("PATCH", path, map[string]any{"times": []string{"07:30"}, "name": "Morning"}))
	if got.Name != "Morning" || len(got.Times) != 1 || got.Times[0] != "07:30" {
		t.Fatalf("patch %+v", got)
	}
	if rec := h.do("PATCH", path, map[string]any{"days": []int{9}}); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("bad day: %d", rec.Code)
	}
	if rec := h.do("DELETE", path, nil); rec.Code != http.StatusNoContent {
		t.Fatalf("delete: %d", rec.Code)
	}
	if rec := h.do("GET", path+"/link", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("gone: %d", rec.Code)
	}
}
