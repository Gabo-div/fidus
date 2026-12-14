package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strconv"
	"testing"
)

func (h *harness) from(remote, method, path string, body any, headers ...string) *httptest.ResponseRecorder {
	h.t.Helper()
	b, _ := json.Marshal(body)
	req := httptest.NewRequest(method, path, bytes.NewReader(b))
	req.RemoteAddr = remote
	req.Header.Set("Content-Type", "application/json")
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	rec := httptest.NewRecorder()
	h.h.ServeHTTP(rec, req)
	return rec
}

var wrongLogin = map[string]string{"username": "owner", "password": "wrong password", "code": "123456"}

func TestClientIdentity(t *testing.T) {
	cases := []struct {
		name    string
		remote  string
		headers map[string]string
		want    string
	}{
		{"direct client", "100.64.0.2:5555", nil, "100.64.0.2"},
		{"direct client ignores proxy headers", "100.64.0.2:5555",
			map[string]string{"Tailscale-User-Login": "alice@example.com", "X-Forwarded-For": "203.0.113.7"}, "100.64.0.2"},
		{"proxied tailnet user", "127.0.0.1:40000",
			map[string]string{"Tailscale-User-Login": "alice@example.com", "X-Forwarded-For": "203.0.113.7"}, "alice@example.com"},
		{"proxied over IPv6 loopback", "[::1]:40000",
			map[string]string{"Tailscale-User-Login": "alice@example.com"}, "alice@example.com"},
		{"proxied without user", "127.0.0.1:40000",
			map[string]string{"X-Forwarded-For": " 203.0.113.7 , 10.0.0.1"}, "203.0.113.7"},
		{"proxied with a bad forwarded address", "127.0.0.1:40000",
			map[string]string{"X-Forwarded-For": "not-an-ip"}, "127.0.0.1"},
		{"proxied without headers", "127.0.0.1:40000", nil, "127.0.0.1"},
		{"address without port", "100.64.0.9", nil, "100.64.0.9"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest("GET", "/", nil)
			req.RemoteAddr = tc.remote
			for k, v := range tc.headers {
				req.Header.Set(k, v)
			}
			if got := clientIdentity(req); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestLoginLimitIsPerTailnetUserBehindTheProxy(t *testing.T) {
	h := newHarness(t)
	for i := 0; i < 5; i++ {
		h.from("127.0.0.1:40000", "POST", "/api/auth/login", wrongLogin, "Tailscale-User-Login", "alice@example.com")
	}
	if rec := h.from("127.0.0.1:40001", "POST", "/api/auth/login", wrongLogin, "Tailscale-User-Login", "alice@example.com"); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("sixth attempt by the same user: %d", rec.Code)
	}
	if rec := h.from("127.0.0.1:40002", "POST", "/api/auth/login", wrongLogin, "Tailscale-User-Login", "bob@example.com"); rec.Code != http.StatusUnauthorized {
		t.Fatalf("another user behind the same proxy: %d", rec.Code)
	}
}

func TestOAuthCallbackDoesNotShareTheLoginLimit(t *testing.T) {
	h := newHarness(t)
	for i := 0; i < 5; i++ {
		h.do("POST", "/api/auth/login", wrongLogin)
	}
	if rec := h.do("GET", "/api/oauth/google/callback?state=forged&code=c", nil); rec.Code != http.StatusSeeOther {
		t.Fatalf("callback after the login limit was used up: %d", rec.Code)
	}

	h = newHarness(t)
	for i := 0; i < 10; i++ {
		h.do("GET", "/api/oauth/google/callback?state=forged&code=c", nil)
	}
	if rec := h.do("POST", "/api/auth/login", wrongLogin); rec.Code != http.StatusUnauthorized {
		t.Fatalf("login after many callbacks: %d", rec.Code)
	}
}

func TestFailedLoginsAreCappedAcrossClients(t *testing.T) {
	h := newHarness(t)
	for i := 0; i < 20; i++ {
		remote := "100.64.1." + strconv.Itoa(i/5) + ":5555"
		if rec := h.from(remote, "POST", "/api/auth/login", wrongLogin); rec.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d: %d", i+1, rec.Code)
		}
	}
	if rec := h.from("100.64.2.1:5555", "POST", "/api/auth/login", wrongLogin); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("a fresh client after many failures everywhere: %d", rec.Code)
	}
}

func TestTheDockerGatewayIsTheProxyThatForwardsTailscaleRequests(t *testing.T) {
	routes := "Iface\tDestination\tGateway \tFlags\tRefCnt\tUse\tMetric\tMask\t\tMTU\tWindow\tIRTT\n" +
		"eth0\t00000000\t010012AC\t0003\t0\t0\t0\t00000000\t0\t0\t0\n" +
		"eth0\t000012AC\t00000000\t0001\t0\t0\t0\t0000FFFF\t0\t0\t0\n"
	if got := defaultGateway(routes); got.String() != "172.18.0.1" {
		t.Fatalf("gateway %v", got)
	}
	if got := defaultGateway("Iface\tDestination\tGateway\n"); got.IsValid() {
		t.Fatalf("no default route gives no gateway, got %v", got)
	}
	req := httptest.NewRequest("GET", "/", nil)
	req.RemoteAddr = "172.18.0.1:40000"
	req.Header.Set("Tailscale-User-Login", "alice@example.com")
	if got, member := identityBehind(req, netip.MustParseAddr("172.18.0.1")); got != "alice@example.com" || !member {
		t.Fatalf("a request through the gateway is the proxy's: %q %v", got, member)
	}
	if got, member := identityBehind(req, netip.Addr{}); got != "172.18.0.1" || member {
		t.Fatalf("without a known gateway only loopback is trusted: %q %v", got, member)
	}
	if got := containerGateway(false, routes); got.IsValid() {
		t.Fatalf("outside a container the default gateway is a router, not the proxy: %v", got)
	}
	if got := containerGateway(true, routes); got.String() != "172.18.0.1" {
		t.Fatalf("inside a container it is the proxy: %v", got)
	}
}

func TestATailnetUserCanStillSignInAfterTheSharedCapIsSpent(t *testing.T) {
	h := newHarness(t)
	for i := 0; i < 20; i++ {
		h.from("100.64.1."+strconv.Itoa(i/5)+":5555", "POST", "/api/auth/login", wrongLogin)
	}
	if rec := h.from("127.0.0.1:40000", "POST", "/api/auth/login", wrongLogin, "X-Forwarded-For", "203.0.113.9"); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("an anonymous client through the proxy after the cap: %d", rec.Code)
	}
	if rec := h.from("127.0.0.1:40000", "POST", "/api/auth/login", wrongLogin, "Tailscale-User-Login", "owner@example.com"); rec.Code != http.StatusUnauthorized {
		t.Fatalf("a tailnet user is still let in to try after the cap: %d", rec.Code)
	}
}
