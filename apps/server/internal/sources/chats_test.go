package sources

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestNewSourcesReadEverythingAndStartDisconnected(t *testing.T) {
	s, _ := newStore(t)
	src, err := s.Create(context.Background(), New{Name: "WhatsApp", Kind: KindWhatsApp})
	if err != nil {
		t.Fatal(err)
	}
	if src.FilterMode != FilterAll || src.Status != StatusDisconnected || src.LastReadAt != nil || src.SelectedChats != 0 {
		t.Fatalf("got %+v", src)
	}
}

func TestChatFilterKeepsOnlyKnownChats(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	src, _ := s.Create(ctx, New{Name: "WhatsApp", Kind: KindWhatsApp})
	seen := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	if err := s.UpsertChats(ctx, src.ID, []Chat{
		{Ref: "mama@s.whatsapp.net", Name: "Mamá", Kind: ChatPerson, LastMessageAt: &seen},
		{Ref: "team@g.us", Name: "Equipo", Kind: ChatGroup},
		{Ref: "family@g.us", Name: "Familia", Kind: ChatGroup},
	}); err != nil {
		t.Fatal(err)
	}

	got, err := s.SetFilter(ctx, src.ID, FilterAllow, []string{"mama@s.whatsapp.net", "team@g.us"})
	if err != nil {
		t.Fatal(err)
	}
	if got.FilterMode != FilterAllow || got.SelectedChats != 2 {
		t.Fatalf("source %+v", got)
	}
	chats, err := s.Chats(ctx, src.ID)
	if err != nil || len(chats) != 3 {
		t.Fatalf("chats %+v err %v", chats, err)
	}
	if chats[0].Name != "Mamá" || !chats[0].Selected || chats[0].LastMessageAt == nil {
		t.Fatalf("most recent first: %+v", chats[0])
	}

	if _, err := s.SetFilter(ctx, src.ID, FilterBlock, []string{"nobody@g.us"}); !errors.Is(err, ErrUnknownChat) {
		t.Fatalf("unknown chat: %v", err)
	}
	if got, _ := s.Get(ctx, src.ID); got.FilterMode != FilterAllow || got.SelectedChats != 2 {
		t.Fatalf("a rejected filter must not change anything: %+v", got)
	}

	if err := s.UpsertChats(ctx, src.ID, []Chat{{Ref: "team@g.us", Name: "Equipo Proyecto Web", Kind: ChatGroup}}); err != nil {
		t.Fatal(err)
	}
	chats, _ = s.Chats(ctx, src.ID)
	for _, c := range chats {
		if c.Ref == "team@g.us" && (c.Name != "Equipo Proyecto Web" || !c.Selected) {
			t.Fatalf("renaming a chat keeps its selection: %+v", c)
		}
	}

	if _, err := s.SetFilter(ctx, 999, FilterAll, nil); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing source: %v", err)
	}
	if _, err := s.Chats(ctx, 999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing source chats: %v", err)
	}
}

func TestAllowChatLetsOneChatThroughWhateverTheMode(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	src, _ := s.Create(ctx, New{Name: "WA", Kind: KindWhatsApp})
	s.UpsertChats(ctx, src.ID, []Chat{{Ref: "a", Name: "Laura", Kind: ChatPerson}, {Ref: "b", Name: "Team", Kind: ChatGroup}})

	s.SetFilter(ctx, src.ID, FilterAllow, nil)
	if err := s.AllowChat(ctx, src.ID, "a"); err != nil {
		t.Fatal(err)
	}
	chats, _ := s.Chats(ctx, src.ID)
	if sel := selectedRefs(chats); len(sel) != 1 || sel[0] != "a" {
		t.Fatalf("allow mode selects it: %v", sel)
	}

	s.SetFilter(ctx, src.ID, FilterBlock, []string{"b"})
	s.AllowChat(ctx, src.ID, "b")
	chats, _ = s.Chats(ctx, src.ID)
	if sel := selectedRefs(chats); len(sel) != 0 {
		t.Fatalf("block mode unblocks it: %v", sel)
	}
	if err := s.AllowChat(ctx, src.ID, "zzz"); !errors.Is(err, ErrUnknownChat) {
		t.Fatalf("unknown chat: %v", err)
	}
}

func selectedRefs(chats []Chat) []string {
	var out []string
	for _, c := range chats {
		if c.Selected {
			out = append(out, c.Ref)
		}
	}
	return out
}
