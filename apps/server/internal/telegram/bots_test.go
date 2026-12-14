package telegram

import (
	"testing"

	"github.com/gotd/td/tg"
)

func TestChatsWithBotsAreNotRead(t *testing.T) {
	e := entities()
	e.Users[12] = &tg.User{ID: 12, Bot: true, FirstName: "Fidus", Username: "fidus_bot"}
	if m, ok := toMessage(e, message(&tg.PeerUser{UserID: 12}, nil, false, "New proposal: pay the rent")); ok {
		t.Fatalf("a bot's message is dropped: %+v", m)
	}
	if m, ok := toMessage(e, message(&tg.PeerUser{UserID: 12}, nil, true, "/status")); ok {
		t.Fatalf("the owner's message to a bot is dropped: %+v", m)
	}
	if _, ok := toMessage(e, message(&tg.PeerUser{UserID: 10}, nil, false, "hi")); !ok {
		t.Fatal("a person's chat is still read")
	}
}
