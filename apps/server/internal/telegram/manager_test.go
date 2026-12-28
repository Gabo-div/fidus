package telegram

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"net"
	"os"
	"path/filepath"
	"testing"

	"github.com/gotd/td/telegram/dcs"
	"github.com/gotd/td/tg"

	"github.com/Gabo-div/n8n-assistant/server/internal/inbox"
	"github.com/Gabo-div/n8n-assistant/server/internal/secretbox"
	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
	"github.com/Gabo-div/n8n-assistant/server/internal/syncer"
	"github.com/Gabo-div/n8n-assistant/server/internal/testutil"
)

func TestManagerWithoutSessions(t *testing.T) {
	conn := testutil.DB(t)
	clock := testutil.NewClock()
	box, _ := secretbox.New(bytes.Repeat([]byte{4}, secretbox.KeySize))
	srcs := sources.NewStore(conn, clock.Now)
	in := inbox.NewStore(conn, clock.Now)
	ctx := context.Background()
	src, _ := srcs.Create(ctx, sources.New{Name: "Telegram", Kind: sources.KindTelegram})
	broken, _ := srcs.Create(ctx, sources.New{Name: "Old", Kind: sources.KindTelegram})
	sealed, _ := syncer.Seal(box, src.ID, []byte("session"))
	srcs.Connect(ctx, broken.ID, "@old", sealed)

	dir := t.TempDir()
	m := NewManager(1, "hash", dir, srcs, box, in, clock.Now)
	t.Cleanup(m.Stop)
	m.Start(ctx)

	after, _ := srcs.Get(ctx, broken.ID)
	if after.Status != sources.StatusError || after.LastError == "" {
		t.Fatalf("unreadable session must ask for a reconnect: %+v", after)
	}
	if l := m.Login(src.ID); l.Step != StepIdle {
		t.Fatalf("login %+v", l)
	}
	if _, err := m.Submit(ctx, src.ID, "+10000000000"); !errors.Is(err, ErrNoLogin) {
		t.Fatalf("submit without a started login: %v", err)
	}

	os.WriteFile(filepath.Join(dir, "1.json"), []byte("{}"), 0o600)
	in.Add(ctx, src.ID, toMessageOrFail(t))
	if err := m.Disconnect(ctx, src.ID); err != nil {
		t.Fatal(err)
	}
	if b, _ := in.Poll(ctx, src, nil, ""); len(b.Messages) != 0 {
		t.Fatal("disconnect must drop buffered messages")
	}
	if _, err := os.Stat(filepath.Join(dir, "1.json")); !os.IsNotExist(err) {
		t.Fatal("disconnect must remove the saved update state")
	}
}

func managerFor(t *testing.T) (*Manager, *sql.DB, sources.Source) {
	t.Helper()
	conn := testutil.DB(t)
	clock := testutil.NewClock()
	box, _ := secretbox.New(bytes.Repeat([]byte{4}, secretbox.KeySize))
	srcs := sources.NewStore(conn, clock.Now)
	src, _ := srcs.Create(context.Background(), sources.New{Name: "Telegram", Kind: sources.KindTelegram})
	m := NewManager(1, "hash", t.TempDir(), srcs, box, inbox.NewStore(conn, clock.Now), clock.Now)
	m.options.Resolver = dcs.Plain(dcs.PlainOptions{Dial: func(ctx context.Context, _, _ string) (net.Conn, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}})
	t.Cleanup(m.Stop)
	return m, conn, src
}

func TestBeginReplacesAnEarlierSignIn(t *testing.T) {
	m, _, src := managerFor(t)
	if _, err := m.Begin(src.ID); err != nil {
		t.Fatal(err)
	}
	m.mu.Lock()
	first := m.conns[src.ID]
	m.mu.Unlock()
	if _, err := m.Begin(src.ID); err != nil {
		t.Fatal(err)
	}
	select {
	case <-first.done:
	default:
		t.Fatal("the earlier sign-in must be stopped")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.conns) != 1 || m.conns[src.ID] == first {
		t.Fatalf("conns %v", m.conns)
	}
}

func TestASignInThatEndsEarlySaysWhy(t *testing.T) {
	if got := signInEnded(Login{Step: StepCode}); got.Step != StepFailed || got.Error != "Could not reach Telegram; try again" {
		t.Fatalf("got %+v", got)
	}
	failed := Login{Step: StepFailed, Error: "Sign-in timed out; start again"}
	if got := signInEnded(failed); got != failed {
		t.Fatalf("a known reason is kept: %+v", got)
	}
}

func TestAMessageThatCannotBeBufferedFailsTheUpdate(t *testing.T) {
	m, conn, src := managerFor(t)
	conn.Exec(`DROP TABLE inbox`)
	if err := m.receive(context.Background(), src.ID, ownID, nil, entities(), message(&tg.PeerUser{UserID: 10}, nil, false, "hi")); err == nil {
		t.Fatal("the update must fail so its position is not saved")
	}
}

func TestAnArrivingMessageMovesItsChatUp(t *testing.T) {
	m, _, src := managerFor(t)
	ctx := context.Background()
	if err := m.receive(ctx, src.ID, ownID, nil, entities(), message(&tg.PeerUser{UserID: 10}, nil, false, "hi")); err != nil {
		t.Fatal(err)
	}
	chats, _ := m.sources.Chats(ctx, src.ID)
	if len(chats) != 1 || chats[0].Ref != "user:10" || chats[0].LastMessageAt == nil || !chats[0].LastMessageAt.Equal(sent) {
		t.Fatalf("chats %+v", chats)
	}
}
