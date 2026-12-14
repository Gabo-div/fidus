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
