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
	if len(byRef) != 5 || byRef["channel:40"].Kind != sources.ChatChannel {
		t.Fatalf("people, groups, supergroups and channels: %+v", chats)
	}
	if own := byRef["user:11"]; own.Name != "Saved messages" || own.Kind != sources.ChatPerson {
		t.Fatalf("the chat with oneself: %+v", own)
	}
	if byRef["user:10"].Name != "Ana Pérez" || byRef["chat:20"].Kind != sources.ChatGroup || byRef["channel:30"].Name != "Team" {
		t.Fatalf("%+v", byRef)
	}
}

func TestPhotoLocationsForPeopleGroupsAndChannels(t *testing.T) {
	locs := photoLocations([]tg.UserClass{
		&tg.User{ID: 10, AccessHash: 99, Photo: &tg.UserProfilePhoto{PhotoID: 5}},
		&tg.User{ID: 11},
	}, []tg.ChatClass{
		&tg.Chat{ID: 20, Photo: &tg.ChatPhoto{PhotoID: 6}},
		&tg.Channel{ID: 40, AccessHash: 77, Broadcast: true, Photo: &tg.ChatPhoto{PhotoID: 7}},
	})
	user, ok := locs["user:10"].(*tg.InputPeerPhotoFileLocation)
	if !ok || user.PhotoID != 5 || user.Peer.(*tg.InputPeerUser).AccessHash != 99 {
		t.Fatalf("user %+v", locs["user:10"])
	}
	if _, ok := locs["user:11"]; ok {
		t.Fatal("no photo, no location")
	}
	if c, ok := locs["chat:20"].(*tg.InputPeerPhotoFileLocation); !ok || c.PhotoID != 6 {
		t.Fatalf("chat %+v", locs["chat:20"])
	}
	if c, ok := locs["channel:40"].(*tg.InputPeerPhotoFileLocation); !ok || c.Peer.(*tg.InputPeerChannel).AccessHash != 77 {
		t.Fatalf("channel %+v", locs["channel:40"])
	}
}

func TestDialogsGiveEachChatItsLastMessageTime(t *testing.T) {
	dates := dialogDates([]tg.DialogClass{
		&tg.Dialog{Peer: &tg.PeerUser{UserID: 10}, TopMessage: 5},
		&tg.Dialog{Peer: &tg.PeerChannel{ChannelID: 40}, TopMessage: 9},
		&tg.Dialog{Peer: &tg.PeerChat{ChatID: 20}, TopMessage: 3},
	}, []tg.MessageClass{
		&tg.Message{ID: 5, PeerID: &tg.PeerUser{UserID: 10}, Date: 1797000000},
		&tg.Message{ID: 9, PeerID: &tg.PeerChannel{ChannelID: 40}, Date: 1797000600},
		&tg.Message{ID: 5, PeerID: &tg.PeerChat{ChatID: 20}, Date: 1},
	})
	if got := dates["user:10"]; got.Unix() != 1797000000 {
		t.Fatalf("user %v", got)
	}
	if got := dates["channel:40"]; got.Unix() != 1797000600 {
		t.Fatalf("channel %v", got)
	}
	if _, ok := dates["chat:20"]; ok {
		t.Fatal("a message of another chat with the same id is not used")
	}
}

func TestPeopleOutsideTheContactsShowTheirNumberFirst(t *testing.T) {
	chats := knownChats([]tg.UserClass{
		&tg.User{ID: 10, FirstName: "Ana", Phone: "5491100000000", Contact: true},
		&tg.User{ID: 11, FirstName: "Luis", Phone: "5491100000001"},
		&tg.User{ID: 12, FirstName: "Hidden"},
	}, nil)
	names := map[string]string{}
	for _, c := range chats {
		names[c.Ref] = c.Name
	}
	if names["user:10"] != "Ana" || names["user:11"] != "+5491100000001 (Luis)" || names["user:12"] != "Hidden" {
		t.Fatalf("names %v", names)
	}
}
