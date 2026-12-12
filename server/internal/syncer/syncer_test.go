package syncer

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/agents"
	"github.com/Gabo-div/n8n-assistant/server/internal/ingest"
	"github.com/Gabo-div/n8n-assistant/server/internal/memory"
	"github.com/Gabo-div/n8n-assistant/server/internal/providers"
	"github.com/Gabo-div/n8n-assistant/server/internal/secretbox"
	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
	"github.com/Gabo-div/n8n-assistant/server/internal/tasks"
	"github.com/Gabo-div/n8n-assistant/server/internal/testutil"
)

type fakePoller struct {
	calls   []string
	creds   []string
	batch   Batch
	err     error
	release chan struct{}
}

func (f *fakePoller) Poll(ctx context.Context, _ sources.Source, creds []byte, cursor string) (Batch, error) {
	f.calls = append(f.calls, cursor)
	f.creds = append(f.creds, string(creds))
	if f.release != nil {
		<-f.release
	}
	return f.batch, f.err
}

type silent struct{}

func (silent) Propose(context.Context, agents.Request) (agents.Proposal, error) {
	return agents.Proposal{}, nil
}

type rig struct {
	s       *Syncer
	poller  *fakePoller
	sources *sources.Store
	box     *secretbox.Box
	src     sources.Source
}

func setup(t *testing.T) *rig {
	t.Helper()
	conn := testutil.DB(t)
	clock := testutil.NewClock()
	box, _ := secretbox.New(bytes.Repeat([]byte{2}, secretbox.KeySize))
	prov := providers.NewStore(conn, box, clock.Now)
	srcs := sources.NewStore(conn, clock.Now)
	ctx := context.Background()
	p, _ := prov.Create(ctx, providers.New{Name: "a", Kind: providers.KindOpenAI, BaseURL: "https://x/v1", Model: "m"})
	src, _ := srcs.Create(ctx, sources.New{Name: "Gmail", Kind: sources.KindGmail, Enabled: true, ProviderID: &p.ID})
	sealed, _ := Seal(box, src.ID, []byte("token-1"))
	srcs.Connect(ctx, src.ID, "owner@example.com", sealed)
	pipeline := ingest.New(conn, srcs, tasks.NewStore(conn, clock.Now), memory.NewStore(conn, clock.Now), prov, func(providers.Provider, string) agents.Client { return silent{} }, clock.Now)
	poller := &fakePoller{}
	return &rig{s: New(srcs, box, pipeline, map[sources.Kind]Poller{sources.KindGmail: poller}), poller: poller, sources: srcs, box: box, src: src}
}

func TestSyncAdvancesTheCursorAndRotatesCredentials(t *testing.T) {
	r := setup(t)
	ctx := context.Background()
	r.poller.batch = Batch{Messages: []ingest.Message{{ExternalID: "m1", Body: "hola", SentAt: time.Now(), Kind: tasks.ContextEmail}}, Cursor: "100", Credentials: []byte("token-2")}
	res, err := r.s.SyncSource(ctx, r.src.ID)
	if err != nil || res.New != 1 {
		t.Fatalf("res %+v err %v", res, err)
	}
	if r.poller.creds[0] != "token-1" || r.poller.calls[0] != "" {
		t.Fatalf("first poll saw creds %v cursor %v", r.poller.creds, r.poller.calls)
	}
	r.poller.batch = Batch{Cursor: "200"}
	r.s.SyncSource(ctx, r.src.ID)
	if r.poller.creds[1] != "token-2" || r.poller.calls[1] != "100" {
		t.Fatalf("second poll saw creds %v cursor %v", r.poller.creds, r.poller.calls)
	}
	if c, _ := r.sources.Cursor(ctx, r.src.ID); c != "200" {
		t.Fatalf("cursor %q", c)
	}
}

func TestAFailedPollMarksTheSourceAndASuccessRecoversIt(t *testing.T) {
	r := setup(t)
	ctx := context.Background()
	r.poller.err = errors.New("gmail answered 401")
	if _, err := r.s.SyncSource(ctx, r.src.ID); err == nil {
		t.Fatal("poll errors surface")
	}
	src, _ := r.sources.Get(ctx, r.src.ID)
	if src.Status != sources.StatusError || src.LastError != "gmail answered 401" {
		t.Fatalf("source %+v", src)
	}
	r.poller.err = nil
	r.poller.batch = Batch{Cursor: "1"}
	if _, err := r.s.SyncSource(ctx, r.src.ID); err != nil {
		t.Fatal(err)
	}
	if src, _ := r.sources.Get(ctx, r.src.ID); src.Status != sources.StatusConnected || src.LastError != "" {
		t.Fatalf("recovered %+v", src)
	}
}

func TestOneSyncPerSourceAtATime(t *testing.T) {
	r := setup(t)
	ctx := context.Background()
	r.poller.release = make(chan struct{})
	done := make(chan error, 1)
	go func() {
		_, err := r.s.SyncSource(ctx, r.src.ID)
		done <- err
	}()
	time.Sleep(20 * time.Millisecond)
	if _, err := r.s.SyncSource(ctx, r.src.ID); !errors.Is(err, ErrBusy) {
		t.Fatalf("second sync: %v", err)
	}
	close(r.poller.release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestOnlyConnectedSourcesWithAConnectorAreSynced(t *testing.T) {
	r := setup(t)
	ctx := context.Background()
	if _, err := r.sources.Disconnect(ctx, r.src.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := r.s.SyncSource(ctx, r.src.ID); !errors.Is(err, ErrNotConnected) {
		t.Fatalf("disconnected: %v", err)
	}
	tg, _ := r.sources.Create(ctx, sources.New{Name: "TG", Kind: sources.KindTelegram})
	r.sources.Connect(ctx, tg.ID, "+1", []byte("x"))
	if _, err := r.s.SyncSource(ctx, tg.ID); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("no connector: %v", err)
	}
	r.s.SyncAll(ctx)
	if len(r.poller.calls) != 0 {
		t.Fatalf("nothing to poll: %v", r.poller.calls)
	}
}

func TestCredentialsAreBoundToTheirSource(t *testing.T) {
	r := setup(t)
	sealed, _ := Seal(r.box, 1, []byte("secret"))
	if _, err := Open(r.box, 2, sealed); err == nil {
		t.Fatal("credentials copied to another source must not open")
	}
	if raw, err := Open(r.box, 1, sealed); err != nil || string(raw) != "secret" {
		t.Fatalf("raw %q err %v", raw, err)
	}
}
