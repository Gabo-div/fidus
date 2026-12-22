package whatsapp

import (
	"context"
	"encoding/binary"
	"errors"
	"testing"
	"time"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"
)

func TestSendTextValidationAndDelivery(t *testing.T) {
	m := &Manager{clients: map[int64]*whatsmeow.Client{}, recent: map[int64][]recentMsg{}}
	ctx := context.Background()

	for _, bad := range []string{"", "not-a-jid", "123@newsletter", "status@broadcast", "all@broadcast", "@s.whatsapp.net"} {
		if _, err := m.SendText(ctx, 1, bad, "hi", ""); !errors.Is(err, ErrInvalidChat) {
			t.Errorf("SendText(%q) = %v, want ErrInvalidChat", bad, err)
		}
	}

	if _, err := m.SendText(ctx, 1, "584141234567@s.whatsapp.net", "hi", ""); !errors.Is(err, ErrNotConnected) {
		t.Errorf("disconnected source: got %v, want ErrNotConnected", err)
	}

	var gotJID types.JID
	var gotText string
	m.send = func(_ context.Context, _ *whatsmeow.Client, jid types.JID, text string, _ *recentMsg) (string, error) {
		gotJID, gotText = jid, text
		return "wa-msg-1", nil
	}
	id, err := m.SendText(ctx, 1, "584141234567:2@s.whatsapp.net", "hello", "")
	if err != nil {
		t.Fatal(err)
	}
	if id != "wa-msg-1" || gotJID.String() != "584141234567@s.whatsapp.net" || gotText != "hello" {
		t.Fatalf("got id=%q jid=%q text=%q", id, gotJID, gotText)
	}
}

func TestRecentMessagesMediaDownloadReactAndSendMedia(t *testing.T) {
	m := &Manager{clients: map[int64]*whatsmeow.Client{}, recent: map[int64][]recentMsg{}}
	ctx := context.Background()
	chatJID := types.NewJID("584141234567", types.DefaultUserServer)
	quotedImg := &waE2E.Message{ImageMessage: &waE2E.ImageMessage{Mimetype: proto.String("image/jpeg"), FileLength: proto.Uint64(5)}}
	evt := &events.Message{
		Info: types.MessageInfo{
			MessageSource: types.MessageSource{Chat: chatJID, Sender: chatJID, IsFromMe: false},
			ID:            "m-42",
			Timestamp:     time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC),
			PushName:      "Alice",
		},
		Message: &waE2E.Message{
			ExtendedTextMessage: &waE2E.ExtendedTextMessage{
				Text:        proto.String("make a sticker"),
				ContextInfo: &waE2E.ContextInfo{StanzaID: proto.String("m-41"), QuotedMessage: quotedImg},
			},
		},
	}
	m.remember(ctx, 1, nil, evt)

	msgs, err := m.RecentMessages(ctx, 1, chatJID.String(), 10)
	if err != nil || len(msgs) != 1 {
		t.Fatalf("RecentMessages = %+v, %v", msgs, err)
	}
	if msgs[0].ID != "m-42" || msgs[0].ReplyToID != "m-41" || msgs[0].QuotedMediaKind != "image" {
		t.Fatalf("msg = %+v", msgs[0])
	}

	m.download = func(_ context.Context, _ *whatsmeow.Client, _ whatsmeow.DownloadableMessage) ([]byte, error) {
		return []byte("jpeg!"), nil
	}
	dl, err := m.DownloadMedia(ctx, 1, chatJID.String(), "m-42", true)
	if err != nil || dl.Kind != "image" || string(dl.Data) != "jpeg!" {
		t.Fatalf("DownloadMedia = %+v, %v", dl, err)
	}

	var reactedEmoji string
	m.react = func(_ context.Context, _ *whatsmeow.Client, _ types.JID, _ types.JID, id, emoji string) error {
		if id != "m-42" {
			t.Errorf("react id = %q", id)
		}
		reactedEmoji = emoji
		return nil
	}
	if err := m.React(ctx, 1, chatJID.String(), "m-42", "⏳"); err != nil || reactedEmoji != "⏳" {
		t.Fatalf("React = %v, emoji=%q", err, reactedEmoji)
	}

	if _, err := m.SendMedia(ctx, 1, chatJID.String(), MediaUpload{Kind: "sound_sticker", Data: []byte("webp")}); !errors.Is(err, ErrInvalidMedia) {
		t.Errorf("sound_sticker without audio = %v, want ErrInvalidMedia", err)
	}
	var gotKind string
	m.sendMedia = func(_ context.Context, _ *whatsmeow.Client, _ types.JID, u MediaUpload, target *recentMsg) (string, error) {
		gotKind = u.Kind
		if target == nil || target.id != "m-42" {
			t.Errorf("reply target = %+v", target)
		}
		return "st-1", nil
	}
	if id, err := m.SendMedia(ctx, 1, chatJID.String(), MediaUpload{
		Kind: "sound_sticker", Data: []byte("webp"), AudioData: []byte("ogg"), ReplyToID: "m-42",
	}); err != nil || id != "st-1" || gotKind != "sound_sticker" {
		t.Fatalf("SendMedia = %q, %v, kind=%q", id, err, gotKind)
	}
}

func TestWebPAndOggHeaders(t *testing.T) {
	// Minimal VP8X animated 512x512 WebP header.
	vp8x := make([]byte, 30)
	copy(vp8x[0:4], "RIFF")
	copy(vp8x[8:12], "WEBP")
	copy(vp8x[12:16], "VP8X")
	vp8x[20] = 0x02 // animation flag
	// width-1 = 511 (0x01ff), height-1 = 511 (0x01ff)
	vp8x[24], vp8x[25], vp8x[26] = 0xff, 0x01, 0x00
	vp8x[27], vp8x[28], vp8x[29] = 0xff, 0x01, 0x00
	anim, w, h := webpInfo(vp8x)
	if !anim || w != 512 || h != 512 {
		t.Fatalf("webpInfo = (%v, %d, %d), want (true, 512, 512)", anim, w, h)
	}

	// Minimal OggS page with 48000*3 granule -> 3.0s.
	ogg := make([]byte, 16)
	copy(ogg[0:4], "OggS")
	binary.LittleEndian.PutUint64(ogg[6:14], 48000*3)
	if secs := oggSeconds(ogg); secs != 3.0 {
		t.Fatalf("oggSeconds = %v, want 3.0", secs)
	}
}
