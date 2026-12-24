package telegram

import (
	"context"
	"database/sql"
	"errors"
	"sync/atomic"
	"testing"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/tg"
)

type countingInvoker struct{ calls atomic.Int32 }

func (c *countingInvoker) Invoke(context.Context, bin.Encoder, bin.Decoder) error {
	c.calls.Add(1)
	return errors.New("offline")
}

func photoReply() *tg.Message {
	m := message(&tg.PeerUser{UserID: 10}, nil, false, "look")
	m.SetMedia(&tg.MessageMediaPhoto{Photo: &tg.Photo{ID: 1, Sizes: []tg.PhotoSizeClass{&tg.PhotoSize{Type: "x", Size: 90000}}}})
	m.SetReplyTo(&tg.MessageReplyHeader{ReplyToMsgID: 5})
	return m
}

func TestADisabledSourceBuffersAndDownloadsNothing(t *testing.T) {
	m, conn, src := managerFor(t)
	ctx := context.Background()
	inv := &countingInvoker{}
	if err := m.receive(ctx, src.ID, ownID, tg.NewClient(inv), entities(), photoReply()); err != nil {
		t.Fatal(err)
	}
	if n := inv.calls.Load(); n != 0 {
		t.Fatalf("a disabled source reached Telegram %d times", n)
	}
	var buffered int
	conn.QueryRow(`SELECT COUNT(*) FROM inbox WHERE source_id = ?`, src.ID).Scan(&buffered)
	if buffered != 0 {
		t.Fatalf("a disabled source buffered %d messages", buffered)
	}
	if chats, _ := m.sources.Chats(ctx, src.ID); len(chats) != 1 {
		t.Fatalf("chat activity is still recorded: %+v", chats)
	}

	enableSource(t, conn, src.ID)
	if err := m.receive(ctx, src.ID, ownID, tg.NewClient(inv), entities(), photoReply()); err != nil {
		t.Fatal(err)
	}
	if inv.calls.Load() == 0 {
		t.Fatal("an enabled source fetches the reply and the photo")
	}
	conn.QueryRow(`SELECT COUNT(*) FROM inbox WHERE source_id = ?`, src.ID).Scan(&buffered)
	if buffered != 1 {
		t.Fatalf("an enabled source buffers the message, got %d", buffered)
	}
}

func enableSource(t *testing.T, conn *sql.DB, id int64) {
	t.Helper()
	res, err := conn.Exec(`INSERT INTO ai_providers (name, kind, base_url, model, created_at, updated_at) VALUES ('a', 'openai', 'https://x/v1', 'm', 0, 0)`)
	if err != nil {
		t.Fatal(err)
	}
	provider, _ := res.LastInsertId()
	if _, err := conn.Exec(`UPDATE sources SET enabled = 1, provider_id = ? WHERE id = ?`, provider, id); err != nil {
		t.Fatal(err)
	}
}
