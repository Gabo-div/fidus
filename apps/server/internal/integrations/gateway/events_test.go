package gateway

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/integrations"
	"github.com/Gabo-div/n8n-assistant/server/internal/secretbox"
	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
	"github.com/Gabo-div/n8n-assistant/server/internal/testutil"
	"github.com/Gabo-div/n8n-assistant/server/internal/transport"
)

const numbered = "584125550199@s.whatsapp.net"

// bench is the gateway over a real database, with a connected WhatsApp account.
type bench struct {
	t        *testing.T
	db       *sql.DB
	clock    *testutil.Clock
	store    *integrations.Store
	accounts *sources.Store
	hub      *integrations.Hub
	server   *Server
	files    *downloads
	platform *platform
	outbox   *integrations.Outbox
	source   int64
	// looked is signalled when the hub reads its clock, which a poll does at every look at its queue.
	looked chan struct{}
}

func newBench(t *testing.T) *bench {
	t.Helper()
	conn, clock := testutil.DB(t), testutil.NewClock()
	b := &bench{t: t, db: conn, clock: clock, store: integrations.NewStore(conn, clock.Now),
		accounts: sources.NewStore(conn, clock.Now), files: &downloads{}, platform: &platform{}, looked: make(chan struct{}, 2)}
	box, err := secretbox.New(make([]byte, secretbox.KeySize))
	b.check(err)
	gate := integrations.NewGate(b.store, clock.Now)
	b.hub = integrations.NewHub(b.store, gate, box, func() time.Time {
		select {
		case b.looked <- struct{}{}:
		default:
		}
		return clock.Now()
	})
	b.outbox = integrations.NewOutbox(b.store, gate, b.hub, box,
		map[sources.Kind]transport.Sender{sources.KindWhatsApp: b.platform}, b.accounts, clock.Now)
	b.server = New(Deps{Store: b.store, Gate: gate, Hub: b.hub, Sources: b.accounts, Outbox: b.outbox,
		Files: map[sources.Kind]transport.Downloader{sources.KindWhatsApp: b.files}})

	src, err := b.accounts.Create(context.Background(), sources.New{Name: "Personal", Kind: sources.KindWhatsApp})
	b.check(err)
	b.source = src.ID
	_, err = b.accounts.Connect(context.Background(), src.ID, phone, []byte("sealed"))
	b.check(err)
	b.exec(`INSERT INTO ai_providers (id, name, kind, base_url, model, created_at, updated_at)
		VALUES (1, 'p', 'openai', 'https://x.example/v1', 'm', 0, 0)`)
	b.exec(`UPDATE sources SET provider_id = 1, enabled = 1`)
	return b
}

func (b *bench) check(err error) {
	b.t.Helper()
	if err != nil {
		b.t.Fatal(err)
	}
}

func (b *bench) exec(query string) {
	b.t.Helper()
	_, err := b.db.Exec(query)
	b.check(err)
}

func (b *bench) chat(ref, name string, kind sources.ChatKind) {
	b.t.Helper()
	b.check(b.accounts.UpsertChats(context.Background(), b.source, []sources.Chat{{Ref: ref, Name: name, Kind: kind}}))
}

func everything() integrations.Manifest {
	return integrations.Manifest{
		Commands: []integrations.Command{{Name: "!report", Help: "Send the report"}},
		Capabilities: []integrations.Capability{integrations.EventsCommands, integrations.EventsMessages,
			integrations.MediaRead, integrations.IdentityRead},
	}
}

// integration has a key and caps in the chats named, or in every chat.
func (b *bench) integration(name string, chats []string, caps ...integrations.Capability) int64 {
	b.t.Helper()
	ctx := context.Background()
	in, err := b.store.Create(ctx, name, everything())
	b.check(err)
	b.grant(in.ID, chats, caps...)
	_, _, err = b.store.IssueKey(ctx, in.ID, 0, integrations.WithCode)
	b.check(err)
	return in.ID
}

func (b *bench) grant(id int64, chats []string, caps ...integrations.Capability) {
	b.t.Helper()
	_, err := b.store.SetGrant(context.Background(), id, integrations.GrantInput{
		SourceID: b.source, AllChats: chats == nil, Chats: chats, Capabilities: caps}, integrations.WithCode)
	b.check(err)
}

// said is what the owner writes now in the chat named after its number.
func (b *bench) said(id, text string) transport.Message {
	return transport.Message{SourceID: b.source, ChatRef: numbered, ChatName: "+58 412 5550199", ChatKind: sources.ChatPerson,
		ID: id, SenderRef: "584120000000@s.whatsapp.net", SenderName: "Me", FromOwner: true, SentAt: b.clock.Now(), Text: text}
}

func (b *bench) publish(m transport.Message) {
	b.t.Helper()
	_, err := b.hub.Publish(context.Background(), m)
	b.check(err)
}

func (b *bench) call(id int64, method, path, body string, again func(context.Context) error) *httptest.ResponseRecorder {
	in, err := b.store.Get(context.Background(), id)
	if err != nil {
		b.t.Error(err)
	}
	req := httptest.NewRequest(method, Prefix+path, strings.NewReader(body))
	rec := httptest.NewRecorder()
	b.server.Handler().ServeHTTP(rec, req.WithContext(WithIntegration(req.Context(), in, again)))
	return rec
}

func (b *bench) public(id int64, kind integrations.RefKind, ref string) string {
	b.t.Helper()
	public, err := b.hub.PublicID(context.Background(), id, kind, b.source, ref)
	b.check(err)
	if !strings.HasPrefix(public, string(kind)+"_") {
		b.t.Fatalf("id %q of a %s", public, kind)
	}
	return public
}

type polled struct {
	Events []map[string]any `json:"events"`
	Cursor string           `json:"cursor"`
}

func (b *bench) poll(id int64, body string) polled {
	b.t.Helper()
	rec := b.call(id, http.MethodPost, "/events/poll", body, nil)
	if rec.Code != http.StatusOK {
		b.t.Fatalf("poll: %d %s", rec.Code, rec.Body)
	}
	var out polled
	b.check(json.Unmarshal(rec.Body.Bytes(), &out))
	return out
}

func (b *bench) sameJSON(step string, got any, want string) {
	b.t.Helper()
	var wanted, normal any
	b.check(json.Unmarshal([]byte(want), &wanted))
	raw, err := json.Marshal(got)
	b.check(err)
	b.check(json.Unmarshal(raw, &normal))
	if !reflect.DeepEqual(normal, wanted) {
		b.t.Errorf("%s: got %s\nwant %s", step, raw, want)
	}
}

// refusal checks that rec is a JSON error with this status and returns its message and reason.
func (b *bench) refusal(step string, rec *httptest.ResponseRecorder, status int) (string, string) {
	b.t.Helper()
	var body map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body["error"] == "" || rec.Code != status ||
		!strings.HasPrefix(rec.Header().Get("Content-Type"), "application/json") {
		b.t.Errorf("%s: %d %v %s", step, rec.Code, rec.Header(), rec.Body)
	}
	return body["error"], body["reason"]
}

func TestPollShowsTheEvent(t *testing.T) {
	t.Parallel()
	b := newBench(t)
	b.chat(numbered, "+58 412 5550199", sources.ChatPerson)
	id := b.integration("Helper", []string{numbered},
		integrations.EventsCommands, integrations.EventsMessages, integrations.MediaRead)

	command := b.said("3EB0M1", "!report @584125550123 now")
	command.Mentions = []string{"@584125550123"}
	command.Quoted = &transport.Quoted{MessageID: "3EB0Q", By: transport.ByOther, Text: "call @584125550123",
		Files: []transport.File{{Kind: transport.KindDocument, MIME: "application/pdf", Name: "q3.pdf", Size: 48210, Ref: []byte("q")}}}
	b.publish(command)
	theirs := b.said("3EB0M2", "ask @584125550123")
	theirs.Mentions = command.Mentions
	theirs.FromOwner, theirs.Forwarded = false, true
	theirs.SenderRef, theirs.SenderName = numbered, "+58 412-5550199 (Ana Gomez)"
	theirs.SenderPhone, theirs.SenderUsername = "+584125550199", "ana_g"
	theirs.Files = []transport.File{{Kind: transport.KindImage, MIME: "image/jpeg", Size: 12, Ref: []byte("p")}}
	b.publish(theirs)

	expect := func(step string, got polled, chatName, senderJSON, mention string) {
		t.Helper()
		if len(got.Events) != 2 || got.Cursor == "" {
			t.Fatalf("%s: %+v", step, got)
		}
		suffix := func(i int) string {
			public, _ := got.Events[i]["id"].(string)
			rest, ok := strings.CutPrefix(public, "evt_")
			if !ok {
				t.Fatalf("%s: event id %q", step, public)
			}
			return rest
		}
		fill := strings.NewReplacer("$one", suffix(0), "$two", suffix(1), "$mention", mention, "$chatName", chatName,
			"$sender", senderJSON, "$src", b.public(id, integrations.RefSource, ""),
			"$chat", b.public(id, integrations.RefChat, numbered), "$user", b.public(id, integrations.RefUser, numbered))
		b.sameJSON(step, got.Events, fill.Replace(fill.Replace(`[
			{"id": "evt_$one", "type": "command", "command": "!report", "args": "$mention now", "source_id": "$src",
				"chat": {"id": "$chat", "name": "$chatName", "kind": "person"}, "message_id": "msg_$one",
				"sent_at": "2026-12-11T12:00:00Z", "forwarded": false, "trigger": {"by": "owner"},
				"content": {"text": "!report $mention now", "files": []},
				"quoted": {"by": "other", "text": "call $mention",
					"files": [{"id": "file_$one_q0", "kind": "document", "mime": "application/pdf", "name": "q3.pdf", "size": 48210}]}},
			{"id": "evt_$two", "type": "message", "source_id": "$src",
				"chat": {"id": "$chat", "name": "$chatName", "kind": "person"}, "message_id": "msg_$two",
				"sent_at": "2026-12-11T12:00:00Z", "forwarded": true, "trigger": {"by": "other", "sender": $sender},
				"content": {"text": "ask $mention",
					"files": [{"id": "file_$two_0", "kind": "image", "mime": "image/jpeg", "name": "", "size": 12}]}}]`)))
	}
	without := b.poll(id, `{"wait": 0}`)
	expect("without identity.read", without, "Unknown", `{"id": "$user", "name": "(Ana Gomez)"}`, "@Unknown")
	for _, secret := range []string{"5550199", "5550123", "ana_g"} {
		if raw, _ := json.Marshal(without); strings.Contains(string(raw), secret) {
			t.Errorf("without identity.read the answer shows %s: %s", secret, raw)
		}
	}

	// Handed out again, as the grant is now.
	b.grant(id, []string{numbered}, integrations.EventsCommands, integrations.EventsMessages,
		integrations.MediaRead, integrations.IdentityRead)
	expect("with identity.read", b.poll(id, `{"wait": 0}`), "+58 412 5550199",
		`{"id": "$user", "name": "+58 412-5550199 (Ana Gomez)", "phone": "+584125550199", "username": "ana_g"}`, "@584125550123")

	b.clock.Advance(25 * time.Hour)
	lost := b.poll(id, `{"wait": 0}`)
	if len(lost.Events) != 1 {
		t.Fatalf("after a day: %+v", lost)
	}
	gap, _ := lost.Events[0]["id"].(string)
	b.sameJSON("a gap", lost.Events, `[{"id": "`+gap+`", "type": "gap"}]`)
}

func TestPollLimits(t *testing.T) {
	t.Parallel()
	b := newBench(t)
	id := b.integration("Helper", nil, integrations.EventsMessages)
	b.publish(b.said("m1", "one"))

	for _, body := range []string{`{"limit": 0}`, `{"limit": 101}`, `{"wait": -1}`, `{"wait": 26}`, `{"limits": 1}`,
		`{"wait": "1"}`, `nope`, `{} {}`} {
		b.refusal(body, b.call(id, http.MethodPost, "/events/poll", body, nil), http.StatusBadRequest)
	}
	var cursor string
	for _, body := range []string{``, `{"limit": 1, "wait": 0}`, `{"limit": 100, "wait": 25}`} {
		page := b.poll(id, body)
		if len(page.Events) != 1 {
			t.Fatalf("%q: %+v", body, page)
		}
		cursor = page.Cursor
	}

	drain := func() {
		for len(b.looked) > 0 {
			<-b.looked
		}
	}
	// waiting starts a poll that finds nothing, and returns once it has looked.
	waiting := func(again func(context.Context) error) chan *httptest.ResponseRecorder {
		drain()
		answer := make(chan *httptest.ResponseRecorder, 1)
		go func() {
			answer <- b.call(id, http.MethodPost, "/events/poll", `{"cursor": "`+cursor+`", "wait": 25}`, again)
		}()
		<-b.looked
		return answer
	}

	ctx, cancel := context.WithCancel(context.Background())
	drain()
	held := make(chan struct{})
	for range 2 {
		go func() {
			_, _ = b.hub.Wait(ctx, id, cursor, 1, time.Minute, nil)
			held <- struct{}{}
		}()
		<-b.looked
	}
	busy := b.call(id, http.MethodPost, "/events/poll", `{"wait": 0}`, nil)
	b.refusal("a third poll", busy, http.StatusTooManyRequests)
	if busy.Header().Get("Retry-After") == "" {
		t.Errorf("a third poll: %v", busy.Header())
	}
	cancel()
	<-held
	<-held

	for _, c := range []struct {
		message string
		err     error
		status  int
	}{
		{"m2", integrations.ErrNoKey, http.StatusUnauthorized},
		{"m3", errors.New("584125550199 is gone"), http.StatusInternalServerError},
	} {
		answer := waiting(func(context.Context) error { return c.err })
		b.publish(b.said(c.message, "later"))
		said, _ := b.refusal(c.err.Error(), <-answer, c.status)
		if strings.Contains(said, "5550199") {
			t.Errorf("the error reaches the program: %s", said)
		}
		var state string
		b.check(b.db.QueryRow(`SELECT state FROM integration_events WHERE message_id = ?`, c.message).Scan(&state))
		if state != "queued" {
			t.Errorf("%s: the event is %s", c.message, state)
		}
		cursor = b.poll(id, `{"cursor": "`+cursor+`", "wait": 0}`).Cursor
	}
}

func TestChats(t *testing.T) {
	t.Parallel()
	b := newBench(t)
	const team, room, unnamed, handle = "1@g.us", "2@g.us", "584125550111@s.whatsapp.net", "3@g.us"
	b.chat(numbered, "+58 412 5550199", sources.ChatPerson)
	b.chat(team, "Ana (412) 555-0199", sources.ChatGroup)
	b.chat(room, "Room 12", sources.ChatGroup)
	b.chat(unnamed, "", sources.ChatPerson)
	b.chat(handle, "\u202a+58\u00a0412-555.0199\u202c (@ana_g)", sources.ChatGroup)
	id := b.integration("Helper", []string{numbered, team}, integrations.EventsMessages)

	expect := func(step string, names map[string]string) {
		t.Helper()
		rec := b.call(id, http.MethodGet, "/chats", "", nil)
		var out struct {
			Chats []map[string]string `json:"chats"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || rec.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", step, rec.Code, rec.Body)
		}
		want, got := map[string]map[string]string{}, map[string]map[string]string{}
		for ref, name := range names {
			kind := "group"
			if ref == numbered || ref == unnamed {
				kind = "person"
			}
			public := b.public(id, integrations.RefChat, ref)
			want[public] = map[string]string{"id": public, "source_id": b.public(id, integrations.RefSource, ""), "name": name, "kind": kind}
		}
		for _, c := range out.Chats {
			got[c["id"]] = c
		}
		if len(out.Chats) != len(want) || !reflect.DeepEqual(got, want) {
			t.Errorf("%s: got %s\nwant %v", step, rec.Body, want)
		}
	}
	expect("the granted ones", map[string]string{numbered: "Unknown", team: "Ana"})

	b.publish(b.said("m1", "hello"))
	event := b.poll(id, `{"wait": 0}`).Events[0]
	if chat, _ := event["chat"].(map[string]any); chat["id"] != b.public(id, integrations.RefChat, numbered) ||
		event["source_id"] != b.public(id, integrations.RefSource, "") {
		t.Errorf("the event names another chat or account: %v", event)
	}

	b.grant(id, nil, integrations.EventsMessages)
	expect("every chat", map[string]string{numbered: "Unknown", team: "Ana", room: "Room 12", unnamed: "Unknown", handle: "Unknown"})

	b.grant(id, []string{numbered, team}, integrations.EventsMessages, integrations.IdentityRead)
	expect("with identity.read", map[string]string{numbered: "+58 412 5550199", team: "Ana (412) 555-0199"})

	b.check(b.store.Pause(context.Background(), id, "enough"))
	for range 2 {
		if _, reason := b.refusal("paused", b.call(id, http.MethodGet, "/chats", "", nil), http.StatusForbidden); reason != "paused" {
			t.Errorf("paused: reason %q", reason)
		}
	}
	var logged int
	b.check(b.db.QueryRow(`SELECT COUNT(*) FROM integration_log WHERE integration_id = ? AND action = 'list_chats'
		AND result = 'refused' AND reason = 'paused'`, id).Scan(&logged))
	if logged != 1 {
		t.Errorf("paused: logged %d times", logged)
	}
	b.check(b.store.Resume(context.Background(), id))
	_, err := b.accounts.Disconnect(context.Background(), b.source)
	b.check(err)
	expect("a disconnected account", nil)
}

func TestManifest(t *testing.T) {
	t.Parallel()
	b := newBench(t)
	ctx := context.Background()
	id := b.integration("Helper", nil, integrations.EventsMessages)
	declare := func(body string) *httptest.ResponseRecorder {
		return b.call(id, http.MethodPut, "/manifest", body, nil)
	}
	expect := func(step, body, status string) {
		t.Helper()
		rec := declare(body)
		if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != `{"status":"`+status+`"}` {
			t.Errorf("%s: %d %s, want %s", step, rec.Code, rec.Body, status)
		}
	}
	// The order of what is asked for says nothing.
	expect("what is approved", `{"name": "Helper", "description": "", "commands": [{"name": "!report", "help": "Send the report"}],
		"capabilities": ["identity.read", "media.read", "events.messages", "events.commands"]}`, "approved")
	narrower := integrations.Manifest{Capabilities: []integrations.Capability{integrations.EventsMessages}}
	const asked = `{"capabilities": ["events.messages"]}`
	expect("something else", asked, "pending")
	b.check(b.store.RejectPending(ctx, id, narrower))
	expect("what was rejected", asked, "rejected")

	said, _ := b.refusal("invalid", declare(`{"capabilities": ["fly"]}`), http.StatusUnprocessableEntity)
	if said != `Unknown capability "fly"` {
		t.Errorf("invalid: %s", said)
	}
	for _, body := range []string{`{"capabilities": ["events.messages"], "grants": []}`, `nope`} {
		b.refusal(body, declare(body), http.StatusBadRequest)
	}
	// One change is already counted, so nine more are all an hour allows.
	for i := range 9 {
		expect("change", `{"description": "`+strings.Repeat("d", i+1)+`", "capabilities": ["events.messages"]}`, "pending")
	}
	b.refusal("too many", declare(`{"description": "one more", "capabilities": ["events.messages"]}`), http.StatusTooManyRequests)
}

func TestRouting(t *testing.T) {
	t.Parallel()
	b := newBench(t)
	id := b.integration("Helper", nil, integrations.EventsMessages)
	for path, allowed := range map[string]string{
		"/me": "GET", "/manifest": "PUT", "/events/poll": "POST", "/chats": "GET", "/files/file_x_0": "GET",
		"/files": "POST", "/messages": "POST", "/messages/msg_x": "GET, PATCH, DELETE", "/messages/msg_x/reaction": "PUT",
	} {
		for _, method := range []string{"GET", "HEAD", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"} {
			if slices.Contains(strings.Split(allowed, ", "), method) {
				continue
			}
			rec := b.call(id, method, path, "", nil)
			b.refusal(method+" "+path, rec, http.StatusMethodNotAllowed)
			if rec.Header().Get("Allow") != allowed {
				t.Errorf("%s %s: Allow %q", method, path, rec.Header().Get("Allow"))
			}
		}
	}
	for _, path := range []string{"", "/", "/me/", "/manifest/x", "/events", "/events/poll/", "/chats/", "/chats/chat_x/messages",
		"/files/", "/files/file_x_0/", "/files/a/b", "/messages/", "/messages/a/b", "/messages/msg_x/reaction/",
		"/messages//reaction", "/nothing"} {
		for _, method := range []string{"GET", "POST", "PUT", "DELETE"} {
			b.refusal(method+" "+path, b.call(id, method, path, "", nil), http.StatusNotFound)
		}
	}
}
