package api

import (
	"testing"

	"github.com/Gabo-div/n8n-assistant/server/internal/auth"
	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
)

func TestAGoogleSignInBelongsToTheSessionThatStartedIt(t *testing.T) {
	h := newHarness(t)
	h.login()
	src := decode[sources.Source](t, h.do("POST", "/api/sources", map[string]any{"name": "Gmail", "kind": "gmail"}))
	h.do("POST", "/api/sources/"+itoa(src.ID)+"/connect", nil)
	if len(h.google.sessions) != 1 || h.google.sessions[0] != auth.SessionKey(h.cookie.Value) {
		t.Fatalf("sign-in bound to %q", h.google.sessions)
	}
}
