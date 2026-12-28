package integrations

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"testing"

	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
)

// rows counts what a setup can leave behind: integrations, grants, keys and log entries.
func rows(t *testing.T, db *sql.DB) (n [4]int) {
	t.Helper()
	if err := db.QueryRow(`SELECT (SELECT COUNT(*) FROM integrations), (SELECT COUNT(*) FROM integration_grants),
		(SELECT COUNT(*) FROM integration_keys), (SELECT COUNT(*) FROM integration_log)`).Scan(&n[0], &n[1], &n[2], &n[3]); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestSetup(t *testing.T) {
	t.Parallel()
	s, db, clock := setup(t)
	ctx := context.Background()
	wa := account(t, db, clock, sources.KindWhatsApp, group("team"))
	tg := account(t, db, clock, sources.KindTelegram, group("home"))
	onWA := GrantInput{SourceID: wa, Chats: []string{"team"}, Capabilities: []Capability{EventsCommands, SendReply}}
	onTG := GrantInput{SourceID: tg, AllChats: true, Capabilities: []Capability{SendStart}}
	unknownChat := onTG
	unknownChat.AllChats, unknownChat.Chats = false, []string{"nobody"}
	helper := Setup{Name: "Helper", Manifest: all(), Grants: []GrantInput{onWA, onTG}}

	refused := func(name string, in Setup, code Code, is func(error) bool) {
		t.Helper()
		before := rows(t, db)
		i, key, err := s.Setup(ctx, in, code)
		if !is(err) || key != "" || i.ID != 0 {
			t.Fatalf("%s, code %v: err = %v", name, code, err)
		}
		if got := rows(t, db); got != before {
			t.Fatalf("%s, code %v: stored %v, had %v", name, code, got, before)
		}
	}
	grantError := func(err error) bool { var e GrantError; return errors.As(err, &e) }
	needsCode := func(err error) bool { return errors.Is(err, ErrNeedsCode) }

	refused("no code", helper, NoCode, needsCode)
	for _, code := range []Code{NoCode, WithCode} {
		refused("an unknown chat", Setup{Name: "Helper", Manifest: all(), Grants: []GrantInput{onWA, unknownChat}}, code, grantError)
		refused("one account twice", Setup{Name: "Helper", Manifest: all(), Grants: []GrantInput{onTG, onTG}}, code, grantError)
	}

	i, key, err := s.Setup(ctx, helper, WithCode)
	if err != nil {
		t.Fatal(err)
	}
	if i.Name != "Helper" || !i.Manifest.Same(all()) || len(grants(t, s, i.ID)) != 2 {
		t.Fatalf("integration = %+v", i)
	}
	if got, err := s.VerifyKey(ctx, key); err != nil || got.ID != i.ID {
		t.Fatalf("VerifyKey = %+v, %v", got, err)
	}
	if got, want := actions(t, s, &i.ID), []string{"key_issued Helper", "granted Helper", "granted Helper", "created Helper"}; !slices.Equal(got, want) {
		t.Fatalf("log = %v", got)
	}

	clash := func(err error) bool {
		var e ClashError
		return errors.As(err, &e) && e == ClashError{Command: "!report", Integration: "Helper"}
	}
	for _, code := range []Code{NoCode, WithCode} {
		refused("a command clash", Setup{Name: "Other", Manifest: all(), Grants: []GrantInput{onWA}}, code, clash)
	}

	bare, key, err := s.Setup(ctx, Setup{Name: "Bare", Manifest: all()}, WithCode)
	if err != nil || key == "" || len(grants(t, s, bare.ID)) != 0 {
		t.Fatalf("without grants: %+v, %v", bare, err)
	}
}
