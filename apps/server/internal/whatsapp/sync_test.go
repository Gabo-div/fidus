package whatsapp

import (
	"testing"
	"time"

	"go.mau.fi/whatsmeow/proto/waHistorySync"
	"go.mau.fi/whatsmeow/types"
	"google.golang.org/protobuf/proto"

	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
)

func TestSavedContactsKeepTheirNameAndOthersShowTheirNumberFirst(t *testing.T) {
	pn := types.NewJID("5491100000000", types.DefaultUserServer)
	if got := displayName(pn, "Ana Pérez", "Anita"); got != "Ana Pérez" {
		t.Fatalf("saved: %q", got)
	}
	if got := displayName(pn, "", "Anita"); got != "+5491100000000 (Anita)" {
		t.Fatalf("not saved: %q", got)
	}
	if got := displayName(pn, "", ""); got != "+5491100000000" {
		t.Fatalf("no name at all: %q", got)
	}
	lid := types.NewJID("123", types.HiddenUserServer)
	if got := displayName(lid, "", "Anita"); got != "Anita" {
		t.Fatalf("a LID has no number to show: %q", got)
	}
	chats := knownChats(nil, map[types.JID]types.ContactInfo{pn: {Found: true, PushName: "Anita"}})
	if chats[0].Name != "+5491100000000 (Anita)" {
		t.Fatalf("known chats use the same rule: %+v", chats)
	}
}

func TestHistoryGivesEachChatItsLastActivity(t *testing.T) {
	at := time.Date(2026, 12, 10, 18, 0, 0, 0, time.UTC)
	data := &waHistorySync.HistorySync{Conversations: []*waHistorySync.Conversation{
		{ID: proto.String("5491100000000@s.whatsapp.net"), ConversationTimestamp: proto.Uint64(uint64(at.Unix()))},
		{ID: proto.String("120363000@g.us"), Name: proto.String("Team"), LastMsgTimestamp: proto.Uint64(uint64(at.Add(time.Hour).Unix()))},
		{ID: proto.String("status@broadcast"), ConversationTimestamp: proto.Uint64(1)},
		{ID: proto.String("not a jid")},
	}}
	names := func(j types.JID) string { return "name of " + j.User }
	chats := historyChats(data, names)
	if len(chats) != 2 {
		t.Fatalf("chats %+v", chats)
	}
	person, group := chats[0], chats[1]
	if person.Kind != sources.ChatPerson || person.Name != "name of 5491100000000" || !person.LastMessageAt.Equal(at) {
		t.Fatalf("person %+v", person)
	}
	if group.Kind != sources.ChatGroup || group.Name != "Team" || !group.LastMessageAt.Equal(at.Add(time.Hour)) {
		t.Fatalf("group %+v", group)
	}
}

func TestSyncProgressAfterLinking(t *testing.T) {
	start := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	s := newSync(start)
	if syncing, progress := s.state(start); !syncing || progress != 0 {
		t.Fatalf("just linked: %v %d", syncing, progress)
	}
	s.progress(40, start.Add(time.Minute))
	if _, progress := s.state(start.Add(time.Minute)); progress != 40 {
		t.Fatalf("progress %d", progress)
	}
	s.progress(100, start.Add(2*time.Minute))
	if syncing, _ := s.state(start.Add(2 * time.Minute)); syncing {
		t.Fatal("done at 100%")
	}
	stuck := newSync(start)
	if syncing, _ := stuck.state(start.Add(syncGiveUp + time.Second)); syncing {
		t.Fatal("a sync that never reports the end stops counting as syncing")
	}
}
