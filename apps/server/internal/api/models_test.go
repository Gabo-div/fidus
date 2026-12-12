package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Gabo-div/n8n-assistant/server/internal/providers"
)

func TestModelsCanBeListedBeforeAndAfterSavingAnAgent(t *testing.T) {
	var keys []string
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		keys = append(keys, r.Header.Get("Authorization"))
		json.NewEncoder(w).Encode(map[string]any{"data": []any{map[string]any{"id": "m1"}}})
	}))
	defer api.Close()
	h := newHarness(t)
	h.login()

	res := decode[providers.ModelList](t, h.do("POST", "/api/providers/models", map[string]any{"kind": "openai", "base_url": api.URL, "api_key": "sk-new"}))
	if !res.OK || len(res.Models) != 1 || keys[0] != "Bearer sk-new" {
		t.Fatalf("before saving: %+v %v", res, keys)
	}

	agent := decode[providers.Provider](t, h.do("POST", "/api/providers", map[string]any{"name": "Router", "kind": "openai", "base_url": api.URL, "model": "m1", "api_key": "sk-saved"}))
	res = decode[providers.ModelList](t, h.do("POST", "/api/providers/models", map[string]any{"kind": "openai", "base_url": api.URL, "provider_id": agent.ID}))
	if !res.OK || keys[1] != "Bearer sk-saved" {
		t.Fatalf("the saved key is used for the saved address: %+v %v", res, keys)
	}

	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		keys = append(keys, r.Header.Get("Authorization"))
		w.Write([]byte(`{"data":[]}`))
	}))
	defer other.Close()
	h.do("POST", "/api/providers/models", map[string]any{"kind": "openai", "base_url": other.URL, "provider_id": agent.ID})
	if keys[len(keys)-1] != "" {
		t.Fatal("the saved key never goes to another address")
	}
	if rec := h.do("POST", "/api/providers/models", map[string]any{"kind": "openai", "base_url": "not a url"}); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("bad url: %d", rec.Code)
	}
}
