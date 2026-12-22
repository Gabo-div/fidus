package telegram

import (
	"context"
	"errors"
	"testing"

	"github.com/gotd/td/tg"
)

func TestPeerLocationsAndMessagingPrimitives(t *testing.T) {
	peers := peerLocations(
		[]tg.UserClass{
			&tg.User{ID: 7, AccessHash: 111},
			&tg.User{ID: 8, Self: true},
			&tg.User{ID: 9, Bot: true},
		},
		[]tg.ChatClass{
			&tg.Chat{ID: 20, Title: "Group"},
			&tg.Channel{ID: 30, AccessHash: 222, Title: "Super"},
		},
	)
	if len(peers) != 3 {
		t.Fatalf("peers = %+v", peers)
	}

	m := &Manager{conns: map[int64]*conn{}}
	ctx := context.Background()
	if _, err := m.SendText(ctx, 1, "user:7", "hi", ""); !errors.Is(err, ErrNotConnected) {
		t.Errorf("missing conn: got %v, want ErrNotConnected", err)
	}

	m.conns[1] = &conn{peers: peers}
	var gotReply int
	m.sendText = func(_ context.Context, _ *tg.Client, peer tg.InputPeerClass, text string, replyID int, rid int64) (string, error) {
		gotReply = replyID
		if peer == nil || text == "" || rid <= 0 {
			t.Errorf("bad send args: %#v %q %d", peer, text, rid)
		}
		return "tg-99", nil
	}
	if _, err := m.SendText(ctx, 1, "user:999", "hi", ""); !errors.Is(err, ErrUnknownChat) {
		t.Errorf("unknown peer: got %v, want ErrUnknownChat", err)
	}
	if _, err := m.SendText(ctx, 1, "user:7", "hi", "not-a-num"); !errors.Is(err, ErrInvalidMsgID) {
		t.Errorf("bad reply id: got %v, want ErrInvalidMsgID", err)
	}
	if id, err := m.SendText(ctx, 1, "user:7", "hello", "12"); err != nil || id != "tg-99" || gotReply != 12 {
		t.Fatalf("SendText = %q, %v, reply=%d", id, err, gotReply)
	}

	if _, err := m.SendMedia(ctx, 1, "user:7", MediaUpload{Kind: "sound_sticker", Data: []byte("x")}); !errors.Is(err, ErrInvalidMedia) {
		t.Errorf("unsupported sound_sticker: got %v, want ErrInvalidMedia", err)
	}
	m.sendMedia = func(_ context.Context, _ *tg.Client, _ tg.InputPeerClass, u MediaUpload, replyID int, _ int64) (string, error) {
		if u.Kind != "voice" || replyID != 12 {
			t.Errorf("bad media args: %+v %d", u, replyID)
		}
		return "tg-100", nil
	}
	if id, err := m.SendMedia(ctx, 1, "user:7", MediaUpload{Kind: "voice", Data: []byte("ogg"), ReplyToID: "12"}); err != nil || id != "tg-100" {
		t.Fatalf("SendMedia = %q, %v", id, err)
	}

	var gotEmoji string
	m.react = func(_ context.Context, _ *tg.Client, _ tg.InputPeerClass, id int, emoji string) error {
		if id != 12 {
			t.Errorf("react id = %d", id)
		}
		gotEmoji = emoji
		return nil
	}
	if err := m.React(ctx, 1, "user:7", "12", "✅"); err != nil || gotEmoji != "✅" {
		t.Fatalf("React = %v, emoji=%q", err, gotEmoji)
	}
}
