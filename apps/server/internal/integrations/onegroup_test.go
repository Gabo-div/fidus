package integrations

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
	"github.com/Gabo-div/n8n-assistant/server/internal/transport"
)

// linkedAccount makes the queue's source the owner's Telegram account, user 7, with these chats.
func linkedAccount(t *testing.T, q queue, chats ...sources.Chat) {
	t.Helper()
	if _, err := q.db.Exec(`UPDATE sources SET kind = 'telegram', name = 'Personal', account = '@me', account_id = '7' WHERE id = ?`,
		q.source); err != nil {
		t.Fatal(err)
	}
	if err := sources.NewStore(q.db, q.clock.Now).UpsertChats(context.Background(), q.source, chats); err != nil {
		t.Fatal(err)
	}
}

// meets lists chats on a bot's account, as if someone had written there.
func meets(t *testing.T, s *Store, b Bot, chats ...sources.Chat) {
	t.Helper()
	for _, c := range chats {
		if _, err := s.MeetBotChat(context.Background(), b.SourceID, c); err != nil {
			t.Fatal(err)
		}
	}
}

// A group is the same chat for a bot and for a linked account, but its messages cannot be told apart.
func TestOneGroupTwoAccounts(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	groups := []sources.Chat{group("chat:4"), group("channel:9"), person("user:5")}
	type world struct {
		q             queue
		helper, other int64
		bot           Bot
	}
	build := func(t *testing.T) world {
		t.Helper()
		q := newQueue(t)
		linkedAccount(t, q, groups...)
		w := world{q: q, helper: declaring(t, q.s, "Helper", every()), other: declaring(t, q.s, "Other", every())}
		w.bot = owned(t, q.s, w.helper, 555, 7)
		meets(t, q.s, w.bot, groups...)
		return w
	}
	run := []Capability{EventsCommands}
	on := func(source int64, chats ...string) GrantInput {
		return GrantInput{SourceID: source, Chats: chats, Capabilities: run}
	}
	everyChat := func(source int64) GrantInput {
		return GrantInput{SourceID: source, AllChats: true, Capabilities: run}
	}

	t.Run("two integrations and one command", func(t *testing.T) {
		t.Parallel()
		refused := func(t *testing.T, w world, id int64, in GrantInput, holder string) {
			t.Helper()
			_, err := w.q.s.SetGrant(ctx, id, in, WithCode)
			var clash ClashError
			if !errors.As(err, &clash) || clash != (ClashError{Command: "!report", Integration: holder}) {
				t.Fatalf("%+v: %v", in, err)
			}
		}
		w := build(t)
		grant(t, w.q.s, w.helper, on(w.bot.SourceID, "chat:4", "user:5"))
		refused(t, w, w.other, on(w.q.source, "chat:4"), "Helper")
		refused(t, w, w.other, everyChat(w.q.source), "Helper")
		// Another group, and a private chat, which is another chat for each account.
		grant(t, w.q.s, w.other, on(w.q.source, "channel:9", "user:5"))
		refused(t, w, w.helper, on(w.bot.SourceID, "chat:4", "channel:9"), "Other")

		w = build(t)
		grant(t, w.q.s, w.other, everyChat(w.q.source))
		grant(t, w.q.s, w.helper, on(w.bot.SourceID, "user:5", "user:7"))
		refused(t, w, w.helper, on(w.bot.SourceID, "channel:9"), "Other")
	})

	t.Run("a wider manifest", func(t *testing.T) {
		t.Parallel()
		w := build(t)
		third := declaring(t, w.q.s, "Third", commands("!other"))
		grant(t, w.q.s, w.helper, on(w.bot.SourceID, "chat:4"))
		grant(t, w.q.s, third, on(w.q.source, "chat:4"))
		wider := commands("!other", "!report")
		if err := w.q.s.Declare(ctx, third, wider); err != nil {
			t.Fatal(err)
		}
		var clash ClashError
		if err := w.q.s.ApprovePending(ctx, third, wider, WithCode); !errors.As(err, &clash) || clash.Integration != "Helper" {
			t.Fatalf("approve = %v", err)
		}
	})

	t.Run("one integration through both", func(t *testing.T) {
		t.Parallel()
		refused := func(t *testing.T, w world, in GrantInput, account string) {
			t.Helper()
			want := GrantError{Msg: "It already gets one of these groups through " + account + ". Choose one of the two."}
			_, err := w.q.s.SetGrant(ctx, w.helper, in, WithCode)
			var got GrantError
			if !errors.As(err, &got) || got != want {
				t.Fatalf("%+v: %v", in, err)
			}
		}
		receiving := func(source int64, c Capability, chats ...string) GrantInput {
			return GrantInput{SourceID: source, Chats: chats, Capabilities: []Capability{c}}
		}
		w := build(t)
		grant(t, w.q.s, w.helper, receiving(w.bot.SourceID, EventsMine, "chat:4", "user:5"))
		refused(t, w, receiving(w.q.source, EventsMessages, "chat:4"), "@bot555")
		refused(t, w, everyChat(w.q.source), "@bot555")
		// Only sending there, or only receiving elsewhere, is not receiving the group twice.
		grant(t, w.q.s, w.helper, receiving(w.q.source, SendStart, "chat:4"))
		grant(t, w.q.s, w.helper, receiving(w.q.source, EventsMessages, "channel:9", "user:5"))

		w = build(t)
		grant(t, w.q.s, w.helper, everyChat(w.q.source))
		refused(t, w, receiving(w.bot.SourceID, EventsMessages, "channel:9"), "Personal")
		grant(t, w.q.s, w.helper, receiving(w.bot.SourceID, EventsMessages, "user:7"))
	})
}

// A command for a bot, and the talk with one, are no news for the agents of the account that also sees them.
func TestAgentsDoNotReadABot(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	q := newQueue(t)
	linkedAccount(t, q, group("chat:4"), group("channel:9"), person("user:555"), person("user:556"))
	helper := declaring(t, q.s, "Helper", commands("!report", "/ping"))
	logger := declaring(t, q.s, "Logger", Manifest{Capabilities: []Capability{EventsMessages}})
	for _, id := range []int64{helper, logger} {
		if _, _, err := q.s.IssueKey(ctx, id, 0, WithCode); err != nil {
			t.Fatal(err)
		}
	}
	b := owned(t, q.s, helper, 555, 7)
	meets(t, q.s, b, group("chat:4"), group("channel:9"))
	grant(t, q.s, helper, GrantInput{SourceID: b.SourceID, Chats: []string{"chat:4", "user:7"}, Capabilities: []Capability{EventsCommands}})
	grant(t, q.s, logger, GrantInput{SourceID: q.source, AllChats: true, Capabilities: []Capability{EventsMessages}})

	linked := func(id, chat, text string) transport.Message {
		m := q.said(id, text)
		m.ChatRef, m.SenderRef = chat, "user:7"
		return m
	}
	bots := func(id, chat, text string) transport.Message {
		m := linked(id, chat, text)
		m.SourceID = b.SourceID
		return m
	}
	// One event, the bot's, and neither copy is left for the agents.
	q.publish(t, linked("1", "chat:4", "!report"), true)
	q.publish(t, bots("70", "chat:4", "!report"), true)
	q.publish(t, linked("2", "chat:4", "lunch?"), false)
	holds(t, q.take(t, helper, ""), "70")
	holds(t, q.take(t, logger, ""), "2")
	// The apps write a command in a group with the bot's name.
	q.publish(t, linked("6", "chat:4", "/ping@BOT555 now"), true)
	q.publish(t, linked("7", "chat:4", "/ping@other_bot"), false)

	// Only what the bot would run is taken.
	q.publish(t, linked("3", "channel:9", "!report"), false)
	old := linked("4", "chat:4", "!report")
	old.SentAt = q.clock.Now().Add(-MaxAge - time.Second)
	q.publish(t, old, false)
	theirs := linked("5", "chat:4", "!report")
	theirs.FromOwner, theirs.SenderRef = false, "user:5"
	q.publish(t, theirs, false)
	off := func(name, change, undo string) {
		t.Helper()
		if _, err := q.db.Exec(change); err != nil {
			t.Fatal(err)
		}
		q.publish(t, linked(name, "chat:4", "!report"), false)
		if _, err := q.db.Exec(undo); err != nil {
			t.Fatal(err)
		}
	}
	off("paused", `UPDATE integrations SET paused = 1 WHERE name = 'Helper'`, `UPDATE integrations SET paused = 0`)
	off("all paused", `UPDATE integration_settings SET paused = 1`, `UPDATE integration_settings SET paused = 0`)
	off("bot down", `UPDATE sources SET status = 'error' WHERE kind = 'telegram_bot'`,
		`UPDATE sources SET status = 'connected' WHERE kind = 'telegram_bot'`)
	// The account that writes is not who the bot takes commands from.
	off("not me", `UPDATE sources SET account_id = '8' WHERE kind = 'telegram'`, `UPDATE sources SET account_id = '7' WHERE kind = 'telegram'`)
	off("no key", `UPDATE integration_keys SET expires_at = 1 WHERE integration_id = (SELECT id FROM integrations WHERE name = 'Helper')`,
		`UPDATE integration_keys SET expires_at = NULL`)

	// The private chat with the bot, both ways, text and files, whatever becomes of the integration.
	if _, err := q.db.Exec(`UPDATE integrations SET paused = 1 WHERE name = 'Helper'`); err != nil {
		t.Fatal(err)
	}
	seen := q.take(t, logger, "").Cursor
	private := func(id, sender string, fromOwner bool, files ...transport.File) {
		t.Helper()
		m := linked(id, "user:555", "hello")
		m.ChatKind, m.SenderRef, m.FromOwner, m.Files = sources.ChatPerson, sender, fromOwner, files
		q.publish(t, m, true)
	}
	private("10", "user:7", true)
	private("11", "user:555", false)
	private("12", "user:7", true, transport.File{Kind: transport.KindDocument, Name: "a.pdf", Ref: []byte("ref")})
	holds(t, q.take(t, logger, seen))
	other := linked("13", "user:556", "hello")
	other.ChatKind = sources.ChatPerson
	q.publish(t, other, false)
}

// Moving "me" keeps what the owner chose for that chat: nothing comes back by itself.
func TestMovingMe(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, db, clock := setup(t)
	id := declaring(t, s, "Helper", every())
	b := owned(t, s, id, 555, 7)
	if err := sources.NewStore(db, clock.Now).UpsertChats(ctx, b.SourceID, []sources.Chat{group("g1"), person("user:5")}); err != nil {
		t.Fatal(err)
	}
	link := func(user int64) {
		t.Helper()
		if ok, err := s.LinkBotOwner(ctx, b.SourceID, startCode(t, s, id), user, "Bea"); err != nil || !ok {
			t.Fatalf("link = %v, %v", ok, err)
		}
	}
	hears := func(want bool) {
		t.Helper()
		if got, err := s.BotHearsOwner(ctx, b.SourceID); err != nil || got != want {
			t.Fatalf("hears = %v, %v", got, err)
		}
	}
	chosen := func(in GrantInput) Grant {
		t.Helper()
		in.SourceID = b.SourceID
		return grant(t, s, id, in)
	}
	now := func(want Grant) {
		t.Helper()
		got := grants(t, s, id)
		if len(got) != 1 {
			t.Fatalf("grants = %+v", got)
		}
		g := got[0]
		if !slices.Equal(g.Chats, want.Chats) || !slices.Equal(g.Capabilities, want.Capabilities) || g.CommandsFrom != want.CommandsFrom ||
			!slices.Equal(g.People, want.People) || g.AskFirst != want.AskFirst {
			t.Fatalf("grant = %+v, want %+v", g, want)
		}
	}
	hears(true)

	no := false
	had := chosen(GrantInput{Chats: []string{"user:7"}, Capabilities: []Capability{EventsCommands, SendStart}, CommandsFrom: FromAnyone, AskFirst: &no})
	link(8)
	had.Chats = []string{"user:8"}
	now(had)
	hears(true)

	// The former owner leaves the chosen people; the others stay.
	had = chosen(GrantInput{Chats: []string{"user:8"}, Capabilities: []Capability{EventsCommands}, CommandsFrom: FromPeople,
		People: []string{"user:8", "user:5"}})
	link(9)
	had.Chats, had.People = []string{"user:9"}, []string{"user:5"}
	now(had)

	chosen(GrantInput{Chats: []string{"user:9"}, Capabilities: []Capability{SendStart}})
	link(10)
	now(Grant{Chats: []string{"user:10"}, Capabilities: []Capability{SendStart}, CommandsFrom: FromOwner, AskFirst: true})
	hears(false)

	// Without the private chat in the grant, the new owner's is not added either.
	had = chosen(GrantInput{Chats: []string{"g1"}, Capabilities: []Capability{EventsCommands}})
	link(11)
	now(had)
	hears(false)
	if err := s.RemoveGrant(ctx, id, b.SourceID); err != nil {
		t.Fatal(err)
	}
	link(12)
	if got := grants(t, s, id); len(got) != 0 {
		t.Fatalf("grants = %+v", got)
	}
	hears(false)
}
