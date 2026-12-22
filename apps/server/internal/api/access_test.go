package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Gabo-div/n8n-assistant/server/internal/connect"
	"github.com/Gabo-div/n8n-assistant/server/internal/providers"
	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
	"github.com/Gabo-div/n8n-assistant/server/internal/syncer"
)

var initialize = map[string]any{
	"jsonrpc": "2.0", "id": 1, "method": "initialize",
	"params": map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "test", "version": "1"}},
}

// mcpCall posts an initialize request to /mcp from addr with the given Authorization header ("" for none).
func (h *harness) mcpCall(authorization, addr string, extra ...string) *httptest.ResponseRecorder {
	h.t.Helper()
	headers := append([]string{"Accept", "application/json, text/event-stream"}, extra...)
	if authorization != "" {
		headers = append(headers, "Authorization", authorization)
	}
	saved := h.cookie
	h.cookie = nil
	defer func() { h.cookie = saved }()
	if addr == "" {
		return h.do("POST", "/mcp", initialize, headers...)
	}
	return h.doFrom(addr, "POST", "/mcp", initialize, headers...)
}

// doFrom is do from another client address.
func (h *harness) doFrom(addr, method, path string, body any, headers ...string) *httptest.ResponseRecorder {
	h.t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(mustJSON(h.t, body)))
	req.RemoteAddr = addr
	req.Header.Set("Content-Type", "application/json")
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	rec := httptest.NewRecorder()
	h.h.ServeHTTP(rec, req)
	return rec
}

func (h *harness) newToken(name string) string {
	h.t.Helper()
	_, secret, err := h.tokens.Create(context.Background(), name, nil)
	if err != nil {
		h.t.Fatal(err)
	}
	return secret
}

func TestAccessTokensREST(t *testing.T) {
	h := newHarness(t)
	if rec := h.do("GET", "/api/access/tokens", nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("without a session: %d", rec.Code)
	}
	h.login()
	rec := h.do("POST", "/api/access/tokens", map[string]any{"name": "Claude Code", "provider_id": nil})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}
	created := decode[CreatedAccessToken](t, rec)
	if created.Token.Name != "Claude Code" || created.Token.ProviderID != nil || !strings.HasPrefix(created.Secret, "fidus_mcp_") {
		t.Fatalf("created %+v", created)
	}
	rec = h.do("GET", "/api/access/tokens", nil)
	list := decode[AccessTokenList](t, rec)
	if len(list.Tokens) != 1 || list.Tokens[0].ID != created.Token.ID || list.Tokens[0].LastUsedAt != nil {
		t.Fatalf("list %+v", list)
	}
	if body := rec.Body.String(); strings.Contains(body, created.Secret) || strings.Contains(body, "hash") {
		t.Errorf("list leaks: %s", body)
	}

	for _, c := range []struct {
		body any
		code int
		msg  string
	}{
		{map[string]any{"name": ""}, http.StatusUnprocessableEntity, ""},
		{map[string]any{"name": "   "}, http.StatusUnprocessableEntity, "the name must have 1 to 60 characters"},
		{map[string]any{"name": strings.Repeat("a", 61)}, http.StatusUnprocessableEntity, ""},
		{map[string]any{"name": "x", "extra": 1}, http.StatusBadRequest, ""},
		{map[string]any{"name": "x", "provider_id": 999}, http.StatusUnprocessableEntity, "agent not found"},
	} {
		rec := h.do("POST", "/api/access/tokens", c.body)
		if rec.Code != c.code || !strings.Contains(rec.Body.String(), c.msg) {
			t.Errorf("%v: %d %s", c.body, rec.Code, rec.Body)
		}
	}

	agent, err := providers.NewStore(h.db, h.box, h.clock.Now).Create(context.Background(), providers.New{Name: "Work", Kind: providers.KindOpenAI, BaseURL: "http://x", Model: "m"})
	if err != nil {
		t.Fatal(err)
	}
	lane := decode[CreatedAccessToken](t, h.do("POST", "/api/access/tokens", map[string]any{"name": "Lane", "provider_id": agent.ID}))
	if lane.Token.ProviderID == nil || *lane.Token.ProviderID != agent.ID {
		t.Errorf("lane token %+v", lane.Token)
	}
	for i := 2; i < 20; i++ {
		if rec := h.do("POST", "/api/access/tokens", map[string]any{"name": "t"}); rec.Code != http.StatusCreated {
			t.Fatalf("token %d: %d", i+1, rec.Code)
		}
	}
	if rec := h.do("POST", "/api/access/tokens", map[string]any{"name": "t"}); rec.Code != http.StatusConflict ||
		!strings.Contains(rec.Body.String(), "there are already 20 tokens; revoke one first") {
		t.Errorf("21st: %d %s", rec.Code, rec.Body)
	}

	path := "/api/access/tokens/" + itoa(created.Token.ID)
	if rec := h.do("DELETE", path, nil); rec.Code != http.StatusNoContent {
		t.Errorf("revoke: %d", rec.Code)
	}
	if rec := h.do("DELETE", path, nil); rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "token not found") {
		t.Errorf("revoke again: %d %s", rec.Code, rec.Body)
	}
}

func TestMCPNeedsAToken(t *testing.T) {
	h := newHarness(t)
	secret := h.newToken("Claude Code")
	rec := h.mcpCall("", "")
	if rec.Code != http.StatusUnauthorized || rec.Header().Get("WWW-Authenticate") != "Bearer" {
		t.Errorf("no token: %d %q", rec.Code, rec.Header().Get("WWW-Authenticate"))
	}
	for _, bad := range []string{"Bearer fidus_mcp_wrong", "Basic abc", "Bearer ", secret} {
		if rec := h.mcpCall(bad, ""); rec.Code != http.StatusUnauthorized {
			t.Errorf("%q: %d", bad, rec.Code)
		}
	}
	rec = h.mcpCall("Bearer "+secret, "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"result"`) {
		t.Fatalf("with the token: %d %s", rec.Code, rec.Body)
	}
	if rec.Header().Get("Cache-Control") != "no-store" || rec.Header().Get("Content-Security-Policy") == "" {
		t.Errorf("headers %v", rec.Header())
	}
	if rec := h.mcpCall("bearer "+secret, ""); rec.Code != http.StatusOK {
		t.Errorf("lower-case scheme: %d", rec.Code)
	}
	list, _ := h.tokens.List(context.Background())
	if err := h.tokens.Revoke(context.Background(), list[0].ID); err != nil {
		t.Fatal(err)
	}
	if rec := h.mcpCall("Bearer "+secret, ""); rec.Code != http.StatusUnauthorized {
		t.Errorf("revoked: %d", rec.Code)
	}
}

// TestMCPAnswers405ToOtherMethods is Review Focus 1: a client opening a stream gets 405, not the web app.
func TestMCPAnswers405ToOtherMethods(t *testing.T) {
	h := newHarness(t)
	secret := h.newToken("Claude Code")
	for _, method := range []string{"GET", "DELETE"} {
		rec := h.do(method, "/mcp", nil, "Authorization", "Bearer "+secret)
		if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != "POST" || strings.Contains(rec.Body.String(), "<html>") {
			t.Errorf("%s: %d %q %s", method, rec.Code, rec.Header().Get("Allow"), rec.Body)
		}
	}
}

// TestMCPLimits is Review Focus 2: bad tokens are throttled per client and in all, without locking out good ones.
func TestMCPLimits(t *testing.T) {
	h := newHarness(t)
	a, b := h.newToken("A"), h.newToken("B")
	for i := range 10 {
		if rec := h.mcpCall("Bearer fidus_mcp_wrong", "100.64.0.9:1"); rec.Code != http.StatusUnauthorized {
			t.Fatalf("bad token %d: %d", i+1, rec.Code)
		}
	}
	if rec := h.mcpCall("Bearer fidus_mcp_wrong", "100.64.0.9:1"); rec.Code != http.StatusTooManyRequests {
		t.Errorf("11th bad token: %d", rec.Code)
	}
	if rec := h.mcpCall("Bearer "+a, "100.64.0.9:1"); rec.Code != http.StatusOK {
		t.Errorf("a good token from a throttled address: %d", rec.Code)
	}
	for i := range 20 {
		h.mcpCall("Bearer fidus_mcp_wrong", "100.64.1."+strconv.Itoa(i)+":1")
	}
	if rec := h.mcpCall("Bearer "+a, "100.64.2.1:1"); rec.Code != http.StatusOK {
		t.Errorf("a good token after the shared cap: %d", rec.Code)
	}

	h.clock.Advance(time.Minute)
	for i := range 120 {
		if rec := h.mcpCall("Bearer "+a, ""); rec.Code != http.StatusOK {
			t.Fatalf("call %d: %d", i+1, rec.Code)
		}
	}
	rec := h.mcpCall("Bearer "+a, "")
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") != "1" {
		t.Errorf("121st call: %d %q", rec.Code, rec.Header().Get("Retry-After"))
	}
	if rec := h.mcpCall("Bearer "+b, ""); rec.Code != http.StatusOK {
		t.Errorf("token B: %d", rec.Code)
	}
	h.clock.Advance(time.Minute)
	if rec := h.mcpCall("Bearer "+a, ""); rec.Code != http.StatusOK {
		t.Errorf("a minute later: %d", rec.Code)
	}
}

func TestMCPAndTheAppStayApart(t *testing.T) {
	h := newHarness(t)
	h.login()
	secret := h.newToken("Claude Code")
	if rec := h.do("POST", "/mcp", initialize, "Accept", "application/json, text/event-stream"); rec.Code != http.StatusUnauthorized {
		t.Errorf("cookie alone opened /mcp: %d", rec.Code)
	}
	saved := h.cookie
	h.cookie = nil
	if rec := h.do("GET", "/api/tasks", nil, "Authorization", "Bearer "+secret); rec.Code != http.StatusUnauthorized {
		t.Errorf("token opened /api/: %d", rec.Code)
	}
	h.cookie = saved
	if rec := h.mcpCall("Bearer "+secret, "", "Sec-Fetch-Site", "cross-site"); rec.Code != http.StatusForbidden {
		t.Errorf("cross-site: %d", rec.Code)
	}
	big := map[string]any{"jsonrpc": "2.0", "id": 1, "method": "ping", "params": map[string]any{"pad": strings.Repeat("x", 2<<20)}}
	rec := h.do("POST", "/mcp", big, "Authorization", "Bearer "+secret, "Accept", "application/json, text/event-stream")
	if rec.Code == http.StatusOK {
		t.Errorf("a body over 1 MiB was read")
	}
}

// refusingConnector fails the test if the MCP server ever reaches a connector.
type refusingConnector struct{ t *testing.T }

func (c refusingConnector) Verify(context.Context, connect.Fields) (connect.Account, error) {
	c.t.Error("Verify called")
	return connect.Account{}, nil
}

func (c refusingConnector) Poll(context.Context, sources.Source, []byte, string) (syncer.Batch, error) {
	c.t.Error("Poll called")
	return syncer.Batch{}, nil
}

func (c refusingConnector) Chats(context.Context, connect.Fields) ([]sources.Chat, error) {
	c.t.Error("Chats called")
	return nil, nil
}

type withBearer struct{ secret string }

func (b withBearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.secret)
	return http.DefaultTransport.RoundTrip(r)
}

func TestChatListNeverAsksTheConnector(t *testing.T) {
	h := newHarnessWith(t, func(d *Deps) {
		d.Connectors = map[sources.Kind]connect.Connector{sources.KindGitHub: refusingConnector{t}}
	})
	ctx := context.Background()
	store := sources.NewStore(h.db, h.clock.Now)
	src, err := store.Create(ctx, sources.New{Name: "GitHub", Kind: sources.KindGitHub})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.UpsertChats(ctx, src.ID, []sources.Chat{{Ref: "octo/api", Name: "octo/api", Kind: sources.ChatGroup}}); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h.h)
	defer srv.Close()
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	cs, err := client.Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint: srv.URL + "/mcp", HTTPClient: &http.Client{Transport: withBearer{h.newToken("Claude Code")}},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "list_source_chats", Arguments: map[string]any{"source_id": src.ID}})
	if err != nil || res.IsError {
		t.Fatalf("list_source_chats: %v %+v", err, res)
	}
	text := res.Content[0].(*mcp.TextContent).Text
	if !strings.Contains(text, "octo/api") {
		t.Errorf("stored chats not returned: %s", text)
	}
}

func TestAccessTokenWritePermissionsREST(t *testing.T) {
	h := newHarness(t)
	h.login()
	ctx := context.Background()
	store := sources.NewStore(h.db, h.clock.Now)
	wa, err := store.Create(ctx, sources.New{Name: "WhatsApp", Kind: sources.KindWhatsApp})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.UpsertChats(ctx, wa.ID, []sources.Chat{{Ref: "584141234567@s.whatsapp.net", Name: "Mom", Kind: sources.ChatPerson}}); err != nil {
		t.Fatal(err)
	}

	// Enabling WhatsApp send without allowlisted chats returns 422.
	if rec := h.do("POST", "/api/access/tokens", map[string]any{
		"name":                "No chats",
		"allow_whatsapp_send": true,
	}); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("empty allowlist: %d %s", rec.Code, rec.Body)
	}

	// Enabling WhatsApp send with a valid stored chat succeeds and persists the allowlist.
	rec := h.do("POST", "/api/access/tokens", map[string]any{
		"name":                "WhatsApp Sender",
		"allow_whatsapp_send": true,
		"write_chats":         []map[string]any{{"source_id": wa.ID, "chat_ref": "584141234567@s.whatsapp.net"}},
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create write token: %d %s", rec.Code, rec.Body)
	}
	created := decode[CreatedAccessToken](t, rec)
	if !created.Token.AllowWhatsAppSend || created.Token.AllowTelegramSend || len(created.Token.WriteChats) != 1 {
		t.Fatalf("created = %+v", created.Token)
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
