package integrations

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base32"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
	"github.com/Gabo-div/n8n-assistant/server/internal/transport"
)

const (
	// MaxQueued is how many events may wait for one integration.
	MaxQueued = 1000
	// keptFor is how long an event is stored; only a command stops waiting sooner.
	keptFor = 24 * time.Hour
)

// waiting are the states of an event its integration has not acknowledged. sources.dropEvents names them too,
// since sources cannot import this package.
const waiting = `('queued', 'handed')`

const actionDelivered = "delivered"

// Event is something an integration receives.
type Event struct {
	ID, MessageID string // "evt_x", "msg_x"; a gap has no message
	Type          string // "command", "message" or "gap"
	Command, Args string
	By            string // "owner" or "other"
	IntegrationID int64
	Message       transport.Message // zero for a gap
	Grant         Grant             // as it is now
	Manifest      Manifest          // approved now
}

// Received is what Authorize needs to know of an event being answered; nil for a gap, which answers nothing.
func (e Event) Received() *Received {
	if e.Type == typeGap {
		return nil
	}
	return &Received{IntegrationID: e.IntegrationID, SourceID: e.Message.SourceID, ChatRef: e.Message.ChatRef, At: e.Message.SentAt}
}

type Page struct {
	Events []Event
	Cursor string
}

// payload is what is stored sealed of an event.
type payload struct {
	Command, Args string
	Message       transport.Message
}

// sealing binds a payload to its row, so that it opens nowhere else.
func sealing(integrationID int64, publicID string) string {
	return fmt.Sprintf("integration:%d:event:%s", integrationID, publicID)
}

func newID(prefix string) (string, error) {
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return prefix + strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(raw)), nil
}

func messageID(eventID string) string { return "msg_" + strings.TrimPrefix(eventID, "evt_") }

// open reads the sealed payload into an event.
func (h *Hub) open(e *Event, sealed []byte) error {
	body, err := h.box.Open(sealed, sealing(e.IntegrationID, e.ID))
	if err != nil {
		return err
	}
	var p payload
	if err := json.Unmarshal(body, &p); err != nil {
		return err
	}
	e.MessageID, e.Command, e.Args, e.Message = messageID(e.ID), p.Command, p.Args, p.Message
	e.By = "other"
	if p.Message.FromOwner {
		e.By = "owner"
	}
	return nil
}

// drop ends the wait of the events that match, and forgets what they held.
func drop(ctx context.Context, tx *sql.Tx, where string, args ...any) error {
	_, err := tx.ExecContext(ctx,
		`UPDATE integration_events SET state = 'dropped', payload = NULL WHERE state IN `+waiting+` AND (`+where+`)`, args...) //nolint:gosec // where is always a constant of this package
	return err
}

// lose drops the events of one integration that match, and leaves a gap where the first of them was.
func lose(ctx context.Context, tx *sql.Tx, at time.Time, integrationID int64, where string, args ...any) error {
	var first sql.NullInt64
	if err := tx.QueryRowContext(ctx, `SELECT MIN(id) FROM integration_events
		WHERE integration_id = ? AND state IN `+waiting+` AND type <> 'gap' AND (`+where+`)`,
		append([]any{integrationID}, args...)...).Scan(&first); err != nil || !first.Valid {
		return err
	}
	if err := drop(ctx, tx, `integration_id = ? AND type <> 'gap' AND (`+where+`)`, append([]any{integrationID}, args...)...); err != nil {
		return err
	}
	public, err := newID("evt_")
	if err != nil {
		return err
	}
	// One gap says it all, and it is already in front. If it had been handed out it becomes a new, unseen one:
	// a cursor sent for the old does not take it, and a program that drops repeated ids still reads it.
	told, err := tx.ExecContext(ctx, `UPDATE integration_events
		SET state = 'queued', handout = NULL, public_id = CASE state WHEN 'handed' THEN ? ELSE public_id END
		WHERE integration_id = ? AND type = 'gap' AND state IN `+waiting, public, integrationID)
	if err != nil {
		return err
	}
	if n, err := told.RowsAffected(); err != nil || n > 0 {
		return err
	}
	// Events are read in the order of their ids, so the gap takes the place of what was lost. The row that was
	// there moves out of the way and stays, to remember its message.
	if _, err := tx.ExecContext(ctx, `UPDATE integration_events SET id = (SELECT MAX(id) + 1 FROM integration_events) WHERE id = ?`,
		first.Int64); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO integration_events (id, public_id, integration_id, type, created_at, expires_at)
		VALUES (?, ?, ?, ?, ?, ?)`, first.Int64, public, integrationID, typeGap, at.Unix(), at.Add(keptFor).Unix())
	return err
}

// sweep expires what has waited too long and forgets what is past keeping.
func sweep(ctx context.Context, tx *sql.Tx, at time.Time) error {
	now := at.Unix()
	// A command running out is what it is meant to do; a message running out is a loss to tell of.
	const overdue = `type = 'message' AND expires_at <= ?`
	rows, err := tx.QueryContext(ctx, `SELECT DISTINCT integration_id FROM integration_events
		WHERE state IN `+waiting+` AND `+overdue, now)
	if err != nil {
		return err
	}
	defer rows.Close()
	var losers []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return err
		}
		losers = append(losers, id)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	rows.Close()
	for _, id := range losers {
		if err := lose(ctx, tx, at, id, overdue, now); err != nil {
			return err
		}
	}
	if err := drop(ctx, tx, `type = 'command' AND expires_at <= ?`, now); err != nil {
		return err
	}
	// A gap stays until it is acknowledged or dropped, or the loss might never be told.
	if _, err := tx.ExecContext(ctx, `DELETE FROM integration_events WHERE created_at <= ? AND NOT (type = 'gap' AND state IN `+waiting+`)`,
		at.Add(-keptFor).Unix()); err != nil {
		return err
	}
	// What was sent is forgotten once its text no longer tells it apart, and the row later.
	if _, err := tx.ExecContext(ctx, `UPDATE integration_messages SET content = NULL
		WHERE content IS NOT NULL AND updated_at <= ? AND state IN ('sent', 'failed', 'unknown')`, at.Add(-echoFor).Unix()); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `DELETE FROM integration_messages WHERE created_at <= ?`, at.Add(-keptSent).Unix())
	return err
}

// Tidy expires and forgets what is past keeping. It also runs at startup with integrations off, so that what was
// kept while they were on does not stay.
func (s *Store) Tidy(ctx context.Context) error {
	// Asked before the transaction: the outbox is never waited for while the database is held.
	running, live := []int64{}, []int64{}
	if s.holding != nil {
		running, live = s.holding()
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	at := s.now()
	if err := settleStuck(ctx, tx, at, running, live); err != nil {
		return err
	}
	if err := tidyAsked(ctx, tx, at); err != nil {
		return err
	}
	if err := sweep(ctx, tx, at); err != nil {
		return err
	}
	return tx.Commit()
}

// standing is what an integration may receive right now.
type standing struct {
	name     string
	approved Manifest
	paused   bool // by itself or with all the others
	grants   map[int64]holding
}

// holding is a grant and the state of its source.
type holding struct {
	Grant
	on     bool // enabled and connected
	broken bool // enabled, with a connection that may recover
	kind   sources.Kind
}

func standingOf(ctx context.Context, tx *sql.Tx, integrationID int64) (standing, error) {
	i, err := scan(tx.QueryRowContext(ctx, `SELECT `+columns+` FROM integrations WHERE id = ?`, integrationID))
	if err != nil {
		return standing{}, err
	}
	var all bool
	if err := tx.QueryRowContext(ctx, `SELECT paused FROM integration_settings WHERE id = 1`).Scan(&all); err != nil {
		return standing{}, err
	}
	out := standing{name: i.Name, approved: i.Manifest, paused: all || i.Paused, grants: map[int64]holding{}}
	rows, err := tx.QueryContext(ctx, `SELECT `+grantColumns+`, s.enabled AND s.status = ?, s.enabled AND s.status = ?, s.kind
		FROM integration_grants g JOIN sources s ON s.id = g.source_id WHERE g.integration_id = ?`,
		sources.StatusConnected, sources.StatusError, integrationID)
	if err != nil {
		return standing{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var h holding
		if h.Grant, err = scanGrant(rows, &h.on, &h.broken, &h.kind); err != nil {
			return standing{}, err
		}
		out.grants[h.ID] = h
	}
	return out, rows.Err()
}

// listed is one waiting event as read from the queue.
type listed struct {
	event   Event
	id      int64
	queued  bool  // never handed out
	handout int64 // 0 when it has no number to be acknowledged by
}

// Take acknowledges what was handed out up to cursor, and hands out what waits and may still be received. The
// cursor is "<id>.<number>" of the event with the highest hand-out number on its page; the events of a page are in
// the order of the queue.
func (h *Hub) Take(ctx context.Context, integrationID int64, cursor string, limit int) (Page, error) {
	tx, err := h.store.db.BeginTx(ctx, nil)
	if err != nil {
		return Page{}, err
	}
	defer tx.Rollback()
	// A cursor counts only while the event it names still has the number it says, and otherwise acknowledges nothing.
	// Sent again under a later number, that event would take with it others that never arrived; and a number alone
	// is given out again after a restored backup. A number that cannot be read is 0, which no event has.
	named, number, _ := strings.Cut(cursor, ".")
	handout, _ := strconv.ParseInt(number, 10, 64)
	if _, err := tx.ExecContext(ctx, `UPDATE integration_events SET state = 'taken'
		WHERE integration_id = ?1 AND state = 'handed'
			AND handout <= (SELECT handout FROM integration_events WHERE public_id = ?2 AND integration_id = ?1 AND handout = ?3)`,
		integrationID, named, handout); err != nil {
		return Page{}, err
	}
	at := h.now()
	if err := sweep(ctx, tx, at); err != nil {
		return Page{}, err
	}
	st, err := standingOf(ctx, tx, integrationID)
	if err != nil {
		return Page{}, err
	}
	var found []listed
	var refused []int64
	for {
		var unreadable []listed
		if found, refused, unreadable, err = h.list(ctx, tx, integrationID, st, max(limit, 1)); err != nil {
			return Page{}, err
		}
		if len(unreadable) == 0 {
			break
		}
		// One that cannot be opened must not hold back the rest; it is told of as a loss, and the list read again.
		for _, r := range unreadable {
			if err := lose(ctx, tx, at, integrationID, `id = ?`, r.id); err != nil {
				return Page{}, err
			}
			slog.Error("integrations: an event could not be opened and is lost", "integration", integrationID, "event", r.event.ID)
		}
	}
	for _, id := range refused {
		if err := drop(ctx, tx, `id = ?`, id); err != nil {
			return Page{}, err
		}
	}
	page, err := handOut(ctx, tx, at, integrationID, st.name, cursor, found)
	if err != nil {
		return Page{}, err
	}
	if err := tx.Commit(); err != nil {
		return Page{}, err
	}
	return page, nil
}

// handOut numbers what is sent for the first time and makes the page, with its cursor.
func handOut(ctx context.Context, tx *sql.Tx, at time.Time, integrationID int64, name, cursor string, found []listed) (Page, error) {
	page := Page{Events: []Event{}, Cursor: cursor}
	if len(found) == 0 {
		return page, nil
	}
	var highest int64
	ids := make([]int64, 0, len(found))
	for _, r := range found {
		if r.handout == 0 {
			if err := tx.QueryRowContext(ctx, `UPDATE integrations SET last_handout = last_handout + 1 WHERE id = ?
				RETURNING last_handout`, integrationID).Scan(&r.handout); err != nil {
				return Page{}, err
			}
			if _, err := tx.ExecContext(ctx, `UPDATE integration_events SET state = 'handed', handout = ? WHERE id = ?`,
				r.handout, r.id); err != nil {
				return Page{}, err
			}
			if r.queued {
				if err := logDelivery(ctx, tx, at, name, r.event); err != nil {
					return Page{}, err
				}
			}
		}
		if r.handout > highest {
			highest, page.Cursor = r.handout, r.event.ID+"."+strconv.FormatInt(r.handout, 10)
		}
		ids = append(ids, r.id)
		page.Events = append(page.Events, r.event)
	}
	sent, err := json.Marshal(ids)
	if err != nil {
		return Page{}, err
	}
	// The cursor acknowledges every number up to it, so what is not on this page gives up any such number, and
	// gets a new one when it is sent again.
	_, err = tx.ExecContext(ctx, `UPDATE integration_events SET handout = NULL
		WHERE integration_id = ? AND state = 'handed' AND handout <= ? AND id NOT IN (SELECT value FROM json_each(?))`,
		integrationID, highest, string(sent))
	return page, err
}

// list reads the waiting events in order and sorts them into those to hand out, at most limit and a gap, those that
// may no longer be received and those that cannot be opened. What waits for its source to recover is left as it is.
func (h *Hub) list(ctx context.Context, tx *sql.Tx, integrationID int64, st standing, limit int) (found []listed, refused []int64, unreadable []listed, err error) {
	rows, err := tx.QueryContext(ctx, `SELECT id, public_id, type, state = 'queued', COALESCE(handout, 0), grant_id, payload
		FROM integration_events WHERE integration_id = ? AND state IN `+waiting+` ORDER BY id`, integrationID)
	if err != nil {
		return nil, nil, nil, err
	}
	defer rows.Close()
	// The gap takes no room: with a full queue and a limit of 1 it would be all a program ever got.
	for taken := 0; taken < limit && rows.Next(); {
		r := listed{event: Event{IntegrationID: integrationID, Manifest: st.approved}}
		var grantID sql.NullInt64
		var sealed []byte
		if err := rows.Scan(&r.id, &r.event.ID, &r.event.Type, &r.queued, &r.handout, &grantID, &sealed); err != nil {
			return nil, nil, nil, err
		}
		if st.paused {
			refused = append(refused, r.id)
			continue
		}
		if r.event.Type != typeGap {
			grant, ok := st.grants[grantID.Int64]
			if !ok || (!grant.on && !grant.broken) {
				refused = append(refused, r.id)
				continue
			}
			if err := h.open(&r.event, sealed); err != nil {
				unreadable = append(unreadable, r)
				continue
			}
			if !stillDelivers(grant.Grant, grant.kind, st.approved, inbound(r.event.Message), r.event.Type, r.event.Command) {
				refused = append(refused, r.id)
				continue
			}
			if grant.broken {
				continue
			}
			r.event.Grant = grant.Grant
			taken++
		}
		found = append(found, r)
	}
	return found, refused, unreadable, rows.Err()
}

// logDelivery notes that an event was handed out: every command, and a chat's messages once a minute at most,
// so that a busy chat does not bury the rest of the log.
func logDelivery(ctx context.Context, tx *sql.Tx, at time.Time, name string, e Event) error {
	if e.Type == typeGap {
		return nil
	}
	m := e.Message
	if e.Type == typeMessage {
		var logged bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM integration_log
			WHERE source_id = ? AND action = ? AND at > ? AND integration_id = ? AND chat_ref = ?)`,
			m.SourceID, actionDelivered, at.Add(-time.Minute).Unix(), e.IntegrationID, m.ChatRef).Scan(&logged); err != nil || logged {
			return err
		}
	}
	_, err := record(ctx, tx, at, Entry{IntegrationID: &e.IntegrationID, IntegrationName: name, SourceID: &m.SourceID,
		ChatRef: m.ChatRef, ChatName: m.ChatName, Action: actionDelivered, Result: resultOK})
	return err
}

// latest is the reference of the newest message of a chat still kept for this integration, or nil.
func (h *Hub) latest(ctx context.Context, integrationID, sourceID int64, chatRef string) ([]byte, error) {
	e := Event{IntegrationID: integrationID}
	var sealed []byte
	err := h.store.db.QueryRowContext(ctx, `SELECT public_id, payload FROM integration_events
		WHERE integration_id = ? AND source_id = ? AND chat_ref = ? AND type <> 'gap' AND payload IS NOT NULL AND created_at > ?
		ORDER BY id DESC LIMIT 1`, integrationID, sourceID, chatRef, h.now().Add(-keptFor).Unix()).Scan(&e.ID, &sealed)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	// One that cannot be opened is no reason not to send.
	if h.open(&e, sealed) == nil {
		return e.Message.Raw, nil
	}
	return nil, nil
}

// Received loads an event by its id or its message's, once handed out and while it is still kept.
func (h *Hub) Received(ctx context.Context, integrationID int64, publicID string) (Event, error) {
	if rest, ok := strings.CutPrefix(publicID, "msg_"); ok {
		publicID = "evt_" + rest
	}
	tx, err := h.store.db.BeginTx(ctx, nil)
	if err != nil {
		return Event{}, err
	}
	defer tx.Rollback()
	e := Event{ID: publicID, IntegrationID: integrationID}
	var grantID int64
	var sealed []byte
	err = tx.QueryRowContext(ctx, `SELECT type, grant_id, payload FROM integration_events
		WHERE public_id = ? AND integration_id = ? AND state IN ('handed', 'taken') AND type <> 'gap'
			AND payload IS NOT NULL AND created_at > ?`,
		publicID, integrationID, h.now().Add(-keptFor).Unix()).Scan(&e.Type, &grantID, &sealed)
	if errors.Is(err, sql.ErrNoRows) {
		return Event{}, ErrNotFound
	}
	if err != nil {
		return Event{}, err
	}
	st, err := standingOf(ctx, tx, integrationID)
	if err != nil {
		return Event{}, err
	}
	held, ok := st.grants[grantID]
	if !ok {
		return Event{}, ErrNotFound
	}
	e.Grant, e.Manifest = held.Grant, st.approved
	if err := h.open(&e, sealed); err != nil {
		return Event{}, err
	}
	return e, nil
}
