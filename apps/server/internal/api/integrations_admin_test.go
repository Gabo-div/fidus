package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/pquerna/otp/totp"

	"github.com/Gabo-div/n8n-assistant/server/internal/integrations"
	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
)

var adminRoutes = [][2]string{
	{"GET", "/api/integrations"},
	{"POST", "/api/integrations"},
	{"DELETE", "/api/integrations/1"},
	{"POST", "/api/integrations/1/pause"},
	{"POST", "/api/integrations/1/resume"},
	{"PUT", "/api/settings/integrations"},
	{"PUT", "/api/integrations/1/limits"},
	{"PUT", "/api/integrations/1/grants/1"},
	{"DELETE", "/api/integrations/1/grants/1"},
	{"POST", "/api/integrations/1/keys"},
	{"DELETE", "/api/integrations/1/keys"},
	{"POST", "/api/integrations/1/change/approve"},
	{"POST", "/api/integrations/1/change/reject"},
	{"GET", "/api/integrations/1/log"},
	{"PUT", "/api/integrations/1/bot"},
	{"POST", "/api/integrations/1/bot/start"},
	{"DELETE", "/api/integrations/1/bot"},
	{"GET", "/api/integrations/1/bot/chats"},
}

// freshCode moves to the next step of the authenticator app, whose code nothing has used yet.
func (h *harness) freshCode() string {
	h.t.Helper()
	h.clock.Advance(30 * time.Second)
	code, err := totp.GenerateCode(h.secret, h.clock.Now())
	if err != nil {
		h.t.Fatal(err)
	}
	return code
}

// account is a WhatsApp source with the chats 1 and 2.
func (h *harness) account() int64 {
	h.t.Helper()
	ctx := context.Background()
	store := sources.NewStore(h.db, h.clock.Now)
	src, err := store.Create(ctx, sources.New{Name: "Phone", Kind: sources.KindWhatsApp})
	if err != nil {
		h.t.Fatal(err)
	}
	if err := store.UpsertChats(ctx, src.ID, []sources.Chat{
		{Ref: "1", Name: "Ana", Kind: sources.ChatPerson}, {Ref: "2", Name: "Team", Kind: sources.ChatGroup},
	}); err != nil {
		h.t.Fatal(err)
	}
	return src.ID
}

var reportManifest = integrations.Manifest{
	Description:  "Sends the report",
	Commands:     []integrations.Command{{Name: "!report", Help: "Today's report"}},
	Capabilities: []integrations.Capability{integrations.EventsCommands, integrations.SendReply},
}

func grantOf(chats ...string) map[string]any {
	return map[string]any{"all_chats": false, "chats": chats, "capabilities": []string{"events.commands", "send.reply"}}
}

func newIntegrationBody(name string, source int64) map[string]any {
	grant := grantOf("1")
	grant["source_id"] = source
	return map[string]any{"name": name, "manifest": reportManifest, "grants": []any{grant}}
}

// create sets up "Report helper" on a new account and returns the answer and the account.
func (h *harness) create() (IntegrationSecret, int64) {
	h.t.Helper()
	source := h.account()
	body := newIntegrationBody("Report helper", source)
	body["code"] = h.freshCode()
	rec := h.do("POST", "/api/integrations", body)
	wantStatus(h.t, "create", rec, http.StatusCreated)
	return decode[IntegrationSecret](h.t, rec), source
}

func (h *harness) list() IntegrationList {
	h.t.Helper()
	rec := h.do("GET", "/api/integrations", nil)
	wantStatus(h.t, "list", rec, http.StatusOK)
	return decode[IntegrationList](h.t, rec)
}

func wantStatus(t *testing.T, name string, rec *httptest.ResponseRecorder, status int) {
	t.Helper()
	if rec.Code != status {
		t.Fatalf("%s: %d %s, want %d", name, rec.Code, rec.Body, status)
	}
}

// wantRefusal fails unless rec has the status, says text, and asks for a code exactly when the status is 403.
func wantRefusal(t *testing.T, name string, rec *httptest.ResponseRecorder, status int, text string) {
	t.Helper()
	wantStatus(t, name, rec, status)
	got := decode[ErrorResponse](t, rec)
	if !strings.Contains(got.Error, text) || got.CodeRequired != (status == http.StatusForbidden) {
		t.Errorf("%s: %s", name, rec.Body)
	}
}

const needsCode = "enter a code from your authenticator app"

func TestIntegrationRoutesNeedASession(t *testing.T) {
	h := newHarness(t)
	_, key := h.newIntegration("Report helper")
	for _, r := range adminRoutes {
		wantStatus(t, r[0]+" "+r[1], h.do(r[0], r[1], nil), http.StatusUnauthorized)
		wantStatus(t, r[0]+" "+r[1]+" with a key", h.do(r[0], r[1], nil, "Authorization", "Bearer "+key), http.StatusUnauthorized)
	}
}

func TestIntegrationsSwitchedOff(t *testing.T) {
	h := newHarnessWith(t, func(d *Deps) { d.IntegrationsAPI = nil })
	h.login()
	h.newIntegration("Left from before")
	rec := h.do("GET", adminRoutes[0][1], nil)
	wantStatus(t, "list", rec, http.StatusOK)
	if got := rec.Body.String(); got != `{"enabled":false,"paused":false,"integrations":[]}` {
		t.Errorf("list: %s", got)
	}
	for _, r := range adminRoutes[1:] {
		wantJSONError(t, r[0]+" "+r[1], h.do(r[0], r[1], map[string]any{}), http.StatusNotFound)
	}
}

func TestCreateIntegration(t *testing.T) {
	h := newHarness(t)
	h.login()
	source := h.account()
	if got := h.do("GET", "/api/integrations", nil).Body.String(); got != `{"enabled":true,"paused":false,"integrations":[]}` {
		t.Errorf("empty list: %s", got)
	}
	body := newIntegrationBody("Report helper", source)
	wantRefusal(t, "without a code", h.do("POST", "/api/integrations", body), http.StatusForbidden, needsCode)
	if n := len(h.list().Integrations); n != 0 {
		t.Fatalf("%d stored without a code", n)
	}

	body["code"] = h.freshCode()
	rec := h.do("POST", "/api/integrations", body)
	wantStatus(t, "create", rec, http.StatusCreated)
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("the secret may be cached: %v", rec.Header())
	}
	made := decode[IntegrationSecret](t, rec)
	in := made.Integration
	if in.Name != "Report helper" || in.Pending != nil || in.LastSeenAt != nil || len(in.Keys) != 1 || in.Keys[0].ExpiresAt != nil ||
		in.Limits != (IntegrationLimits{PerMinute: 20, PerDay: 500, PerChatMinute: 10, NewChatsPerHour: 5}) || len(in.Grants) != 1 {
		t.Fatalf("created %s", rec.Body)
	}
	if g := in.Grants[0]; g.SourceID != source || !g.AskFirst || g.CommandsFrom != "owner" || !slices.Equal(g.Chats, []string{"1"}) || g.People == nil {
		t.Errorf("grant %+v", g)
	}
	wantStatus(t, "the key", h.program(programAddr, mePath, made.Secret), http.StatusOK)
	rec = h.do("GET", "/api/integrations", nil)
	if strings.Contains(rec.Body.String(), made.Secret) || strings.Contains(rec.Body.String(), integrations.KeyPrefix) {
		t.Errorf("the list leaks the secret: %s", rec.Body)
	}
	if list := decode[IntegrationList](t, rec); len(list.Integrations) != 1 || list.Integrations[0].LastSeenAt == nil {
		t.Errorf("last seen after a call: %s", rec.Body)
	}

	// One code for every refusal: none of them may spend it.
	code := h.freshCode()
	with := func(name string, change func(map[string]any)) map[string]any {
		b := newIntegrationBody(name, source)
		b["manifest"] = integrations.Manifest{Capabilities: []integrations.Capability{integrations.SendStart}}
		grant := b["grants"].([]any)[0].(map[string]any)
		grant["capabilities"] = []string{"send.start"}
		change(b)
		b["code"] = code
		return b
	}
	for _, c := range []struct {
		name   string
		body   map[string]any
		status int
		text   string
	}{
		{"manifest", with("Other", func(b map[string]any) { b["manifest"] = integrations.Manifest{} }), 422, "It asks for no capabilities"},
		{"name", with("   ", func(map[string]any) {}), 422, "a name has 1 to 60 characters"},
		{"grant", with("Other", func(b map[string]any) { b["grants"].([]any)[0].(map[string]any)["chats"] = []string{"9"} }), 422, `The account has no chat "9"`},
		{"clash", with("Other", func(b map[string]any) {
			b["manifest"] = reportManifest
			b["grants"].([]any)[0].(map[string]any)["capabilities"] = []string{"events.commands"}
		}), 409, `"Report helper" already answers "!report"`},
		{"unknown field", with("Other", func(b map[string]any) { b["paused"] = true }), 400, "malformed request"},
	} {
		wantRefusal(t, c.name, h.do("POST", "/api/integrations", c.body), c.status, c.text)
	}
	wantStatus(t, "the unspent code", h.do("POST", "/api/integrations", with("Second", func(map[string]any) {})), http.StatusCreated)

	for i := 2; i < 20; i++ {
		h.newIntegration("n" + strconv.Itoa(i))
	}
	code = h.freshCode()
	wantRefusal(t, "21st", h.do("POST", "/api/integrations", with("Extra", func(map[string]any) {})), 409, "too many integrations")
	wantStatus(t, "delete", h.do("DELETE", "/api/integrations/"+itoa(in.ID), nil), http.StatusNoContent)
	wantStatus(t, "the code after the 21st", h.do("POST", "/api/integrations", with("Extra", func(map[string]any) {})), http.StatusCreated)
}

func TestCodeAttemptsAreLimited(t *testing.T) {
	h := newHarness(t)
	h.login()
	body := newIntegrationBody("Report helper", h.account())
	for range 8 {
		wantRefusal(t, "without a code", h.do("POST", "/api/integrations", body), http.StatusForbidden, needsCode)
	}
	right := h.freshCode()
	body["code"] = "abcdef"
	for range 5 {
		wantRefusal(t, "wrong code", h.do("POST", "/api/integrations", body), http.StatusForbidden, "wait for the next one")
	}
	body["code"] = right
	wantStatus(t, "a right code after five wrong ones", h.do("POST", "/api/integrations", body), http.StatusTooManyRequests)
	h.clock.Advance(time.Minute)
	body["code"] = h.freshCode()
	wantStatus(t, "a minute later", h.do("POST", "/api/integrations", body), http.StatusCreated)
}

func TestOwnerChangesAnIntegration(t *testing.T) {
	h := newHarness(t)
	h.login()
	made, source := h.create()
	path := "/api/integrations/" + itoa(made.Integration.ID)
	grantPath := path + "/grants/" + itoa(source)

	// change answers 200 with the integration after it.
	change := func(method, target string, body any) Integration {
		t.Helper()
		rec := h.do(method, target, body)
		wantStatus(t, method+" "+target, rec, http.StatusOK)
		return decode[Integration](t, rec)
	}
	refused := func(method, target string, body any) {
		t.Helper()
		wantRefusal(t, method+" "+target, h.do(method, target, body), http.StatusForbidden, needsCode)
	}

	if !change("POST", path+"/pause", nil).Paused {
		t.Error("not paused")
	}
	if change("POST", path+"/resume", nil).Paused {
		t.Error("still paused")
	}
	for _, on := range []bool{true, false} {
		wantStatus(t, "pause all", h.do("PUT", "/api/settings/integrations", map[string]any{"paused": on}), http.StatusNoContent)
		if h.list().Paused != on {
			t.Errorf("paused all: not %v", on)
		}
	}
	wantStatus(t, "pause all without saying", h.do("PUT", "/api/settings/integrations", map[string]any{}), http.StatusUnprocessableEntity)

	limits := map[string]any{"per_minute": 5, "per_day": 100, "per_chat_minute": 2, "new_chats_per_hour": 0}
	if got := change("PUT", path+"/limits", limits).Limits; got != (IntegrationLimits{PerMinute: 5, PerDay: 100, PerChatMinute: 2}) {
		t.Errorf("lowered to %+v", got)
	}
	limits["per_day"] = 200
	refused("PUT", path+"/limits", limits)
	limits["code"] = h.freshCode()
	if got := change("PUT", path+"/limits", limits).Limits.PerDay; got != 200 {
		t.Errorf("per day %d", got)
	}

	wider := grantOf("1", "2")
	refused("PUT", grantPath, wider)
	wider["code"] = h.freshCode()
	if got := change("PUT", grantPath, wider).Grants[0].Chats; !slices.Equal(got, []string{"1", "2"}) {
		t.Errorf("widened to %v", got)
	}
	if got := change("PUT", grantPath, grantOf("1")).Grants[0].Chats; !slices.Equal(got, []string{"1"}) {
		t.Errorf("narrowed to %v", got)
	}
	// A change that needs no code never looks at the one it is sent.
	narrow := grantOf("1")
	narrow["code"] = "abcdef"
	change("PUT", grantPath, narrow)
	wantRefusal(t, "a grant of an unknown chat", h.do("PUT", grantPath, grantOf("9")), 422, `The account has no chat "9"`)

	rotate := map[string]any{"keep_old_hours": 1}
	refused("POST", path+"/keys", rotate)
	rotate["code"] = h.freshCode()
	rec := h.do("POST", path+"/keys", rotate)
	wantStatus(t, "new key", rec, http.StatusCreated)
	rotated := decode[IntegrationSecret](t, rec)
	if keys := rotated.Integration.Keys; len(keys) != 2 || keys[0].ExpiresAt != nil || keys[1].ExpiresAt == nil ||
		!keys[1].ExpiresAt.Equal(h.clock.Now().Add(time.Hour).Truncate(time.Second)) {
		t.Errorf("keys %s", rec.Body)
	}
	wantStatus(t, "the new key", h.program(programAddr, mePath, rotated.Secret), http.StatusOK)
	wantStatus(t, "the old key", h.program(programAddr, mePath, made.Secret), http.StatusOK)
	// Leaving it out must not mean zero, which would end the old key at once.
	if rec := h.do("POST", path+"/keys", map[string]any{}); rec.Code != 422 {
		t.Errorf("no keep_old_hours: %d %s", rec.Code, rec.Body)
	}
	for _, hours := range []any{-1, 25, 1.5} {
		if rec := h.do("POST", path+"/keys", map[string]any{"keep_old_hours": hours}); rec.Code != 422 && rec.Code != 400 {
			t.Errorf("keep %v: %d %s", hours, rec.Code, rec.Body)
		}
	}

	rec = h.do("DELETE", path+"/keys", nil)
	wantStatus(t, "revoke", rec, http.StatusOK)
	if !strings.Contains(rec.Body.String(), `"keys":[]`) {
		t.Errorf("revoked: %s", rec.Body)
	}
	wantStatus(t, "a revoked key", h.program(programAddr, mePath, rotated.Secret), http.StatusUnauthorized)

	rec = h.do("DELETE", grantPath, nil)
	wantStatus(t, "remove the grant", rec, http.StatusOK)
	if !strings.Contains(rec.Body.String(), `"grants":[]`) {
		t.Errorf("removed: %s", rec.Body)
	}
	wantStatus(t, "remove it again", h.do("DELETE", grantPath, nil), http.StatusNotFound)
	wantStatus(t, "delete", h.do("DELETE", path, nil), http.StatusNoContent)
	wantStatus(t, "pause a deleted one", h.do("POST", path+"/pause", nil), http.StatusNotFound)
}

func TestChangeRequest(t *testing.T) {
	h := newHarness(t)
	h.login()
	made, _ := h.create()
	id := made.Integration.ID
	path := "/api/integrations/" + itoa(id) + "/change/"
	declare := func(description string, extra ...integrations.Capability) integrations.Manifest {
		t.Helper()
		m := reportManifest
		m.Description = description
		m.Capabilities = append(slices.Clone(m.Capabilities), extra...)
		if err := h.integrations.Declare(context.Background(), id, m); err != nil {
			t.Fatal(err)
		}
		return m
	}

	read := declare("Also reads history", integrations.HistoryRead)
	now := declare("Also writes first", integrations.SendStart)
	wantRefusal(t, "approve what was read before", h.do("POST", path+"approve", map[string]any{"seen": read, "code": h.freshCode()}), 409, "the request changed")
	pending := h.list().Integrations[0].Pending
	if pending == nil || pending.Description != now.Description {
		t.Fatalf("pending %+v", pending)
	}
	body := map[string]any{"seen": pending}
	wantRefusal(t, "approve without a code", h.do("POST", path+"approve", body), http.StatusForbidden, needsCode)
	body["code"] = h.freshCode()
	rec := h.do("POST", path+"approve", body)
	wantStatus(t, "approve", rec, http.StatusOK)
	if got := decode[Integration](t, rec); got.Pending != nil || got.Manifest.Description != now.Description {
		t.Errorf("approved %s", rec.Body)
	}

	// Without commands, so that the answer shows they are a list all the same.
	bare := integrations.Manifest{Capabilities: []integrations.Capability{integrations.SendStart}}
	if err := h.integrations.Declare(context.Background(), id, bare); err != nil {
		t.Fatal(err)
	}
	rec = h.do("GET", "/api/integrations", nil)
	if !strings.Contains(rec.Body.String(), `"commands":[]`) {
		t.Errorf("no commands: %s", rec.Body)
	}
	seen := map[string]any{"seen": decode[IntegrationList](t, rec).Integrations[0].Pending}
	rec = h.do("POST", path+"reject", seen)
	wantStatus(t, "reject", rec, http.StatusOK)
	if got := decode[Integration](t, rec); got.Pending != nil || got.Manifest.Description != now.Description {
		t.Errorf("rejected %s", rec.Body)
	}
	wantRefusal(t, "nothing waiting", h.do("POST", path+"reject", seen), 409, "no change is waiting")
	wantStatus(t, "nothing seen", h.do("POST", path+"approve", map[string]any{}), 422)
}

func TestIntegrationLog(t *testing.T) {
	h := newHarness(t)
	h.login()
	made, source := h.create()
	h.clock.Advance(time.Hour)
	if err := h.integrations.Pause(context.Background(), made.Integration.ID, "too many sends"); err != nil {
		t.Fatal(err)
	}
	if _, err := h.db.Exec(`UPDATE integration_log SET chat_ref = 'chat-1', chat_name = 'Family' WHERE action = 'granted'`); err != nil {
		t.Fatal(err)
	}
	rec := h.do("GET", "/api/integrations/"+itoa(made.Integration.ID)+"/log", nil)
	wantStatus(t, "log", rec, http.StatusOK)
	var log struct{ Entries []map[string]any }
	if err := json.Unmarshal(rec.Body.Bytes(), &log); err != nil {
		t.Fatal(err)
	}
	var actions []string
	for _, e := range log.Entries {
		actions = append(actions, e["action"].(string))
	}
	if !slices.Equal(actions, []string{"paused", "key_issued", "granted", "created"}) {
		t.Fatalf("actions %v", actions)
	}
	paused, granted := log.Entries[0], log.Entries[2]
	if paused["at"] != h.clock.Now().UTC().Truncate(time.Second).Format(time.RFC3339) || paused["result"] != "ok" ||
		paused["reason"] != "too many sends" || paused["source_id"] != nil || granted["source_id"] != float64(source) ||
		granted["chat_ref"] != "chat-1" || granted["chat_name"] != "Family" {
		t.Errorf("entries %s", rec.Body)
	}
	wantStatus(t, "unknown integration", h.do("GET", "/api/integrations/99/log", nil), http.StatusNotFound)
}
