package whatsapp

import (
	"testing"
	"time"

	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"google.golang.org/protobuf/proto"

	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
)

var channel = types.NewJID("120363000000000000", types.NewsletterServer)

func TestAChannelPostIsAMessageFromTheChannel(t *testing.T) {
	m, ok := toMessage(event(channel, false, text("Exam moved to Friday")), "Uni news")
	if !ok || m.ChatKind != sources.ChatChannel || m.ChatRef != channel.String() || m.Author != "Uni news" || m.FromOwner {
		t.Fatalf("got %+v ok %v", m, ok)
	}
	if m.ExternalID != channel.String()+"/ABC123" {
		t.Fatalf("external id %q", m.ExternalID)
	}
}

func TestSubscribedChannelsAreChats(t *testing.T) {
	list := []*types.NewsletterMetadata{
		{ID: channel, ThreadMeta: types.NewsletterThreadMetadata{Name: types.NewsletterText{Text: "Uni news"}}},
		{ID: types.NewJID("1", types.NewsletterServer)},
	}
	chats := newsletterChats(list)
	if len(chats) != 1 || chats[0].Ref != channel.String() || chats[0].Name != "Uni news" || chats[0].Kind != sources.ChatChannel {
		t.Fatalf("chats %+v", chats)
	}
}

func TestPolledPostsBecomeMessagesWithTheSameIDAsLiveOnes(t *testing.T) {
	at := time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)
	post := &types.NewsletterMessage{MessageID: "ABC123", MessageServerID: 77, Timestamp: at, Message: &waE2E.Message{Conversation: proto.String("Exam moved")}}
	m, ok := fromNewsletter(channel, "Uni news", post)
	live, _ := toMessage(event(channel, false, text("Exam moved")), "Uni news")
	if !ok || m.ExternalID != live.ExternalID || !m.SentAt.Equal(at) || m.Body != "Exam moved" {
		t.Fatalf("polled %+v live %+v", m, live)
	}
	if _, ok := fromNewsletter(channel, "Uni news", &types.NewsletterMessage{MessageID: "X"}); ok {
		t.Fatal("an update without a message body is skipped")
	}
}

func TestOnlyPostsAfterTheLastPollAreTaken(t *testing.T) {
	since := time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)
	posts := []*types.NewsletterMessage{
		{MessageID: "old", Timestamp: since.Add(-time.Minute)},
		{MessageID: "same", Timestamp: since},
		{MessageID: "new", Timestamp: since.Add(time.Hour)},
		{MessageID: "newer", Timestamp: since.Add(2 * time.Hour)},
	}
	fresh, newest := after(posts, since)
	if len(fresh) != 2 || fresh[0].MessageID != "new" || fresh[1].MessageID != "newer" || !newest.Equal(since.Add(2*time.Hour)) {
		t.Fatalf("fresh %+v newest %v", fresh, newest)
	}
	if _, newest := after(nil, since); !newest.Equal(since) {
		t.Fatal("nothing new keeps the mark")
	}
}
