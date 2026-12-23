package integrations

import (
	"context"
	"database/sql"
	"reflect"
	"testing"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
)

func TestMatch(t *testing.T) {
	declared := []Command{{Name: "!report"}}
	for _, c := range []struct {
		text, args string
		ok         bool
	}{
		{text: "!report", ok: true},
		{text: "  !Report\n weekly ", args: "weekly", ok: true},
		{text: `!report "a  b"`, args: `"a  b"`, ok: true},
		{text: "!reports"},
		{text: "say !report"},
		{text: "!"},
		{text: ""},
	} {
		want := ""
		if c.ok {
			want = "!report"
		}
		if name, args, ok := match(c.text, declared); name != want || args != c.args || ok != c.ok {
			t.Errorf("%q: %q, %q, %v", c.text, name, args, ok)
		}
	}
}

// listening asks for every way of receiving, so that each grant chooses.
func listening() Manifest {
	return Manifest{
		Commands:     []Command{{Name: "!report"}},
		Capabilities: []Capability{EventsCommands, EventsMine, EventsMessages},
	}
}

// inbox is a connected, enabled account with two groups and two people.
func inbox(t *testing.T) (*Store, *Gate, *sql.DB, Inbound) {
	t.Helper()
	s, db, clock := setup(t)
	wa := account(t, db, clock, sources.KindWhatsApp, group("1"), group("2"), person("ana"), person("bo"))
	if _, err := db.Exec(`INSERT INTO ai_providers (id, name, kind, base_url, model, created_at, updated_at)
		VALUES (1, 'p', 'openai', 'https://x.example/v1', 'm', 0, 0)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE sources SET provider_id = 1, enabled = 1, status = 'connected'`); err != nil {
		t.Fatal(err)
	}
	return s, NewGate(s, clock.Now), db, Inbound{
		SourceID: wa, ChatRef: "1", ChatKind: sources.ChatGroup, MessageID: "m1", SenderRef: "me",
		FromOwner: true, SentAt: clock.Now(), Text: "!report weekly",
	}
}

func TestRoute(t *testing.T) {
	t.Parallel()
	type scene struct {
		in    Inbound
		grant GrantInput
		// after changes what is stored once the grant is in place.
		after func(s *Store, db *sql.DB, id int64) error
	}
	other := func(ref string) func(*scene) {
		return func(c *scene) { c.in.FromOwner, c.in.SenderRef = false, ref }
	}
	by := func(who CommandsFrom, ref string, people ...string) func(*scene) {
		return func(c *scene) {
			other(ref)(c)
			c.grant.CommandsFrom, c.grant.People = who, people
		}
	}
	granted := func(caps ...Capability) func(*scene) {
		return func(c *scene) { c.grant.Capabilities = caps }
	}
	plain := func(c *scene) { c.in.Text = "see you at noon" }
	forwarded := func(c *scene) { c.in.Forwarded = true }
	aged := func(d time.Duration) func(*scene) {
		return func(c *scene) { c.in.SentAt = c.in.SentAt.Add(-d) }
	}
	stored := func(query string) func(*scene) {
		return func(c *scene) {
			c.after = func(_ *Store, db *sql.DB, _ int64) error {
				_, err := db.Exec(query)
				return err
			}
		}
	}
	command := &Delivery{Type: "command", Command: "!report", Args: "weekly", By: "owner"}
	theirs := &Delivery{Type: "command", Command: "!report", Args: "weekly", By: "other"}
	ownMessage := &Delivery{Type: "message", By: "owner"}
	theirMessage := &Delivery{Type: "message", By: "other"}

	for _, c := range []struct {
		name    string
		change  []func(*scene)
		want    *Delivery
		claimed bool
	}{
		{name: "the owner's command", want: command, claimed: true},
		{name: "someone else writes it", change: []func(*scene){other("ana")}},
		{name: "someone on the list", change: []func(*scene){by(FromPeople, "ana", "ana")}, want: theirs},
		{name: "someone not listed", change: []func(*scene){by(FromPeople, "bo", "ana")}},
		// Even a list that somehow holds the empty ref must not let an unnamed sender in.
		{name: "someone without a ref", change: []func(*scene){
			by(FromPeople, "", "ana"),
			stored(`INSERT INTO integration_grant_people (grant_id, sender_ref) SELECT id, '' FROM integration_grants`),
		}},
		{name: "the owner of a grant for people", change: []func(*scene){
			func(c *scene) { c.grant.CommandsFrom, c.grant.People = FromPeople, []string{"ana"} },
		}, want: command, claimed: true},
		{name: "anyone", change: []func(*scene){by(FromAnyone, "bo")}, want: theirs},
		{name: "edited", change: []func(*scene){func(c *scene) { c.in.Edited = true }}},
		{name: "forwarded by the owner", change: []func(*scene){forwarded}},
		{name: "forwarded by the owner, still their message", change: []func(*scene){
			forwarded, granted(EventsCommands, EventsMine),
		}, want: &Delivery{Type: "message", By: "owner", Forwarded: true}},
		{name: "forwarded by anyone", change: []func(*scene){by(FromAnyone, "bo"), forwarded}},
		{name: "from an integration", change: []func(*scene){func(c *scene) { c.in.FromIntegration = true }}},
		{name: "exactly 10 minutes old", change: []func(*scene){aged(10 * time.Minute)}, want: command, claimed: true},
		{name: "too old", change: []func(*scene){aged(10*time.Minute + time.Second)}},
		{name: "exactly 10 minutes in the future", change: []func(*scene){aged(-10 * time.Minute)}, want: command, claimed: true},
		{name: "too far in the future", change: []func(*scene){aged(-10*time.Minute - time.Second)}},
		{name: "too old for a command, still a message", change: []func(*scene){
			aged(time.Hour), granted(EventsCommands, EventsMessages),
		}, want: ownMessage},
		{name: "a channel", change: []func(*scene){func(c *scene) { c.in.ChatKind = sources.ChatChannel }}},
		{name: "an unknown kind of chat", change: []func(*scene){func(c *scene) { c.in.ChatKind = "" }}},
		{name: "another chat", change: []func(*scene){func(c *scene) { c.in.ChatRef = "2" }}},
		{name: "all chats", change: []func(*scene){
			func(c *scene) { c.grant.AllChats, c.grant.Chats, c.in.ChatRef = true, nil, "never seen" },
		}, want: command, claimed: true},
		{name: "integration paused", change: []func(*scene){func(c *scene) {
			c.after = func(s *Store, _ *sql.DB, id int64) error { return s.Pause(context.Background(), id, "") }
		}}},
		{name: "all paused", change: []func(*scene){func(c *scene) {
			c.after = func(s *Store, _ *sql.DB, _ int64) error { return s.PauseAll(context.Background(), true) }
		}}},
		{name: "source off", change: []func(*scene){stored(`UPDATE sources SET enabled = 0`)}},
		{name: "source in error", change: []func(*scene){stored(`UPDATE sources SET status = 'error'`)}},
		{name: "mine, the owner's text", change: []func(*scene){granted(EventsMine), plain}, want: ownMessage},
		{name: "mine, someone else's text", change: []func(*scene){granted(EventsMine), plain, other("ana")}},
		{name: "messages, someone else's text", change: []func(*scene){granted(EventsMessages), plain, other("ana")}, want: theirMessage},
		{name: "someone else's command is their message", change: []func(*scene){
			granted(EventsCommands, EventsMessages), other("ana"),
		}, want: theirMessage},
		{name: "the owner's command is only a command", change: []func(*scene){
			granted(EventsCommands, EventsMine, EventsMessages),
		}, want: command, claimed: true},
		{name: "no longer asked for", change: []func(*scene){granted(EventsMine, EventsMessages), plain, func(c *scene) {
			c.after = func(s *Store, _ *sql.DB, id int64) error {
				ctx := context.Background()
				if err := s.Declare(ctx, id, report()); err != nil {
					return err
				}
				return s.ApprovePending(ctx, id, report(), WithCode)
			}
		}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			s, gate, db, in := inbox(t)
			id := declaring(t, s, "Helper", listening())
			sc := scene{in: in, grant: GrantInput{SourceID: in.SourceID, Chats: []string{"1"}, Capabilities: []Capability{EventsCommands}}}
			for _, change := range c.change {
				change(&sc)
			}
			g := grant(t, s, id, sc.grant)
			if sc.after != nil {
				if err := sc.after(s, db, id); err != nil {
					t.Fatal(err)
				}
			}
			want := Routing{Claimed: c.claimed}
			if c.want != nil {
				d := *c.want
				d.IntegrationID, d.GrantID = id, g.ID
				want.Deliveries = []Delivery{d}
			}
			got, err := gate.Route(context.Background(), sc.in)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("routing = %+v, want %+v", got, want)
			}
		})
	}
}

func TestRouteFailsClosed(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, gate, db, in := inbox(t)
	for _, name := range []string{"A", "B"} {
		id := declaring(t, s, name, listening())
		capability := EventsCommands
		if name == "B" {
			capability = EventsMessages
		}
		grant(t, s, id, GrantInput{SourceID: in.SourceID, Chats: []string{"1"}, Capabilities: []Capability{capability}})
	}
	nothing := func(what string, failing bool) {
		t.Helper()
		got, err := gate.Route(ctx, in)
		if (err != nil) != failing || !reflect.DeepEqual(got, Routing{}) {
			t.Fatalf("%s: routing = %+v, err = %v", what, got, err)
		}
	}
	// B is read after A has already taken the command.
	var manifest string
	if err := db.QueryRow(`SELECT manifest FROM integrations WHERE name = 'B'`).Scan(&manifest); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE integrations SET manifest = '{' WHERE name = 'B'`); err != nil {
		t.Fatal(err)
	}
	nothing("a manifest that cannot be read", true)

	if _, err := db.Exec(`UPDATE integrations SET manifest = ? WHERE name = 'B'`, manifest); err != nil {
		t.Fatal(err)
	}
	if got, err := gate.Route(ctx, in); err != nil || len(got.Deliveries) != 2 {
		t.Fatalf("repaired: routing = %+v, err = %v", got, err)
	}
	// A grant that cannot be read, again after A's has been.
	const ofB = ` WHERE integration_id = (SELECT id FROM integrations WHERE name = 'B')`
	var granted string
	if err := db.QueryRow(`SELECT capabilities FROM integration_grants` + ofB).Scan(&granted); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE integration_grants SET capabilities = '{'` + ofB); err != nil {
		t.Fatal(err)
	}
	nothing("capabilities that cannot be read", true)

	if _, err := db.Exec(`UPDATE integration_grants SET capabilities = ?`+ofB, granted); err != nil {
		t.Fatal(err)
	}
	if got, err := gate.Route(ctx, in); err != nil || len(got.Deliveries) != 2 {
		t.Fatalf("repaired grant: routing = %+v, err = %v", got, err)
	}
	if _, err := db.Exec(`DELETE FROM integration_settings`); err != nil {
		t.Fatal(err)
	}
	nothing("no settings row", false)
}

func TestRouteToSeveral(t *testing.T) {
	t.Parallel()
	s, gate, _, in := inbox(t)
	takes := declaring(t, s, "A", listening())
	hears := declaring(t, s, "B", listening())
	on := func(id int64, c Capability) Grant {
		return grant(t, s, id, GrantInput{SourceID: in.SourceID, Chats: []string{"1"}, Capabilities: []Capability{c}})
	}
	a, b := on(takes, EventsCommands), on(hears, EventsMessages)
	got, err := gate.Route(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	want := Routing{Claimed: true, Deliveries: []Delivery{
		{IntegrationID: takes, GrantID: a.ID, Type: "command", Command: "!report", Args: "weekly", By: "owner"},
		{IntegrationID: hears, GrantID: b.ID, Type: "message", By: "owner"},
	}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("routing = %+v", got)
	}
}
