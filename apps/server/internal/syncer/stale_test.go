package syncer

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/ingest"
	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
	"github.com/Gabo-div/n8n-assistant/server/internal/tasks"
)

type midwayPoller struct {
	during func()
	batch  Batch
}

func (p *midwayPoller) Poll(context.Context, sources.Source, []byte, string) (Batch, error) {
	p.during()
	return p.batch, nil
}

func refreshed() Batch {
	return Batch{Messages: []ingest.Message{{ExternalID: "m1", Body: "hola", SentAt: time.Now(), Kind: tasks.ContextEmail}}, Cursor: "100", Credentials: []byte("token-2")}
}

func TestARefreshedTokenIsDroppedWhenTheSourceIsDisconnectedDuringTheSync(t *testing.T) {
	r := setup(t)
	ctx := context.Background()
	r.s.pollers[sources.KindGmail] = &midwayPoller{batch: refreshed(), during: func() {
		r.sources.Disconnect(ctx, r.src.ID)
	}}
	if _, err := r.s.SyncSource(ctx, r.src.ID); !errors.Is(err, ErrStale) {
		t.Fatalf("err %v", err)
	}
	got, _ := r.sources.Get(ctx, r.src.ID)
	if got.Status != sources.StatusDisconnected {
		t.Fatalf("the disconnect must win: %+v", got)
	}
	if creds, _ := r.sources.Credentials(ctx, r.src.ID); creds != nil {
		t.Fatal("the old mailbox's token was written back")
	}
	if c, _ := r.sources.Cursor(ctx, r.src.ID); c != "" {
		t.Fatalf("cursor %q", c)
	}
}

func TestARefreshedTokenIsDroppedWhenAnotherAccountConnectsDuringTheSync(t *testing.T) {
	r := setup(t)
	ctx := context.Background()
	other, _ := Seal(r.box, r.src.ID, []byte("other-token"))
	r.s.pollers[sources.KindGmail] = &midwayPoller{batch: refreshed(), during: func() {
		r.sources.Connect(ctx, r.src.ID, "other@example.com", other)
	}}
	res, err := r.s.SyncSource(ctx, r.src.ID)
	if !errors.Is(err, ErrStale) || res.New != 0 {
		t.Fatalf("res %+v err %v", res, err)
	}
	sealed, _ := r.sources.Credentials(ctx, r.src.ID)
	if raw, err := Open(r.box, r.src.ID, sealed); err != nil || string(raw) != "other-token" {
		t.Fatalf("the new account's credentials must stay: %q %v", raw, err)
	}
	if c, _ := r.sources.Cursor(ctx, r.src.ID); c != "" {
		t.Fatalf("cursor %q", c)
	}
}

func TestACursorIsNotWrittenWhenTheSourceIsDisconnectedDuringTheSync(t *testing.T) {
	r := setup(t)
	ctx := context.Background()
	r.s.pollers[sources.KindGmail] = &midwayPoller{batch: Batch{Cursor: "100"}, during: func() {
		r.sources.Disconnect(ctx, r.src.ID)
	}}
	if _, err := r.s.SyncSource(ctx, r.src.ID); !errors.Is(err, ErrStale) {
		t.Fatalf("err %v", err)
	}
	if c, _ := r.sources.Cursor(ctx, r.src.ID); c != "" {
		t.Fatalf("cursor %q", c)
	}
	if got, _ := r.sources.Get(ctx, r.src.ID); got.Status != sources.StatusDisconnected {
		t.Fatalf("source %+v", got)
	}
}
