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
	ErrStale        = errors.New("syncer: the source was disconnected or reconnected during the sync")
)

// Batch is what a connector returns: new messages, where to resume, and credentials if it refreshed them.
type Batch struct {
	Messages    []ingest.Message
	Cursor      string
	Credentials []byte
	// Buffered means the messages came from a local buffer, so the read proves nothing about the connection.
	Buffered bool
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
	// broke holds sources this syncer marked as failed, so a buffered source can clear its own error
	// without hiding one its live connection reported.
	broke  map[int64]bool
	last   map[int64]time.Time
	failed map[int64]bool
}

func New(s *sources.Store, box *secretbox.Box, p *ingest.Pipeline, pollers map[sources.Kind]Poller) *Syncer {
	return &Syncer{sources: s, box: box, pipeline: p, pollers: pollers, running: map[int64]bool{}, broke: map[int64]bool{}, last: map[int64]time.Time{}, failed: map[int64]bool{}}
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
	fresh := sealed
	if batch.Credentials != nil {
		if fresh, err = Seal(s.box, id, batch.Credentials); err != nil {
			return ingest.Result{}, err
		}
	}
	if current, err := s.sources.SwapCredentials(ctx, id, sealed, fresh); err != nil {
		return ingest.Result{}, err
	} else if !current {
		return ingest.Result{}, ErrStale
	}
	res, err := s.pipeline.Ingest(ctx, id, batch.Messages)
	if _, ok := errors.AsType[*ingest.AgentError](err); ok {
		return res, err
	}
	if err != nil {
		return res, s.fail(ctx, id, err.Error())
	}
	if current, err := s.sources.AdvanceCursor(ctx, id, fresh, batch.Cursor); err != nil {
		return res, err
	} else if !current {
		return res, ErrStale
	}
	s.mu.Lock()
	broke := s.broke[id]
	delete(s.broke, id)
	s.mu.Unlock()
	if batch.Buffered && !broke {
		return res, nil
	}
	return res, s.sources.Recover(ctx, id)
}

func (s *Syncer) fail(ctx context.Context, id int64, reason string) error {
	s.mu.Lock()
	s.broke[id] = true
	s.mu.Unlock()
	if err := s.sources.Fail(ctx, id, reason); err != nil {
		return err
	}
	return errors.New(reason)
}

func (s *Syncer) eligible(ctx context.Context) []sources.Source {
	list, err := s.sources.List(ctx)
	if err != nil {
		slog.Error("sync: list sources", "err", err)
		return nil
	}
	var out []sources.Source
	for _, src := range list {
		if src.Enabled && src.Status != sources.StatusDisconnected && s.pollers[src.Kind] != nil {
			out = append(out, src)
		}
	}
	return out
}

func (s *Syncer) syncLogged(ctx context.Context, id int64) error {
	run, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	res, err := s.SyncSource(run, id)
	if err != nil && !errors.Is(err, ErrBusy) {
		slog.Warn("sync failed", "source", id, "err", err)
	} else if res.New > 0 {
		slog.Info("synced", "source", id, "new", res.New, "tasks", res.Tasks, "facts", res.Facts)
	}
	return err
}

// SyncAll reads every enabled, connected source that has a connector, one after another.
func (s *Syncer) SyncAll(ctx context.Context) {
	for _, src := range s.eligible(ctx) {
		_ = s.syncLogged(ctx, src.ID)
	}
}

// retryAfter is the longest a failed read waits before it is tried again.
const retryAfter = 15 * time.Minute

// SyncDue reads the sources whose own interval, or fallback when they have none, has passed since their last read.
// A failed read is retried within retryAfter; a source that was busy is tried again on the next call.
func (s *Syncer) SyncDue(ctx context.Context, now time.Time, fallback time.Duration) {
	for _, src := range s.eligible(ctx) {
		every := fallback
		if src.SyncMinutes != nil {
			every = time.Duration(*src.SyncMinutes) * time.Minute
		}
		s.mu.Lock()
		last, seen := s.last[src.ID]
		wait := every
		if s.failed[src.ID] {
			wait = min(every, retryAfter)
		}
		due := !seen || now.Sub(last) >= wait
		s.mu.Unlock()
		if !due {
			continue
		}
		err := s.syncLogged(ctx, src.ID)
		if errors.Is(err, ErrBusy) {
			continue
		}
		s.mu.Lock()
		s.last[src.ID] = now
		s.failed[src.ID] = err != nil
		s.mu.Unlock()
	}
}

// Run checks every minute which sources are due until ctx is cancelled.
func (s *Syncer) Run(ctx context.Context, fallback time.Duration, now func() time.Time) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		s.SyncDue(ctx, now(), fallback)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
