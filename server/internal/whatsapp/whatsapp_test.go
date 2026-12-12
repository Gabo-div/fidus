package whatsapp

import (
	"errors"
	"testing"
	"time"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"

	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
	"github.com/Gabo-div/n8n-assistant/server/internal/tasks"
)

var sent = time.Date(2026, 12, 11, 9, 30, 0, 0, time.UTC)

func event(chat types.JID, fromMe bool, m *waE2E.Message) *events.Message {
	return &events.Message{
		Info: types.MessageInfo{
			MessageSource: types.MessageSource{Chat: chat, Sender: types.NewJID("5491100000000", types.DefaultUserServer), IsFromMe: fromMe, IsGroup: chat.Server == types.GroupServer},
			ID:            "ABC123", PushName: "Ana", Timestamp: sent,
		},
		Message: m,
	}
}

func text(s string) *waE2E.Message { return &waE2E.Message{Conversation: proto.String(s)} }

func TestToMessageFromAPerson(t *testing.T) {
	chat := types.NewJID("5491100000000", types.DefaultUserServer)
	m, ok := toMessage(event(chat, false, text("send the report by friday")), "Ana Pérez")
	if !ok {
		t.Fatal("a text message must be kept")
	}
	want := "5491100000000@s.whatsapp.net"
	if m.ExternalID != want+"/ABC123" || m.ChatRef != want || m.ChatName != "Ana Pérez" || m.ChatKind != sources.ChatPerson {
		t.Fatalf("ids %+v", m)
	}
	if m.Author != "Ana" || m.Body != "send the report by friday" || !m.SentAt.Equal(sent) || m.Kind != tasks.ContextMessage {
		t.Fatalf("content %+v", m)
	}
	if m.Link != "https://wa.me/5491100000000" {
		t.Fatalf("link %q", m.Link)
	}
}

func TestToMessageInAGroupFromTheOwner(t *testing.T) {
	chat := types.NewJID("1203630000", types.GroupServer)
	m, ok := toMessage(event(chat, true, &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: proto.String("I'll do it")}}), "Team")
	if !ok || m.ChatKind != sources.ChatGroup || m.Author != "Me" || m.Body != "I'll do it" || m.Link != "" {
		t.Fatalf("got %+v ok %v", m, ok)
	}
}

func TestToMessageUsesMediaCaptions(t *testing.T) {
	chat := types.NewJID("5491100000000", types.DefaultUserServer)
	for _, msg := range []*waE2E.Message{
		{ImageMessage: &waE2E.ImageMessage{Caption: proto.String("invoice")}},
		{VideoMessage: &waE2E.VideoMessage{Caption: proto.String("invoice")}},
		{DocumentMessage: &waE2E.DocumentMessage{Caption: proto.String("invoice")}},
	} {
		if m, ok := toMessage(event(chat, false, msg), "Ana"); !ok || m.Body != "invoice" {
			t.Fatalf("caption not read from %v: %+v", msg, m)
		}
	}
}

func TestToMessageSkipsStatusNewslettersAndEmptyMessages(t *testing.T) {
	person := types.NewJID("5491100000000", types.DefaultUserServer)
	cases := map[string]*events.Message{
		"status":     event(types.StatusBroadcastJID, false, text("story")),
		"broadcast":  event(types.NewJID("123", types.BroadcastServer), false, text("list")),
		"newsletter": event(types.NewJID("123", types.NewsletterServer), false, text("news")),
		"reaction":   event(person, false, &waE2E.Message{ReactionMessage: &waE2E.ReactionMessage{Text: proto.String("👍")}}),
		"blank":      event(person, false, text("   ")),
		"nil":        event(person, false, nil),
	}
	for name, evt := range cases {
		if _, ok := toMessage(evt, "x"); ok {
			t.Errorf("%s should be skipped", name)
		}
	}
}

func TestPairingFollowsTheQRChannel(t *testing.T) {
	p := Pairing{Status: StatusWaiting}
	p = p.next(whatsmeow.QRChannelItem{Event: whatsmeow.QRChannelEventCode, Code: "2@abc"})
	if p.Status != StatusWaiting || p.Code != "2@abc" {
		t.Fatalf("code %+v", p)
	}
	if got := p.next(whatsmeow.QRChannelTimeout); got.Status != StatusExpired || got.Code != "" {
		t.Fatalf("timeout %+v", got)
	}
	if got := p.next(whatsmeow.QRChannelItem{Event: whatsmeow.QRChannelEventError, Error: errors.New("boom")}); got.Status != StatusFailed || got.Code != "" || got.Error == "" {
		t.Fatalf("error %+v", got)
	}
	if got := p.next(whatsmeow.QRChannelClientOutdated); got.Status != StatusFailed {
		t.Fatalf("outdated %+v", got)
	}
}

var personJID = types.NewJID("5491100000000", types.DefaultUserServer)

func TestToMessageNeverShowsALIDAsAPhoneNumber(t *testing.T) {
	lid := types.NewJID("123456789012345", types.HiddenUserServer)
	evt := event(lid, false, text("hi"))
	evt.Info.Sender = lid
	evt.Info.PushName = ""
	m, ok := toMessage(evt, "Ana")
	if !ok || m.Author != "Unknown contact" || m.Link != "" {
		t.Fatalf("got %+v", m)
	}
	if got := fallbackName(lid, ""); got != "Unknown contact" {
		t.Fatalf("lid chat name %q", got)
	}
	if got := fallbackName(lid, "Ana"); got != "Ana" {
		t.Fatalf("push name first %q", got)
	}
	if got := fallbackName(personJID, ""); got != "+5491100000000" {
		t.Fatalf("phone chat name %q", got)
	}
}

func TestOnlyTheFromMeFlagMarksTheOwner(t *testing.T) {
	mine, _ := toMessage(event(personJID, true, text("ok")), "Ana")
	theirs := event(personJID, false, text("ok"))
	theirs.Info.PushName = "Me"
	other, _ := toMessage(theirs, "Ana")
	if !mine.FromOwner || other.FromOwner {
		t.Fatalf("mine %+v other %+v", mine, other)
	}
}

func TestALIDChatIsFiledUnderItsPhoneNumberWhenKnown(t *testing.T) {
	lid := types.NewJID("123456789012345", types.HiddenUserServer)
	m, _ := toMessage(event(lid, false, text("hi")), "Laura")
	got := onPhone(m, personJID)
	if got.ChatRef != personJID.String() || got.Link != "https://wa.me/5491100000000" || got.ExternalID != m.ExternalID {
		t.Fatalf("got %+v", got)
	}
	if same := onPhone(m, types.EmptyJID); same.ChatRef != lid.String() {
		t.Fatalf("unknown phone keeps the LID: %+v", same)
	}
}
