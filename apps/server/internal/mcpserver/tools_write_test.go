package mcpserver

import (
	"context"
	"encoding/base64"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/activity"
	"github.com/Gabo-div/n8n-assistant/server/internal/auth"
	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
)

type sentRecord struct {
	kind      string
	sourceID  int64
	chatRef   string
	text      string
	replyToID string
	dataLen   int
	audioLen  int
	emoji     string
}

type fakeMessenger struct {
	mu       sync.Mutex
	sent     []sentRecord
	messages []PlatformMessage
	media    PlatformMediaDownload
}

func (f *fakeMessenger) SendText(_ context.Context, sourceID int64, chatRef, text, replyToID string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, sentRecord{kind: "text", sourceID: sourceID, chatRef: chatRef, text: text, replyToID: replyToID})
	return "msg-" + string(rune('0'+len(f.sent))), nil
}

func (f *fakeMessenger) SendMedia(_ context.Context, sourceID int64, chatRef string, m PlatformMediaUpload) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, sentRecord{kind: m.Kind, sourceID: sourceID, chatRef: chatRef, text: m.Caption, replyToID: m.ReplyToID, dataLen: len(m.Data), audioLen: len(m.AudioData)})
	return "media-" + string(rune('0'+len(f.sent))), nil
}

func (f *fakeMessenger) React(_ context.Context, sourceID int64, chatRef, messageID, emoji string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, sentRecord{kind: "react", sourceID: sourceID, chatRef: chatRef, replyToID: messageID, emoji: emoji})
	return nil
}

func (f *fakeMessenger) RecentMessages(_ context.Context, _ int64, _ string, _ int) ([]PlatformMessage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.messages, nil
}

func (f *fakeMessenger) DownloadMedia(_ context.Context, _ int64, _, _ string, _ bool) (PlatformMediaDownload, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.media, nil
}

func (f *fakeMessenger) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.sent)
}

func writeFixture(t *testing.T) (fixtureData, sources.Source, *fakeMessenger, *fakeMessenger) {
	t.Helper()
	f := fixture(t)
	ctx := context.Background()
	tgSrc, err := f.sources.Create(ctx, sources.New{Name: "WORK Telegram", Kind: sources.KindTelegram, Enabled: true, ProviderID: &f.workAgent.ID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.sources.Connect(ctx, tgSrc.ID, "WORK-tg", []byte("SECRET-tg")); err != nil {
		t.Fatal(err)
	}
	if err := f.sources.UpsertChats(ctx, tgSrc.ID, []sources.Chat{{Ref: "REF-tg-1", Name: "WORK group", Kind: sources.ChatGroup}}); err != nil {
		t.Fatal(err)
	}
	waSender := &fakeMessenger{
		messages: []PlatformMessage{{
			ID: "wa-1", Author: "Me", FromMe: true, SentAt: f.clock.Now(), Text: "make sticker",
			ReplyToID: "wa-0", QuotedMediaKind: "image", QuotedMediaMime: "image/jpeg", QuotedMediaSize: 4,
		}},
		media: PlatformMediaDownload{Kind: "image", MimeType: "image/jpeg", Data: []byte("JPEG")},
	}
	tgSender := &fakeMessenger{}
	f.deps.WhatsApp = waSender
	f.deps.Telegram = tgSender
	f.deps.ActivityWrite = f.activity
	f.server = New(f.deps)
	return f, tgSrc, waSender, tgSender
}

func TestWriteToolsHiddenUnlessExplicitlyEnabled(t *testing.T) {
	f, tgSrc, waSender, tgSender := writeFixture(t)

	allWriteTools := []string{
		"list_writable_chats", "list_chat_messages", "download_chat_media",
		"send_whatsapp_message", "send_whatsapp_media", "react_whatsapp_message",
		"send_telegram_message", "send_telegram_media", "react_telegram_message",
	}
	for _, tok := range []auth.Token{f.everything, f.work, f.personal} {
		names := toolNames(t, connect(t, f.server, tok))
		for _, forbidden := range allWriteTools {
			if slices.Contains(names, forbidden) {
				t.Errorf("read-only token %s sees %s", tok.Name, forbidden)
			}
		}
		if _, failed := call(t, connect(t, f.server, tok), "send_whatsapp_message", map[string]any{"target_id": 1, "text": "hi"}); !failed {
			t.Errorf("read-only token %s could call send_whatsapp_message", tok.Name)
		}
	}

	waOnly := auth.Token{
		ID: 10, Name: "WA Only", ProviderID: &f.personalAgent.ID, AllowWhatsAppSend: true,
		WriteChats: []auth.WriteChat{{ID: 100, SourceID: f.whatsapp.ID, ChatRef: "REF-personal-1"}},
	}
	waNames := toolNames(t, connect(t, f.server, waOnly))
	sort.Strings(waNames)
	for _, want := range []string{"list_writable_chats", "list_chat_messages", "download_chat_media", "send_whatsapp_message", "send_whatsapp_media", "react_whatsapp_message"} {
		if !slices.Contains(waNames, want) {
			t.Errorf("wa-only missing %s in %v", want, waNames)
		}
	}
	for _, notWant := range []string{"send_telegram_message", "send_telegram_media", "react_telegram_message"} {
		if slices.Contains(waNames, notWant) {
			t.Errorf("wa-only unexpectedly sees %s", notWant)
		}
	}

	tgOnly := auth.Token{
		ID: 11, Name: "TG Only", ProviderID: &f.workAgent.ID, AllowTelegramSend: true,
		WriteChats: []auth.WriteChat{{ID: 101, SourceID: tgSrc.ID, ChatRef: "REF-tg-1"}},
	}
	tgNames := toolNames(t, connect(t, f.server, tgOnly))
	for _, want := range []string{"list_writable_chats", "list_chat_messages", "download_chat_media", "send_telegram_message", "send_telegram_media", "react_telegram_message"} {
		if !slices.Contains(tgNames, want) {
			t.Errorf("tg-only missing %s in %v", want, tgNames)
		}
	}
	for _, notWant := range []string{"send_whatsapp_message", "send_whatsapp_media", "react_whatsapp_message"} {
		if slices.Contains(tgNames, notWant) {
			t.Errorf("tg-only unexpectedly sees %s", notWant)
		}
	}

	if waSender.count() != 0 || tgSender.count() != 0 {
		t.Error("senders were called unexpectedly")
	}
}

func TestWriteMediaReactHistoryRateLimitAndAudit(t *testing.T) {
	f, tgSrc, waSender, tgSender := writeFixture(t)
	ctx := context.Background()

	tok := auth.Token{
		ID: 20, Name: "Claude Sender",
		AllowWhatsAppSend: true, AllowTelegramSend: true,
		WriteChats: []auth.WriteChat{
			{ID: 201, SourceID: f.whatsapp.ID, ChatRef: "REF-personal-1"},
			{ID: 202, SourceID: tgSrc.ID, ChatRef: "REF-tg-1"},
		},
	}
	cs := connect(t, f.server, tok)

	list := result[WritableChatList](t, cs, "list_writable_chats", nil)
	if len(list.Chats) != 2 || list.Chats[0].TargetID != 201 || list.Chats[1].TargetID != 202 || !list.Chats[0].Ready {
		t.Fatalf("writable chats = %+v", list)
	}

	// Read recent messages and download quoted media from allowlisted chat.
	recent := result[RecentChatMessages](t, cs, "list_chat_messages", map[string]any{"target_id": 201})
	if len(recent.Messages) != 1 || recent.Messages[0].ID != "wa-1" || recent.Messages[0].QuotedMediaKind != "image" {
		t.Fatalf("recent = %+v", recent)
	}
	dl := result[DownloadedMedia](t, cs, "download_chat_media", map[string]any{"target_id": 201, "message_id": "wa-1", "quoted": true})
	if dl.Kind != "image" || dl.DataBase64 != base64.StdEncoding.EncodeToString([]byte("JPEG")) {
		t.Fatalf("dl = %+v", dl)
	}

	// Refuses unknown target_id, cross-platform target_id, bad text, bad media, and bad emoji.
	if _, failed := call(t, cs, "send_whatsapp_message", map[string]any{"target_id": 999, "text": "hi"}); !failed {
		t.Error("unknown target_id succeeded")
	}
	if _, failed := call(t, cs, "send_whatsapp_message", map[string]any{"target_id": 202, "text": "hi"}); !failed {
		t.Error("telegram target sent via whatsapp tool")
	}
	if _, failed := call(t, cs, "send_telegram_media", map[string]any{
		"target_id": 202, "kind": "sound_sticker", "data_base64": base64.StdEncoding.EncodeToString([]byte("x")),
	}); !failed {
		t.Error("telegram accepted sound_sticker")
	}
	if _, failed := call(t, cs, "send_whatsapp_media", map[string]any{
		"target_id": 201, "kind": "sound_sticker", "data_base64": base64.StdEncoding.EncodeToString([]byte("webp")),
	}); !failed {
		t.Error("whatsapp sound_sticker without audio_base64 succeeded")
	}
	for _, bad := range []string{"", "   ", strings.Repeat("a", maxSendChars+1), "hi\x00there"} {
		if _, failed := call(t, cs, "send_whatsapp_message", map[string]any{"target_id": 201, "text": bad}); !failed {
			t.Errorf("bad text %q succeeded", bad)
		}
	}

	// Valid text, sound_sticker, voice, and reactions succeed and record audit entries.
	waRes := result[SendResult](t, cs, "send_whatsapp_message", map[string]any{"target_id": 201, "text": "Running 5 min late", "reply_to_message_id": "wa-1"})
	if !waRes.Sent || waRes.Platform != "whatsapp" || waRes.Kind != "text" {
		t.Fatalf("waRes = %+v", waRes)
	}
	stRes := result[SendResult](t, cs, "send_whatsapp_media", map[string]any{
		"target_id":    201,
		"kind":         "sound_sticker",
		"data_base64":  base64.StdEncoding.EncodeToString([]byte("WEBPBYTES")),
		"audio_base64": base64.StdEncoding.EncodeToString([]byte("OGGBYTES")),
	})
	if !stRes.Sent || stRes.Kind != "sound_sticker" {
		t.Fatalf("stRes = %+v", stRes)
	}
	reactRes := result[ReactResult](t, cs, "react_whatsapp_message", map[string]any{"target_id": 201, "message_id": "wa-1", "emoji": "✅"})
	if !reactRes.Reacted || reactRes.Emoji != "✅" {
		t.Fatalf("reactRes = %+v", reactRes)
	}
	tgRes := result[SendResult](t, cs, "send_telegram_media", map[string]any{
		"target_id":   202,
		"kind":        "voice",
		"data_base64": base64.StdEncoding.EncodeToString([]byte("OGG")),
	})
	if !tgRes.Sent || tgRes.Platform != "telegram" || tgRes.Kind != "voice" {
		t.Fatalf("tgRes = %+v", tgRes)
	}
	if waSender.count() != 3 || tgSender.count() != 1 {
		t.Fatalf("counts wa=%d tg=%d", waSender.count(), tgSender.count())
	}
	if log := f.log.String(); strings.Contains(log, "REF-") || strings.Contains(log, "Running 5 min late") || strings.Contains(log, "WEBPBYTES") {
		t.Errorf("log leaked ref, body, or media: %s", log)
	}

	entries, err := f.activity.List(ctx, 10)
	if err != nil {
		t.Fatal(err)
	}
	foundAudit := 0
	for _, e := range entries {
		if e.Kind == activity.KindMCPMessageSent {
			foundAudit++
		}
	}
	if foundAudit != 4 {
		t.Errorf("found %d mcp_message_sent audit entries, want 4", foundAudit)
	}

	// Strict send rate limit: 16 more writes succeed (total 20/min), 21st is refused.
	for i := 0; i < 16; i++ {
		if text, failed := call(t, cs, "send_whatsapp_message", map[string]any{"target_id": 201, "text": "ping"}); failed {
			t.Fatalf("send %d failed: %s", i+5, text)
		}
	}
	if text, failed := call(t, cs, "send_whatsapp_message", map[string]any{"target_id": 201, "text": "spam"}); !failed || !strings.Contains(text, "rate limit") {
		t.Errorf("21st send = %v %s, want rate limit", failed, text)
	}
	f.clock.Advance(time.Minute + time.Second)
	if text, failed := call(t, cs, "send_whatsapp_message", map[string]any{"target_id": 201, "text": "after cooldown"}); failed {
		t.Fatalf("after cooldown failed: %s", text)
	}
}

func TestWriteReChecksLaneAndSourceStateAtCallTime(t *testing.T) {
	f, _, waSender, _ := writeFixture(t)
	ctx := context.Background()

	tok := auth.Token{
		ID: 30, Name: "Personal Sender", ProviderID: &f.personalAgent.ID, AllowWhatsAppSend: true,
		WriteChats: []auth.WriteChat{{ID: 301, SourceID: f.whatsapp.ID, ChatRef: "REF-personal-1"}},
	}
	cs := connect(t, f.server, tok)

	disabled := false
	if _, err := f.sources.Update(ctx, f.whatsapp.ID, sources.Patch{Enabled: &disabled}); err != nil {
		t.Fatal(err)
	}
	if _, failed := call(t, cs, "send_whatsapp_message", map[string]any{"target_id": 301, "text": "hi"}); !failed {
		t.Error("sent on disabled source")
	}
	if _, failed := call(t, cs, "list_chat_messages", map[string]any{"target_id": 301}); !failed {
		t.Error("read chat messages on disabled source")
	}

	enabled := true
	if _, err := f.sources.Update(ctx, f.whatsapp.ID, sources.Patch{Enabled: &enabled, ProviderID: &f.workAgent.ID}); err != nil {
		t.Fatal(err)
	}
	if _, failed := call(t, cs, "send_whatsapp_message", map[string]any{"target_id": 301, "text": "hi"}); !failed {
		t.Error("sent after source was rerouted to another lane")
	}
	if waSender.count() != 0 {
		t.Errorf("waSender called %d times, want 0", waSender.count())
	}
}
