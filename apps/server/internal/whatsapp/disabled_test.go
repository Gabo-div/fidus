package whatsapp

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"google.golang.org/protobuf/proto"
)

func TestADisabledSourceDownloadsNoMedia(t *testing.T) {
	m, _, conn, src := managerFor(t)
	cli := whatsmeow.NewClient(m.container.NewDevice(), m.log)
	downloads := 0
	m.download = func(context.Context, *whatsmeow.Client, whatsmeow.DownloadableMessage) ([]byte, error) {
		downloads++
		return nil, errors.New("offline")
	}
	photo := &waE2E.Message{ImageMessage: &waE2E.ImageMessage{Mimetype: proto.String("image/jpeg"), FileLength: proto.Uint64(300000)}}
	if !m.handler(src.ID, cli)(event(personJID, false, photo)) {
		t.Fatal("handled")
	}
	if downloads != 0 {
		t.Fatalf("a disabled source downloaded %d files", downloads)
	}

	enableSource(t, conn, src.ID)
	if !m.handler(src.ID, cli)(event(personJID, false, photo)) {
		t.Fatal("handled")
	}
	if downloads != 1 {
		t.Fatalf("an enabled source downloads the photo, got %d", downloads)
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

func TestADisabledSourceBuffersNoMessages(t *testing.T) {
	m, _, conn, src := managerFor(t)
	cli := whatsmeow.NewClient(m.container.NewDevice(), m.log)
	if !m.handler(src.ID, cli)(event(personJID, false, text("hola"))) {
		t.Fatal("handled")
	}
	if b, _ := m.inbox.Poll(context.Background(), src, nil, ""); len(b.Messages) != 0 {
		t.Fatalf("a disabled source buffered %d messages", len(b.Messages))
	}
	enableSource(t, conn, src.ID)
	if !m.handler(src.ID, cli)(event(personJID, false, text("hola"))) {
		t.Fatal("handled")
	}
	if b, _ := m.inbox.Poll(context.Background(), src, nil, ""); len(b.Messages) != 1 {
		t.Fatalf("an enabled source buffers the message, got %d", len(b.Messages))
	}
}
