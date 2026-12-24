package sources

import (
	"context"
	"errors"
	"testing"
)

func selected(t *testing.T, s *Store, id int64) []string {
	t.Helper()
	chats, err := s.Chats(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return selectedRefs(chats)
}

func TestAUsernameChangeKeepsTheChatSelection(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	src, _ := s.Create(ctx, New{Name: "Telegram", Kind: KindTelegram})
	if _, err := s.ConnectIdentity(ctx, src.ID, "42", "@old", []byte("x")); err != nil {
		t.Fatal(err)
	}
	s.UpsertChats(ctx, src.ID, []Chat{{Ref: "a", Name: "A", Kind: ChatPerson}, {Ref: "b", Name: "B", Kind: ChatGroup}})
	s.SetFilter(ctx, src.ID, FilterBlock, []string{"a"})

	s.Disconnect(ctx, src.ID)
	got, err := s.ConnectIdentity(ctx, src.ID, "42", "@new", []byte("y"))
	if err != nil {
		t.Fatal(err)
	}
	if got.Account != "@new" || got.FilterMode != FilterBlock {
		t.Fatalf("source %+v", got)
	}
	if refs := selected(t, s, src.ID); len(refs) != 1 || refs[0] != "a" {
		t.Fatalf("the block list must survive a username change: %v", refs)
	}
	if reads, _ := s.Reads(ctx, src.ID, "a"); reads {
		t.Fatal("a blocked chat is read")
	}

	if _, err := s.ConnectIdentity(ctx, src.ID, "42", "+5491100000000", []byte("z")); err != nil {
		t.Fatal(err)
	}
	if refs := selected(t, s, src.ID); len(refs) != 1 || refs[0] != "a" {
		t.Fatalf("dropping the username keeps the block list too: %v", refs)
	}
}

func TestAnotherAccountDoesNotInheritAnEmptyBlockList(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	src, _ := s.Create(ctx, New{Name: "Telegram", Kind: KindTelegram})
	s.ConnectIdentity(ctx, src.ID, "42", "@same", []byte("x"))
	s.UpsertChats(ctx, src.ID, []Chat{{Ref: "a", Name: "A", Kind: ChatPerson}})
	s.SetFilter(ctx, src.ID, FilterBlock, []string{"a"})

	s.Disconnect(ctx, src.ID)
	got, err := s.ConnectIdentity(ctx, src.ID, "43", "@same", []byte("y"))
	if err != nil {
		t.Fatal(err)
	}
	if got.FilterMode != FilterAllow || got.SelectedChats != 0 {
		t.Fatalf("another account must read nothing until the owner picks chats: %+v", got)
	}
	if chats, _ := s.Chats(ctx, src.ID); len(chats) != 0 {
		t.Fatalf("the old account's chats stay: %+v", chats)
	}
	if reads, _ := s.Reads(ctx, src.ID, "a"); reads {
		t.Fatal("a chat the owner had blocked is read")
	}
}

func TestAnotherAccountByNameFallsBackToAllowWhenBlocking(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	src, _ := s.Create(ctx, New{Name: "WhatsApp", Kind: KindWhatsApp})
	s.Connect(ctx, src.ID, "+1", []byte("x"))
	s.UpsertChats(ctx, src.ID, []Chat{{Ref: "a", Name: "A", Kind: ChatPerson}})
	s.SetFilter(ctx, src.ID, FilterBlock, []string{"a"})
	got, err := s.Connect(ctx, src.ID, "+2", []byte("y"))
	if err != nil {
		t.Fatal(err)
	}
	if got.FilterMode != FilterAllow {
		t.Fatalf("source %+v", got)
	}
	if reads, _ := s.Reads(ctx, src.ID, "a"); reads {
		t.Fatal("a chat the owner had blocked is read")
	}
}

func TestAnIdentityCannotBeConnectedTwice(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	a, _ := s.Create(ctx, New{Name: "A", Kind: KindTelegram})
	b, _ := s.Create(ctx, New{Name: "B", Kind: KindTelegram})
	s.ConnectIdentity(ctx, a.ID, "42", "@old", []byte("x"))
	if _, err := s.ConnectIdentity(ctx, b.ID, "42", "@new", []byte("y")); !errors.Is(err, ErrAccountInUse) {
		t.Fatalf("duplicate: %v", err)
	}
}

func TestAnotherAccountLosesTheGrants(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	src, _ := s.Create(ctx, New{Name: "Telegram", Kind: KindTelegram})
	other, _ := s.Create(ctx, New{Name: "WhatsApp", Kind: KindWhatsApp})
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := s.db.ExecContext(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	count := func(query string, args ...any) (n int) {
		t.Helper()
		if err := s.db.QueryRowContext(ctx, query, args...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	for id, name := range map[int]string{1: "A", 2: "B"} {
		exec(`INSERT INTO integrations (id, name, manifest, created_at, updated_at) VALUES (?, ?, '{}', 0, 0)`, id, name)
	}
	grant := func(integration int, source int64) {
		exec(`INSERT INTO integration_grants (integration_id, source_id, all_chats, capabilities) VALUES (?, ?, 1, '[]')`, integration, source)
	}
	connect := func(identity string) {
		t.Helper()
		if _, err := s.ConnectIdentity(ctx, src.ID, identity, "@"+identity, []byte("x")); err != nil {
			t.Fatal(err)
		}
	}
	grants := func(source int64) int {
		return count(`SELECT COUNT(*) FROM integration_grants WHERE source_id = ?`, source)
	}
	logged := func() int {
		return count(`SELECT COUNT(*) FROM integration_log WHERE action = 'grant_removed' AND result = 'ok'
			AND reason = 'another account was connected' AND source_id = ?
			AND (integration_id, integration_name) IN (VALUES (1, 'A'), (2, 'B'))`, src.ID)
	}

	ids := func(source int64) int {
		return count(`SELECT COUNT(*) FROM integration_refs WHERE source_id = ?`, source)
	}

	connect("42")
	grant(1, src.ID)
	grant(2, src.ID)
	grant(1, other.ID)
	for _, source := range []int64{src.ID, other.ID} {
		exec(`INSERT INTO integration_refs (public_id, integration_id, source_id, kind, ref) VALUES ('chat_' || ?1, 1, ?1, 'chat', '1')`, source)
	}

	connect("42")
	s.Disconnect(ctx, src.ID)
	connect("42")
	if grants(src.ID) != 2 || logged() != 0 || ids(src.ID) != 1 {
		t.Fatalf("the same account: %d grants, %d entries, %d ids", grants(src.ID), logged(), ids(src.ID))
	}

	connect("43")
	if grants(src.ID) != 0 || grants(other.ID) != 1 || logged() != 2 {
		t.Fatalf("another account: %d grants, %d elsewhere, %d entries", grants(src.ID), grants(other.ID), logged())
	}
	// The ids the programs were given would say the two accounts are one.
	if ids(src.ID) != 0 || ids(other.ID) != 1 {
		t.Fatalf("another account: %d ids, %d elsewhere", ids(src.ID), ids(other.ID))
	}

	// A disconnect in between does not make the next account any less another one.
	grant(1, src.ID)
	s.Disconnect(ctx, src.ID)
	connect("44")
	if grants(src.ID) != 0 || logged() != 3 {
		t.Fatalf("after a disconnect: %d grants, %d entries", grants(src.ID), logged())
	}
}
