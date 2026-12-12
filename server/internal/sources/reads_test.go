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
