package integrations

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/secretbox"
	"github.com/Gabo-div/n8n-assistant/server/internal/transport"
)

// maxWaits is how many polls of one integration may wait at once.
const maxWaits = 2

var ErrBusy = errors.New("integrations: too many polls at once")

// Hub keeps what the integrations may receive until they fetch it.
type Hub struct {
	store *Store
	gate  *Gate
	box   *secretbox.Box
	now   func() time.Time

	mu      sync.Mutex
	waiters map[int64][]chan struct{}
	closed  chan struct{}
	once    sync.Once
	swept   time.Time // when Publish last tidied the queue

	stirred  chan struct{} // closed, and replaced, when a send gets its id or its result
	patience time.Duration // echoWait, but for tests
}

func NewHub(s *Store, g *Gate, box *secretbox.Box, now func() time.Time) *Hub {
	return &Hub{store: s, gate: g, box: box, now: now, waiters: map[int64][]chan struct{}{}, closed: make(chan struct{}),
		stirred: make(chan struct{}), patience: echoWait}
}

func inbound(m transport.Message) Inbound {
	return Inbound{SourceID: m.SourceID, ChatRef: m.ChatRef, ChatKind: m.ChatKind, MessageID: m.ID, SenderRef: m.SenderRef,
		FromOwner: m.FromOwner, Edited: m.Edited, Forwarded: m.Forwarded, SentAt: m.SentAt, Text: m.Text}
}

// Publish implements transport.Publisher. On an error nothing is kept and nothing is claimed.
func (h *Hub) Publish(ctx context.Context, m transport.Message) (bool, error) {
	// Asked first: what an integration sent must not reach ingest either, whoever else may receive here.
	back, err := h.recognise(ctx, m)
	if err != nil {
		return false, err
	}
	if back == ours {
		return true, nil
	}
	// A person writing in a chat is what the breaker counts from.
	if back == notEcho && !m.Edited {
		if err := h.store.answered(ctx, m.SourceID, m.ChatRef); err != nil {
			return false, err
		}
	}
	if taken, err := h.gate.botsTake(ctx, inbound(m)); err != nil || taken {
		return taken, err
	}
	routing, err := h.gate.Route(ctx, inbound(m))
	if err != nil {
		return false, err
	}
	if back == perhapsOurs {
		routing = Routing{}
	}
	// Most messages are nobody's to receive, and must not cost a write.
	if len(routing.Deliveries) == 0 && !m.FromOwner {
		return false, nil
	}
	tx, err := h.store.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	at := h.now()
	if h.sweepDue(at) {
		if err := sweep(ctx, tx, at); err != nil {
			return false, err
		}
	}
	var reached []int64
	for _, d := range routing.Deliveries {
		queued, err := h.enqueue(ctx, tx, at, d, m)
		if err != nil {
			return false, err
		}
		if queued {
			reached = append(reached, d.IntegrationID)
		}
	}
	// Asked of what is stored, so that the same message delivered again is claimed again. Only the owner's own
	// can be: others choose their message ids on some platforms.
	var claimed bool
	if m.FromOwner {
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM integration_events
			WHERE source_id = ? AND chat_ref = ? AND message_id = ? AND type = ? AND type <> 'gap' AND by_owner -- not a gap: for the index
				AND integration_id IN (SELECT integration_id FROM integration_keys WHERE `+live+`))`,
			m.SourceID, m.ChatRef, m.ID, typeCommand, at.Unix()).Scan(&claimed); err != nil {
			return false, err
		}
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	h.wake(reached...)
	return claimed, nil
}

// sweepDue says whether Publish should tidy the queue: once a minute at most. Take always does.
func (h *Hub) sweepDue(at time.Time) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if since := at.Sub(h.swept); since >= 0 && since < time.Minute {
		return false
	}
	h.swept = at
	return true
}

// enqueue stores one delivery, unless its integration has no key to fetch it with or may no longer have it.
func (h *Hub) enqueue(ctx context.Context, tx *sql.Tx, at time.Time, d Delivery, m transport.Message) (bool, error) {
	var keyed bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM integration_keys WHERE integration_id = ? AND `+live+`)`,
		d.IntegrationID, at.Unix()).Scan(&keyed); err != nil || !keyed {
		return false, err
	}
	// The gate answered before this transaction began, and a pause or a change may have come in between.
	st, err := standingOf(ctx, tx, d.IntegrationID)
	if err != nil {
		return false, err
	}
	held, ok := st.grants[d.GrantID]
	if st.paused || !ok || !held.on || !stillDelivers(held.Grant, held.kind, st.approved, inbound(m), d.Type, d.Command) {
		return false, nil
	}

	public, err := newID("evt_")
	if err != nil {
		return false, err
	}
	body, err := json.Marshal(payload{Command: d.Command, Args: d.Args, Message: m})
	if err != nil {
		return false, err
	}
	sealed, err := h.box.Seal(body, sealing(d.IntegrationID, public))
	if err != nil {
		return false, err
	}
	expires := at.Add(keptFor)
	if d.Type == typeCommand {
		expires = m.SentAt.Add(MaxAge)
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO integration_events (public_id, integration_id, grant_id, source_id, type, by_owner, chat_ref, message_id,
			created_at, expires_at, payload)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT DO NOTHING`,
		public, d.IntegrationID, d.GrantID, m.SourceID, d.Type, m.FromOwner, m.ChatRef, m.ID, at.Unix(), expires.Unix(), sealed); err != nil {
		return false, err
	}
	return true, lose(ctx, tx, at, d.IntegrationID, `id <= (SELECT id FROM integration_events
		WHERE integration_id = ? AND state IN `+waiting+` AND type <> 'gap' ORDER BY id DESC LIMIT 1 OFFSET ?)`,
		d.IntegrationID, MaxQueued)
}

// Wait takes, or waits up to wait for something to take. again runs before every look at the queue after the
// first, and when the wait runs out; an error from it ends the wait with that error.
func (h *Hub) Wait(ctx context.Context, integrationID int64, cursor string, limit int, wait time.Duration,
	again func(context.Context) error) (Page, error) {
	woken := make(chan struct{}, 1)
	// Registered before the first look, so that nothing published after it goes unnoticed.
	if !h.join(integrationID, woken) {
		return Page{}, ErrBusy
	}
	defer h.leave(integrationID, woken)
	timer := time.NewTimer(wait)
	defer timer.Stop()
	if again == nil {
		again = func(context.Context) error { return nil }
	}
	for first := true; ; first = false {
		if !first {
			if err := again(ctx); err != nil {
				return Page{}, err
			}
		}
		page, err := h.Take(ctx, integrationID, cursor, limit)
		if err != nil || len(page.Events) > 0 {
			return page, err
		}
		select {
		case <-woken:
		case <-timer.C:
			// So that a key revoked while nothing arrived is not answered as if it still worked.
			if err := again(ctx); err != nil {
				return Page{}, err
			}
			return page, nil
		case <-h.closed:
			return page, nil
		case <-ctx.Done():
			return Page{}, ctx.Err()
		}
	}
}

// Close ends every wait, for shutdown.
func (h *Hub) Close() {
	h.once.Do(func() { close(h.closed) })
}

func (h *Hub) join(integrationID int64, woken chan struct{}) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.waiters[integrationID]) >= maxWaits {
		return false
	}
	h.waiters[integrationID] = append(h.waiters[integrationID], woken)
	return true
}

func (h *Hub) leave(integrationID int64, woken chan struct{}) {
	h.mu.Lock()
	defer h.mu.Unlock()
	left := slices.DeleteFunc(h.waiters[integrationID], func(c chan struct{}) bool { return c == woken })
	if len(left) == 0 {
		delete(h.waiters, integrationID)
		return
	}
	h.waiters[integrationID] = left
}

// wake makes the waiting polls of these integrations look again.
func (h *Hub) wake(integrationIDs ...int64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, id := range integrationIDs {
		for _, woken := range h.waiters[id] {
			select {
			case woken <- struct{}{}:
			default:
			}
		}
	}
}
