package sources

import (
	"context"
	"testing"

	"github.com/Gabo-div/n8n-assistant/server/internal/testutil"
)

func TestReadsFollowsTheChatFilter(t *testing.T) {
	conn := testutil.DB(t)
	s := NewStore(conn, testutil.NewClock().Now)
	ctx := context.Background()
	src, _ := s.Create(ctx, New{Name: "WhatsApp", Kind: KindWhatsApp})
	s.UpsertChats(ctx, src.ID, []Chat{{Ref: "a", Name: "A", Kind: ChatPerson}, {Ref: "b", Name: "B", Kind: ChatGroup}})
	check := func(ref string, want bool) {
		t.Helper()
		if got, err := s.Reads(ctx, src.ID, ref); err != nil || got != want {
			t.Fatalf("%s: got %v %v, want %v", ref, got, err, want)
		}
	}
	check("a", true)
	check("new", true)
	s.SetFilter(ctx, src.ID, FilterAllow, []string{"a"})
	check("a", true)
	check("b", false)
	check("new", false)
	s.SetFilter(ctx, src.ID, FilterBlock, []string{"a"})
	check("a", false)
	check("b", true)
	check("new", true)
}

func TestHasChatOnlyForChatsOfThatSource(t *testing.T) {
	s := NewStore(testutil.DB(t), testutil.NewClock().Now)
	ctx := context.Background()
	a, _ := s.Create(ctx, New{Name: "A", Kind: KindWhatsApp})
	b, _ := s.Create(ctx, New{Name: "B", Kind: KindWhatsApp})
	s.UpsertChats(ctx, a.ID, []Chat{{Ref: "x", Name: "X", Kind: ChatPerson}})
	if ok, err := s.HasChat(ctx, a.ID, "x"); err != nil || !ok {
		t.Fatalf("%v %v", ok, err)
	}
	if ok, _ := s.HasChat(ctx, b.ID, "x"); ok {
		t.Fatal("another source does not have it")
	}
}

func TestLinkingAnotherAccountForgetsTheOldChats(t *testing.T) {
	s := NewStore(testutil.DB(t), testutil.NewClock().Now)
	ctx := context.Background()
	src, _ := s.Create(ctx, New{Name: "WhatsApp", Kind: KindWhatsApp})
	s.Connect(ctx, src.ID, "+5491100000000", []byte("x"))
	s.UpsertChats(ctx, src.ID, []Chat{{Ref: "old", Name: "Old friend", Kind: ChatPerson}})
	s.SetFilter(ctx, src.ID, FilterAllow, []string{"old"})

	s.Disconnect(ctx, src.ID)
	s.Connect(ctx, src.ID, "+5491100000000", []byte("x"))
	if chats, _ := s.Chats(ctx, src.ID); len(chats) != 1 || !chats[0].Selected {
		t.Fatalf("the same account keeps its chats and choices: %+v", chats)
	}

	s.Disconnect(ctx, src.ID)
	s.Connect(ctx, src.ID, "+5491199999999", []byte("x"))
	if chats, _ := s.Chats(ctx, src.ID); len(chats) != 0 {
		t.Fatalf("another account starts with no chats: %+v", chats)
	}
	if got, _ := s.Get(ctx, src.ID); got.SelectedChats != 0 {
		t.Fatalf("nothing stays chosen: %+v", got)
	}
}
