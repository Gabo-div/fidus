package sources

import (
	"context"
	"testing"
)

func TestAChatNameThatCouldNotBeResolvedKeepsTheStoredOne(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	src, _ := s.Create(ctx, New{Name: "Slack", Kind: KindSlack})
	if err := s.UpsertChats(ctx, src.ID, []Chat{{Ref: "D1", Name: "Ana Ruiz", Kind: ChatPerson}}); err != nil {
		t.Fatal(err)
	}
	if err := s.UpsertChats(ctx, src.ID, []Chat{{Ref: "D1", Kind: ChatPerson}, {Ref: "D2", Kind: ChatPerson}}); err != nil {
		t.Fatal(err)
	}
	names := map[string]string{}
	chats, _ := s.Chats(ctx, src.ID)
	for _, c := range chats {
		names[c.Ref] = c.Name
	}
	if names["D1"] != "Ana Ruiz" {
		t.Fatalf("an unresolved name replaced the stored one: %q", names["D1"])
	}
	if names["D2"] != "D2" {
		t.Fatalf("a new chat without a name must show its ref: %q", names["D2"])
	}

	s.UpsertChats(ctx, src.ID, []Chat{{Ref: "D1", Name: "Ana R.", Kind: ChatPerson}, {Ref: "D2", Name: "Bob Lee", Kind: ChatPerson}})
	chats, _ = s.Chats(ctx, src.ID)
	for _, c := range chats {
		names[c.Ref] = c.Name
	}
	if names["D1"] != "Ana R." || names["D2"] != "Bob Lee" {
		t.Fatalf("a resolved name must replace the stored one: %v", names)
	}
}
