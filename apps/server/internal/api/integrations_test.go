package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/integrations"
)

// wantJSONError fails unless rec is a JSON error with this status, never the web app.
func wantJSONError(t *testing.T, name string, rec *httptest.ResponseRecorder, status int) {
	t.Helper()
	if rec.Code != status || !strings.HasPrefix(rec.Header().Get("Content-Type"), "application/json") ||
		decode[ErrorResponse](t, rec).Error == "" {
		t.Errorf("%s: %d %q %s", name, rec.Code, rec.Header().Get("Content-Type"), rec.Body)
	}
}

// The API's path under other spellings is still not the web app's; its neighbours are.
var (
	misspelled = []string{"//integrations/v1/me", "/integrations//v1/me", "/integrations/./v1/me", "/integrations/v1/../x"}
	webPaths   = []string{"/integrations", "/integrations/", "/integrations/x", "/integrations/v1x", "/integrations/v2"}
)

func TestIntegrationsOff(t *testing.T) {
	h := newHarnessWith(t, func(d *Deps) { d.IntegrationsAPI = nil })
	for _, method := range []string{"GET", "POST", "PUT", "DELETE"} {
		for _, path := range []string{"/integrations/v1/me", "/integrations/v1", "/integrations/v1/"} {
			wantJSONError(t, method+" "+path, h.do(method, path, nil), http.StatusNotFound)
		}
	}
	for _, path := range misspelled {
		wantJSONError(t, path, h.do("GET", path, nil), http.StatusNotFound)
	}
	for _, path := range webPaths {
		if rec := h.do("GET", path, nil); rec.Code != http.StatusOK || rec.Body.String() != "<html>app</html>" {
			t.Errorf("%s is the web app's: %d %s", path, rec.Code, rec.Body)
		}
	}
}

// newIntegration makes an integration with no grants and returns its id and a key.
func (h *harness) newIntegration(name string) (int64, string) {
	h.t.Helper()
	ctx := context.Background()
	in, err := h.integrations.Create(ctx, name, integrations.Manifest{Capabilities: []integrations.Capability{integrations.SendStart}})
	if err != nil {
		h.t.Fatal(err)
	}
	_, key, err := h.integrations.IssueKey(ctx, in.ID, 0, integrations.WithCode)
	if err != nil {
		h.t.Fatal(err)
	}
	return in.ID, key
}

// program calls the integrations API as an outside program does, from addr and without the owner's cookie.
func (h *harness) program(addr, path, secret string) *httptest.ResponseRecorder {
	h.t.Helper()
	var headers []string
	if secret != "" {
		headers = []string{"Authorization", "Bearer " + secret}
	}
	return h.doFrom(addr, "GET", path, nil, headers...)
}

const mePath, programAddr = "/integrations/v1/me", "100.64.0.7:1"

func TestIntegrationsDoor(t *testing.T) {
	h := newHarness(t)
	h.login()
	_, key := h.newIntegration("Report helper")
	token := h.newToken("Claude Code")

	for name, secret := range map[string]string{
		"no key": "", "a wrong key": "fidus_int_wrong", "an MCP token": token,
	} {
		rec := h.program(programAddr, mePath, secret)
		wantJSONError(t, name, rec, http.StatusUnauthorized)
		if rec.Header().Get("WWW-Authenticate") != "Bearer" {
			t.Errorf("%s: %v", name, rec.Header())
		}
	}
	// h.do sends the owner's session cookie, which must open nothing here.
	wantJSONError(t, "the session cookie alone", h.do("GET", mePath, nil), http.StatusUnauthorized)

	rec := h.program(programAddr, mePath, key)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"name":"Report helper"`) {
		t.Fatalf("with the key: %d %s", rec.Code, rec.Body)
	}
	if rec.Header().Get("Cache-Control") != "no-store" || rec.Header().Get("Content-Security-Policy") == "" {
		t.Errorf("headers %v", rec.Header())
	}

	if rec := h.mcpCall("Bearer "+key, programAddr); rec.Code != http.StatusUnauthorized {
		t.Errorf("the key opened /mcp: %d", rec.Code)
	}
	if rec := h.program(programAddr, "/api/tasks", key); rec.Code != http.StatusUnauthorized {
		t.Errorf("the key opened /api/: %d", rec.Code)
	}
	for _, path := range []string{"/integrations/v1", "/integrations/v1/", "/integrations/v1/nothing", mePath + "/"} {
		rec := h.program(programAddr, path, key)
		wantJSONError(t, path, rec, http.StatusNotFound)
		if rec.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("%s: %v", path, rec.Header())
		}
	}
	for _, path := range misspelled {
		rec := h.program(programAddr, path, key)
		wantJSONError(t, path, rec, http.StatusNotFound)
		if rec.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("%s: %v", path, rec.Header())
		}
	}
	for _, path := range webPaths {
		if rec := h.program(programAddr, path, ""); rec.Code != http.StatusOK || rec.Body.String() != "<html>app</html>" {
			t.Errorf("%s is the web app's: %d %s", path, rec.Code, rec.Body)
		}
	}
	wantJSONError(t, "POST /me", h.doFrom(programAddr, "POST", mePath, nil, "Authorization", "Bearer "+key), http.StatusMethodNotAllowed)
	if rec := h.doFrom(programAddr, "POST", mePath, nil, "Authorization", "Bearer "+key, "Sec-Fetch-Site", "cross-site"); rec.Code != http.StatusForbidden {
		t.Errorf("cross-site: %d", rec.Code)
	}
}

func TestIntegrationThrottling(t *testing.T) {
	h := newHarness(t)
	a, keyA := h.newIntegration("A")
	_, keyB := h.newIntegration("B")

	for i := range 10 {
		if rec := h.program(programAddr, mePath, "fidus_int_wrong"); rec.Code != http.StatusUnauthorized {
			t.Fatalf("bad key %d: %d", i+1, rec.Code)
		}
	}
	wantJSONError(t, "11th bad key", h.program(programAddr, mePath, "fidus_int_wrong"), http.StatusTooManyRequests)
	if rec := h.program(programAddr, mePath, keyA); rec.Code != http.StatusOK {
		t.Errorf("a good key from a throttled address: %d", rec.Code)
	}
	for i := range 20 {
		h.program("100.64.1."+strconv.Itoa(i)+":1", mePath, "fidus_int_wrong")
	}
	wantJSONError(t, "a new address after the shared cap", h.program("100.64.2.1:1", mePath, "fidus_int_wrong"), http.StatusTooManyRequests)
	if rec := h.program("100.64.2.2:1", mePath, keyA); rec.Code != http.StatusOK {
		t.Errorf("a good key after the shared cap: %d", rec.Code)
	}

	h.clock.Advance(time.Minute)
	for i := range 120 {
		if rec := h.program(programAddr, mePath, keyA); rec.Code != http.StatusOK {
			t.Fatalf("call %d: %d", i+1, rec.Code)
		}
	}
	rec := h.program(programAddr, mePath, keyA)
	wantJSONError(t, "121st call", rec, http.StatusTooManyRequests)
	if rec.Header().Get("Retry-After") != "1" {
		t.Errorf("121st call: %v", rec.Header())
	}
	_, rotated, err := h.integrations.IssueKey(context.Background(), a, 0, integrations.WithCode)
	if err != nil {
		t.Fatal(err)
	}
	wantJSONError(t, "a new key of the same integration", h.program(programAddr, mePath, rotated), http.StatusTooManyRequests)
	if rec := h.program(programAddr, mePath, keyB); rec.Code != http.StatusOK {
		t.Errorf("another integration: %d", rec.Code)
	}
}
