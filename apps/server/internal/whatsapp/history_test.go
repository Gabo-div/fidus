package whatsapp

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"

	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
	"github.com/Gabo-div/n8n-assistant/server/internal/transport"
)

// session is a linked account that hands messages out.
type session struct {
	t      *testing.T
	m      *Manager
	id     int64
	handle func(any) bool
	srcs   *sources.Store
	conn   *sql.DB
}

// another is a second account on the same manager, on and listening.
func (s session) another() session {
	s.t.Helper()
	src, err := s.srcs.Create(context.Background(), sources.New{Name: "Tablet", Kind: sources.KindWhatsApp})
	if err != nil {
		s.t.Fatal(err)
	}
	if _, err := s.conn.Exec(`UPDATE sources SET enabled = 1, provider_id = (SELECT MIN(id) FROM ai_providers) WHERE id = ?`, src.ID); err != nil {
		s.t.Fatal(err)
	}
	cli := linked(s.m)
	s.m.clients[src.ID] = cli
	s.id, s.handle = src.ID, s.m.handler(src.ID, cli)
	return s
}

func listening(t *testing.T, publisher bool) session {
	t.Helper()
	m, srcs, conn, src := managerFor(t)
	enableSource(t, conn, src.ID)
	if publisher {
		m.PublishTo(&fakePublisher{})
	}
	cli := linked(m)
	m.clients[src.ID] = cli
	return session{t: t, m: m, id: src.ID, handle: m.handler(src.ID, cli), srcs: srcs, conn: conn}
}

// say is a message arriving now in chat.
func (s session) say(chat types.JID, id string, fromMe bool, msg *waE2E.Message) {
	s.t.Helper()
	e := event(chat, fromMe, msg)
	e.Info.ID, e.Info.Timestamp = id, time.Now()
	if !s.handle(e) {
		s.t.Fatal("not handled")
	}
}

func (s session) history(chat types.JID, limit int) []transport.Message {
	s.t.Helper()
	got, err := s.m.History(context.Background(), s.id, chat.String(), limit)
	if err != nil {
		s.t.Fatal(err)
	}
	return got
}

// holds lists a chat as "id:text".
func (s session) holds(chat types.JID, want ...string) {
	s.t.Helper()
	got := []string{}
	for _, m := range s.history(chat, 50) {
		got = append(got, m.ID+":"+m.Text)
	}
	if !slices.Equal(got, want) {
		s.t.Fatalf("holds %q, want %q", got, want)
	}
}

func about(id string, kind waE2E.ProtocolMessage_Type, edited string) *waE2E.Message {
	p := &waE2E.ProtocolMessage{Type: kind.Enum(), Key: &waCommon.MessageKey{ID: proto.String(id)}}
	if edited != "" {
		p.EditedMessage = text(edited)
	}
	return &waE2E.Message{ProtocolMessage: p}
}

func TestHistory(t *testing.T) {
	other := types.NewJID("1203630001", types.GroupServer)

	t.Run("what arrived, the oldest first", func(t *testing.T) {
		s := listening(t, true)
		s.say(groupJID, "A", true, text("one"))
		s.say(other, "B", false, text("elsewhere"))
		s.say(groupJID, "C", false, text("two"))
		s.say(groupJID, "D", false, text("three"))
		// Delivered again, when buffering it failed the first time.
		s.say(groupJID, "D", false, text("three"))
		s.holds(groupJID, "A:one", "C:two", "D:three")
		got := s.history(groupJID, 2)
		if len(got) != 2 || got[0].ID != "C" || got[1].ID != "D" || got[0].FromOwner || got[0].SenderName != "+5491100000000 (Ana)" ||
			got[0].SourceID != s.id || got[0].ChatName != "Team" || got[0].ChatRef != groupJID.String() {
			t.Fatalf("the newest two: %+v", got)
		}
		if !s.history(groupJID, 50)[0].FromOwner {
			t.Fatal("the owner's")
		}
	})

	t.Run("edits and deletions", func(t *testing.T) {
		s := listening(t, true)
		for _, id := range []string{"A", "B", "C", "D", "E"} {
			s.say(groupJID, id, id == "A", text("first "+id))
		}
		edit, revoke := waE2E.ProtocolMessage_MESSAGE_EDIT, waE2E.ProtocolMessage_REVOKE
		s.say(groupJID, "x1", false, about("B", edit, "second B"))
		// Only its author changes a message: this is not the owner, nor is the last one Ana.
		s.say(groupJID, "x2", false, about("A", edit, "forged"))
		stranger := event(groupJID, false, about("E", edit, "forged"))
		stranger.Info.Sender, stranger.Info.ID = lauraJID, "x3"
		s.handle(stranger)
		// An edit that cannot be read leaves nothing to show.
		s.say(groupJID, "x4", false, &waE2E.Message{SecretEncryptedMessage: &waE2E.SecretEncryptedMessage{
			SecretEncType:    waE2E.SecretEncryptedMessage_MESSAGE_EDIT.Enum(),
			TargetMessageKey: &waCommon.MessageKey{ID: proto.String("C")},
		}})
		// The same id in another chat is another message.
		s.say(other, "x5", false, about("E", revoke, ""))
		s.say(groupJID, "x6", false, about("D", revoke, ""))
		s.holds(groupJID, "A:first A", "B:second B", "E:first E")

		s.handle(&events.DeleteForMe{ChatJID: groupJID, MessageID: "A"})
		s.holds(groupJID, "B:second B", "E:first E")
		s.handle(&events.ClearChat{JID: groupJID, Timestamp: time.Now()})
		s.holds(groupJID)
		s.say(groupJID, "F", false, text("after"))
		// An old clearing, replayed, leaves what came later.
		s.handle(&events.DeleteChat{JID: groupJID, Timestamp: time.Now().Add(-time.Hour)})
		s.holds(groupJID, "F:after")
		s.handle(&events.DeleteChat{JID: groupJID, Timestamp: time.Now()})
		s.holds(groupJID)
	})

	t.Run("only its author takes a message back, or an admin of the group", func(t *testing.T) {
		s := listening(t, true)
		for _, id := range []string{"A", "B", "C", "D"} {
			s.say(groupJID, id, id == "A", text("first "+id))
		}
		// Another member naming any message.
		other := func(id string, msg *waE2E.Message, mark types.EditAttribute) {
			e := event(groupJID, false, msg)
			e.Info.Sender, e.Info.ID, e.Info.Edit = lauraJID, id, mark
			s.handle(e)
		}
		revoke := waE2E.ProtocolMessage_REVOKE
		other("x1", about("A", revoke, ""), types.EditAttributeSenderRevoke)
		other("x2", about("B", revoke, ""), types.EditAttributeSenderRevoke)
		other("x3", &waE2E.Message{SecretEncryptedMessage: &waE2E.SecretEncryptedMessage{
			SecretEncType:    waE2E.SecretEncryptedMessage_MESSAGE_EDIT.Enum(),
			TargetMessageKey: &waCommon.MessageKey{ID: proto.String("C")},
		}}, types.EditAttributeEmpty)
		s.holds(groupJID, "A:first A", "B:first B", "C:first C", "D:first D")
		other("x4", about("B", revoke, ""), types.EditAttributeAdminRevoke)
		s.say(groupJID, "x5", false, about("C", revoke, ""))
		s.holds(groupJID, "A:first A", "D:first D")
	})

	t.Run("a channel takes its posts back", func(t *testing.T) {
		s := listening(t, true)
		channel := types.NewJID("120363999", types.NewsletterServer)
		s.m.groups[channel] = "News"
		s.say(channel, "A", false, text("post"))
		e := event(channel, false, &waE2E.Message{})
		e.Info.ID, e.Info.Edit = "A", types.EditAttributeAdminRevoke
		s.handle(e)
		s.holds(channel)
	})

	t.Run("what Fidus sent, and its changes", func(t *testing.T) {
		s := listening(t, true)
		fake := &fakeWire{}
		s.m.online = func(*whatsmeow.Client) (wire, bool) { return fake, true }
		ctx, chat := context.Background(), groupJID.String()
		s.say(groupJID, "A", false, text("hi"))
		send := func(out transport.Outgoing) error {
			out.ChatRef = chat
			_, err := s.m.Send(ctx, s.id, out)
			return err
		}
		own := func(id string) transport.Own { return transport.Own{MessageID: id, SentAt: time.Now()} }
		check := func(err error) {
			t.Helper()
			if err != nil {
				t.Fatal(err)
			}
		}
		check(send(transport.Outgoing{SendID: "S1", Text: "from the program"}))
		check(send(transport.Outgoing{SendID: "S2", Text: "the bill", Quote: &transport.Target{MessageID: "A", Raw: s.history(groupJID, 50)[0].Raw},
			File: &transport.OutFile{Kind: transport.KindDocument, MIME: "application/pdf", Name: "q3.pdf", Data: []byte("12345")}}))
		check(send(transport.Outgoing{SendID: "S3", File: &transport.OutFile{Kind: transport.KindSoundSticker, Data: animatedWebP(), Audio: []byte("OggS")}}))
		// The same message coming back is not another one.
		s.say(groupJID, "S1", true, text("from the program"))
		s.holds(groupJID, "A:hi", "S1:from the program", "S2:the bill", "S3:")
		got := s.history(groupJID, 50)
		if m := got[1]; !m.FromOwner || m.SourceID != s.id || m.ChatRef != chat || m.ChatKind != sources.ChatGroup || m.SentAt.IsZero() {
			t.Fatalf("sent: %+v", m)
		}
		if m := got[2]; len(m.Files) != 1 || m.Files[0].Kind != transport.KindDocument || m.Files[0].Name != "q3.pdf" || m.Files[0].Size != 5 ||
			m.Quoted == nil || m.Quoted.MessageID != "A" || m.Quoted.Text != "hi" {
			t.Fatalf("with a file: %+v", m)
		}
		if m := got[3]; len(m.Files) != 1 || m.Files[0].Kind != transport.KindSticker {
			t.Fatalf("a sticker: %+v", m)
		}

		check(s.m.Edit(ctx, s.id, chat, own("S1"), "changed"))
		check(s.m.Delete(ctx, s.id, chat, own("S3")))
		// What the platform did not take changes nothing.
		fake.sendErr = whatsmeow.ErrServerReturnedError
		if send(transport.Outgoing{SendID: "S4", Text: "lost"}) == nil || s.m.Edit(ctx, s.id, chat, own("S1"), "refused") == nil ||
			s.m.Delete(ctx, s.id, chat, own("S2")) == nil {
			t.Fatal("refused")
		}
		s.holds(groupJID, "A:hi", "S1:changed", "S2:the bill")
	})

	t.Run("nothing sent is kept without a publisher", func(t *testing.T) {
		s := listening(t, false)
		s.m.online = func(*whatsmeow.Client) (wire, bool) { return &fakeWire{}, true }
		if _, err := s.m.Send(context.Background(), s.id, transport.Outgoing{ChatRef: groupJID.String(), SendID: "S1", Text: "x"}); err != nil {
			t.Fatal(err)
		}
		s.holds(groupJID)
	})

	t.Run("a disappearing message goes when its time is up", func(t *testing.T) {
		s := listening(t, true)
		for id, age := range map[string]time.Duration{"gone": 2 * time.Minute, "there": 0} {
			e := event(groupJID, false, &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: proto.String("soon"),
				ContextInfo: &waE2E.ContextInfo{Expiration: proto.Uint32(60)}}})
			e.Info.ID, e.Info.Timestamp = id, time.Now().Add(-age)
			s.handle(e)
		}
		s.holds(groupJID, "there:soon")
	})

	t.Run("at most 200 an account", func(t *testing.T) {
		s := listening(t, true)
		for i := range 150 {
			s.say(groupJID, strconv.Itoa(i), false, text("a"))
			s.say(other, strconv.Itoa(i), false, text("b"))
		}
		one, two := s.history(groupJID, 500), s.history(other, 500)
		if len(one) != 100 || len(two) != 100 || one[0].ID != "50" || two[99].ID != "149" {
			t.Fatalf("%d and %d", len(one), len(two))
		}
	})

	t.Run("at most 2 MiB", func(t *testing.T) {
		s := listening(t, true)
		for i := range 60 {
			s.say(groupJID, strconv.Itoa(i), false, text(strings.Repeat("a", 60_000)))
		}
		got := s.history(groupJID, 100)
		size := 0
		for _, m := range got {
			size += len(m.Text) + len(m.Raw)
		}
		if size > 2<<20 || size < 1<<20 || got[len(got)-1].ID != "59" {
			t.Fatalf("%d messages of %d bytes", len(got), size)
		}
	})

	t.Run("whatever a sender chooses the size of counts", func(t *testing.T) {
		large := strings.Repeat("a", 100_000)
		for name, grow := range map[string]func(*events.Message){
			"the sender's name": func(e *events.Message) { e.Info.PushName = large },
			"the message's id":  func(e *events.Message) { e.Info.ID += large },
			"a file's type": func(e *events.Message) {
				e.Message = &waE2E.Message{DocumentMessage: &waE2E.DocumentMessage{Mimetype: proto.String(large)}}
			},
		} {
			s := listening(t, true)
			for i := range 40 {
				e := event(groupJID, false, text("a"))
				e.Info.ID, e.Info.Timestamp = strconv.Itoa(i), time.Now()
				grow(e)
				s.handle(e)
			}
			if got := len(s.history(groupJID, 100)); got == 0 || got > 2<<20/100_000 {
				t.Errorf("%s: %d messages of 100 kB each", name, got)
			}
		}
	})

	t.Run("two accounts, each with its 200 and 2 MiB between them", func(t *testing.T) {
		one := listening(t, true)
		two := one.another()
		for i := range 250 {
			one.say(groupJID, strconv.Itoa(i), false, text("a"))
			two.say(groupJID, strconv.Itoa(i), false, text("b"))
		}
		a, b := one.history(groupJID, 500), two.history(groupJID, 500)
		if len(a) != maxHeard || len(b) != maxHeard || a[0].ID != "50" || b[0].ID != "50" || a[0].Text != "a" || b[0].Text != "b" {
			t.Fatalf("%d and %d", len(a), len(b))
		}
		for i := range 30 {
			one.say(groupJID, "big"+strconv.Itoa(i), false, text(strings.Repeat("a", 60_000)))
		}
		for i := range 30 {
			two.say(groupJID, "big"+strconv.Itoa(i), false, text(strings.Repeat("b", 60_000)))
		}
		size := 0
		for _, m := range append(one.history(groupJID, 500), two.history(groupJID, 500)...) {
			size += len(m.Text) + len(m.Raw)
		}
		got := two.history(groupJID, 500)
		if size > maxHeardBytes || got[len(got)-1].ID != "big29" {
			t.Fatalf("%d bytes between both", size)
		}
	})

	t.Run("a source that is off keeps nothing", func(t *testing.T) {
		s := listening(t, true)
		s.m.online = func(*whatsmeow.Client) (wire, bool) { return &fakeWire{}, true }
		if _, err := s.conn.Exec(`UPDATE sources SET enabled = 0 WHERE id = ?`, s.id); err != nil {
			t.Fatal(err)
		}
		s.say(groupJID, "A", false, text("arrived"))
		if _, err := s.m.Send(context.Background(), s.id, transport.Outgoing{ChatRef: groupJID.String(), SendID: "S1", Text: "sent"}); err != nil {
			t.Fatal(err)
		}
		s.holds(groupJID)
	})

	t.Run("nothing without a publisher", func(t *testing.T) {
		s := listening(t, false)
		s.say(groupJID, "A", false, text("one"))
		s.holds(groupJID)
	})

	t.Run("disconnecting empties it", func(t *testing.T) {
		s := listening(t, true)
		old := s.m.clients[s.id]
		s.say(groupJID, "A", false, text("one"))
		if err := s.m.Disconnect(context.Background(), s.id); err != nil {
			t.Fatal(err)
		}
		if _, err := s.m.History(context.Background(), s.id, groupJID.String(), 10); !errors.Is(err, transport.ErrNotConnected) {
			t.Fatalf("disconnected: %v", err)
		}
		// Linked to another account since; what the old session still hands out is not its.
		s.m.clients[s.id] = linked(s.m)
		s.m.handler(s.id, old)(event(groupJID, false, text("late")))
		s.holds(groupJID)
	})

	t.Run("being logged out empties it", func(t *testing.T) {
		s := listening(t, true)
		cli := s.m.clients[s.id]
		s.say(groupJID, "A", false, text("one"))
		s.handle(&events.LoggedOut{})
		s.m.clients[s.id] = cli
		s.holds(groupJID)
	})
}
