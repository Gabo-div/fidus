package telegram

import (
	"testing"

	"github.com/gotd/td/tg"

	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
)

func TestKnownChatsFromDialogs(t *testing.T) {
	chats := knownChats([]tg.UserClass{
		&tg.User{ID: 10, FirstName: "Ana", LastName: "Pérez"},
		&tg.User{ID: 11, Self: true, FirstName: "Me"},
		&tg.User{ID: 12, Bot: true, FirstName: "Some bot"},
	}, []tg.ChatClass{
		&tg.Chat{ID: 20, Title: "Family"},
		&tg.Channel{ID: 30, Title: "Team", Megagroup: true},
		&tg.Channel{ID: 40, Title: "News", Broadcast: true},
	})
	byRef := map[string]sources.Chat{}
	for _, c := range chats {
		byRef[c.Ref] = c
	}
	if len(byRef) != 4 || byRef["channel:40"].Kind != sources.ChatChannel {
		t.Fatalf("people, groups, supergroups and channels: %+v", chats)
	}
	if byRef["user:10"].Name != "Ana Pérez" || byRef["chat:20"].Kind != sources.ChatGroup || byRef["channel:30"].Name != "Team" {
		t.Fatalf("%+v", byRef)
	}
}
