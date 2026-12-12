package whatsapp

import (
	"bytes"
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"

	"github.com/Gabo-div/n8n-assistant/server/internal/inbox"
	"github.com/Gabo-div/n8n-assistant/server/internal/ingest"
	"github.com/Gabo-div/n8n-assistant/server/internal/secretbox"
	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
	"github.com/Gabo-div/n8n-assistant/server/internal/syncer"
	"github.com/Gabo-div/n8n-assistant/server/internal/testutil"
)

func TestManagerStartsWithNothingLinked(t *testing.T) {
	conn := testutil.DB(t)
	clock := testutil.NewClock()
	box, _ := secretbox.New(bytes.Repeat([]byte{3}, secretbox.KeySize))
	srcs := sources.NewStore(conn, clock.Now)
	in := inbox.NewStore(conn, clock.Now)
	ctx := context.Background()
	src, _ := srcs.Create(ctx, sources.New{Name: "Phone", Kind: sources.KindWhatsApp})
	gone, _ := srcs.Create(ctx, sources.New{Name: "Old phone", Kind: sources.KindWhatsApp})
	sealed, _ := syncer.Seal(box, gone.ID, []byte("5491100000000:7@s.whatsapp.net"))
	srcs.Connect(ctx, gone.ID, "+5491100000000", sealed)

	m, err := NewManager(filepath.Join(t.TempDir(), "whatsapp.db"), srcs, box, in)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Stop)
	m.Start(ctx)

	if p := m.Pairing(src.ID); p.Status != StatusIdle {
		t.Fatalf("pairing %+v", p)
	}
	after, _ := srcs.Get(ctx, gone.ID)
	if after.Status != sources.StatusError || after.LastError == "" {
		t.Fatalf("a source whose device is missing must ask for a reconnect: %+v", after)
	}

	in.Add(ctx, src.ID, toMessageOrFail(t))
	if err := m.Disconnect(ctx, src.ID); err != nil {
		t.Fatal(err)
	}
	if b, _ := in.Poll(ctx, src, nil, ""); len(b.Messages) != 0 {
		t.Fatal("disconnect must drop buffered messages")
	}
}

func toMessageOrFail(t *testing.T) ingest.Message {
	t.Helper()
	m, ok := toMessage(event(personJID, false, text("hi")), "Ana")
	if !ok {
		t.Fatal("fixture message skipped")
	}
	return m
}

func TestConnectionEventsSetTheSourceStatus(t *testing.T) {
	conn := testutil.DB(t)
	clock := testutil.NewClock()
	box, _ := secretbox.New(bytes.Repeat([]byte{3}, secretbox.KeySize))
	srcs := sources.NewStore(conn, clock.Now)
	ctx := context.Background()
	src, _ := srcs.Create(ctx, sources.New{Name: "Phone", Kind: sources.KindWhatsApp})
	sealed, _ := syncer.Seal(box, src.ID, []byte("5491100000000:7@s.whatsapp.net"))
	srcs.Connect(ctx, src.ID, "+5491100000000", sealed)
	m, err := NewManager(filepath.Join(t.TempDir(), "whatsapp.db"), srcs, box, inbox.NewStore(conn, clock.Now))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Stop)

	handle := m.handler(src.ID, nil)
	handle(&events.LoggedOut{})
	if got, _ := srcs.Get(ctx, src.ID); got.Status != sources.StatusError || got.LastError == "" {
		t.Fatalf("logged out %+v", got)
	}
	handle(&events.Connected{})
	if got, _ := srcs.Get(ctx, src.ID); got.Status != sources.StatusConnected || got.LastError != "" {
		t.Fatalf("connected again %+v", got)
	}
}

func managerFor(t *testing.T) (*Manager, *sources.Store, *sql.DB, sources.Source) {
	t.Helper()
	conn := testutil.DB(t)
	clock := testutil.NewClock()
	box, _ := secretbox.New(bytes.Repeat([]byte{3}, secretbox.KeySize))
	srcs := sources.NewStore(conn, clock.Now)
	src, _ := srcs.Create(context.Background(), sources.New{Name: "Phone", Kind: sources.KindWhatsApp})
	m, err := NewManager(filepath.Join(t.TempDir(), "whatsapp.db"), srcs, box, inbox.NewStore(conn, clock.Now))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Stop)
	return m, srcs, conn, src
}

func TestAPairingThatWasCancelledDoesNotLink(t *testing.T) {
	m, srcs, _, src := managerFor(t)
	cli := whatsmeow.NewClient(m.container.NewDevice(), m.log)
	jid := types.NewJID("5491100000000", types.DefaultUserServer)
	cli.Store.ID = &jid
	stale := &pairSession{state: Pairing{Status: StatusWaiting}, cancel: func() {}, client: cli}

	m.finish(src.ID, stale)
	if got, _ := srcs.Get(context.Background(), src.ID); got.Status != sources.StatusDisconnected {
		t.Fatalf("a cancelled pairing linked the source: %+v", got)
	}
	if m.Pairing(src.ID).Status != StatusIdle {
		t.Fatal("a cancelled pairing must not leave a client behind")
	}
}

func TestAMessageThatCannotBeBufferedIsNotAcknowledged(t *testing.T) {
	m, _, conn, src := managerFor(t)
	cli := whatsmeow.NewClient(m.container.NewDevice(), m.log)
	conn.Exec(`DROP TABLE inbox`)
	if m.handler(src.ID, cli)(event(personJID, false, text("hi"))) {
		t.Fatal("the handler must report the failure so WhatsApp delivers the message again")
	}
}

func TestReconnectingKeepsAnErrorFromReading(t *testing.T) {
	m, srcs, _, src := managerFor(t)
	ctx := context.Background()
	srcs.Connect(ctx, src.ID, "+5491100000000", []byte("x"))
	srcs.Fail(ctx, src.ID, "agent for Phone: agent answered 401")
	m.handler(src.ID, nil)(&events.Connected{})
	if got, _ := srcs.Get(ctx, src.ID); got.Status != sources.StatusError {
		t.Fatalf("a reconnect must not hide a reading error: %+v", got)
	}
}

func TestAnArrivingMessageMovesItsChatUpEvenWhenTheSourceIsOff(t *testing.T) {
	m, srcs, _, src := managerFor(t)
	cli := whatsmeow.NewClient(m.container.NewDevice(), m.log)
	ctx := context.Background()
	srcs.UpsertChats(ctx, src.ID, []sources.Chat{{Ref: personJID.String(), Name: "Ana", Kind: sources.ChatPerson}})
	if !m.handler(src.ID, cli)(event(personJID, false, text("hi"))) {
		t.Fatal("handled")
	}
	chats, _ := srcs.Chats(ctx, src.ID)
	if len(chats) != 1 || chats[0].LastMessageAt == nil || !chats[0].LastMessageAt.Equal(sent) {
		t.Fatalf("chats %+v", chats)
	}
}
