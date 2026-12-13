package providers

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestModelsAreListedFromAnOpenAICompatibleAPI(t *testing.T) {
	var auth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" {
			t.Errorf("path %s", r.URL.Path)
		}
		auth = r.Header.Get("Authorization")
		json.NewEncoder(w).Encode(map[string]any{"data": []any{
			map[string]any{"id": "openai/gpt-x", "name": "GPT X"},
			map[string]any{"id": "anthropic/claude-y"},
		}})
	}))
	defer srv.Close()
	res := ListModels(context.Background(), srv.Client(), KindOpenAI, srv.URL+"/v1/", "sk-test")
	if !res.OK || len(res.Models) != 2 || auth != "Bearer sk-test" {
		t.Fatalf("result %+v auth %q", res, auth)
	}
	if res.Models[0].ID != "anthropic/claude-y" || res.Models[0].Name != "anthropic/claude-y" || res.Models[1].Name != "GPT X" {
		t.Fatalf("sorted by id, named by id when there is no name: %+v", res.Models)
	}
}

func TestModelErrorsSayWhatIsWrong(t *testing.T) {
	denied := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusUnauthorized) }))
	defer denied.Close()
	if res := ListModels(context.Background(), denied.Client(), KindOpenAI, denied.URL, "bad"); res.OK || res.Error != "The API key was rejected." {
		t.Fatalf("401: %+v", res)
	}
	garbage := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("<html>")) }))
	defer garbage.Close()
	if res := ListModels(context.Background(), garbage.Client(), KindOpenAI, garbage.URL, ""); res.OK || res.Error == "" {
		t.Fatalf("not an API: %+v", res)
	}
	if res := ListModels(context.Background(), http.DefaultClient, KindOpenAI, "http://127.0.0.1:1", ""); res.OK || res.Error == "" {
		t.Fatalf("unreachable: %+v", res)
	}
}

func claudeService(t *testing.T, loggedIn bool) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/health":
			if !loggedIn {
				w.WriteHeader(http.StatusServiceUnavailable)
			}
			json.NewEncoder(w).Encode(map[string]any{"ok": loggedIn, "logged_in": loggedIn})
		case "/models":
			json.NewEncoder(w).Encode(map[string]any{"data": []any{map[string]any{"id": "sonnet", "name": "Sonnet (latest)"}, map[string]any{"id": "claude-opus-5-5", "name": "Claude Opus 5.5"}}, "default": "haiku"})
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestTheClaudeServiceListsItsModelsWhenItIsSignedIn(t *testing.T) {
	srv := claudeService(t, true)
	res := ListModels(context.Background(), srv.Client(), KindClaudeCode, srv.URL, "t")
	if !res.OK || len(res.Models) != 2 || res.Models[0].ID != "claude-opus-5-5" {
		t.Fatalf("result %+v", res)
	}
}

func TestTheClaudeServiceSaysWhenItCannotRun(t *testing.T) {
	out := claudeService(t, false)
	if res := ListModels(context.Background(), out.Client(), KindClaudeCode, out.URL, ""); res.OK || !strings.Contains(res.Error, "not signed in") {
		t.Fatalf("signed out: %+v", res)
	}
	if res := ListModels(context.Background(), http.DefaultClient, KindClaudeCode, "http://127.0.0.1:1", ""); res.OK || !strings.Contains(res.Error, "claude service") {
		t.Fatalf("down: %+v", res)
	}
}

func TestAnOlderClaudeServiceStillOffersTheAliases(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/health" {
			json.NewEncoder(w).Encode(map[string]any{"ok": true, "logged_in": true})
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()
	res := ListModels(context.Background(), srv.Client(), KindClaudeCode, srv.URL, "t")
	if !res.OK || len(res.Models) != 3 || res.Models[0].ID != "haiku" {
		t.Fatalf("result %+v", res)
	}
}

func TestTheClaudeServiceIsAskedWithTheAgentsToken(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		signedIn := r.Header.Get("Authorization") == "Bearer sk-ant-oat-1"
		if r.URL.Path == "/health" {
			json.NewEncoder(w).Encode(map[string]any{"ok": signedIn, "logged_in": signedIn})
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"data": []map[string]string{{"id": "haiku", "name": "Haiku"}}})
	}))
	defer srv.Close()
	if res := ListModels(context.Background(), srv.Client(), KindClaudeCode, srv.URL, "sk-ant-oat-1"); !res.OK {
		t.Fatalf("with the token: %+v", res)
	}
	if res := ListModels(context.Background(), srv.Client(), KindClaudeCode, srv.URL, ""); res.OK || !strings.Contains(res.Error, "Claude Code token") {
		t.Fatalf("without it: %+v", res)
	}
}

func TestAClaudeServiceSignedInOnItsOwnStillNeedsTheAgentsToken(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/health" {
			json.NewEncoder(w).Encode(map[string]any{"ok": true, "logged_in": true})
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"data": []map[string]string{{"id": "haiku", "name": "Haiku"}}})
	}))
	defer srv.Close()
	if res := ListModels(context.Background(), srv.Client(), KindClaudeCode, srv.URL, ""); res.OK || !strings.Contains(res.Error, "Claude Code token") {
		t.Fatalf("without a token: %+v", res)
	}
}
