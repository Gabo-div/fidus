package whatsapp

import (
	"testing"

	"go.mau.fi/whatsmeow/types"

	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
)

func TestKnownChatsFromGroupsAndContacts(t *testing.T) {
	group := types.NewJID("1203630000", types.GroupServer)
	ana := types.NewJID("5491100000000", types.DefaultUserServer)
	nameless := types.NewJID("5491100000001", types.DefaultUserServer)
	lid := types.NewJID("123456789", types.HiddenUserServer)
	chats := knownChats([]*types.GroupInfo{{JID: group, GroupName: types.GroupName{Name: "Team"}}}, map[types.JID]types.ContactInfo{
		ana:      {Found: true, FullName: "Ana Pérez"},
		nameless: {Found: true},
		lid:      {Found: true, PushName: "Hidden"},
	})
	byRef := map[string]sources.Chat{}
	for _, c := range chats {
		byRef[c.Ref] = c
	}
	if c := byRef[group.String()]; c.Name != "Team" || c.Kind != sources.ChatGroup {
		t.Fatalf("group %+v", c)
	}
	if c := byRef[ana.String()]; c.Name != "Ana Pérez" || c.Kind != sources.ChatPerson {
		t.Fatalf("contact %+v", c)
	}
	if c := byRef[nameless.String()]; c.Name != "+5491100000001" {
		t.Fatalf("a contact without a name shows its number: %+v", c)
	}
	if _, ok := byRef[lid.String()]; ok {
		t.Fatal("LID entries duplicate phone contacts and are left out")
	}
}
