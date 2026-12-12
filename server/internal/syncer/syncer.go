// Package syncer polls connected sources and feeds what they return to the ingest pipeline.
package syncer

import (
	"context"
	"errors"
	"log/slog"
	"strconv"
	"sync"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/ingest"
	"github.com/Gabo-div/n8n-assistant/server/internal/secretbox"
	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
)

var (
	ErrBusy         = errors.New("syncer: this source is already syncing")
	ErrNotConnected = errors.New("syncer: source is not connected")
	ErrUnsupported  = errors.New("syncer: no connector for this kind of source")
)

// Batch is what a connector returns: new messages, where to resume, and credentials if it refreshed them.
type Batch struct {
	Messages    []ingest.Message
	Cursor      string
	Credentials []byte
}

type Poller interface {
	Poll(ctx context.Context, src sources.Source, credentials []byte, cursor string) (Batch, error)
}

func credentialsContext(id int64) string {
	return "source:" + strconv.FormatInt(id, 10) + ":credentials"
}

// Seal encrypts credentials for one source; they will not open under another source's id.
func Seal(box *secretbox.Box, sourceID int64, raw []byte) ([]byte, error) {
	return box.Seal(raw, credentialsContext(sourceID))
}

func Open(box *secretbox.Box, sourceID int64, sealed []byte) ([]byte, error) {
	return box.Open(sealed, credentialsContext(sourceID))
}

type Syncer struct {
	sources  *sources.Store
	box      *secretbox.Box
	pipeline *ingest.Pipeline
	pollers  map[sources.Kind]Poller
	mu       sync.Mutex
	running  map[int64]bool
}

func New(s *sources.Store, box *secretbox.Box, p *ingest.Pipeline, pollers map[sources.Kind]Poller) *Syncer {
	return &Syncer{sources: s, box: box, pipeline: p, pollers: pollers, running: map[int64]bool{}}
}

func (s *Syncer) claim(id int64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.running[id] {
		return false
	}
	s.running[id] = true
	return true
}

func (s *Syncer) release(id int64) {
	s.mu.Lock()
	delete(s.running, id)
	s.mu.Unlock()
}

// SyncSource reads one source now. The cursor only moves after ingest succeeded, so a failed run is retried.
func (s *Syncer) SyncSource(ctx context.Context, id int64) (ingest.Result, error) {
	src, err := s.sources.Get(ctx, id)
	if err != nil {
		return ingest.Result{}, err
	}
	if src.Status == sources.StatusDisconnected {
		return ingest.Result{}, ErrNotConnected
	}
	poller, ok := s.pollers[src.Kind]
	if !ok {
		return ingest.Result{}, ErrUnsupported
	}
	if !s.claim(id) {
		return ingest.Result{}, ErrBusy
	}
	defer s.release(id)

	sealed, err := s.sources.Credentials(ctx, id)
	if err != nil {
		return ingest.Result{}, err
	}
	creds, err := Open(s.box, id, sealed)
	if err != nil {
		return ingest.Result{}, s.fail(ctx, id, "stored credentials could not be read; reconnect the source")
	}
	cursor, err := s.sources.Cursor(ctx, id)
	if err != nil {
		return ingest.Result{}, err
	}
	batch, err := poller.Poll(ctx, src, creds, cursor)
	if err != nil {
		return ingest.Result{}, s.fail(ctx, id, err.Error())
	}
	if batch.Credentials != nil {
		fresh, err := Seal(s.box, id, batch.Credentials)
		if err != nil {
			return ingest.Result{}, err
		}
		if err := s.sources.SetCredentials(ctx, id, fresh); err != nil {
			return ingest.Result{}, err
		}
	}
	res, err := s.pipeline.Ingest(ctx, id, batch.Messages)
	if err != nil {
		return res, s.fail(ctx, id, err.Error())
	}
	if err := s.sources.SetCursor(ctx, id, batch.Cursor); err != nil {
		return res, err
	}
	return res, s.sources.Recover(ctx, id)
}

func (s *Syncer) fail(ctx context.Context, id int64, reason string) error {
	if err := s.sources.Fail(ctx, id, reason); err != nil {
		return err
	}
	return errors.New(reason)
}

// SyncAll reads every enabled, connected source that has a connector, one after another.
func (s *Syncer) SyncAll(ctx context.Context) {
	list, err := s.sources.List(ctx)
	if err != nil {
		slog.Error("sync: list sources", "err", err)
		return
	}
	for _, src := range list {
		if !src.Enabled || src.Status == sources.StatusDisconnected || s.pollers[src.Kind] == nil {
			continue
		}
		run, cancel := context.WithTimeout(ctx, 5*time.Minute)
		res, err := s.SyncSource(run, src.ID)
		cancel()
		if err != nil && !errors.Is(err, ErrBusy) {
			slog.Warn("sync failed", "source", src.ID, "err", err)
		} else if res.New > 0 {
			slog.Info("synced", "source", src.ID, "new", res.New, "tasks", res.Tasks, "facts", res.Facts)
		}
	}
}

// Run syncs every interval until ctx is cancelled.
func (s *Syncer) Run(ctx context.Context, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		s.SyncAll(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
