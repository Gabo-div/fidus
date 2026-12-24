package gateway

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/Gabo-div/n8n-assistant/server/internal/integrations"
	"github.com/Gabo-div/n8n-assistant/server/internal/secretbox"
	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
	"github.com/Gabo-div/n8n-assistant/server/internal/testutil"
	"github.com/Gabo-div/n8n-assistant/server/internal/transport"
)

const phone, chatRef = "+58 412 5550199", "584125550123@s.whatsapp.net"

func TestMe(t *testing.T) {
	ctx := context.Background()
	conn, clock := testutil.DB(t), testutil.NewClock()
	store, accounts := integrations.NewStore(conn, clock.Now), sources.NewStore(conn, clock.Now)
	box, err := secretbox.New(make([]byte, secretbox.KeySize))
	if err != nil {
		t.Fatal(err)
	}
	hub := integrations.NewHub(store, integrations.NewGate(store, clock.Now), box, clock.Now)
	gate := integrations.NewGate(store, clock.Now)
	outbox := integrations.NewOutbox(store, gate, hub, box,
		map[sources.Kind]transport.Sender{sources.KindWhatsApp: &platform{}}, accounts, clock.Now)
	server := New(Deps{Store: store, Sources: accounts, Hub: hub, Outbox: outbox})
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}

	src, err := accounts.Create(ctx, sources.New{Name: "Personal", Kind: sources.KindWhatsApp})
	check(err)
	_, err = accounts.Connect(ctx, src.ID, phone, []byte("sealed"))
	check(err)
	check(accounts.UpsertChats(ctx, src.ID, []sources.Chat{{Ref: chatRef, Name: "Ana", Kind: sources.ChatPerson}}))
	manifest := integrations.Manifest{
		Commands:     []integrations.Command{{Name: "!report", Help: "Send the report"}},
		Capabilities: []integrations.Capability{integrations.EventsCommands, integrations.SendReply},
	}
	in, err := store.Create(ctx, "Report helper", manifest)
	check(err)

	// get asks as the door does: with the integration as it is now.
	get := func() (map[string]any, string) {
		t.Helper()
		now, err := store.Get(ctx, in.ID)
		check(err)
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/integrations/v1/me", nil)
		server.Handler().ServeHTTP(rec, req.WithContext(WithIntegration(req.Context(), now, nil)))
		if rec.Code != http.StatusOK {
			t.Fatalf("%d %s", rec.Code, rec.Body)
		}
		var out map[string]any
		check(json.Unmarshal(rec.Body.Bytes(), &out))
		return out, rec.Body.String()
	}
	account, err := hub.PublicID(ctx, in.ID, integrations.RefSource, src.ID, "")
	check(err)
	expect := func(step, want string) {
		t.Helper()
		want = strings.ReplaceAll(want, `"account":`, `"source_id": "`+account+`", "account":`)
		var wanted map[string]any
		check(json.Unmarshal([]byte(want), &wanted))
		got, body := get()
		if !reflect.DeepEqual(got, wanted) {
			t.Errorf("%s: got %s\nwant %s", step, body, want)
		}
		if strings.Contains(body, "5550199") || strings.Contains(body, "5550123") {
			t.Errorf("%s: the body names a number or a chat: %s", step, body)
		}
	}
	const limits = `"limits": {"per_minute": 20, "per_day": 500, "per_chat_minute": 10, "new_chats_per_hour": 5}`

	expect("no grants", `{"name": "Report helper", "paused": false, "pause_reason": "", "change_pending": false,
		"max_file_bytes": 16777216, `+limits+`, "grants": []}`)

	grant := integrations.GrantInput{SourceID: src.ID, Chats: []string{chatRef}, Capabilities: manifest.Capabilities}
	_, err = store.SetGrant(ctx, in.ID, grant, integrations.WithCode)
	check(err)
	expect("granted", `{"name": "Report helper", "paused": false, "pause_reason": "", "change_pending": false,
		"max_file_bytes": 16777216, `+limits+`,
		"grants": [{"account": "Personal", "kind": "whatsapp", "all_chats": false, "chats": 1,
			"capabilities": ["events.commands", "send.reply"], "commands_from": "owner", "ask_first": true,
			"file_kinds": ["image", "document"]}]}`)

	grant.AllChats, grant.Chats = true, nil
	_, err = store.SetGrant(ctx, in.ID, grant, integrations.WithCode)
	check(err)
	narrower := manifest
	narrower.Capabilities = []integrations.Capability{integrations.EventsCommands}
	check(store.Declare(ctx, in.ID, narrower))
	check(store.Pause(ctx, in.ID, "Too many refused calls"))
	expect("paused with a change waiting", `{"name": "Report helper", "paused": true,
		"pause_reason": "Too many refused calls", "change_pending": true, "max_file_bytes": 16777216, `+limits+`,
		"grants": [{"account": "Personal", "kind": "whatsapp", "all_chats": true, "chats": 0,
			"capabilities": ["events.commands", "send.reply"], "commands_from": "owner", "ask_first": true,
			"file_kinds": ["image", "document"]}]}`)

	check(store.PauseAll(ctx, true))
	expect("paused and all paused", `{"name": "Report helper", "paused": true,
		"pause_reason": "All integrations are paused", "change_pending": true, "max_file_bytes": 16777216, `+limits+`,
		"grants": [{"account": "Personal", "kind": "whatsapp", "all_chats": true, "chats": 0,
			"capabilities": ["events.commands", "send.reply"], "commands_from": "owner", "ask_first": true,
			"file_kinds": ["image", "document"]}]}`)
	check(store.PauseAll(ctx, false))

	// What the approved manifest no longer asks for is not effective, though the grant still holds it.
	check(store.ApprovePending(ctx, in.ID, narrower, integrations.WithCode))
	check(store.Resume(ctx, in.ID))
	check(store.PauseAll(ctx, true))
	expect("all paused", `{"name": "Report helper", "paused": true, "pause_reason": "All integrations are paused",
		"change_pending": false, "max_file_bytes": 16777216, `+limits+`,
		"grants": [{"account": "Personal", "kind": "whatsapp", "all_chats": true, "chats": 0,
			"capabilities": ["events.commands"], "commands_from": "owner", "ask_first": true,
			"file_kinds": ["image", "document"]}]}`)
}

// TestRefusals covers what the handler refuses by itself, before it reads anything.
func TestRefusals(t *testing.T) {
	handler := New(Deps{}).Handler()
	for _, c := range []struct {
		name, method string
		status       int
		allow        string
	}{
		{"no integration in the context", http.MethodGet, http.StatusUnauthorized, ""},
		{"a wrong method", http.MethodPost, http.StatusMethodNotAllowed, "GET"},
	} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(c.method, "/integrations/v1/me", nil))
		var body map[string]string
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body["error"] == "" || rec.Code != c.status ||
			rec.Header().Get("Allow") != c.allow || !strings.HasPrefix(rec.Header().Get("Content-Type"), "application/json") {
			t.Errorf("%s: %d %v %s", c.name, rec.Code, rec.Header(), rec.Body)
		}
	}
}
