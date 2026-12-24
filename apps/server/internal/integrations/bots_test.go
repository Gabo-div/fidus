package integrations

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
	"github.com/Gabo-div/n8n-assistant/server/internal/transport"
)

// sealed stands for the transport's sealing of a token.
func sealed(token string) func(int64) ([]byte, error) {
	return func(id int64) ([]byte, error) { return []byte(fmt.Sprintf("%d:%s", id, token)), nil }
}

func setBot(t *testing.T, s *Store, id, botID int64) Bot {
	t.Helper()
	b, _, err := s.SetBot(context.Background(), id, BotIdentity{ID: botID, Username: fmt.Sprintf("bot%d", botID)}, sealed("t"), WithCode)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func startCode(t *testing.T, s *Store, id int64) string {
	t.Helper()
	start, err := s.BotStartCode(context.Background(), id, WithCode)
	if err != nil {
		t.Fatal(err)
	}
	return start.Code
}

// owned gives the integration a bot whose owner is userID.
func owned(t *testing.T, s *Store, id, botID, userID int64) Bot {
	t.Helper()
	b := setBot(t, s, id, botID)
	if ok, err := s.LinkBotOwner(context.Background(), b.SourceID, startCode(t, s, id), userID, "Ana"); err != nil || !ok {
		t.Fatalf("LinkBotOwner = %v, %v", ok, err)
	}
	return b
}

func count(t *testing.T, db *sql.DB, query string, args ...any) (n int) {
	t.Helper()
	if err := db.QueryRow(query, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// botChats lists the chats of a bot's account.
func botChats(t *testing.T, db *sql.DB, sourceID int64) []sources.Chat {
	t.Helper()
	chats, err := sources.NewStore(db, time.Now).Chats(context.Background(), sourceID)
	if err != nil {
		t.Fatal(err)
	}
	return chats
}

func TestSetBot(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	d := newDesk(t)
	id := declaring(t, d.s, "Helper", every())
	other := declaring(t, d.s, "Other", report())
	if _, _, err := d.s.IssueKey(ctx, id, 0, WithCode); err != nil {
		t.Fatal(err)
	}
	if _, err := d.s.Bot(ctx, id); !errors.Is(err, ErrNotFound) {
		t.Fatalf("no bot yet: %v", err)
	}
	if _, err := d.s.BotStartCode(ctx, id, NoCode); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a code without a bot: %v", err)
	}
	who := BotIdentity{ID: 555, Username: "helper_bot"}
	bots := func() int {
		return count(t, d.db, `SELECT (SELECT COUNT(*) FROM sources WHERE kind = 'telegram_bot') + (SELECT COUNT(*) FROM integration_bots)`)
	}
	if _, _, err := d.s.SetBot(ctx, id, who, sealed("t1"), NoCode); !errors.Is(err, ErrNeedsCode) || bots() != 0 {
		t.Fatalf("without a code: %v, %d rows", err, bots())
	}
	if _, _, err := d.s.SetBot(ctx, 999, who, sealed("t1"), WithCode); !errors.Is(err, ErrNotFound) {
		t.Fatalf("no such integration: %v", err)
	}
	b, first, err := d.s.SetBot(ctx, id, who, sealed("t1"), WithCode)
	if err != nil {
		t.Fatal(err)
	}
	if want := (Bot{SourceID: b.SourceID, IntegrationID: id, Username: "@helper_bot", Status: sources.StatusConnected}); b != want || b.SourceID == 0 {
		t.Fatalf("bot = %+v", b)
	}
	token := func() string {
		t.Helper()
		got, err := d.accounts.Credentials(ctx, b.SourceID)
		if err != nil {
			t.Fatal(err)
		}
		return string(got)
	}
	if got := token(); got != fmt.Sprintf("%d:t1", b.SourceID) {
		t.Fatalf("credentials = %q", got)
	}
	for _, code := range []Code{NoCode, WithCode} {
		if _, _, err := d.s.SetBot(ctx, other, who, sealed("t"), code); !errors.Is(err, ErrBotTaken) {
			t.Fatalf("one bot, two integrations, code %v: %v", code, err)
		}
	}
	if bots() != 2 {
		t.Fatalf("%d rows", bots())
	}

	// The first code to press Start with comes with the bot; a new token before anyone did makes another.
	until := d.clock.Now().Add(time.Hour)
	if len(first.Code) < 20 || len(first.Code) > 64 || !first.Expires.Equal(until) {
		t.Fatalf("start = %+v", first)
	}
	_, second, err := d.s.SetBot(ctx, id, who, sealed("t1"), WithCode)
	if err != nil || second.Code == first.Code || second.Code == "" {
		t.Fatalf("start = %+v, %v", second, err)
	}
	if ok, err := d.s.LinkBotOwner(ctx, b.SourceID, first.Code, 9, "Eve"); err != nil || ok {
		t.Fatalf("the replaced code = %v, %v", ok, err)
	}
	// Asking for another takes a code, and refused it changes nothing.
	if _, err := d.s.BotStartCode(ctx, id, NoCode); !errors.Is(err, ErrNeedsCode) {
		t.Fatalf("a start code without a code: %v", err)
	}

	// The owner, a group, an event, a sent message and a request waiting for the owner.
	old := second.Code
	if ok, err := d.s.LinkBotOwner(ctx, b.SourceID, old, 7, "Ana"); err != nil || !ok {
		t.Fatalf("link = %v, %v", ok, err)
	}
	if err := d.accounts.UpsertChats(ctx, b.SourceID, []sources.Chat{group("g1")}); err != nil {
		t.Fatal(err)
	}
	grant(t, d.s, id, GrantInput{SourceID: b.SourceID, Chats: []string{"user:7", "g1"},
		Capabilities: []Capability{EventsMessages, SendReply, SendStart}})
	m := d.theirs("m1", "hello")
	m.SourceID, m.ChatRef, m.ChatKind, m.SenderRef = b.SourceID, "g1", sources.ChatGroup, "user:8"
	d.publish(t, m, false)
	if err := d.accounts.SetCursor(ctx, b.SourceID, "41"); err != nil {
		t.Fatal(err)
	}
	d.exec(t, `INSERT INTO integration_messages (public_id, integration_id, source_id, chat_ref, idempotency_key, state, created_at, updated_at)
		VALUES ('out_1', ?, ?, 'g1', 'k', 'queued', ?, ?)`, id, b.SourceID, d.clock.Now().Unix(), d.clock.Now().Unix())
	stored := func() [5]int {
		t.Helper()
		var n [5]int
		for i, table := range []string{"integration_grants", "integration_grant_chats", "integration_events", "integration_messages", "source_chats"} {
			// The desk's own account has chats too.
			where := ""
			if table == "source_chats" {
				where = fmt.Sprintf(" WHERE source_id <> %d", d.source)
			}
			n[i] = count(t, d.db, `SELECT COUNT(*) FROM `+table+where) //nolint:gosec // the names are the ones above
		}
		return n
	}
	had := stored()

	// Another token of the same bot.
	d.exec(t, `UPDATE sources SET status = 'error', last_error = 'rejected' WHERE id = ?`, b.SourceID)
	if _, _, err := d.s.SetBot(ctx, id, who, sealed("t2"), NoCode); !errors.Is(err, ErrNeedsCode) {
		t.Fatalf("a new token without a code: %v", err)
	}
	who.Username = "renamed_bot"
	again, none, err := d.s.SetBot(ctx, id, who, sealed("t2"), WithCode)
	if err != nil || none != (BotStart{}) {
		t.Fatalf("the same bot with its owner: %+v, %v", none, err)
	}
	if want := (Bot{SourceID: b.SourceID, IntegrationID: id, Username: "@renamed_bot", OwnerID: 7, OwnerName: "Ana",
		Status: sources.StatusConnected}); again != want {
		t.Fatalf("same bot = %+v", again)
	}
	if cursor, err := d.accounts.Cursor(ctx, b.SourceID); err != nil || cursor != "41" || stored() != had {
		t.Fatalf("cursor %q, %v; stored %v, had %v", cursor, err, stored(), had)
	}
	if got := token(); got != fmt.Sprintf("%d:t2", b.SourceID) {
		t.Fatalf("credentials = %q", got)
	}

	// Another bot.
	pending := startCode(t, d.s, id)
	next, fresh, err := d.s.SetBot(ctx, id, BotIdentity{ID: 556, Username: "other_bot"}, sealed("t3"), WithCode)
	if err != nil || fresh.Code == "" {
		t.Fatal(err)
	}
	if want := (Bot{SourceID: next.SourceID, IntegrationID: id, Username: "@other_bot", Status: sources.StatusConnected}); next != want {
		t.Fatalf("another bot = %+v", next)
	}
	if got := stored(); got != [5]int{} {
		t.Fatalf("left of the old bot: %v", got)
	}
	if cursor, err := d.accounts.Cursor(ctx, next.SourceID); err != nil || cursor != "" {
		t.Fatalf("cursor %q, %v", cursor, err)
	}
	if ok, err := d.s.LinkBotOwner(ctx, next.SourceID, pending, 9, "Eve"); err != nil || ok {
		t.Fatalf("the old bot's code = %v, %v", ok, err)
	}
	if n := count(t, d.db, `SELECT COUNT(*) FROM integration_log WHERE action = 'grant_removed' AND reason = ?`, sources.AccountSwitched); n != 1 {
		t.Fatalf("%d grants logged as removed", n)
	}

	if ok, err := d.s.LinkBotOwner(ctx, next.SourceID, fresh.Code, 9, "Eve"); err != nil || !ok {
		t.Fatalf("the new bot's code = %v, %v", ok, err)
	}

	// Removing it needs no code, and leaves nothing.
	if err := d.s.RemoveBot(ctx, id); err != nil {
		t.Fatal(err)
	}
	if _, err := d.s.Bot(ctx, id); !errors.Is(err, ErrNotFound) || bots() != 0 {
		t.Fatalf("after removing: %v, %d rows", err, bots())
	}
	if err := d.s.RemoveBot(ctx, id); !errors.Is(err, ErrNotFound) {
		t.Fatalf("removing twice: %v", err)
	}
	last := owned(t, d.s, id, 555, 7)
	// It says which account was its bot, for whoever reads it to stop.
	if bot, err := d.s.Delete(ctx, id); err != nil || bot != last.SourceID {
		t.Fatalf("Delete = %d, %v", bot, err)
	}
	if bots() != 0 {
		t.Fatalf("a deleted integration left %d rows", bots())
	}
	if bot, err := d.s.Delete(ctx, other); err != nil || bot != 0 {
		t.Fatalf("one without a bot: %d, %v", bot, err)
	}
}

func TestRemovingABotDropsWhatWaits(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for _, c := range []struct {
		name   string
		change func(*testing.T, desk, int64)
	}{
		{"removed", func(t *testing.T, d desk, id int64) {
			if err := d.s.RemoveBot(ctx, id); err != nil {
				t.Fatal(err)
			}
		}},
		{"switched", func(t *testing.T, d desk, id int64) { setBot(t, d.s, id, 556) }},
		{"integration deleted", func(t *testing.T, d desk, id int64) {
			if _, err := d.s.Delete(ctx, id); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			d := newDesk(t)
			id := declaring(t, d.s, "Helper", every())
			if _, _, err := d.s.IssueKey(ctx, id, 0, WithCode); err != nil {
				t.Fatal(err)
			}
			b := setBot(t, d.s, id, 555)
			if err := d.accounts.UpsertChats(ctx, b.SourceID, []sources.Chat{group("g1")}); err != nil {
				t.Fatal(err)
			}
			grant(t, d.s, id, GrantInput{SourceID: b.SourceID, Chats: []string{"g1"}, Capabilities: []Capability{SendStart, SendMedia}})
			file, err := d.out.Upload(id, "application/pdf", "q3.pdf", []byte("pdf"))
			if err != nil {
				t.Fatal(err)
			}
			chat, err := d.hub.PublicID(ctx, id, RefChat, b.SourceID, "g1")
			if err != nil {
				t.Fatal(err)
			}
			sent := d.post(t, id, SendInput{Key: "k1", Chat: chat, File: file.ID, Kind: "document"}, settles)
			if sent.State != StateWaiting || len(d.approvals(t)) != 1 {
				t.Fatalf("sent = %+v", sent)
			}
			// Whoever else watches the accounts stop is told too, as for any account.
			told := 0
			d.accounts.OnStop(func() { told++ })
			c.change(t, d, id)
			if told != 1 {
				t.Fatalf("told %d times", told)
			}
			if d.memory() != 0 || len(d.approvals(t)) != 0 || d.platform.calls() != 0 {
				t.Fatalf("memory %d, %d waiting", d.memory(), len(d.approvals(t)))
			}
			if got := d.results(t); !slices.Equal(got, []string{"expired", "asked"}) {
				t.Fatalf("log = %v", got)
			}
		})
	}
}

func TestBotOwner(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	q := newQueue(t)
	id := declaring(t, q.s, "Helper", every())
	if _, _, err := q.s.IssueKey(ctx, id, 0, WithCode); err != nil {
		t.Fatal(err)
	}
	b := setBot(t, q.s, id, 555)
	otherBot := setBot(t, q.s, declaring(t, q.s, "Other", report()), 556)

	nobody := func(name string, sourceID int64, code string, user int64) {
		t.Helper()
		ok, err := q.s.LinkBotOwner(ctx, sourceID, code, user, "Ana")
		if err != nil || ok {
			t.Fatalf("%s: %v, %v", name, ok, err)
		}
		owner, err := q.s.BotOwner(ctx, b.SourceID)
		if err != nil || owner != 0 || len(grants(t, q.s, id)) != 0 || len(botChats(t, q.db, b.SourceID)) != 0 {
			t.Fatalf("%s: owner %d, %v", name, owner, err)
		}
	}
	nobody("nothing after start", b.SourceID, "", 7)
	start, err := q.s.BotStartCode(ctx, id, WithCode)
	if err != nil || !start.Expires.Equal(q.clock.Now().Add(time.Hour)) || len(start.Code) < 20 || len(start.Code) > 64 {
		t.Fatalf("start = %+v, %v", start, err)
	}
	code := start.Code
	nobody("a wrong code", b.SourceID, code+"x", 7)
	nobody("no code", b.SourceID, "", 7)
	nobody("another bot", otherBot.SourceID, code, 7)
	nobody("no such bot", 999, code, 7)
	nobody("no user", b.SourceID, code, 0)
	next := startCode(t, q.s, id)
	nobody("a replaced code", b.SourceID, code, 7)
	q.clock.Advance(time.Hour)
	nobody("an expired code", b.SourceID, next, 7)

	link := func(user int64, name string) string {
		t.Helper()
		code := startCode(t, q.s, id)
		if ok, err := q.s.LinkBotOwner(ctx, b.SourceID, code, user, name); err != nil || !ok {
			t.Fatalf("link %d: %v, %v", user, ok, err)
		}
		got, err := q.s.Bot(ctx, id)
		if err != nil || got.OwnerID != user || got.OwnerName != name {
			t.Fatalf("bot = %+v, %v", got, err)
		}
		return code
	}
	used := link(7, "Ana")
	if ok, err := q.s.LinkBotOwner(ctx, b.SourceID, used, 8, "Eve"); err != nil || ok {
		t.Fatalf("a used code: %v, %v", ok, err)
	}
	if owner, _ := q.s.BotOwner(ctx, b.SourceID); owner != 7 {
		t.Fatalf("owner = %d", owner)
	}
	if chats := botChats(t, q.db, b.SourceID); len(chats) != 1 || chats[0].Ref != "user:7" || chats[0].Name != "Ana" ||
		chats[0].Kind != sources.ChatPerson {
		t.Fatalf("chats = %+v", chats)
	}
	asked := slices.DeleteFunc(every().Capabilities, func(c Capability) bool { return c == HistoryRead })
	slices.Sort(asked)
	wants := func(chats ...string) Grant {
		t.Helper()
		got := grants(t, q.s, id)
		if len(got) != 1 {
			t.Fatalf("grants = %+v", got)
		}
		if g := got[0]; g.SourceID != b.SourceID || g.AllChats || !slices.Equal(g.Chats, chats) {
			t.Fatalf("grant = %+v", g)
		}
		return got[0]
	}
	if g := wants("user:7"); !slices.Equal(g.Capabilities, asked) || !g.AskFirst || g.CommandsFrom != FromOwner || len(g.People) != 0 {
		t.Fatalf("grant = %+v", g)
	}

	// Pressing Start again leaves what the owner has narrowed since.
	grant(t, q.s, id, GrantInput{SourceID: b.SourceID, Chats: []string{"user:7"}, Capabilities: []Capability{EventsCommands}})
	link(7, "Ana")
	if g := wants("user:7"); !slices.Equal(g.Capabilities, []Capability{EventsCommands}) {
		t.Fatalf("grant = %+v", g)
	}

	// A second person replaces the owner; a command of the first that waits no longer runs.
	m := q.said("m1", "!report")
	m.SourceID, m.ChatRef, m.ChatKind, m.SenderRef = b.SourceID, "user:7", sources.ChatPerson, "user:7"
	q.publish(t, m, true)
	link(8, "Bea")
	if g := wants("user:8"); !slices.Equal(g.Capabilities, []Capability{EventsCommands}) {
		t.Fatalf("grant = %+v", g)
	}
	if page := q.take(t, id, ""); len(page.Events) != 0 {
		t.Fatalf("events = %+v", page.Events)
	}
	// With a group granted too, only the old owner's chat goes.
	if err := sources.NewStore(q.db, q.clock.Now).UpsertChats(ctx, b.SourceID, []sources.Chat{group("g1")}); err != nil {
		t.Fatal(err)
	}
	grant(t, q.s, id, GrantInput{SourceID: b.SourceID, Chats: []string{"user:8", "g1"}, Capabilities: []Capability{EventsCommands}})
	m.ID, m.ChatRef, m.ChatKind, m.SenderRef = "m2", "g1", sources.ChatGroup, "user:8"
	q.publish(t, m, true)
	link(9, "Cy")
	wants("g1", "user:9")
	if page := q.take(t, id, ""); len(page.Events) != 0 {
		t.Fatalf("events = %+v", page.Events)
	}
}

// What pressing Start grants must be a grant the owner could have saved.
func TestBotOwnerGrant(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for _, c := range []struct {
		name  string
		asks  []Capability
		wants []Capability // nil: no grant
	}{
		{"all it needs is there", []Capability{SendMedia, SendStart}, []Capability{SendMedia, SendStart}},
		{"nothing to receive with", []Capability{SendReply, SendMedia, React, MediaRead, OwnEdit}, []Capability{OwnEdit}},
		{"nothing left", []Capability{SendReply, SendMedia}, nil},
	} {
		s, _, _ := setup(t)
		id := declaring(t, s, "Helper", Manifest{Capabilities: c.asks})
		owned(t, s, id, 555, 7)
		got := grants(t, s, id)
		if c.wants == nil {
			if len(got) != 0 {
				t.Errorf("%s: %+v", c.name, got)
			}
			continue
		}
		slices.Sort(c.wants)
		if len(got) != 1 || !slices.Equal(got[0].Capabilities, c.wants) {
			t.Errorf("%s: %+v, want %v", c.name, got, c.wants)
		}
	}

	s, db, clock := setup(t)
	id := declaring(t, s, "Helper", Manifest{Capabilities: []Capability{OwnEdit, SendStart}})
	b := setBot(t, s, id, 555)
	// A wider manifest that still waits for the owner counts for nothing.
	if err := s.Declare(ctx, id, every()); err != nil {
		t.Fatal(err)
	}
	link := func(user int64) Grant {
		t.Helper()
		if ok, err := s.LinkBotOwner(ctx, b.SourceID, startCode(t, s, id), user, "Ana"); err != nil || !ok {
			t.Fatalf("link = %v, %v", ok, err)
		}
		got := grants(t, s, id)
		if len(got) != 1 {
			t.Fatalf("grants = %+v", got)
		}
		return got[0]
	}
	if g := link(7); !slices.Equal(g.Capabilities, []Capability{OwnEdit, SendStart}) {
		t.Fatalf("grant = %+v", g)
	}

	// A grant that is there gains the chat without what the approved manifest no longer asks.
	if err := sources.NewStore(db, clock.Now).UpsertChats(ctx, b.SourceID, []sources.Chat{group("g1")}); err != nil {
		t.Fatal(err)
	}
	grant(t, s, id, GrantInput{SourceID: b.SourceID, Chats: []string{"g1"}, Capabilities: []Capability{OwnEdit, SendStart}})
	less := Manifest{Capabilities: []Capability{SendStart}}
	if err := s.Declare(ctx, id, less); err != nil {
		t.Fatal(err)
	}
	if err := s.ApprovePending(ctx, id, less, WithCode); err != nil {
		t.Fatal(err)
	}
	if g := link(7); !slices.Equal(g.Chats, []string{"g1", "user:7"}) || !slices.Equal(g.Capabilities, []Capability{SendStart}) {
		t.Fatalf("grant = %+v", g)
	}
}

// Whoever replaces the owner takes over neither what was chosen for them nor what waits.
func TestANewBotOwner(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	d := newDesk(t)
	id := declaring(t, d.s, "Helper", every())
	if _, _, err := d.s.IssueKey(ctx, id, 0, WithCode); err != nil {
		t.Fatal(err)
	}
	b := owned(t, d.s, id, 555, 7)
	if err := d.accounts.UpsertChats(ctx, b.SourceID, []sources.Chat{group("g1"), person("user:5")}); err != nil {
		t.Fatal(err)
	}
	link := func(user int64) {
		t.Helper()
		if ok, err := d.s.LinkBotOwner(ctx, b.SourceID, startCode(t, d.s, id), user, "Bea"); err != nil || !ok {
			t.Fatalf("link = %v, %v", ok, err)
		}
	}
	// people grants the group and the chat of the present owner, with commands for these people too.
	people := func(owner string, who ...string) {
		t.Helper()
		grant(t, d.s, id, GrantInput{SourceID: b.SourceID, Chats: []string{"g1", owner}, Capabilities: []Capability{EventsCommands},
			CommandsFrom: FromPeople, People: who})
	}
	now := func() Grant {
		t.Helper()
		got := grants(t, d.s, id)
		if len(got) != 1 {
			t.Fatalf("grants = %+v", got)
		}
		return got[0]
	}
	ended := func(asked Confirmation) {
		t.Helper()
		if got := d.collected(t, id, asked.ID, 0); got.State != ConfirmationExpired || len(d.approvals(t)) != 0 {
			t.Fatalf("confirmation = %+v", got)
		}
	}

	// The former owner was also among the chosen people: they go, the others stay.
	people("user:7", "user:7", "user:5")
	link(8)
	if g := now(); g.CommandsFrom != FromPeople || !slices.Equal(g.People, []string{"user:5"}) {
		t.Fatalf("grant = %+v", g)
	}
	// With nobody left the commands are the owner's alone. The grant lost the former owner's chat, and what waited
	// ends as when the owner narrows one.
	people("user:8", "user:8")
	asked, _ := d.confirm(t, id, "restart the server")
	link(9)
	if g := now(); g.CommandsFrom != FromOwner || len(g.People) != 0 || !slices.Equal(g.Chats, []string{"g1", "user:9"}) {
		t.Fatalf("grant = %+v", g)
	}
	ended(asked)
	// So does a grant that goes altogether, having only that chat.
	grant(t, d.s, id, GrantInput{SourceID: b.SourceID, Chats: []string{"user:9"}, Capabilities: []Capability{SendStart}})
	asked, _ = d.confirm(t, id, "restart it again")
	link(10)
	ended(asked)

	// The former owner may be only among the chosen people, not the chats: what waits ends all the same, when
	// someone else presses Start and when Fidus gets another owner.
	chosen := func(owner string) {
		t.Helper()
		grant(t, d.s, id, GrantInput{SourceID: b.SourceID, Chats: []string{"g1"}, Capabilities: []Capability{EventsCommands},
			CommandsFrom: FromPeople, People: []string{owner}})
	}
	chosen("user:10")
	asked, _ = d.confirm(t, id, "and again")
	link(11)
	ended(asked)
	chosen("user:11")
	asked, _ = d.confirm(t, id, "once more")
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if err := sources.ForgetBotOwner(ctx, tx, d.clock.Now(), `TRUE`); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	ended(asked)
}

func TestMeetBotChat(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, db, clock := setup(t)
	id := declaring(t, s, "Helper", every())
	b := owned(t, s, id, 555, 7)
	at := clock.Now()
	meet := func(ref, name string, granted bool) {
		t.Helper()
		at = at.Add(time.Second)
		kind := sources.ChatPerson
		if ref == "chat:1" {
			kind = sources.ChatGroup
		}
		got, err := s.MeetBotChat(ctx, b.SourceID, sources.Chat{Ref: ref, Name: name, Kind: kind, LastMessageAt: &at})
		if err != nil || got != granted {
			t.Fatalf("%s: granted = %v, %v", ref, got, err)
		}
	}
	listed := func() map[string]sources.Chat {
		t.Helper()
		out := map[string]sources.Chat{}
		for _, c := range botChats(t, db, b.SourceID) {
			out[c.Ref] = c
		}
		return out
	}
	wa := account(t, db, clock, sources.KindWhatsApp)
	if got, err := s.MeetBotChat(ctx, wa, sources.Chat{Ref: "a", Kind: sources.ChatPerson}); got || !errors.Is(err, ErrNotFound) {
		t.Fatalf("a source that is no bot: %v, %v", got, err)
	}
	if len(botChats(t, db, wa)) != 0 {
		t.Fatal("a chat was added to a source")
	}

	// The oldest of all: a group, and a person the owner chooses for commands. The owner's chat has no time.
	meet("chat:1", "Team", false)
	meet("user:5", "Dee", false)
	grant(t, s, id, GrantInput{SourceID: b.SourceID, Chats: []string{"chat:1"}, Capabilities: []Capability{EventsCommands},
		CommandsFrom: FromPeople, People: []string{"user:5"}})
	meet("chat:1", "The team", true)
	if c := listed()["chat:1"]; c.Name != "The team" || c.Kind != sources.ChatGroup || c.LastMessageAt == nil || !c.LastMessageAt.Equal(at) {
		t.Fatalf("chat = %+v", c)
	}
	for n := range 100 {
		meet(fmt.Sprint("user:", 1000+n), "Stranger", false)
	}
	kept := func(strangers ...string) {
		t.Helper()
		chats := listed()
		// A hundred strangers, the group, the chosen person and the owner.
		if len(chats) != 103 {
			t.Fatalf("%d chats", len(chats))
		}
		for _, ref := range append(strangers, "chat:1", "user:5", "user:7") {
			if _, ok := chats[ref]; !ok {
				t.Fatalf("%s is gone", ref)
			}
		}
	}
	kept("user:1000", "user:1099")
	meet("user:2000", "One more", false)
	kept("user:1001", "user:2000")
	if _, ok := listed()["user:1000"]; ok {
		t.Fatal("the oldest stranger stays")
	}

	// The owner's chat is kept with no grant too, and without its grant a chat is not granted.
	meet("user:7", "Ana", false)
	if err := s.RemoveGrant(ctx, id, b.SourceID); err != nil {
		t.Fatal(err)
	}
	meet("chat:1", "The team", false)
	if _, err := s.Delete(ctx, id); err != nil {
		t.Fatal(err)
	}
	if got, err := s.MeetBotChat(ctx, b.SourceID, sources.Chat{Ref: "chat:1", Kind: sources.ChatGroup}); got || !errors.Is(err, ErrNotFound) {
		t.Fatalf("after the integration is gone: %v, %v", got, err)
	}
}

func TestBotGrants(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, db, clock := setup(t)
	id := declaring(t, s, "Helper", every())
	other := declaring(t, s, "Other", every())
	b := setBot(t, s, id, 555)
	if err := sources.NewStore(db, clock.Now).UpsertChats(ctx, b.SourceID, []sources.Chat{group("g1"), person("user:9")}); err != nil {
		t.Fatal(err)
	}
	chosen := GrantInput{SourceID: b.SourceID, Chats: []string{"g1", "user:9"}, Capabilities: []Capability{EventsMessages, SendStart}}
	everyChat, history := chosen, chosen
	everyChat.AllChats, everyChat.Chats = true, nil
	history.Capabilities = []Capability{EventsMessages, HistoryRead}
	for _, c := range []struct {
		name        string
		integration int64
		in          GrantInput
		why         string
	}{
		{"every chat", id, everyChat, "A bot cannot be given every chat: choose the chats"},
		{"history", id, history, "A bot cannot read history"},
		{"another integration's bot", other, chosen, "That account does not exist"},
	} {
		for _, code := range []Code{NoCode, WithCode} {
			var refused GrantError
			if _, err := s.SetGrant(ctx, c.integration, c.in, code); !errors.As(err, &refused) || refused.Msg != c.why {
				t.Errorf("%s, code %v: %v", c.name, code, err)
			}
		}
	}
	if _, err := s.SetGrant(ctx, id, chosen, NoCode); !errors.Is(err, ErrNeedsCode) {
		t.Fatalf("without a code: %v", err)
	}
	grant(t, s, id, chosen)
}

func TestBotSendsToItsOwnerWithoutAsking(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	d := newDesk(t)
	id := declaring(t, d.s, "Helper", every())
	if _, _, err := d.s.IssueKey(ctx, id, 0, WithCode); err != nil {
		t.Fatal(err)
	}
	b := owned(t, d.s, id, 555, 7)
	if err := d.accounts.UpsertChats(ctx, b.SourceID, []sources.Chat{group("g1"), person("user:9")}); err != nil {
		t.Fatal(err)
	}
	g := grant(t, d.s, id, GrantInput{SourceID: b.SourceID, Chats: []string{"user:7", "g1", "user:9"},
		Capabilities: []Capability{SendStart, OwnEdit}})
	if !g.AskFirst {
		t.Fatal("Ask me first is on unless turned off")
	}
	for n, c := range []struct {
		chat  string
		state SendState
	}{{"user:7", StateSent}, {"g1", StateWaiting}, {"user:9", StateWaiting}} {
		chat, err := d.hub.PublicID(ctx, id, RefChat, b.SourceID, c.chat)
		if err != nil {
			t.Fatal(err)
		}
		if got := d.post(t, id, SendInput{Key: fmt.Sprint(n), Chat: chat, Text: "done"}, settles); got.State != c.state {
			t.Errorf("%s: %+v", c.chat, got)
		}
		// Nor does editing what was said there long ago.
		v, err := d.gate.Authorize(ctx, Call{IntegrationID: id, SourceID: b.SourceID, ChatRef: c.chat, Op: OpEditOwn,
			Rewrites: d.clock.Now().Add(-time.Hour)})
		if err != nil || v.Allowed() != (c.state == StateSent) {
			t.Errorf("edit in %s: %+v, %v", c.chat, v, err)
		}
	}
}

func TestBotMessagesAreNobodysOrders(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	q := newQueue(t)
	phone := account(t, q.db, q.clock, sources.KindTelegram, group("-100"))
	q.exec(t, `UPDATE sources SET enabled = 1, provider_id = (SELECT provider_id FROM sources WHERE id = ?), status = 'connected'
		WHERE id = ?`, q.source, phone)
	listener := declaring(t, q.s, "Listener", every())
	grant(t, q.s, listener, GrantInput{SourceID: phone, Chats: []string{"-100"}, CommandsFrom: FromAnyone,
		Capabilities: []Capability{EventsCommands, EventsMessages}})
	helper := declaring(t, q.s, "Helper", report())
	for _, id := range []int64{listener, helper} {
		if _, _, err := q.s.IssueKey(ctx, id, 0, WithCode); err != nil {
			t.Fatal(err)
		}
	}
	setBot(t, q.s, helper, 555)

	n := 0
	from := func(sender, text string, files ...transport.File) transport.Message {
		n++
		m := q.theirs(fmt.Sprint("m", n), text)
		m.SourceID, m.ChatRef, m.ChatKind, m.SenderRef, m.Files = phone, "-100", sources.ChatGroup, sender, files
		return m
	}
	picture := transport.File{Kind: transport.KindImage}
	// A person's is heard, or the rest would prove nothing.
	q.publish(t, from("user:556", "!report"), false)
	if page := q.take(t, listener, ""); len(page.Events) != 1 {
		t.Fatalf("events = %+v", page.Events)
	}
	for _, state := range []string{"running", "paused"} {
		if state == "paused" {
			if err := q.s.Pause(ctx, helper, ""); err != nil {
				t.Fatal(err)
			}
		}
		q.publish(t, from("user:555", "!report"), true)
		q.publish(t, from("user:555", "here is the report"), true)
		q.publish(t, from("user:555", "", picture), true)
		q.publish(t, from("user:555", "!report", picture), true)
		if got := q.count(t, `1`); got != 1 {
			t.Fatalf("%s: %d events stored", state, got)
		}
	}
}

// The bot and the owner's linked account share a group: what an integration sends from the account reaches the
// bot as the words of its owner.
func TestABotDoesNotTakeWhatTheOwnersAccountSent(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	d, sender := talker(t, false)
	d.exec(t, `UPDATE sources SET kind = 'telegram', account = '@me', account_id = '7' WHERE id = ?`, d.source)
	id := declaring(t, d.s, "Helper", report())
	if _, _, err := d.s.IssueKey(ctx, id, 0, WithCode); err != nil {
		t.Fatal(err)
	}
	b := owned(t, d.s, id, 555, 7)
	if err := d.accounts.UpsertChats(ctx, b.SourceID, []sources.Chat{group("1")}); err != nil {
		t.Fatal(err)
	}
	grant(t, d.s, id, GrantInput{SourceID: b.SourceID, Chats: []string{"user:7", "1"}, CommandsFrom: FromAnyone,
		Capabilities: []Capability{EventsCommands}})
	d.post(t, sender, SendInput{Key: "k1", Chat: d.chat(t, sender, "1"), Text: "!report"}, settles)

	seen := func(message, text string) transport.Message {
		m := d.said(message, text)
		m.SourceID, m.SenderRef = b.SourceID, "user:7"
		return m
	}
	// The platform may number it differently for the bot, so its words tell it.
	d.publish(t, seen("900", "!report"), true)
	if page := d.take(t, id, ""); len(page.Events) != 0 {
		t.Fatalf("events = %+v", page.Events)
	}
	// What the owner types is still theirs.
	d.publish(t, seen("901", "!report now"), true)
	if page := d.take(t, id, ""); len(page.Events) != 1 {
		t.Fatalf("events = %+v", page.Events)
	}
}
