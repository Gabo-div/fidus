package api

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/pquerna/otp/totp"

	"github.com/Gabo-div/n8n-assistant/server/internal/activity"
	"github.com/Gabo-div/n8n-assistant/server/internal/auth"
	"github.com/Gabo-div/n8n-assistant/server/internal/gmail"
	"github.com/Gabo-div/n8n-assistant/server/internal/health"
	"github.com/Gabo-div/n8n-assistant/server/internal/integrations"
	"github.com/Gabo-div/n8n-assistant/server/internal/integrations/gateway"
	"github.com/Gabo-div/n8n-assistant/server/internal/mcpserver"
	"github.com/Gabo-div/n8n-assistant/server/internal/memory"
	"github.com/Gabo-div/n8n-assistant/server/internal/modes"
	"github.com/Gabo-div/n8n-assistant/server/internal/providers"
	"github.com/Gabo-div/n8n-assistant/server/internal/secretbox"
	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
	"github.com/Gabo-div/n8n-assistant/server/internal/syncer"
	"github.com/Gabo-div/n8n-assistant/server/internal/tasks"
	"github.com/Gabo-div/n8n-assistant/server/internal/testutil"
)

const password = "correct horse battery"

type harness struct {
	t      *testing.T
	h      http.Handler
	clock  *testutil.Clock
	secret string
	cookie *http.Cookie
	db     *sql.DB
	google *fakeGoogle
	box    *secretbox.Box
	tokens *auth.Tokens

	integrations *integrations.Store
}

type fakeGoogle struct {
	began    []int64
	sessions []string
	source   int64
	account  string
	err      error
}

func (g *fakeGoogle) Begin(id int64, session string) string {
	g.began = append(g.began, id)
	g.sessions = append(g.sessions, session)
	return "https://accounts.example/auth?state=s"
}

func (g *fakeGoogle) Finish(_ context.Context, state, code string) (int64, []byte, string, error) {
	if state != "s" || code == "" {
		return 0, nil, "", gmail.ErrBadState
	}
	return g.source, []byte(`{"refresh_token":"rt"}`), g.account, g.err
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	return newHarnessWith(t, func(*Deps) {})
}

func newHarnessWith(t *testing.T, tweak func(*Deps)) *harness {
	t.Helper()
	return newHarnessWithDB(t, func(d *Deps, _ *sql.DB) { tweak(d) })
}

func newHarnessWithDB(t *testing.T, tweak func(*Deps, *sql.DB)) *harness {
	t.Helper()
	conn := testutil.DB(t)
	clock := testutil.NewClock()
	box, _ := secretbox.New(bytes.Repeat([]byte{3}, secretbox.KeySize))
	authSvc := auth.NewService(conn, box, clock.Now)
	e, err := authSvc.SetOwner(context.Background(), "owner", password)
	if err != nil {
		t.Fatal(err)
	}
	providerStore := providers.NewStore(conn, box, clock.Now)
	sourceStore := sources.NewStore(conn, clock.Now)
	google := &fakeGoogle{}
	taskStore := tasks.NewStore(conn, clock.Now)
	memoryStore := memory.NewStore(conn, clock.Now)
	activityStore := activity.NewStore(conn, clock.Now)
	tokens := auth.NewTokens(conn, clock.Now)
	mcp := mcpserver.New(mcpserver.Deps{
		Tasks: taskStore, Facts: memoryStore, Sources: sourceStore, Agents: providerStore, Modes: modes.NewStore(conn, clock.Now),
		Activity: activityStore, Location: time.UTC, Now: clock.Now,
		Health: func(context.Context) (health.Report, error) {
			return health.Report{Issues: []health.Issue{}, CheckedAt: clock.Now()}, nil
		},
	})
	integrationStore := integrations.NewStore(conn, clock.Now)
	gate := integrations.NewGate(integrationStore, clock.Now)
	hub := integrations.NewHub(integrationStore, gate, box, clock.Now)
	outbox := integrations.NewOutbox(integrationStore, gate, hub, box, nil, sourceStore, clock.Now)
	deps := Deps{
		Integrations:        integrationStore,
		Outbox:              outbox,
		IntegrationsAPI:     gateway.New(gateway.Deps{Store: integrationStore, Sources: sourceStore, Hub: hub, Outbox: outbox}).Handler(),
		IntegrationFailures: auth.NewLimiter(10, time.Minute, clock.Now),
		IntegrationCalls:    auth.NewLimiter(120, time.Minute, clock.Now),
		CodeLimiter:         auth.NewCodeLimiter(clock.Now),

		Tokens:        tokens,
		MCP:           mcp.Handler(),
		MCPFailures:   auth.NewLimiter(10, time.Minute, clock.Now),
		MCPCalls:      auth.NewLimiter(120, time.Minute, clock.Now),
		Auth:          authSvc,
		Limiter:       auth.NewLimiter(5, time.Minute, clock.Now),
		OAuthLimiter:  auth.NewLimiter(10, time.Minute, clock.Now),
		Tasks:         taskStore,
		Memory:        memoryStore,
		Providers:     providerStore,
		Sources:       sourceStore,
		Activity:      activityStore,
		Checker:       providers.NewChecker(providerStore, http.DefaultClient),
		Location:      time.UTC,
		Box:           box,
		Google:        google,
		Syncer:        syncer.New(sourceStore, box, nil, nil),
		Static:        fstest.MapFS{"index.html": {Data: []byte("<html>app</html>")}, "assets/app.js": {Data: []byte("js")}},
		SecureCookies: true,
	}
	tweak(&deps, conn)
	h := NewHandler(deps)
	return &harness{t: t, h: h, clock: clock, secret: e.Secret, db: conn, google: google, box: box, tokens: tokens, integrations: integrationStore}
}

func (h *harness) do(method, path string, body any, headers ...string) *httptest.ResponseRecorder {
	h.t.Helper()
	var reader io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		reader = bytes.NewReader(b)
	}
	req := httptest.NewRequest(method, path, reader)
	req.RemoteAddr = "100.64.0.2:5555"
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	if h.cookie != nil {
		req.AddCookie(h.cookie)
	}
	rec := httptest.NewRecorder()
	h.h.ServeHTTP(rec, req)
	return rec
}

func (h *harness) login() {
	h.t.Helper()
	code, _ := totp.GenerateCode(h.secret, h.clock.Now())
	rec := h.do("POST", "/api/auth/login", map[string]string{"username": "owner", "password": password, "code": code})
	if rec.Code != http.StatusNoContent {
		h.t.Fatalf("login: %d %s", rec.Code, rec.Body)
	}
	cookies := rec.Result().Cookies()
	if len(cookies) != 1 {
		h.t.Fatalf("cookies: %v", cookies)
	}
	h.cookie = cookies[0]
}

func decode[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatalf("decode %s: %v", rec.Body, err)
	}
	return v
}

func TestProtectedRoutesNeedASession(t *testing.T) {
	h := newHarness(t)
	for _, r := range [][2]string{{"GET", "/api/tasks"}, {"GET", "/api/memory"}, {"GET", "/api/auth/me"}, {"DELETE", "/api/tasks/1"},
		{"GET", "/api/providers"}, {"POST", "/api/providers"}, {"GET", "/api/sources"}, {"PATCH", "/api/sources/1"},
		{"GET", "/api/tasks/1"}, {"POST", "/api/tasks/1/accept"}, {"POST", "/api/tasks/1/discard"}, {"GET", "/api/activity"},
		{"GET", "/api/stats"}, {"GET", "/api/sources/1/chats"}, {"PUT", "/api/sources/1/filter"}, {"POST", "/api/providers/1/check"},
		{"POST", "/api/sources/1/connect"}, {"POST", "/api/sources/1/disconnect"}, {"POST", "/api/sources/1/sync"}} {
		if rec := h.do(r[0], r[1], nil); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s %s: %d", r[0], r[1], rec.Code)
		}
	}
	h.cookie = &http.Cookie{Name: "__Host-session", Value: "forged"}
	if rec := h.do("GET", "/api/tasks", nil); rec.Code != http.StatusUnauthorized {
		t.Errorf("forged cookie: %d", rec.Code)
	}
}

func TestLoginSetsAHardenedCookie(t *testing.T) {
	h := newHarness(t)
	if rec := h.do("POST", "/api/auth/login", map[string]string{"username": "owner", "password": "nope nope nope", "code": "123456"}); rec.Code != http.StatusUnauthorized {
		t.Fatalf("bad login: %d", rec.Code)
	}
	h.login()
	c := h.cookie
	if c.Name != "__Host-session" || !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteStrictMode || c.Path != "/" || c.Domain != "" {
		t.Fatalf("cookie %+v", c)
	}
	me := decode[map[string]string](t, h.do("GET", "/api/auth/me", nil))
	if me["username"] != "owner" {
		t.Fatalf("me: %v", me)
	}

	rec := h.do("POST", "/api/auth/logout", nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("logout: %d", rec.Code)
	}
	if cleared := rec.Result().Cookies(); len(cleared) != 1 || cleared[0].MaxAge >= 0 {
		t.Fatalf("logout cookie: %v", cleared)
	}
	if rec := h.do("GET", "/api/auth/me", nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("after logout: %d", rec.Code)
	}
}

func TestLoginIsRateLimited(t *testing.T) {
	h := newHarness(t)
	body := map[string]string{"username": "owner", "password": "wrong password", "code": "123456"}
	for i := 0; i < 5; i++ {
		h.do("POST", "/api/auth/login", body)
	}
	if rec := h.do("POST", "/api/auth/login", body); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("sixth attempt: %d", rec.Code)
	}
}

func TestCrossSiteWritesAreRejected(t *testing.T) {
	h := newHarness(t)
	h.login()
	rec := h.do("POST", "/api/tasks", map[string]string{"title": "x"}, "Sec-Fetch-Site", "cross-site")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("cross-site post: %d", rec.Code)
	}
	rec = h.do("POST", "/api/tasks", map[string]string{"title": "x"}, "Origin", "https://evil.example")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("foreign origin: %d", rec.Code)
	}
}

func TestTaskLifecycle(t *testing.T) {
	h := newHarness(t)
	h.login()

	a := decode[tasks.Task](t, h.do("POST", "/api/tasks", map[string]any{"title": "a", "status": "todo", "area": "Work"}))
	b := decode[tasks.Task](t, h.do("POST", "/api/tasks", map[string]any{"title": "b", "status": "todo"}))
	if a.ID == 0 || a.Area != "Work" {
		t.Fatalf("created %+v", a)
	}
	if rec := h.do("POST", "/api/tasks", map[string]any{"title": "c", "status": "nonsense"}); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("invalid status: %d", rec.Code)
	}
	if rec := h.do("POST", "/api/tasks", map[string]any{"title": ""}); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("empty title: %d", rec.Code)
	}

	moved := decode[tasks.Task](t, h.do("POST", "/api/tasks/"+itoa(b.ID)+"/move", map[string]any{"status": "todo"}))
	if moved.ID != b.ID {
		t.Fatalf("moved %+v", moved)
	}
	list := decode[struct{ Tasks []tasks.Task }](t, h.do("GET", "/api/tasks?status=todo", nil))
	if len(list.Tasks) != 2 || list.Tasks[0].Title != "b" {
		t.Fatalf("list %+v", list)
	}

	patched := decode[tasks.Task](t, h.do("PATCH", "/api/tasks/"+itoa(a.ID), map[string]any{"title": "a2", "due": "2026-12-20T15:00:00Z"}))
	if patched.Title != "a2" || patched.Due == nil {
		t.Fatalf("patched %+v", patched)
	}
	if rec := h.do("DELETE", "/api/tasks/"+itoa(a.ID), nil); rec.Code != http.StatusNoContent {
		t.Fatalf("delete: %d", rec.Code)
	}
	if rec := h.do("PATCH", "/api/tasks/"+itoa(a.ID), map[string]any{"title": "x"}); rec.Code != http.StatusNotFound {
		t.Fatalf("patch deleted: %d", rec.Code)
	}
}

func TestMemoryLifecycle(t *testing.T) {
	h := newHarness(t)
	h.login()
	f := decode[memory.Fact](t, h.do("POST", "/api/memory", map[string]any{"text": "fact"}))
	if f.Status != memory.StatusConfirmed {
		t.Fatalf("facts the owner adds are confirmed, got %q", f.Status)
	}
	if rec := h.do("POST", "/api/memory/"+itoa(f.ID)+"/confirm", nil); rec.Code != http.StatusOK {
		t.Fatalf("confirm: %d", rec.Code)
	}
	list := decode[struct{ Facts []memory.Fact }](t, h.do("GET", "/api/memory", nil))
	if len(list.Facts) != 1 {
		t.Fatalf("list %+v", list)
	}
}

func TestSecurityHeaders(t *testing.T) {
	h := newHarness(t)
	for _, path := range []string{"/", "/api/health"} {
		rec := h.do("GET", path, nil)
		hd := rec.Header()
		if !strings.Contains(hd.Get("Content-Security-Policy"), "default-src 'self'") ||
			!strings.Contains(hd.Get("Content-Security-Policy"), "frame-ancestors 'none'") ||
			hd.Get("X-Content-Type-Options") != "nosniff" ||
			hd.Get("Referrer-Policy") != "no-referrer" {
			t.Errorf("%s headers: %v", path, hd)
		}
	}
	if rec := h.do("GET", "/api/health", nil); rec.Header().Get("Cache-Control") != "no-store" {
		t.Error("api responses are cacheable")
	}
}

func TestStaticFilesAndSPAFallback(t *testing.T) {
	h := newHarness(t)
	if rec := h.do("GET", "/board", nil); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "app") {
		t.Fatalf("fallback: %d %s", rec.Code, rec.Body)
	}
	rec := h.do("GET", "/assets/app.js", nil)
	if rec.Code != http.StatusOK || rec.Body.String() != "js" || !strings.Contains(rec.Header().Get("Cache-Control"), "immutable") {
		t.Fatalf("asset: %d %v", rec.Code, rec.Header())
	}
	if rec := h.do("GET", "/assets/missing.js", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("missing asset: %d", rec.Code)
	}
	if rec := h.do("GET", "/api/nope", nil); rec.Code != http.StatusNotFound || strings.Contains(rec.Body.String(), "<html>") {
		t.Fatalf("unknown api route: %d %s", rec.Code, rec.Body)
	}
}

func itoa(id int64) string { return strconv.FormatInt(id, 10) }

func TestRejectsUnknownFieldsAndOversizedBodies(t *testing.T) {
	h := newHarness(t)
	h.login()
	if rec := h.do("POST", "/api/tasks", map[string]any{"title": "x", "status": "todo", "owner": "someone"}); rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown field: %d", rec.Code)
	}
	big := map[string]any{"title": "x", "notes": strings.Repeat("a", 2<<20)}
	if rec := h.do("POST", "/api/tasks", big); rec.Code != http.StatusBadRequest {
		t.Fatalf("oversized body: %d", rec.Code)
	}
}

func TestProvidersNeverRevealTheirKey(t *testing.T) {
	h := newHarness(t)
	h.login()

	rec := h.do("POST", "/api/providers", map[string]any{
		"name": "OpenRouter", "kind": "openai", "base_url": "https://openrouter.ai/api/v1", "model": "x/y", "api_key": "sk-very-secret"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}
	p := decode[providers.Provider](t, rec)
	if !p.HasAPIKey {
		t.Fatalf("created %+v", p)
	}
	for _, r := range []*httptest.ResponseRecorder{rec, h.do("GET", "/api/providers", nil),
		h.do("PATCH", "/api/providers/"+itoa(p.ID), map[string]any{"api_key": "sk-other-secret"})} {
		if strings.Contains(r.Body.String(), "secret") {
			t.Fatalf("key leaked: %s", r.Body)
		}
	}
	cleared := decode[providers.Provider](t, h.do("PATCH", "/api/providers/"+itoa(p.ID), map[string]any{"clear_api_key": true}))
	if cleared.HasAPIKey {
		t.Fatalf("cleared %+v", cleared)
	}
}

func TestProviderValidation(t *testing.T) {
	h := newHarness(t)
	h.login()
	for _, body := range []map[string]any{
		{"name": "x", "kind": "mystery", "base_url": "https://a.example", "model": "m"},
		{"name": "x", "kind": "openai", "base_url": "ftp://a.example", "model": "m"},
		{"name": "x", "kind": "openai", "base_url": "not a url", "model": "m"},
		{"name": "", "kind": "openai", "base_url": "https://a.example", "model": "m"},
		{"name": "x", "kind": "openai", "base_url": "https://a.example", "model": ""},
	} {
		if rec := h.do("POST", "/api/providers", body); rec.Code != http.StatusUnprocessableEntity {
			t.Errorf("%v: %d", body, rec.Code)
		}
	}
	if rec := h.do("PATCH", "/api/providers/99", map[string]any{"name": "x"}); rec.Code != http.StatusNotFound {
		t.Errorf("patch missing: %d", rec.Code)
	}
}

func TestSourcesAreRoutedToProviders(t *testing.T) {
	h := newHarness(t)
	h.login()
	p := decode[providers.Provider](t, h.do("POST", "/api/providers", map[string]any{
		"name": "Claude", "kind": "claude_code", "base_url": "http://claude:8080", "model": "haiku"}))

	if rec := h.do("POST", "/api/sources", map[string]any{"name": "Gmail", "kind": "gmail", "enabled": true}); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("enabled without provider: %d", rec.Code)
	}
	if rec := h.do("POST", "/api/sources", map[string]any{"name": "Gmail", "kind": "gmail", "provider_id": 99}); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("unknown provider: %d", rec.Code)
	}
	if rec := h.do("POST", "/api/sources", map[string]any{"name": "Fax", "kind": "fax"}); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("unknown kind: %d", rec.Code)
	}

	rec := h.do("POST", "/api/sources", map[string]any{"name": "Gmail trabajo", "kind": "gmail", "enabled": true, "provider_id": p.ID})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}
	src := decode[sources.Source](t, rec)
	if !src.Enabled || src.ProviderID == nil || *src.ProviderID != p.ID {
		t.Fatalf("created %+v", src)
	}

	if rec := h.do("DELETE", "/api/providers/"+itoa(p.ID), nil); rec.Code != http.StatusConflict {
		t.Fatalf("delete provider in use: %d", rec.Code)
	}
	off := decode[sources.Source](t, h.do("PATCH", "/api/sources/"+itoa(src.ID), map[string]any{"enabled": false, "clear_provider": true}))
	if off.Enabled || off.ProviderID != nil {
		t.Fatalf("patched %+v", off)
	}
	if rec := h.do("DELETE", "/api/providers/"+itoa(p.ID), nil); rec.Code != http.StatusNoContent {
		t.Fatalf("delete provider: %d", rec.Code)
	}

	list := decode[struct{ Sources []sources.Source }](t, h.do("GET", "/api/sources", nil))
	if len(list.Sources) != 1 {
		t.Fatalf("list %+v", list)
	}
	if rec := h.do("DELETE", "/api/sources/"+itoa(src.ID), nil); rec.Code != http.StatusNoContent {
		t.Fatalf("delete source: %d", rec.Code)
	}
}

func TestProposalsCanBeAcceptedOrDiscarded(t *testing.T) {
	h := newHarness(t)
	h.login()
	ctx := context.Background()
	store := tasks.NewStore(h.db, h.clock.Now)
	var src int64
	h.db.QueryRow(`INSERT INTO sources (name, kind, enabled, created_at, updated_at) VALUES ('Gmail', 'gmail', 0, 0, 0) RETURNING id`).Scan(&src)
	keep, _ := store.Create(ctx, tasks.New{Title: "keep", SourceID: &src, Context: []tasks.Context{{Kind: tasks.ContextEmail, Author: "Laura", Subject: "Q1", Body: "antes del viernes", SentAt: h.clock.Now()}}})
	drop, _ := store.Create(ctx, tasks.New{Title: "drop", SourceID: &src})
	mine := decode[tasks.Task](t, h.do("POST", "/api/tasks", map[string]any{"title": "mine", "status": "todo"}))

	detail := decode[TaskDetail](t, h.do("GET", "/api/tasks/"+itoa(keep.ID), nil))
	if detail.Task.ID != keep.ID || len(detail.Context) != 1 || detail.Context[0].Author != "Laura" || *detail.Task.SourceID != src {
		t.Fatalf("detail %+v", detail)
	}
	if rec := h.do("GET", "/api/tasks/999", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("missing detail: %d", rec.Code)
	}

	accepted := decode[tasks.Task](t, h.do("POST", "/api/tasks/"+itoa(keep.ID)+"/accept", nil))
	if accepted.Status != tasks.StatusTodo {
		t.Fatalf("accepted %+v", accepted)
	}
	if rec := h.do("POST", "/api/tasks/"+itoa(mine.ID)+"/accept", nil); rec.Code != http.StatusConflict {
		t.Fatalf("accept owner task: %d", rec.Code)
	}
	if rec := h.do("POST", "/api/tasks/"+itoa(mine.ID)+"/discard", nil); rec.Code != http.StatusConflict {
		t.Fatalf("discard owner task: %d", rec.Code)
	}
	if rec := h.do("POST", "/api/tasks/"+itoa(drop.ID)+"/discard", nil); rec.Code != http.StatusNoContent {
		t.Fatalf("discard: %d", rec.Code)
	}

	feed := decode[ActivityList](t, h.do("GET", "/api/activity?limit=2", nil))
	if len(feed.Activity) != 2 || feed.Activity[0].Kind != activity.KindTaskDiscarded {
		t.Fatalf("activity %+v", feed)
	}
	if rec := h.do("GET", "/api/activity?limit=1000", nil); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("limit is bounded: %d", rec.Code)
	}

	stats := decode[activity.Proposals](t, h.do("GET", "/api/stats?days=7", nil))
	if len(stats.Days) != 7 || stats.Days[6].Count != 2 || stats.Sources[0].Tasks != 2 {
		t.Fatalf("stats %+v", stats)
	}
	if rec := h.do("GET", "/api/stats?days=5", nil); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("days is one of 7, 14, 30: %d", rec.Code)
	}
}

func TestSourceChatFilter(t *testing.T) {
	h := newHarness(t)
	h.login()
	src := decode[sources.Source](t, h.do("POST", "/api/sources", map[string]any{"name": "WhatsApp", "kind": "whatsapp"}))
	if src.FilterMode != sources.FilterAll || src.Status != sources.StatusDisconnected {
		t.Fatalf("created %+v", src)
	}
	store := sources.NewStore(h.db, h.clock.Now)
	store.UpsertChats(context.Background(), src.ID, []sources.Chat{{Ref: "a@g.us", Name: "Equipo", Kind: sources.ChatGroup}, {Ref: "b@s", Name: "Mamá", Kind: sources.ChatPerson}})

	chats := decode[ChatList](t, h.do("GET", "/api/sources/"+itoa(src.ID)+"/chats", nil))
	if len(chats.Chats) != 2 {
		t.Fatalf("chats %+v", chats)
	}
	got := decode[sources.Source](t, h.do("PUT", "/api/sources/"+itoa(src.ID)+"/filter", map[string]any{"mode": "allow", "chats": []string{"a@g.us"}}))
	if got.FilterMode != sources.FilterAllow || got.SelectedChats != 1 {
		t.Fatalf("filter %+v", got)
	}
	if rec := h.do("PUT", "/api/sources/"+itoa(src.ID)+"/filter", map[string]any{"mode": "allow", "chats": []string{"nope"}}); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("unknown chat: %d", rec.Code)
	}
	if rec := h.do("PUT", "/api/sources/"+itoa(src.ID)+"/filter", map[string]any{"mode": "maybe"}); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("bad mode: %d", rec.Code)
	}
	if rec := h.do("GET", "/api/sources/999/chats", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("missing source: %d", rec.Code)
	}
}

func TestProviderCheck(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusUnauthorized) }))
	defer upstream.Close()
	h := newHarness(t)
	h.login()
	p := decode[providers.Provider](t, h.do("POST", "/api/providers", map[string]any{"name": "x", "kind": "openai", "base_url": upstream.URL, "model": "m", "api_key": "bad"}))
	res := decode[providers.CheckResult](t, h.do("POST", "/api/providers/"+itoa(p.ID)+"/check", nil))
	if res.OK || res.Status != http.StatusUnauthorized {
		t.Fatalf("check %+v", res)
	}
	if rec := h.do("POST", "/api/providers/999/check", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("missing: %d", rec.Code)
	}
}

func TestGmailConnectFlow(t *testing.T) {
	h := newHarness(t)
	h.login()
	src := decode[sources.Source](t, h.do("POST", "/api/sources", map[string]any{"name": "Gmail", "kind": "gmail"}))
	h.google.source, h.google.account = src.ID, "owner@example.com"

	start := decode[ConnectResponse](t, h.do("POST", "/api/sources/"+itoa(src.ID)+"/connect", nil))
	if start.AuthURL == "" || h.google.began[0] != src.ID {
		t.Fatalf("connect %+v", start)
	}

	cookie := h.cookie
	h.cookie = nil
	rec := h.do("GET", "/api/oauth/google/callback?state=s&code=c", nil)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/sources?connected="+itoa(src.ID) {
		t.Fatalf("callback works without the strict session cookie: %d %s", rec.Code, rec.Header().Get("Location"))
	}
	h.cookie = cookie
	got := decode[SourceList](t, h.do("GET", "/api/sources", nil)).Sources[0]
	if got.Status != sources.StatusConnected || got.Account != "owner@example.com" {
		t.Fatalf("connected %+v", got)
	}
	var sealed []byte
	h.db.QueryRow(`SELECT credentials FROM sources WHERE id = ?`, src.ID).Scan(&sealed)
	if bytes.Contains(sealed, []byte("rt")) {
		t.Fatal("credentials must be stored encrypted")
	}
	if raw, err := syncer.Open(h.box, src.ID, sealed); err != nil || !bytes.Contains(raw, []byte("rt")) {
		t.Fatalf("credentials open for their source: %s %v", raw, err)
	}

	if rec := h.do("GET", "/api/oauth/google/callback?state=forged&code=c", nil); rec.Header().Get("Location") != "/sources?error=expired" {
		t.Fatalf("bad state: %s", rec.Header().Get("Location"))
	}
	if rec := h.do("GET", "/api/oauth/google/callback?error=access_denied", nil); rec.Header().Get("Location") != "/sources?error=denied" {
		t.Fatalf("denied: %s", rec.Header().Get("Location"))
	}
	other := decode[sources.Source](t, h.do("POST", "/api/sources", map[string]any{"name": "Gmail 2", "kind": "gmail"}))
	h.google.source = other.ID
	if rec := h.do("GET", "/api/oauth/google/callback?state=s&code=c", nil); rec.Header().Get("Location") != "/sources?error=account_in_use" {
		t.Fatalf("same account twice: %s", rec.Header().Get("Location"))
	}

	off := decode[sources.Source](t, h.do("POST", "/api/sources/"+itoa(src.ID)+"/disconnect", nil))
	if off.Status != sources.StatusDisconnected || off.Account != "" {
		t.Fatalf("disconnected %+v", off)
	}
	if rec := h.do("POST", "/api/sources/"+itoa(src.ID)+"/sync", nil); rec.Code != http.StatusConflict {
		t.Fatalf("sync a disconnected source: %d", rec.Code)
	}
}

func TestConnectWithoutGoogleConfigured(t *testing.T) {
	harness := newHarnessWith(t, func(d *Deps) { d.Google = nil })
	harness.login()
	src := decode[sources.Source](t, harness.do("POST", "/api/sources", map[string]any{"name": "Gmail", "kind": "gmail"}))
	rec := harness.do("POST", "/api/sources/"+itoa(src.ID)+"/connect", nil)
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "GOOGLE_CLIENT_ID") {
		t.Fatalf("not configured: %d %s", rec.Code, rec.Body)
	}
}

func TestAnAgentIsGivenItsAreas(t *testing.T) {
	h := newHarness(t)
	h.login()
	rec := h.do("POST", "/api/providers", map[string]any{
		"name": "DeepSeek", "kind": "openai", "base_url": "https://openrouter.ai/api/v1", "model": "x/y", "areas": []string{"University", "Dolita"}})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}
	p := decode[providers.Provider](t, rec)
	if strings.Join(p.Areas, ",") != "Dolita,University" {
		t.Fatalf("created %+v", p)
	}
	p = decode[providers.Provider](t, h.do("PATCH", "/api/providers/"+itoa(p.ID), map[string]any{"areas": []string{"Personal"}}))
	if strings.Join(p.Areas, ",") != "Personal" {
		t.Fatalf("updated %+v", p)
	}
	if rec := h.do("PATCH", "/api/providers/"+itoa(p.ID), map[string]any{"areas": []string{strings.Repeat("a", 101)}}); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("a long area: %d", rec.Code)
	}
}
