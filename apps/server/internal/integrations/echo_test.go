package integrations

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
	"github.com/Gabo-div/n8n-assistant/server/internal/transport"
)

// talker is a desk with an integration that runs commands, hears everything and writes in chats "1" and "2".
func talker(t *testing.T, fixed bool) (desk, int64) {
	t.Helper()
	d := newDesk(t)
	d.platform.fixed = fixed
	id := declaring(t, d.s, "Helper", every())
	no := false
	grant(t, d.s, id, GrantInput{SourceID: d.source, Chats: []string{"1", "2"}, AskFirst: &no,
		Capabilities: []Capability{EventsCommands, EventsMessages, SendStart, SendMedia, OwnEdit}})
	if _, _, err := d.s.IssueKey(context.Background(), id, 0, WithCode); err != nil {
		t.Fatal(err)
	}
	return d, id
}

// heardBy checks what was delivered since the last look.
func (d desk) heardBy(t *testing.T, id int64, want ...string) {
	t.Helper()
	page := d.take(t, id, "")
	holds(t, page, want...)
	holds(t, d.take(t, id, page.Cursor))
}

func TestReturningMessages(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	const command = "!report"
	send := func(t *testing.T, d desk, id int64, key string, wait time.Duration) Sent {
		t.Helper()
		return d.post(t, id, SendInput{Key: key, Chat: d.chat(t, id, "1"), Text: command}, wait)
	}
	// publishing publishes from another goroutine, as a transport does while the send call has not returned.
	publishing := func(t *testing.T, d desk, m transport.Message) <-chan bool {
		t.Helper()
		out := make(chan bool, 1)
		go func() {
			claimed, err := d.hub.Publish(ctx, m)
			if err != nil {
				t.Error(err)
			}
			out <- claimed
		}()
		return out
	}

	t.Run("a fixed id, before and after Send returns", func(t *testing.T) {
		t.Parallel()
		d, id := talker(t, true)
		release := d.platform.hold()
		send(t, d, id, "k1", 0)
		m := <-d.platform.entered
		d.publish(t, d.said(m.SendID, command), true)
		release()
		// Its id is the platform's own, so the chat it is filed under does not matter.
		elsewhere := d.said(m.SendID, command)
		elsewhere.ChatRef = "2"
		d.publish(t, elsewhere, true)
		d.publish(t, d.said(m.SendID, command), true)
		d.heardBy(t, id)
		// Someone else who copies the id is heard, and not kept from ingest.
		d.publish(t, d.theirs(m.SendID, "lunch?"), false)
		d.heardBy(t, id, m.SendID)
	})

	t.Run("after Resolve", func(t *testing.T) {
		t.Parallel()
		d, id := talker(t, false)
		release := d.platform.hold()
		defer release()
		got := send(t, d, id, "k1", 0)
		m := <-d.platform.entered
		if err := d.hub.Resolve(ctx, d.source, m.SendID, "r1"); err != nil {
			t.Fatal(err)
		}
		d.publish(t, d.said("r1", command), true)
		d.heardBy(t, id)
		// The platform said it has it, whatever the call says afterwards.
		d.platform.fail(context.DeadlineExceeded)
		release()
		eventually(t, func() bool { return d.results(t)[0] == "ok" })
		if now, err := d.out.Get(ctx, id, got.ID); err != nil || now.State != StateSent || now.Reason != "" {
			t.Fatalf("sent = %+v, %v", now, err)
		}
	})

	t.Run("after Send returned", func(t *testing.T) {
		t.Parallel()
		d, id := talker(t, false)
		send(t, d, id, "k1", settles)
		d.publish(t, d.said("real-s1", command), true)
		d.publish(t, d.said("real-s1", command), true)
		d.heardBy(t, id)
		d.publish(t, d.said("own1", "typed"), false)
		d.heardBy(t, id, "own1")
	})

	t.Run("an unfixed send in flight is waited for", func(t *testing.T) {
		t.Parallel()
		d, id := talker(t, false)
		release := d.platform.hold()
		send(t, d, id, "k1", 0)
		<-d.platform.entered
		// Another chat does not wait.
		elsewhere := d.said("e1", "typed")
		elsewhere.ChatRef = "2"
		d.publish(t, elsewhere, false)
		ours, owners := publishing(t, d, d.said("real-s1", "changed by the platform")), publishing(t, d, d.said("own1", "typed"))
		select {
		case <-ours:
			t.Fatal("did not wait")
		case <-owners:
			t.Fatal("did not wait")
		case <-time.After(50 * time.Millisecond):
		}
		release()
		if !<-ours || <-owners {
			t.Fatal("the send was not claimed, or the owner's message was")
		}
		d.heardBy(t, id, "e1", "own1")
	})

	t.Run("an unfixed send that takes too long", func(t *testing.T) {
		t.Parallel()
		d, id := talker(t, false)
		d.hub.patience = 20 * time.Millisecond
		release := d.platform.hold()
		defer release()
		got := send(t, d, id, "k1", 0)
		<-d.platform.entered
		d.publish(t, d.said("own1", "!report now"), false)
		d.heardBy(t, id)
		d.publish(t, d.said("x1", command), true)
		d.heardBy(t, id)
		release()
		eventually(t, func() bool { return d.results(t)[0] == "ok" })
		if now, err := d.out.Get(ctx, id, got.ID); err != nil || now.State != StateSent {
			t.Fatalf("sent = %+v, %v", now, err)
		}
	})

	t.Run("after an unknown send", func(t *testing.T) {
		t.Parallel()
		d, id := talker(t, false)
		d.platform.fail(context.DeadlineExceeded)
		got := send(t, d, id, "k1", settles)
		if got.State != StateUnknown {
			t.Fatalf("sent = %+v", got)
		}
		// The owner's, for ingest, but nobody receives it or runs it.
		d.publish(t, d.said("own1", "!report now"), false)
		d.heardBy(t, id)
		elsewhere := d.said("e1", "typed")
		elsewhere.ChatRef = "2"
		d.publish(t, elsewhere, false)
		d.publish(t, d.theirs("t1", "hi"), false)
		d.heardBy(t, id, "e1", "t1")

		d.publish(t, d.said("late1", " "+command+" "), true)
		d.publish(t, d.said("late1", command), true)
		d.heardBy(t, id)
		if now, err := d.out.Get(ctx, id, got.ID); err != nil || now.State != StateSent || now.Reason != "" {
			t.Fatalf("sent = %+v, %v", now, err)
		}
		// The first may have been typed by the owner, so one more counts as the send, and no third.
		d.publish(t, d.said("late2", command), true)
		d.publish(t, d.said("late1", command), true)
		d.publish(t, d.said("late2", command), true)
		d.publish(t, d.said("third", command), false)
		d.publish(t, d.said("third", command), false)
		d.heardBy(t, id)
		d.publish(t, d.said("own2", "typed"), false)
		d.heardBy(t, id, "own2")

		send(t, d, id, "k2", settles)
		d.clock.Advance(10*time.Minute + time.Second)
		d.publish(t, d.said("own3", "typed"), false)
		d.heardBy(t, id, "own3")
	})

	t.Run("after an unknown send with a fixed id", func(t *testing.T) {
		t.Parallel()
		d, id := talker(t, true)
		d.platform.fail(context.DeadlineExceeded)
		got := send(t, d, id, "k1", settles)
		// The same words under another id are not that send.
		d.publish(t, d.said("own1", command), false)
		d.heardBy(t, id)
		if now, err := d.out.Get(ctx, id, got.ID); err != nil || now.State != StateUnknown {
			t.Fatalf("sent = %+v, %v", now, err)
		}
		d.publish(t, d.said("s1", command), true)
		if now, err := d.out.Get(ctx, id, got.ID); err != nil || now.State != StateSent {
			t.Fatalf("sent = %+v, %v", now, err)
		}
	})

	// picture sends a file, with or without a caption.
	picture := func(t *testing.T, d desk, id int64, key, caption string, wait time.Duration) Sent {
		t.Helper()
		u, err := d.out.Upload(id, "image/png", "a.png", []byte("png"))
		if err != nil {
			t.Fatal(err)
		}
		return d.post(t, id, SendInput{Key: key, Chat: d.chat(t, id, "1"), Text: caption, File: u.ID, Kind: transport.KindImage}, wait)
	}
	photo := func(d desk, message, caption string) transport.Message {
		m := d.said(message, caption)
		m.Files = []transport.File{{Kind: transport.KindImage}}
		return m
	}
	state := func(t *testing.T, d desk, id int64, sent Sent, want SendState) {
		t.Helper()
		if now, err := d.out.Get(ctx, id, sent.ID); err != nil || now.State != want {
			t.Fatalf("sent = %+v, %v, want %s", now, err, want)
		}
	}
	notMine := func(t *testing.T, d desk, id int64, sent Sent) {
		t.Helper()
		for _, err := range []error{d.out.Edit(ctx, id, sent.ID, "x"), d.out.Delete(ctx, id, sent.ID)} {
			if !errors.Is(err, ErrNotFound) {
				t.Fatalf("on a guessed id: %v", err)
			}
		}
	}
	mine := func(t *testing.T, d desk, id int64, sent Sent, message string) {
		t.Helper()
		if err := d.out.Delete(ctx, id, sent.ID); err != nil {
			t.Fatal(err)
		}
		if did := d.platform.done(); did[len(did)-1] != "delete 1 "+message {
			t.Fatalf("did %v", did)
		}
	}

	t.Run("an id told by the text is not one to edit", func(t *testing.T) {
		t.Parallel()
		d, id := talker(t, false)
		d.platform.fail(context.DeadlineExceeded)
		got := send(t, d, id, "k1", settles)
		// The owner types the same words before the send itself shows up.
		d.publish(t, d.said("typed", command), true)
		state(t, d, id, got, StateSent)
		notMine(t, d, id, got)
		// The one that was sent is still kept out, and so is each when delivered again.
		d.publish(t, d.said("real-s1", command), true)
		d.publish(t, d.said("typed", command), true)
		d.publish(t, d.said("again", command), false)
		d.heardBy(t, id)
		// Other words are the owner's as usual.
		d.publish(t, d.said("own1", "other"), false)
		d.heardBy(t, id, "own1")
		d.platform.fail(nil)
		if err := d.hub.Resolve(ctx, d.source, "s1", "real-s1"); err != nil {
			t.Fatal(err)
		}
		mine(t, d, id, got, "real-s1")
	})

	t.Run("a guess while sending gives way to the answer", func(t *testing.T) {
		t.Parallel()
		d, id := talker(t, false)
		d.hub.patience = 20 * time.Millisecond
		release := d.platform.hold()
		defer release()
		got := send(t, d, id, "k1", 0)
		<-d.platform.entered
		d.publish(t, d.said("typed", command), true)
		release()
		eventually(t, func() bool { return d.results(t)[0] == "ok" })
		mine(t, d, id, got, "real-s1")
	})

	t.Run("a guess while sending, with no answer", func(t *testing.T) {
		t.Parallel()
		d, id := talker(t, false)
		d.hub.patience = 20 * time.Millisecond
		d.platform.fail(context.DeadlineExceeded)
		release := d.platform.hold()
		defer release()
		got := send(t, d, id, "k1", 0)
		<-d.platform.entered
		d.publish(t, d.said("typed", command), true)
		release()
		eventually(t, func() bool { return d.results(t)[0] == "ok" })
		state(t, d, id, got, StateSent)
		d.platform.fail(nil)
		notMine(t, d, id, got)
	})

	t.Run("a file without a caption", func(t *testing.T) {
		t.Parallel()
		d, id := talker(t, false)
		d.hub.patience = 20 * time.Millisecond
		release := d.platform.hold()
		defer release()
		d.platform.fail(context.DeadlineExceeded)
		got := picture(t, d, id, "k1", "", 0)
		<-d.platform.entered
		// It may be that file or one the owner sent: ingest reads it, and nobody else.
		d.publish(t, photo(d, "p1", ""), false)
		d.heardBy(t, id)
		state(t, d, id, got, StateSending)
		release()
		eventually(t, func() bool { return d.results(t)[0] == "unknown" })
		d.publish(t, photo(d, "p2", ""), false)
		d.heardBy(t, id)
		state(t, d, id, got, StateUnknown)
		d.clock.Advance(10*time.Minute + time.Second)
		d.publish(t, photo(d, "p3", ""), false)
		d.heardBy(t, id, "p3")
	})

	t.Run("a file waits as a text does", func(t *testing.T) {
		t.Parallel()
		d, id := talker(t, false)
		release := d.platform.hold()
		defer release()
		picture(t, d, id, "k1", "look", 0)
		<-d.platform.entered
		// A file may wait for a text, and a text for a file: neither is known until the send has its id.
		typed := publishing(t, d, d.said("own1", "typed"))
		select {
		case <-typed:
			t.Fatal("did not wait")
		case <-time.After(50 * time.Millisecond):
		}
		release()
		if <-typed {
			t.Fatal("claimed")
		}
		release = d.platform.hold()
		defer release()
		send(t, d, id, "k2", 0)
		<-d.platform.entered
		filed := publishing(t, d, photo(d, "p1", ""))
		select {
		case <-filed:
			t.Fatal("did not wait")
		case <-time.After(50 * time.Millisecond):
		}
		release()
		if <-filed {
			t.Fatal("claimed")
		}
	})

	t.Run("left sending", func(t *testing.T) {
		t.Parallel()
		// As when the result could never be stored: the row says sending for good.
		d := unstarted(t)
		d.platform.fixed = false
		id := d.program(t, "Helper", nil, SendStart)
		one := d.post(t, id, SendInput{Key: "k1", Chat: d.chat(t, id, "1"), Text: "one"}, 0)
		two := d.post(t, id, SendInput{Key: "k2", Chat: d.chat(t, id, "1"), Text: "two"}, 0)
		d.exec(t, `UPDATE integration_messages SET state = 'sending', send_id = idempotency_key`)
		d.clock.Advance(3 * time.Minute)
		d.hub.patience = time.Hour
		publish := func(m transport.Message, claimed bool) {
			t.Helper()
			bounded, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			if got, err := d.hub.Publish(bounded, m); err != nil || got != claimed {
				t.Fatalf("claimed = %v, %v", got, err)
			}
		}
		publish(d.said("own1", "typed"), false)
		publish(d.said("real-1", "one"), true)
		if err := d.s.Tidy(ctx); err != nil {
			t.Fatal(err)
		}
		state(t, d, id, one, StateSent)
		state(t, d, id, two, StateUnknown)
		if got := d.results(t); !slices.Equal(got, []string{"ok", "unknown"}) {
			t.Fatalf("log = %v", got)
		}
		d.clock.Advance(10 * time.Minute)
		if err := d.s.Tidy(ctx); err != nil {
			t.Fatal(err)
		}
		var kept int
		if err := d.db.QueryRow(`SELECT COUNT(content) FROM integration_messages`).Scan(&kept); err != nil || kept != 0 {
			t.Fatalf("kept = %d, %v", kept, err)
		}
	})

	t.Run("content is forgotten", func(t *testing.T) {
		t.Parallel()
		d, id := talker(t, true)
		send(t, d, id, "k1", settles)
		kept := func(want int) {
			t.Helper()
			if err := d.s.Tidy(ctx); err != nil {
				t.Fatal(err)
			}
			var n int
			if err := d.db.QueryRow(`SELECT COUNT(content) + COUNT(*) * 10 FROM integration_messages`).Scan(&n); err != nil || n != want {
				t.Fatalf("kept = %d, want %d (%v)", n, want, err)
			}
		}
		d.clock.Advance(10*time.Minute - time.Second)
		kept(11)
		d.clock.Advance(time.Second)
		kept(10)
		// Recognised by its id for as long as the row is kept.
		d.publish(t, d.said("s1", command), true)
		d.clock.Advance(30 * 24 * time.Hour)
		kept(0)
	})
}

func TestTwoAccounts(t *testing.T) {
	t.Parallel()
	const text = "!report"
	// pair is two accounts of one platform in the group "1": A's integration writes there and B's answers anyone.
	pair := func(t *testing.T, kind sources.Kind, fixed bool) (d desk, b, a, listener int64) {
		t.Helper()
		d = newDesk(t)
		d.platform.fixed = fixed
		a = account(t, d.db, d.clock, kind, group("1"), person("user:222"))
		b = account(t, d.db, d.clock, kind, group("1"), person("user:111"))
		d.exec(t, `UPDATE sources SET provider_id = 1, enabled = 1, status = 'connected'`)
		d.exec(t, `UPDATE sources SET account = '+111', account_id = ? WHERE id = ?`, map[bool]string{true: "", false: "111"}[fixed], a)
		d.exec(t, `UPDATE sources SET account = '+222', account_id = ? WHERE id = ?`, map[bool]string{true: "", false: "222"}[fixed], b)
		no := false
		writer := declaring(t, d.s, "Writer", every())
		grant(t, d.s, writer, GrantInput{SourceID: a, AllChats: true, AskFirst: &no,
			Capabilities: []Capability{SendStart, SendMedia, OwnEdit}})
		if _, _, err := d.s.IssueKey(context.Background(), writer, 0, WithCode); err != nil {
			t.Fatal(err)
		}
		listener = declaring(t, d.s, "Listener", every())
		grant(t, d.s, listener, GrantInput{SourceID: b, AllChats: true, CommandsFrom: FromAnyone,
			Capabilities: []Capability{EventsCommands, EventsMessages}})
		if _, _, err := d.s.IssueKey(context.Background(), listener, 0, WithCode); err != nil {
			t.Fatal(err)
		}
		d.source = a
		return d, b, writer, listener
	}
	// seen is a message of A's account as B receives it.
	seen := func(d desk, b int64, fixed bool, id string) transport.Message {
		m := d.theirs(id, text)
		m.SourceID, m.SenderRef = b, "user:111"
		if fixed {
			m.SenderRef, m.SenderPhone = "111@s.whatsapp.net", "+111"
		}
		return m
	}

	t.Run("the same id", func(t *testing.T) {
		t.Parallel()
		d, b, writer, listener := pair(t, sources.KindWhatsApp, true)
		release := d.platform.hold()
		defer release()
		d.post(t, writer, SendInput{Key: "k", Chat: d.chat(t, writer, "1"), Text: text}, 0)
		<-d.platform.entered
		d.publish(t, seen(d, b, true, "s1"), true)
		release()
		eventually(t, func() bool { return d.results(t)[0] == "ok" })
		d.clock.Advance(time.Hour)
		d.publish(t, seen(d, b, true, "s1"), true)
		d.heardBy(t, listener)
		// A's owner typing the same words is not that message, and nor is a stranger using its id.
		d.publish(t, seen(d, b, true, "own1"), false)
		stranger := d.theirs("s1", text)
		stranger.SourceID, stranger.SenderPhone = b, "+999"
		stranger.ChatRef = "other"
		d.publish(t, stranger, false)
		d.heardBy(t, listener, "own1", "s1")
	})

	t.Run("a file without a caption", func(t *testing.T) {
		t.Parallel()
		d, b, writer, listener := pair(t, sources.KindTelegram, false)
		u, err := d.out.Upload(writer, "image/png", "a.png", []byte("png"))
		if err != nil {
			t.Fatal(err)
		}
		d.post(t, writer, SendInput{Key: "k", Chat: d.chat(t, writer, "1"), File: u.ID, Kind: transport.KindImage}, settles)
		file := func(id string, kind transport.Kind) transport.Message {
			m := seen(d, b, false, id)
			m.Text, m.Files = "", []transport.File{{Kind: kind}}
			m.SentAt = d.clock.Now()
			return m
		}
		// Not claimed, since it may be another file, and heard by nobody, since it may be this one.
		d.publish(t, file("900", transport.KindImage), false)
		d.heardBy(t, listener)
		d.publish(t, file("901", transport.KindDocument), false)
		d.heardBy(t, listener, "901")
		d.clock.Advance(10*time.Minute + time.Second)
		d.publish(t, file("902", transport.KindImage), false)
		d.heardBy(t, listener, "902")
	})

	t.Run("an edit", func(t *testing.T) {
		t.Parallel()
		ctx := context.Background()
		d, b, writer, listener := pair(t, sources.KindTelegram, false)
		sent := d.post(t, writer, SendInput{Key: "k", Chat: d.chat(t, writer, "1"), Text: text}, settles)
		n := 0
		// shows is B receiving these words from A, and whether they are known for what was sent.
		shows := func(words string, claimed bool) {
			t.Helper()
			n++
			m := seen(d, b, false, strconv.Itoa(n))
			m.Text, m.SentAt = words, d.clock.Now()
			d.publish(t, m, claimed)
		}
		d.platform.fail(transport.ErrRefused)
		d.platform.during = func() { shows("!report first", true) }
		if err := d.out.Edit(ctx, writer, sent.ID, "!report first"); !errors.Is(err, transport.ErrRefused) {
			t.Fatal(err)
		}
		d.platform.during = nil
		shows("!report first", false)
		shows(text, true)

		d.platform.fail(nil)
		if err := d.out.Edit(ctx, writer, sent.ID, "!report second"); err != nil {
			t.Fatal(err)
		}
		shows("!report second", true)
		shows(text, false)
		d.platform.fail(context.DeadlineExceeded)
		if err := d.out.Edit(ctx, writer, sent.ID, "!report third"); !errors.Is(err, ErrNoAnswer) {
			t.Fatal(err)
		}
		shows("!report third", true)

		// Editing an old message does not make its words tell it again.
		d.platform.fail(nil)
		d.clock.Advance(10*time.Minute + time.Second)
		if err := d.out.Edit(ctx, writer, sent.ID, "!report late"); err != nil {
			t.Fatal(err)
		}
		shows("!report late", false)
		d.take(t, listener, "")
	})

	t.Run("a number of another Telegram account", func(t *testing.T) {
		t.Parallel()
		d, b, writer, listener := pair(t, sources.KindTelegram, false)
		if err := d.accounts.UpsertChats(context.Background(), d.source, []sources.Chat{group("channel:9")}); err != nil {
			t.Fatal(err)
		}
		if err := d.accounts.UpsertChats(context.Background(), b, []sources.Chat{group("channel:9")}); err != nil {
			t.Fatal(err)
		}
		for _, chat := range []string{"1", "user:222", "channel:9"} {
			d.post(t, writer, SendInput{Key: chat, Chat: d.chat(t, writer, chat), Text: "a note"}, settles)
		}
		// Each account numbers its private chats and basic groups itself, so what A's owner types there may carry
		// the number of a send, and is still heard.
		typed := seen(d, b, false, "real-s1")
		d.publish(t, typed, false)
		private := seen(d, b, false, "real-s2")
		private.ChatRef, private.ChatKind = "user:111", sources.ChatPerson
		d.publish(t, private, false)
		d.heardBy(t, listener, "real-s1", "real-s2")
		// A channel numbers its messages for everyone.
		posted := seen(d, b, false, "real-s3")
		posted.ChatRef = "channel:9"
		d.publish(t, posted, true)
		d.heardBy(t, listener)
	})

	t.Run("ids that differ", func(t *testing.T) {
		t.Parallel()
		d, b, writer, listener := pair(t, sources.KindTelegram, false)
		d.post(t, writer, SendInput{Key: "k", Chat: d.chat(t, writer, "1"), Text: text}, settles)
		d.publish(t, seen(d, b, false, "900"), true)
		d.heardBy(t, listener)
		// Between the two of them, each calls the chat by the other.
		d.post(t, writer, SendInput{Key: "p", Chat: d.chat(t, writer, "user:222"), Text: "!report private"}, settles)
		private := seen(d, b, false, "901")
		private.ChatRef, private.ChatKind, private.Text = "user:111", sources.ChatPerson, "!report private"
		d.publish(t, private, true)
		d.heardBy(t, listener)

		other := seen(d, b, false, "902")
		other.Text = "typed by A's owner"
		d.publish(t, other, false)
		stranger := seen(d, b, false, "real-s1")
		stranger.SenderRef = "user:999"
		d.publish(t, stranger, false)
		d.heardBy(t, listener, "902", "real-s1")

		d.clock.Advance(10*time.Minute + time.Second)
		late := seen(d, b, false, "903")
		late.SentAt = d.clock.Now()
		d.publish(t, late, false)
		d.heardBy(t, listener, "903")
	})
}

// phoneAndBot is the owner's linked account, which Writer writes from, and the bot of Helper, owned by the same
// person. seen is a message of the owner as the bot receives it.
func phoneAndBot(t *testing.T) (d desk, writer, helper int64, seen func(chat, id, text string) transport.Message) {
	t.Helper()
	ctx := context.Background()
	d = newDesk(t)
	d.platform.fixed = false
	d.exec(t, `UPDATE sources SET kind = 'telegram', account = '@me', account_id = '7' WHERE id = ?`, d.source)
	// The account knows its chat with the bot as user:555, and user:7 is its chat with itself.
	chats := []sources.Chat{person("user:555"), person("user:7"), group("chat:4"), group("channel:9")}
	if err := d.accounts.UpsertChats(ctx, d.source, chats); err != nil {
		t.Fatal(err)
	}
	no := false
	writer = declaring(t, d.s, "Writer", every())
	grant(t, d.s, writer, GrantInput{SourceID: d.source, Chats: []string{"user:555", "user:7", "chat:4", "channel:9"},
		AskFirst: &no, Capabilities: []Capability{SendStart}})
	helper = declaring(t, d.s, "Helper", Manifest{Commands: []Command{{Name: "/report"}},
		Capabilities: []Capability{EventsCommands, SendReply}})
	for _, id := range []int64{writer, helper} {
		if _, _, err := d.s.IssueKey(ctx, id, 0, WithCode); err != nil {
			t.Fatal(err)
		}
	}
	b := owned(t, d.s, helper, 555, 7)
	if err := d.accounts.UpsertChats(ctx, b.SourceID, []sources.Chat{group("chat:4"), group("channel:9")}); err != nil {
		t.Fatal(err)
	}
	grant(t, d.s, helper, GrantInput{SourceID: b.SourceID, Chats: []string{"user:7", "chat:4", "channel:9"},
		Capabilities: []Capability{EventsCommands}})
	return d, writer, helper, func(chat, id, text string) transport.Message {
		m := d.said(id, text)
		m.SourceID, m.ChatRef, m.SenderRef = b.SourceID, chat, "user:7"
		if chat == "user:7" {
			m.ChatKind = sources.ChatPerson
		}
		return m
	}
}

func TestABotKnowsWhatWasSentByWhatWasWritten(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ name, sent, text, written string }{
		{"the bot named in the command", "/report@helper_bot", "/report", "/report@helper_bot"},
		{"more than one line", "/report\nweekly", "/report\nweekly", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			d, writer, helper, seen := phoneAndBot(t)
			d.post(t, writer, SendInput{Key: "k", Chat: d.chat(t, writer, "user:555"), Text: c.sent}, settles)
			m := seen("user:7", "900", c.text)
			m.Written = c.written
			// Kept from ingest as what Fidus sent, and no command of the owner's.
			d.publish(t, m, true)
			d.heardBy(t, helper)
		})
	}
}

// Telegram numbers the messages of private chats and basic groups for each account, and those of supergroups and
// channels for everyone.
func TestABotIsNotToldByANumberOfAnotherAccount(t *testing.T) {
	t.Parallel()
	d, writer, helper, seen := phoneAndBot(t)
	for _, chat := range []string{"user:7", "chat:4", "channel:9"} {
		d.post(t, writer, SendInput{Key: chat, Chat: d.chat(t, writer, chat), Text: "a note"}, settles)
	}
	d.publish(t, seen("user:7", "real-s1", "/report"), true)
	d.publish(t, seen("chat:4", "real-s2", "/report"), true)
	d.heardBy(t, helper, "real-s1", "real-s2")
	// The same number there is the same message, whatever it reads as.
	d.publish(t, seen("channel:9", "real-s3", "/report"), true)
	d.heardBy(t, helper)
}
