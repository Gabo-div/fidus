package gateway

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/integrations"
	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
	"github.com/Gabo-div/n8n-assistant/server/internal/transport"
)

type pastMessages struct {
	messages []transport.Message
	limit    int
}

func (p *pastMessages) History(_ context.Context, _ int64, _ string, limit int) ([]transport.Message, error) {
	p.limit = limit
	return p.messages, nil
}

func TestHistory(t *testing.T) {
	t.Parallel()
	b := newBench(t)
	b.chat(numbered, "+58 412 5550199", sources.ChatPerson)
	asking := everything()
	asking.Capabilities = append(asking.Capabilities, integrations.HistoryRead)
	reader := func(name string, caps ...integrations.Capability) int64 {
		in, err := b.store.Create(context.Background(), name, asking)
		b.check(err)
		b.grant(in.ID, []string{numbered}, caps...)
		_, _, err = b.store.IssueKey(context.Background(), in.ID, 0, integrations.WithCode)
		b.check(err)
		return in.ID
	}
	chat := reader("Named", integrations.EventsMessages, integrations.MediaRead, integrations.HistoryRead, integrations.IdentityRead)
	nameless := reader("Nameless", integrations.EventsMessages, integrations.HistoryRead)
	past := &pastMessages{}
	read := func(id int64, query string) (int, string) {
		rec := b.call(id, http.MethodGet, "/chats/"+b.public(id, integrations.RefChat, numbered)+"/messages"+query, "", nil)
		return rec.Code, rec.Body.String()
	}
	if code, _ := read(chat, ""); code != http.StatusNotFound {
		t.Fatalf("without history: %d", code)
	}
	b.server.history = integrations.NewHistory(b.store, integrations.NewGate(b.store, b.clock.Now), b.hub,
		map[sources.Kind]transport.Historian{sources.KindWhatsApp: past}, b.clock.Now)

	message := func(id, text string, owner bool, ago time.Duration) transport.Message {
		m := b.said(id, text)
		m.FromOwner, m.SentAt = owner, b.clock.Now().Add(-ago)
		if !owner {
			m.SenderRef, m.SenderName = "584121111111@s.whatsapp.net", "Ana +58 412 111 1111"
			m.SenderPhone, m.SenderUsername = "+584121111111", "ana"
		}
		return m
	}
	received := message("m1", "see @584125550123", false, time.Minute)
	received.Mentions, received.Forwarded = []string{"@584125550123"}, true
	received.Files = []transport.File{{Kind: transport.KindDocument, MIME: "application/pdf", Name: "q3.pdf", Size: 48210, Ref: []byte("f")}}
	b.publish(received)
	eventID := map[int64]string{}
	for _, id := range []int64{chat, nameless} {
		eventID[id] = b.poll(id, `{"wait":0}`).Events[0]["id"].(string)
	}
	older := message("m0", "old", false, 2*time.Minute)
	older.Files = []transport.File{{Kind: transport.KindImage, MIME: "image/jpeg", Size: 12, Ref: []byte("g")}}
	mine := message("m2", "ok", true, 0)
	mine.Quoted = &transport.Quoted{MessageID: "m1", By: transport.ByOther, Text: "call @584125550123"}
	past.messages = []transport.Message{older, received, mine}

	want := func(id int64, identity bool) string {
		msg := "msg_" + strings.TrimPrefix(eventID[id], "evt_")
		file := "file_" + strings.TrimPrefix(eventID[id], "evt_") + "_0"
		user := b.public(id, integrations.RefUser, "584121111111@s.whatsapp.net")
		sender := `{"id":"` + user + `","name":"Ana"}`
		mention, quote := "see @Unknown", "call @Unknown"
		if identity {
			sender = `{"id":"` + user + `","name":"Ana +58 412 111 1111","phone":"+584121111111","username":"ana"}`
			mention, quote = "see @584125550123", "call @584125550123"
		}
		return strings.NewReplacer("$sender", sender, "$mention", mention, "$quote", quote, "$msg", msg, "$file", file).Replace(`{"messages":[
			{"sent_at":"2026-12-11T11:58:00Z","forwarded":false,"trigger":{"by":"other"},"sender":$sender,
				"content":{"text":"old","files":[{"kind":"image","name":"","size":12}]}},
			{"message_id":"$msg","sent_at":"2026-12-11T11:59:00Z","forwarded":true,"trigger":{"by":"other"},"sender":$sender,
				"content":{"text":"$mention","files":[{"id":"$file","kind":"document","mime":"application/pdf","name":"q3.pdf","size":48210}]}},
			{"sent_at":"2026-12-11T12:00:00Z","forwarded":false,"trigger":{"by":"owner"},"content":{"text":"ok","files":[]},
				"quoted":{"by":"other","text":"$quote","files":[]}}]}`)
	}
	for id, identity := range map[int64]bool{chat: true, nameless: false} {
		code, body := read(id, "")
		if code != http.StatusOK || past.limit != 30 {
			t.Fatalf("read: %d %s, limit %d", code, body, past.limit)
		}
		b.sameJSON("history", json.RawMessage(body), want(id, identity))
		if !identity && (strings.Contains(body, "5550123") || strings.Contains(body, "1111111") || strings.Contains(body, "username")) {
			t.Fatalf("numbers without identity.read: %s", body)
		}
	}

	if code, _ := read(chat, "?limit=50"); code != http.StatusOK || past.limit != 50 {
		t.Fatalf("limit 50: %d, %d", code, past.limit)
	}
	for _, query := range []string{"?limit=0", "?limit=51", "?limit=x", "?limit="} {
		code, body := read(chat, query)
		if query == "?limit=" {
			if code != http.StatusOK {
				t.Fatalf("%s: %d %s", query, code, body)
			}
		} else if code != http.StatusBadRequest {
			t.Errorf("%s: %d %s", query, code, body)
		}
	}
	foreign := b.public(nameless, integrations.RefChat, numbered)
	b.refusal("another's chat", b.call(chat, http.MethodGet, "/chats/"+foreign+"/messages", "", nil), http.StatusNotFound)
	b.check(b.store.Pause(context.Background(), chat, "enough"))
	if code, body := read(chat, ""); code != http.StatusForbidden || !strings.Contains(body, `"reason":"paused"`) {
		t.Fatalf("paused: %d %s", code, body)
	}
}
