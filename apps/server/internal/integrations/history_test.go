package integrations

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
	"github.com/Gabo-div/n8n-assistant/server/internal/transport"
)

// past is a platform session that holds what the test says.
type past struct {
	messages []transport.Message
	err      error
	during   func()
	asked    []string
}

func (p *past) History(_ context.Context, _ int64, chatRef string, limit int) ([]transport.Message, error) {
	p.asked = append(p.asked, chatRef)
	if p.during != nil {
		p.during()
	}
	return p.messages[:min(limit, len(p.messages))], p.err
}

// reader is a history over a desk, whose platform holds messages.
func reader(d desk, messages ...transport.Message) (*History, *past) {
	p := &past{messages: messages}
	return NewHistory(d.s, d.gate, d.hub,
		map[sources.Kind]transport.Historian{sources.KindWhatsApp: p, sources.KindTelegram: p}, d.clock.Now), p
}

// reads counts the log entries of history reads with this result.
func reads(t *testing.T, d desk, result string) int {
	t.Helper()
	entries, err := d.s.Log(context.Background(), nil, 200)
	if err != nil {
		t.Fatal(err)
	}
	return len(slices.DeleteFunc(entries, func(e Entry) bool {
		return e.Action != string(OpHistory) || e.Result != result
	}))
}

func TestHistoryRead(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	t.Run("needs the permission on that chat", func(t *testing.T) {
		t.Parallel()
		d := newDesk(t)
		without := d.program(t, "Without", nil, SendReply)
		with := d.program(t, "With", []string{"1"}, HistoryRead)
		h, p := reader(d)
		cases := []struct {
			name string
			id   int64
			chat string
			want Reason
		}{
			{"no history.read", without, d.chat(t, without, "1"), "capability"},
			{"a chat not granted", with, d.chat(t, with, "2"), "chat_not_granted"},
		}
		for _, c := range cases {
			if _, err := h.Read(ctx, c.id, c.chat, 10); !refusedFor(err, c.want) {
				t.Errorf("%s: %v", c.name, err)
			}
		}
		source, err := d.hub.PublicID(ctx, with, RefSource, d.source, "")
		if err != nil {
			t.Fatal(err)
		}
		for name, chat := range map[string]string{"another's id": d.chat(t, without, "1"), "the id of an account": source, "no id": "chat_x"} {
			if _, err := h.Read(ctx, with, chat, 10); !errors.Is(err, ErrNotFound) {
				t.Errorf("%s: %v", name, err)
			}
		}
		if len(p.asked) != 0 || reads(t, d, resultOK) != 0 || reads(t, d, resultRefused) != 2 {
			t.Fatalf("asked %v, %d refusals logged", p.asked, reads(t, d, resultRefused))
		}
	})

	t.Run("says who wrote each line", func(t *testing.T) {
		t.Parallel()
		d := newDesk(t)
		id := d.program(t, "Helper", nil, HistoryRead, SendStart)
		other := d.program(t, "Other", nil, HistoryRead, SendStart)
		received := d.heard(t, id, "m1")
		d.take(t, other, "")
		// The other integration never fetched this one, so it has not received it.
		d.publish(t, d.theirs("m2", "not fetched"), false)
		sentAs := func(by int64, key string) (public, platform string) {
			public = d.post(t, by, SendInput{Key: key, Chat: d.chat(t, by, "1"), Text: "from " + key}, settles).ID
			if err := d.db.QueryRow(`SELECT message_id FROM integration_messages WHERE public_id = ?`, public).Scan(&platform); err != nil {
				t.Fatal(err)
			}
			return public, platform
		}
		mine, mineID := sentAs(id, "mine")
		_, theirID := sentAs(other, "theirs")
		h, p := reader(d, d.theirs("m1", "hi"), d.said("m3", "by hand"), d.said(mineID, "from mine"), d.said(theirID, "from theirs"),
			// Someone else using the id of a send must not pass for it.
			d.theirs(mineID, "from mine"), d.theirs("m2", "not fetched"), d.theirs("old", "before"))
		lines, err := h.Read(ctx, id, d.chat(t, id, "1"), 50)
		if err != nil {
			t.Fatal(err)
		}
		if len(lines) != len(p.messages) || p.asked[0] != "1" {
			t.Fatalf("lines %+v of %v", lines, p.asked)
		}
		want := []HistoryLine{{By: "other", EventID: received.ID}, {By: "owner"}, {By: "integration", SentID: mine},
			{By: "integration"}, {By: "other"}, {By: "other"}, {By: "other"}}
		// "m2" waits in this one's queue and has not been handed to it either.
		for i, got := range lines {
			if got.By != want[i].By || got.EventID != want[i].EventID || got.SentID != want[i].SentID || got.ID != p.messages[i].ID {
				t.Errorf("line %d %q: %q %q %q", i, got.Text, got.By, got.EventID, got.SentID)
			}
		}
		// What the other integration received is not this one's.
		lines, err = h.Read(ctx, other, d.chat(t, other, "1"), 1)
		if err != nil || len(lines) != 1 || lines[0].EventID == received.ID || lines[0].EventID == "" {
			t.Fatalf("the other one: %+v, %v", lines, err)
		}
	})

	t.Run("a send with no result yet, and one seen from another account", func(t *testing.T) {
		t.Parallel()
		d := newDesk(t)
		d.platform.fixed = false
		id := d.program(t, "Helper", nil, HistoryRead, SendStart)
		release := d.platform.hold()
		defer release()
		d.post(t, id, SendInput{Key: "k", Chat: d.chat(t, id, "1"), Text: "on its way"}, 0)
		<-d.platform.entered
		linked := d.another(t)
		d.exec(t, `UPDATE sources SET account_id = '111' WHERE id = ?`, d.source)
		d.exec(t, `UPDATE sources SET kind = 'telegram' WHERE id = ?`, d.source)
		d.grantOn(t, id, linked, false, nil, HistoryRead)
		h, p := reader(d, d.said("77", "on its way"))
		lines, err := h.Read(ctx, id, d.chat(t, id, "1"), 10)
		if err != nil || len(lines) != 1 || lines[0].By != "integration" {
			t.Fatalf("lines %+v, %v", lines, err)
		}
		seen := d.theirs("88", "on its way")
		seen.SourceID, seen.SenderRef = linked, "user:111"
		p.messages = []transport.Message{seen}
		chat, err := d.hub.PublicID(ctx, id, RefChat, linked, "1")
		if err != nil {
			t.Fatal(err)
		}
		lines, err = h.Read(ctx, id, chat, 10)
		if err != nil || len(lines) != 1 || lines[0].By != "integration" || lines[0].SentID != "" {
			t.Fatalf("from the linked account %+v, %v", lines, err)
		}
	})

	t.Run("only the sender of what was received gets its event", func(t *testing.T) {
		t.Parallel()
		d := newDesk(t)
		id := d.program(t, "Helper", nil, HistoryRead)
		received := d.heard(t, id, "m1")
		d.publish(t, d.said("m2", "my own note"), false)
		d.take(t, id, "")
		// Another one in the group can give a message the same id.
		forged := d.theirs("m1", "not what arrived")
		forged.SenderRef = "eve"
		h, _ := reader(d, d.theirs("m1", "hi"), forged, d.said("m2", "my own note"), d.theirs("m2", "my own note"))
		lines, err := h.Read(ctx, id, d.chat(t, id, "1"), 10)
		if err != nil || len(lines) != 4 {
			t.Fatalf("lines %+v, %v", lines, err)
		}
		if lines[0].EventID != received.ID || lines[1].EventID != "" || lines[3].EventID != "" {
			t.Fatalf("events %q %q %q", lines[0].EventID, lines[1].EventID, lines[3].EventID)
		}
		if mine := lines[2]; mine.By != "owner" || mine.EventID == "" || !strings.HasPrefix(mine.MessageID(), "msg_") {
			t.Fatalf("the owner's, received: %+v", mine)
		}
		// An event whose words can no longer be opened is left out, as the event list leaves it.
		d.exec(t, `UPDATE integration_events SET payload = x'00' WHERE message_id = 'm1'`)
		if lines, err := h.Read(ctx, id, d.chat(t, id, "1"), 10); err != nil || len(lines) != 4 || lines[0].EventID != "" {
			t.Fatalf("unreadable event: %+v, %v", lines, err)
		}
	})

	t.Run("the owner's words from before Fidus knew the account", func(t *testing.T) {
		t.Parallel()
		d := newDesk(t)
		id := d.program(t, "Helper", nil, HistoryRead)
		at := func(id string, when time.Time) transport.Message {
			m := d.said(id, "hi")
			m.SentAt = when
			return m
		}
		created := d.clock.Now()
		h, p := reader(d, at("1", created.Add(-time.Second)), at("2", created))
		by := func() (out []string) {
			t.Helper()
			lines, err := h.Read(ctx, id, d.chat(t, id, "1"), 50)
			if err != nil {
				t.Fatal(err)
			}
			for _, l := range lines {
				out = append(out, l.By)
			}
			return out
		}
		if got, want := by(), []string{"unknown", "owner"}; !slices.Equal(got, want) {
			t.Fatalf("a new source %v, want %v", got, want)
		}
		// Another account takes the source, and with it go the records of what was sent.
		accounts := sources.NewStore(d.db, d.clock.Now)
		for _, account := range []string{"first", "second"} {
			d.clock.Advance(time.Minute)
			if _, err := accounts.ConnectIdentity(ctx, d.source, account, account, nil); err != nil {
				t.Fatal(err)
			}
		}
		switched := d.clock.Now()
		d.grantOn(t, id, d.source, false, nil, HistoryRead)
		p.messages = []transport.Message{at("3", switched.Add(-time.Second)), at("4", switched)}
		if got, want := by(), []string{"unknown", "owner"}; !slices.Equal(got, want) {
			t.Fatalf("after another account %v, want %v", got, want)
		}
	})

	t.Run("the owner's words only where Fidus can tell", func(t *testing.T) {
		t.Parallel()
		d := newDesk(t)
		d.platform.fixed = false
		id := d.program(t, "Helper", nil, HistoryRead, SendStart)
		before := d.clock.Now()
		d.clock.Advance(time.Minute)
		began := d.clock.Now()
		d.platform.fail(errors.New("timed out"))
		if got := d.post(t, id, SendInput{Key: "k", Chat: d.chat(t, id, "1"), Text: "maybe sent"}, settles); got.State != StateUnknown {
			t.Fatalf("sent = %+v", got)
		}
		at := func(id, text string, when time.Time) transport.Message {
			m := d.said(id, text)
			m.SentAt = when
			return m
		}
		// A file without a caption says nothing that could tell it.
		bare := at("5", "", began.Add(time.Minute))
		bare.Files = []transport.File{{Kind: transport.KindDocument}}
		others := d.theirs("6", "maybe sent")
		others.SentAt = began.Add(time.Minute)
		h, p := reader(d,
			at("1", "maybe sent", before), at("2", "typed before", before),
			at("3", "maybe sent", began.Add(time.Second)), at("4", "something else", began.Add(10*time.Minute)), bare, others,
			at("7", "typed after", began.Add(11*time.Minute)))
		by := func() (out []string) {
			t.Helper()
			lines, err := h.Read(ctx, id, d.chat(t, id, "1"), 50)
			if err != nil {
				t.Fatal(err)
			}
			for _, l := range lines {
				out = append(out, l.By)
			}
			return out
		}
		if got, want := by(), []string{"owner", "owner", "integration", "unknown", "unknown", "other", "owner"}; !slices.Equal(got, want) {
			t.Fatalf("by %v, want %v", got, want)
		}
		// An id Fidus only guessed tells no more than no id.
		d.exec(t, `UPDATE integration_messages SET state = 'sent', message_id = 'guess', guessed = 1`)
		if got, want := by(), []string{"owner", "owner", "integration", "unknown", "unknown", "other", "owner"}; !slices.Equal(got, want) {
			t.Fatalf("with a guessed id %v, want %v", got, want)
		}
		// Fidus forgets its sends after 30 days, and with them which of the owner's messages were not.
		d.clock.Advance(31 * 24 * time.Hour)
		if err := d.s.Tidy(ctx); err != nil {
			t.Fatal(err)
		}
		p.messages = []transport.Message{at("2", "typed before", before), d.said("8", "today"), d.theirs("9", "hi")}
		p.messages[2].SentAt = before
		if got, want := by(), []string{"unknown", "owner", "other"}; !slices.Equal(got, want) {
			t.Fatalf("31 days later %v, want %v", got, want)
		}
	})

	t.Run("refused again and again", func(t *testing.T) {
		t.Parallel()
		d := newDesk(t)
		id := d.program(t, "Helper", []string{"1"}, HistoryRead)
		h, p := reader(d)
		chat := d.chat(t, id, "2")
		for n := range maxStrikes {
			if i := get(t, d.s, id); i.Paused {
				t.Fatalf("paused after %d", n)
			}
			if _, err := h.Read(ctx, id, chat, 10); !refusedFor(err, "chat_not_granted") {
				t.Fatalf("read %d: %v", n, err)
			}
		}
		if i := get(t, d.s, id); !i.Paused || i.PauseReason != pausedStrikes || len(p.asked) != 0 {
			t.Fatalf("integration = %+v, asked %v", i, p.asked)
		}
	})

	t.Run("logged once a minute, ten reads a minute", func(t *testing.T) {
		t.Parallel()
		d := newDesk(t)
		id := d.program(t, "Helper", nil, HistoryRead)
		other := d.program(t, "Other", nil, HistoryRead)
		h, _ := reader(d)
		read := func(by int64, chat string) error {
			_, err := h.Read(ctx, by, d.chat(t, by, chat), 10)
			return err
		}
		for i := range 10 {
			if err := read(id, []string{"1", "2"}[i%2]); err != nil {
				t.Fatalf("read %d: %v", i, err)
			}
		}
		if got := reads(t, d, resultOK); got != 2 {
			t.Fatalf("%d entries for two chats", got)
		}
		for range 3 {
			if err := read(id, "1"); !refusedFor(err, "rate") {
				t.Fatalf("eleventh: %v", err)
			}
		}
		if err := read(other, "1"); err != nil {
			t.Fatalf("another integration: %v", err)
		}
		// Refused reads take no room.
		d.clock.Advance(time.Minute + time.Second)
		for i := range 10 {
			if err := read(id, "1"); err != nil {
				t.Fatalf("a minute later, read %d: %v", i, err)
			}
		}
		if got := reads(t, d, resultOK); got != 4 {
			t.Fatalf("%d entries", got)
		}
	})

	t.Run("one read of a chat hides no other", func(t *testing.T) {
		t.Parallel()
		d := newDesk(t)
		id := d.program(t, "Helper", nil, HistoryRead)
		h, p := reader(d, d.said("m1", "hi"))
		chat := d.chat(t, id, "1")
		// While the first read is out a second one answers, and then the first fails.
		p.during = func() {
			p.during = nil
			if _, err := h.Read(ctx, id, chat, 10); err != nil {
				t.Error(err)
			}
			p.err = errors.New("lost")
		}
		if _, err := h.Read(ctx, id, chat, 10); !errors.Is(err, ErrNotRead) {
			t.Fatal(err)
		}
		if ok, failed := reads(t, d, resultOK), reads(t, d, "failed"); ok != 1 || failed != 1 {
			t.Fatalf("%d ok, %d failed", ok, failed)
		}
	})

	t.Run("what goes wrong while reading", func(t *testing.T) {
		t.Parallel()
		d := newDesk(t)
		id := d.program(t, "Helper", nil, HistoryRead)
		h, p := reader(d, d.said("m1", "hi"))
		chat := d.chat(t, id, "1")
		for _, c := range []struct{ fails, want error }{
			{transport.ErrNotConnected, transport.ErrNotConnected},
			{transport.ErrUnknownChat, transport.ErrUnknownChat},
			{errors.New("rpc error about +5491100000000"), ErrNotRead},
		} {
			p.err = c.fails
			// What the platform said may name someone, so none of it comes through.
			if _, err := h.Read(ctx, id, chat, 10); !errors.Is(err, c.want) || strings.Contains(err.Error(), "+549") {
				t.Errorf("%v: %v", c.fails, err)
			}
			// The log does not say a read that failed was fine.
			if ok, failed := reads(t, d, resultOK), reads(t, d, "failed"); ok != 0 || failed != 1 {
				t.Errorf("%v: %d ok, %d failed", c.fails, ok, failed)
			}
		}
		p.err = nil
		if _, err := h.Read(ctx, id, chat, 10); err != nil || reads(t, d, resultOK) != 1 {
			t.Fatalf("read again: %v, %d ok", err, reads(t, d, resultOK))
		}
		p.during = func() {
			if err := d.s.Pause(ctx, id, "enough"); err != nil {
				t.Error(err)
			}
		}
		if lines, err := h.Read(ctx, id, chat, 10); !refusedFor(err, "paused") || lines != nil {
			t.Fatalf("paused meanwhile: %+v, %v", lines, err)
		}
	})

	t.Run("the log names the kind of a failure and nothing it said", func(t *testing.T) {
		t.Parallel()
		d := newDesk(t)
		id := d.program(t, "Helper", nil, HistoryRead)
		h, p := reader(d, d.said("m1", "hi"))
		var logged []string
		h.warn = func(msg string, args ...any) { logged = append(logged, fmt.Sprint(append([]any{msg}, args...)...)) }
		chat := d.chat(t, id, "1")
		read := func(class string) {
			t.Helper()
			logged = nil
			if _, err := h.Read(ctx, id, chat, 10); err == nil {
				t.Fatalf("%s: read", class)
			}
			if said := strings.Join(logged, "\n"); len(logged) != 1 || !strings.Contains(said, class) || strings.Contains(said, "+549") {
				t.Errorf("want %q, logged %q", class, logged)
			}
		}
		p.err = transport.ErrNotConnected
		read("not connected")
		p.err = context.DeadlineExceeded
		read("timeout")
		p.err = errors.New("rpc error about +5491100000000")
		read("platform")
		p.err, p.during = nil, func() { d.exec(t, `ALTER TABLE integration_events RENAME TO gone`) }
		read("database")
		if ok, failed := reads(t, d, resultOK), reads(t, d, "failed"); ok != 0 || failed != 1 {
			t.Errorf("%d ok, %d failed", ok, failed)
		}
		entries, err := d.s.Log(ctx, nil, 200)
		if err != nil {
			t.Fatal(err)
		}
		i := slices.IndexFunc(entries, func(e Entry) bool { return e.Result == "failed" })
		if i < 0 || entries[i].Reason != "not connected" {
			t.Errorf("the entry has no class: %+v", entries)
		}
	})
}

func TestClosedChat(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	const service, friend = "user:777000", "user:10"
	d := newDesk(t)
	tg := account(t, d.db, d.clock, sources.KindTelegram, person(service), person(friend), group("chat:20"))
	d.exec(t, `UPDATE sources SET provider_id = 1, enabled = 1, status = 'connected'`)
	id := declaring(t, d.s, "Everything", every())

	all := []Capability{EventsCommands, EventsMessages, MediaRead, HistoryRead, SendStart, React, OwnEdit}
	for name, in := range map[string]GrantInput{
		"as a chat":   {SourceID: tg, Chats: []string{service}, Capabilities: all},
		"as a person": {SourceID: tg, AllChats: true, Capabilities: all, CommandsFrom: FromPeople, People: []string{service}},
	} {
		var refusal GrantError
		if _, err := d.s.SetGrant(ctx, id, in, WithCode); !errors.As(err, &refusal) || refusal.Msg != "That chat cannot be given to an integration" {
			t.Errorf("%s: %v", name, err)
		}
	}
	grant(t, d.s, id, GrantInput{SourceID: tg, AllChats: true, Capabilities: all, CommandsFrom: FromAnyone})
	if _, _, err := d.s.IssueKey(ctx, id, 0, WithCode); err != nil {
		t.Fatal(err)
	}

	said := func(chat, sender string) Inbound {
		return Inbound{SourceID: tg, ChatRef: chat, ChatKind: sources.ChatPerson, MessageID: "1", SenderRef: sender,
			FromOwner: true, SentAt: d.clock.Now(), Text: "!report"}
	}
	for name, c := range map[string]struct {
		in   Inbound
		want int
	}{"another chat": {said(friend, friend), 1}, "its chat": {said(service, service), 0}, "written by it": {said("chat:20", service), 0}} {
		routing, err := d.gate.Route(ctx, c.in)
		if err != nil || len(routing.Deliveries) != c.want || routing.Claimed != (c.want == 1) {
			t.Errorf("%s: %+v, %v", name, routing, err)
		}
	}
	for _, op := range []Op{OpSend, OpReact, OpEditOwn, OpHistory, OpDownload} {
		v, err := d.gate.Authorize(ctx, Call{IntegrationID: id, SourceID: tg, ChatRef: service, Op: op})
		if err != nil || v.Reason != "chat_not_granted" {
			t.Errorf("%s: %+v, %v", op, v, err)
		}
	}
	// What waits is asked again. It gets into the queue here the only way it can, on an account of another kind.
	d.exec(t, `UPDATE sources SET kind = 'whatsapp' WHERE id = ?`, tg)
	for message, c := range map[string]Inbound{"q1": said(service, service), "q2": said("chat:20", service), "q3": said(friend, friend)} {
		c.MessageID, c.Text = message, "hello"
		if _, err := d.hub.Publish(ctx, transport.Message{SourceID: tg, ChatRef: c.ChatRef, ChatKind: c.ChatKind, ID: c.MessageID,
			SenderRef: c.SenderRef, SentAt: c.SentAt, Text: c.Text}); err != nil {
			t.Fatal(err)
		}
	}
	d.exec(t, `UPDATE sources SET kind = 'telegram' WHERE id = ?`, tg)
	page, err := d.hub.Take(ctx, id, "", 10)
	if err != nil {
		t.Fatal(err)
	}
	holds(t, page, "q3")
	listings, _, err := d.gate.Chats(ctx, id, sources.NewStore(d.db, d.clock.Now).Chats)
	if err != nil {
		t.Fatal(err)
	}
	listed := []string{}
	for _, l := range listings {
		for _, c := range l.Chats {
			if l.SourceID == tg {
				listed = append(listed, c.Ref)
			}
		}
	}
	slices.Sort(listed)
	if !slices.Equal(listed, []string{"chat:20", friend}) {
		t.Errorf("listed %v", listed)
	}
	h, p := reader(d)
	chat, err := d.hub.PublicID(ctx, id, RefChat, tg, service)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.Read(ctx, id, chat, 10); !refusedFor(err, "chat_not_granted") || len(p.asked) != 0 {
		t.Errorf("history: %v, asked %v", err, p.asked)
	}
}
