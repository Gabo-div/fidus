package integrations

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"testing"

	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
	"github.com/Gabo-div/n8n-assistant/server/internal/testutil"
)

func account(t *testing.T, db *sql.DB, clock *testutil.Clock, kind sources.Kind, chats ...sources.Chat) int64 {
	t.Helper()
	ctx := context.Background()
	store := sources.NewStore(db, clock.Now)
	src, err := store.Create(ctx, sources.New{Name: string(kind), Kind: kind})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.UpsertChats(ctx, src.ID, chats); err != nil {
		t.Fatal(err)
	}
	return src.ID
}

func person(ref string) sources.Chat { return sources.Chat{Ref: ref, Kind: sources.ChatPerson} }
func group(ref string) sources.Chat  { return sources.Chat{Ref: ref, Kind: sources.ChatGroup} }

func declaring(t *testing.T, s *Store, name string, m Manifest) int64 {
	t.Helper()
	i, err := s.Create(context.Background(), name, m)
	if err != nil {
		t.Fatal(err)
	}
	return i.ID
}

func grant(t *testing.T, s *Store, id int64, in GrantInput) Grant {
	t.Helper()
	g, err := s.SetGrant(context.Background(), id, in, WithCode)
	if err != nil {
		t.Fatal(err)
	}
	return g
}

func grants(t *testing.T, s *Store, id int64) []Grant {
	t.Helper()
	list, err := s.Grants(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return list
}

// all asks for every capability but history.read, which is left to be asked for in vain.
func all() Manifest {
	return Manifest{
		Commands: []Command{{Name: "!report"}},
		Capabilities: []Capability{
			EventsCommands, EventsMine, MediaRead, SendReply, SendStart, SendMedia, React,
		},
	}
}

func TestSetGrantRefuses(t *testing.T) {
	t.Parallel()
	s, db, clock := setup(t)
	ctx := context.Background()
	chats := []sources.Chat{group("team"), person("ana")}
	many := []string{}
	for n := range 201 {
		many = append(many, strconv.Itoa(n))
		chats = append(chats, group(strconv.Itoa(n)))
	}
	wa := account(t, db, clock, sources.KindWhatsApp, chats...)
	account(t, db, clock, sources.KindTelegram, group("elsewhere"), person("bo"))
	gmail := account(t, db, clock, sources.KindGmail, group("team"))
	id := declaring(t, s, "Helper", all())
	valid := func() GrantInput {
		return GrantInput{SourceID: wa, Chats: []string{"team"}, Capabilities: []Capability{EventsCommands, SendReply}}
	}
	caps := func(c ...Capability) func(*GrantInput) {
		return func(in *GrantInput) { in.Capabilities = c }
	}
	from := func(who CommandsFrom, people ...string) func(*GrantInput) {
		return func(in *GrantInput) { in.CommandsFrom, in.People = who, people }
	}

	for name, spoil := range map[string]func(*GrantInput){
		"a Gmail source":                   func(in *GrantInput) { in.SourceID = gmail },
		"an unknown source":                func(in *GrantInput) { in.SourceID = 999 },
		"a chat of another source":         func(in *GrantInput) { in.Chats = []string{"team", "elsewhere"} },
		"no chats":                         func(in *GrantInput) { in.Chats = nil },
		"chats and all chats":              func(in *GrantInput) { in.AllChats = true },
		"201 chats":                        func(in *GrantInput) { in.Chats = many },
		"a capability not asked for":       caps(EventsCommands, HistoryRead),
		"files without replying":           caps(EventsCommands, SendMedia),
		"replying without events":          caps(SendReply),
		"reacting without events":          caps(React),
		"reading files without events":     caps(MediaRead),
		"no capabilities":                  caps(),
		"people with nobody chosen":        from(FromPeople),
		"the owner and people":             from(FromOwner, "ana"),
		"anyone and people":                from(FromAnyone, "ana"),
		"an unknown kind of commander":     from("friends"),
		"a person who is a group":          from(FromPeople, "team"),
		"a person of another source":       from(FromPeople, "bo"),
		"a person the source does not see": from(FromPeople, "nobody"),
	} {
		in := valid()
		spoil(&in)
		var refused GrantError
		if _, err := s.SetGrant(ctx, id, in, WithCode); !errors.As(err, &refused) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	if got := grants(t, s, id); len(got) != 0 {
		t.Fatalf("stored after refusals: %+v", got)
	}

	// Next to each refusal, what it differs from.
	for name, adjust := range map[string]func(*GrantInput){
		"as it is":                     func(*GrantInput) {},
		"200 chats":                    func(in *GrantInput) { in.Chats = many[:200] },
		"all chats":                    func(in *GrantInput) { in.AllChats, in.Chats = true, nil },
		"files when starting":          caps(SendStart, SendMedia),
		"reading files with events":    caps(EventsMine, MediaRead, React),
		"chosen people":                from(FromPeople, "ana"),
		"anyone":                       from(FromAnyone),
		"starting without any events":  caps(SendStart),
		"a repeated chat is still one": func(in *GrantInput) { in.Chats = append(many[:200:200], many[0]) },
	} {
		in := valid()
		adjust(&in)
		if _, err := s.SetGrant(ctx, id, in, WithCode); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := s.SetGrant(ctx, 999, valid(), WithCode); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown integration: err = %v", err)
	}
}

func TestAskFirstDefaultsToOn(t *testing.T) {
	t.Parallel()
	s, db, clock := setup(t)
	wa := account(t, db, clock, sources.KindWhatsApp, group("team"))
	id := declaring(t, s, "Helper", all())
	no, yes := false, true
	for _, c := range []struct {
		in   *bool
		want bool
	}{{nil, true}, {&no, false}, {&yes, true}} {
		g := grant(t, s, id, GrantInput{SourceID: wa, AllChats: true, Capabilities: []Capability{SendStart}, AskFirst: c.in})
		if g.AskFirst != c.want || grants(t, s, id)[0].AskFirst != c.want {
			t.Fatalf("ask first = %v, want %v", g.AskFirst, c.want)
		}
	}
}

func TestSetGrantReplaces(t *testing.T) {
	t.Parallel()
	s, db, clock := setup(t)
	ctx := context.Background()
	wa := account(t, db, clock, sources.KindWhatsApp, group("team"), group("home"), person("bo"), person("ana"))
	tg := account(t, db, clock, sources.KindTelegram, group("team"))
	id := declaring(t, s, "Helper", all())
	grant(t, s, id, GrantInput{
		SourceID: wa, Chats: []string{"team"}, Capabilities: []Capability{EventsCommands},
		CommandsFrom: FromPeople, People: []string{"ana"},
	})
	other := grant(t, s, id, GrantInput{SourceID: tg, AllChats: true, Capabilities: []Capability{SendStart}})

	set := grant(t, s, id, GrantInput{
		SourceID: wa, Chats: []string{"home", "bo", "home"}, Capabilities: []Capability{SendReply, EventsMine, SendReply},
		CommandsFrom: FromPeople, People: []string{"bo", "ana", "bo"},
	})
	want := Grant{
		ID: set.ID, IntegrationID: id, SourceID: wa, Chats: []string{"bo", "home"},
		Capabilities: []Capability{EventsMine, SendReply},
		CommandsFrom: FromPeople, People: []string{"ana", "bo"}, AskFirst: true,
	}
	if !reflect.DeepEqual(set, want) {
		t.Fatalf("returned = %+v", set)
	}
	if got := grants(t, s, id); !reflect.DeepEqual(got, []Grant{want, other}) {
		t.Fatalf("grants = %+v", got)
	}
	if !set.Covers("home") || set.Covers("team") || !other.Covers("anything") {
		t.Fatal("Covers does not follow the chats")
	}
	if !set.Has(SendReply) || set.Has(SendStart) {
		t.Fatal("Has does not follow the capabilities")
	}
	// Left empty, only the owner may command.
	if other.CommandsFrom != FromOwner {
		t.Fatalf("commands from = %q", other.CommandsFrom)
	}

	if err := s.RemoveGrant(ctx, id, wa); err != nil {
		t.Fatal(err)
	}
	if err := s.RemoveGrant(ctx, id, wa); !errors.Is(err, ErrNotFound) {
		t.Fatalf("removing twice: err = %v", err)
	}
	if got := grants(t, s, id); !reflect.DeepEqual(got, []Grant{other}) {
		t.Fatalf("after removal: %+v", got)
	}
	entries, err := s.Log(ctx, &id, 50)
	if err != nil {
		t.Fatal(err)
	}
	logged := []string{}
	for _, e := range entries {
		if e.SourceID != nil {
			logged = append(logged, fmt.Sprintf("%s %d", e.Action, *e.SourceID))
		}
	}
	on := func(action string, source int64) string { return fmt.Sprintf("%s %d", action, source) }
	if want := []string{on("grant_removed", wa), on("granted", wa), on("granted", tg), on("granted", wa)}; !slices.Equal(logged, want) {
		t.Fatalf("log = %v", logged)
	}
}

func TestCommandClash(t *testing.T) {
	t.Parallel()
	s, db, clock := setup(t)
	ctx := context.Background()
	wa := account(t, db, clock, sources.KindWhatsApp, group("1"), group("2"))
	tg := account(t, db, clock, sources.KindTelegram, group("1"))
	both := report()
	both.Capabilities = append(both.Capabilities, EventsMine)
	a := declaring(t, s, "A", both)
	b := declaring(t, s, "B", both)
	on := func(source int64, chats ...string) GrantInput {
		return GrantInput{SourceID: source, Chats: chats, AllChats: len(chats) == 0, Capabilities: []Capability{EventsCommands, SendReply}}
	}
	clashes := func(err error, with string) {
		t.Helper()
		var clash ClashError
		if !errors.As(err, &clash) || clash != (ClashError{Command: "!report", Integration: with}) {
			t.Fatalf("err = %v", err)
		}
	}
	try := func(id int64, in GrantInput) error {
		_, err := s.SetGrant(ctx, id, in, WithCode)
		return err
	}
	// Every chat includes the one B wants.
	grant(t, s, a, on(wa))
	clashes(try(b, on(wa, "2")), "A")
	grant(t, s, a, on(wa, "1"))

	clashes(try(b, on(wa, "1")), "A")
	clashes(try(b, on(wa)), "A")
	grant(t, s, b, on(wa, "2"))
	clashes(try(b, on(wa, "2", "1")), "A")
	if got := grants(t, s, b); len(got) != 1 || !slices.Equal(got[0].Chats, []string{"2"}) {
		t.Fatalf("a refused grant changed what was there: %+v", got)
	}
	clashes(try(a, on(wa)), "B")
	grant(t, s, b, on(tg, "1"))
	quiet := on(wa, "1")
	quiet.Capabilities = []Capability{EventsMine, SendReply}
	grant(t, s, b, quiet)

	if err := s.Pause(ctx, a, ""); err != nil {
		t.Fatal(err)
	}
	clashes(try(b, on(wa, "1")), "A")

	// A grant without the capability claims nothing, whatever its manifest lists.
	grant(t, s, a, GrantInput{SourceID: wa, Chats: []string{"1"}, Capabilities: []Capability{EventsMine}})
	grant(t, s, b, on(wa, "1"))
	grant(t, s, a, on(wa, "2"))

	// Only what the owner approved counts, so a command that is merely asked for claims nothing.
	other := both
	other.Commands = []Command{{Name: "!other"}}
	if err := s.Declare(ctx, a, other); err != nil {
		t.Fatal(err)
	}
	if err := s.Declare(ctx, b, other); err != nil {
		t.Fatal(err)
	}
	if err := s.ApprovePending(ctx, b, other, WithCode); err != nil {
		t.Fatal(err)
	}
	grant(t, s, b, on(wa, "2"))

	if err := s.Declare(ctx, b, both); err != nil {
		t.Fatal(err)
	}
	if err := s.ApprovePending(ctx, b, other, WithCode); !errors.Is(err, ErrChanged) {
		t.Fatalf("approving what is no longer asked: err = %v", err)
	}
	before := actions(t, s, &b)
	clashes(s.ApprovePending(ctx, b, both, WithCode), "A")
	after := get(t, s, b)
	if after.Pending == nil || !after.Pending.Same(both) || !after.Manifest.Same(other) {
		t.Fatalf("after a refused approval: %+v", after)
	}
	if got := actions(t, s, &b); !slices.Equal(got, before) {
		t.Fatalf("a refused approval was logged: %v", got)
	}
}

func TestWidens(t *testing.T) {
	yes, no := true, false
	old := func() *Grant {
		return &Grant{
			SourceID: 1, Chats: []string{"1", "2"}, Capabilities: []Capability{EventsCommands, SendReply},
			CommandsFrom: FromPeople, People: []string{"ana", "bo"}, AskFirst: true,
		}
	}
	same := func() GrantInput {
		return GrantInput{
			SourceID: 1, Chats: []string{"2", "1"}, Capabilities: []Capability{SendReply, EventsCommands},
			CommandsFrom: FromPeople, People: []string{"bo", "ana"},
		}
	}
	for _, c := range []struct {
		name string
		old  func(*Grant)
		next func(*GrantInput)
		want bool
	}{
		{name: "nothing changed"},
		{name: "a new chat", next: func(in *GrantInput) { in.Chats = []string{"1", "3"} }, want: true},
		{name: "a chat removed", next: func(in *GrantInput) { in.Chats = []string{"1"} }},
		{name: "all chats", next: func(in *GrantInput) { in.AllChats, in.Chats = true, nil }, want: true},
		{name: "all chats kept", old: func(g *Grant) { g.AllChats, g.Chats = true, nil },
			next: func(in *GrantInput) { in.AllChats, in.Chats = true, nil }},
		{name: "all chats turned off", old: func(g *Grant) { g.AllChats, g.Chats = true, nil }},
		{name: "another source", next: func(in *GrantInput) { in.SourceID = 2 }, want: true},
		{name: "a new capability", next: func(in *GrantInput) { in.Capabilities = append(in.Capabilities, React) }, want: true},
		{name: "a capability removed", next: func(in *GrantInput) { in.Capabilities = []Capability{EventsCommands} }},
		{name: "owner to people", old: func(g *Grant) { g.CommandsFrom, g.People = FromOwner, nil },
			next: func(in *GrantInput) { in.People = []string{"ana"} }, want: true},
		{name: "people to anyone", next: func(in *GrantInput) { in.CommandsFrom, in.People = FromAnyone, nil }, want: true},
		{name: "anyone to people", old: func(g *Grant) { g.CommandsFrom, g.People = FromAnyone, nil }},
		{name: "people to owner", next: func(in *GrantInput) { in.CommandsFrom, in.People = FromOwner, nil }},
		{name: "owner left empty", old: func(g *Grant) { g.CommandsFrom, g.People = FromOwner, nil },
			next: func(in *GrantInput) { in.CommandsFrom, in.People = "", nil }},
		{name: "a new person", next: func(in *GrantInput) { in.People = []string{"ana", "cy"} }, want: true},
		{name: "a person removed", next: func(in *GrantInput) { in.People = []string{"ana"} }},
		{name: "asking turned off", next: func(in *GrantInput) { in.AskFirst = &no }, want: true},
		{name: "asking kept on", next: func(in *GrantInput) { in.AskFirst = &yes }},
		{name: "asking kept off", old: func(g *Grant) { g.AskFirst = false },
			next: func(in *GrantInput) { in.AskFirst = &no }},
		{name: "asking turned back on", old: func(g *Grant) { g.AskFirst = false }},
	} {
		before, next := old(), same()
		if c.old != nil {
			c.old(before)
		}
		if c.next != nil {
			c.next(&next)
		}
		if got := Widens(before, next); got != c.want {
			t.Errorf("%s: widens = %v", c.name, got)
		}
	}
	if !Widens(nil, same()) {
		t.Error("a first grant does not widen")
	}
}

func TestDeletingTheSourceRemovesItsGrants(t *testing.T) {
	t.Parallel()
	s, db, clock := setup(t)
	ctx := context.Background()
	chats := []sources.Chat{group("team"), person("ana")}
	wa := account(t, db, clock, sources.KindWhatsApp, chats...)
	tg := account(t, db, clock, sources.KindTelegram, chats...)
	id := declaring(t, s, "Helper", all())
	for _, source := range []int64{wa, tg} {
		grant(t, s, id, GrantInput{
			SourceID: source, Chats: []string{"team"}, Capabilities: []Capability{EventsCommands},
			CommandsFrom: FromPeople, People: []string{"ana"},
		})
	}
	if err := sources.NewStore(db, clock.Now).Delete(ctx, wa); err != nil {
		t.Fatal(err)
	}
	if got := grants(t, s, id); len(got) != 1 || got[0].SourceID != tg {
		t.Fatalf("grants = %+v", got)
	}
	var logged int
	if err := db.QueryRow(`SELECT COUNT(*) FROM integration_log WHERE action = 'grant_removed' AND result = 'ok'
		AND reason = 'the source was deleted' AND integration_id = ?`, id).Scan(&logged); err != nil || logged != 1 {
		t.Fatalf("%d entries, err = %v", logged, err)
	}
	for _, table := range []string{"integration_grant_chats", "integration_grant_people"} {
		var rows int
		if err := db.QueryRow(`SELECT COUNT(*) FROM ` + table).Scan(&rows); err != nil {
			t.Fatal(err)
		}
		if rows != 1 {
			t.Errorf("%s has %d rows", table, rows)
		}
	}
}

func TestWideningNeedsACode(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	yes, no := true, false
	base := func(source int64) GrantInput {
		return GrantInput{SourceID: source, Chats: []string{"1", "2"}, Capabilities: []Capability{EventsCommands, SendReply}}
	}
	needsCode := func(err error) bool { return errors.Is(err, ErrNeedsCode) }
	for _, c := range []struct {
		name  string
		first bool // no grant yet
		old   func(*GrantInput)
		next  func(*GrantInput)
		// want is nil for what is stored without a code.
		want func(error) bool
	}{
		{name: "a first grant", first: true, want: needsCode},
		{name: "a new chat", next: func(in *GrantInput) { in.Chats = []string{"1", "2", "3"} }, want: needsCode},
		{name: "a new capability", next: func(in *GrantInput) { in.Capabilities = append(in.Capabilities, React) }, want: needsCode},
		{name: "ask first turned off", next: func(in *GrantInput) { in.AskFirst = &no }, want: needsCode},
		{name: "fewer chats", next: func(in *GrantInput) { in.Chats = []string{"1"} }},
		{name: "the same grant again"},
		{name: "ask first turned on", old: func(in *GrantInput) { in.AskFirst = &no },
			next: func(in *GrantInput) { in.AskFirst = &yes }},
		{name: "an unknown chat", next: func(in *GrantInput) { in.Chats = []string{"nobody"} },
			want: func(err error) bool { var e GrantError; return errors.As(err, &e) }},
		{name: "a chat where another answers the command", next: func(in *GrantInput) { in.Chats = []string{"1", "taken"} },
			want: func(err error) bool { var e ClashError; return errors.As(err, &e) }},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			s, db, clock := setup(t)
			wa := account(t, db, clock, sources.KindWhatsApp, group("1"), group("2"), group("3"), group("taken"))
			other := declaring(t, s, "Other", all())
			grant(t, s, other, GrantInput{SourceID: wa, Chats: []string{"taken"}, Capabilities: []Capability{EventsCommands}})
			id := declaring(t, s, "Helper", all())
			if !c.first {
				old := base(wa)
				if c.old != nil {
					c.old(&old)
				}
				grant(t, s, id, old)
			}
			next := base(wa)
			if c.next != nil {
				c.next(&next)
			}
			before, logged := grants(t, s, id), actions(t, s, &id)
			g, err := s.SetGrant(ctx, id, next, NoCode)
			if c.want == nil {
				if err != nil {
					t.Fatal(err)
				}
				if got := grants(t, s, id); !reflect.DeepEqual(got, []Grant{g}) {
					t.Fatalf("grants = %+v, want %+v", got, g)
				}
				return
			}
			if !c.want(err) {
				t.Fatalf("err = %v", err)
			}
			if got := grants(t, s, id); !reflect.DeepEqual(got, before) {
				t.Fatalf("a refused grant was stored: %+v", got)
			}
			if got := actions(t, s, &id); !slices.Equal(got, logged) {
				t.Fatalf("a refused grant was logged: %v", got)
			}
			if !errors.Is(err, ErrNeedsCode) {
				return
			}
			g = grant(t, s, id, next)
			if got := grants(t, s, id); !reflect.DeepEqual(got, []Grant{g}) {
				t.Fatalf("with a code: %+v", got)
			}
		})
	}
}

// What one tab narrowed, another cannot save back without a code.
func TestStaleWideningNeedsACode(t *testing.T) {
	t.Parallel()
	s, db, clock := setup(t)
	ctx := context.Background()
	wa := account(t, db, clock, sources.KindWhatsApp, group("1"), group("2"))
	id := declaring(t, s, "Helper", all())
	stale := GrantInput{SourceID: wa, Chats: []string{"1", "2"}, Capabilities: []Capability{SendStart}}
	grant(t, s, id, stale)
	narrow := stale
	narrow.Chats = []string{"1"}
	if _, err := s.SetGrant(ctx, id, narrow, NoCode); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetGrant(ctx, id, stale, NoCode); !errors.Is(err, ErrNeedsCode) {
		t.Fatalf("err = %v", err)
	}
	if got := grants(t, s, id); !slices.Equal(got[0].Chats, []string{"1"}) {
		t.Fatalf("chats = %v", got[0].Chats)
	}
}
