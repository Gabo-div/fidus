package integrations

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
	"github.com/Gabo-div/n8n-assistant/server/internal/transport"
)

const (
	// readsPerMinute is how often one integration may read back a chat, which asks the platform each time.
	readsPerMinute = 10
	// historyTimeout is within the time the server has to write an answer.
	historyTimeout = 30 * time.Second

	byOwner       = "owner"
	byOther       = "other"
	byIntegration = "integration"
	// byUnknown is a message on the owner's side that Fidus cannot tell from one of its sends.
	byUnknown = "unknown"

	// clockSkew is how far the platform's clock is taken to differ from this one.
	clockSkew = 30 * time.Second
)

// ErrNotRead is a platform that did not give the messages. Its own words may name people, so they are dropped.
var ErrNotRead = errors.New("integrations: the platform could not be read")

// HistoryLine is one message read back from a chat.
type HistoryLine struct {
	transport.Message
	By      string // "owner", "other", "integration" or "unknown"
	EventID string // "evt_x" when this integration received it, else ""
	SentID  string // "msg_x" when this integration sent it, else ""
}

// MessageID is what the program may call the message, "" when it neither received nor sent it.
func (l HistoryLine) MessageID() string {
	if l.SentID != "" || l.EventID == "" {
		return l.SentID
	}
	return messageID(l.EventID)
}

// History reads the recent messages of a granted chat.
type History struct {
	store   *Store
	gate    *Gate
	hub     *Hub
	readers map[sources.Kind]transport.Historian
	now     func() time.Time
	warn    func(msg string, args ...any) // a field for tests

	mu    sync.Mutex
	reads map[int64][]time.Time // by integration, in the last minute
}

func NewHistory(s *Store, g *Gate, h *Hub, readers map[sources.Kind]transport.Historian, now func() time.Time) *History {
	return &History{store: s, gate: g, hub: h, readers: readers, now: now, warn: slog.Warn, reads: map[int64][]time.Time{}}
}

// Read gives the last messages of the chat, the oldest first.
func (h *History) Read(ctx context.Context, integrationID int64, chatID string, limit int) ([]HistoryLine, error) {
	kind, sourceID, chatRef, err := h.hub.Ref(ctx, integrationID, chatID)
	if err == nil && kind != RefChat {
		err = ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	call := Call{IntegrationID: integrationID, SourceID: sourceID, ChatRef: chatRef, Op: OpHistory}
	entry, err := h.gate.admitRead(ctx, call, h.take)
	if err != nil {
		return nil, err
	}
	lines, err := h.lines(ctx, call, limit)
	if err == nil {
		// The platform takes its time, and the owner may have paused or narrowed the integration meanwhile.
		err = h.gate.readDone(ctx, call, entry)
		if refused := (RefusedError{}); errors.As(err, &refused) {
			return nil, err
		}
	}
	if err != nil {
		h.failed(ctx, call, entry, err)
		return nil, err
	}
	return lines, nil
}

func (h *History) lines(ctx context.Context, c Call, limit int) ([]HistoryLine, error) {
	messages, err := h.fetch(ctx, c, limit)
	if err != nil {
		return nil, err
	}
	lines := make([]HistoryLine, 0, len(messages))
	for _, m := range messages {
		line, err := h.line(ctx, c.IntegrationID, m)
		if err != nil {
			return nil, err
		}
		lines = append(lines, line)
	}
	return lines, nil
}

// failed makes the log say that a read did not end well. Of the error only its kind is logged: its words may name
// people.
func (h *History) failed(ctx context.Context, c Call, entry Entry, err error) {
	class := "database"
	switch {
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		class = "timeout"
	case errors.Is(err, transport.ErrNotConnected):
		class = "not connected"
	case errors.Is(err, ErrNotRead), errors.Is(err, transport.ErrUnknownChat):
		class = "platform"
	}
	h.warn("integrations: history not read", "integration", c.IntegrationID, "source", c.SourceID, "class", class)
	entry.Result, entry.Reason = resultFailed, class
	if err := h.gate.readFailed(context.WithoutCancel(ctx), entry); err != nil {
		h.warn("integrations: log a failed read", "integration", c.IntegrationID, "err", err)
	}
}

// take counts one more read, unless the minute is full.
func (h *History) take(integrationID int64, at time.Time) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	recent := slices.DeleteFunc(h.reads[integrationID], func(then time.Time) bool { return at.Sub(then) >= time.Minute })
	free := len(recent) < readsPerMinute
	if free {
		recent = append(recent, at)
	}
	h.reads[integrationID] = recent
	return free
}

// admitRead is Authorize for reading back, with its own limit. The entry it returns is not logged yet: readDone or
// readFailed logs it once it is known how the read ended.
func (g *Gate) admitRead(ctx context.Context, c Call, take func(int64, time.Time) bool) (Entry, error) {
	tx, err := g.store.db.BeginTx(ctx, nil)
	if err != nil {
		return Entry{}, err
	}
	defer tx.Rollback()
	at := g.now()
	st, err := assess(ctx, tx, c, at)
	if err != nil {
		return Entry{}, err
	}
	refused := st.refused
	if refused == "" && !take(c.IntegrationID, at) {
		refused = "rate"
	}
	i := st.integration
	e := Entry{IntegrationID: &i.ID, IntegrationName: i.Name, SourceID: st.sourceID, ChatRef: c.ChatRef, Action: string(c.Op),
		Result: resultOK}
	if refused != "" {
		e.Reason = string(refused)
		if err := recordRefused(ctx, tx, at, e); err != nil {
			return Entry{}, err
		}
		if err := tx.Commit(); err != nil {
			return Entry{}, err
		}
		g.strike(ctx, i.ID, refused)
		return Entry{}, RefusedError{refused}
	}
	return e, tx.Commit()
}

// readFailed logs that a read did not end well: once a minute at most for a chat, whatever went wrong.
func (g *Gate) readFailed(ctx context.Context, e Entry) error {
	tx, err := g.store.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	at := g.now()
	var logged bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM integration_log
		WHERE source_id IS ? AND action = ? AND at > ? AND integration_id = ? AND chat_ref = ? AND result = ?)`,
		e.SourceID, e.Action, at.Add(-time.Minute).Unix(), e.IntegrationID, e.ChatRef, e.Result).Scan(&logged); err != nil || logged {
		return err
	}
	if _, err := record(ctx, tx, at, e); err != nil {
		return err
	}
	return tx.Commit()
}

// readDone asks the gate again about a read that has waited for the platform, and logs it as fine or as refused,
// once a minute at most for a chat.
func (g *Gate) readDone(ctx context.Context, c Call, e Entry) error {
	tx, err := g.store.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	at := g.now()
	reason, err := recheck(ctx, tx, c, at)
	if err != nil {
		return err
	}
	if reason != "" {
		e.Reason = string(reason)
		err = recordRefused(ctx, tx, at, e)
	} else {
		_, err = recordOnce(ctx, tx, at, e)
	}
	if err == nil {
		err = tx.Commit()
	}
	if err == nil && reason != "" {
		err = RefusedError{reason}
	}
	return err
}

func (h *History) fetch(ctx context.Context, c Call, limit int) ([]transport.Message, error) {
	var platform sources.Kind
	if err := h.store.db.QueryRowContext(ctx, `SELECT kind FROM sources WHERE id = ?`, c.SourceID).Scan(&platform); err != nil {
		return nil, err
	}
	reader := h.readers[platform]
	if reader == nil {
		return nil, transport.ErrNotConnected
	}
	ctx, cancel := context.WithTimeout(ctx, historyTimeout)
	defer cancel()
	messages, err := reader.History(ctx, c.SourceID, c.ChatRef, limit)
	switch {
	case err == nil:
		return messages, nil
	case errors.Is(err, transport.ErrNotConnected), errors.Is(err, transport.ErrUnknownChat):
		return nil, err
	case errors.Is(err, context.DeadlineExceeded), ctx.Err() != nil:
		// To the program it is a platform that was not read, like any other.
		return nil, fmt.Errorf("%w: %w", ErrNotRead, context.DeadlineExceeded)
	}
	return nil, ErrNotRead
}

// line says who wrote a message, and what this integration knows it as.
func (h *History) line(ctx context.Context, integrationID int64, m transport.Message) (HistoryLine, error) {
	l := HistoryLine{Message: m, By: byOther}
	if m.FromOwner {
		l.By = byOwner
	}
	sent, id, err := h.sent(ctx, integrationID, m)
	if err != nil {
		return HistoryLine{}, err
	}
	if sent {
		l.By, l.SentID = byIntegration, id
		return l, nil
	}
	if m.FromOwner {
		doubt, err := h.doubtful(ctx, m)
		if err != nil {
			return HistoryLine{}, err
		}
		if doubt {
			l.By = byUnknown
		}
	}
	l.EventID, err = h.eventOf(ctx, integrationID, m)
	return l, err
}

// doubtful says whether Fidus cannot tell if the owner wrote m: it has forgotten what it sent that long ago, the
// message is older than what it keeps of this account, or a send of about then has no known result and no id of
// the platform's own.
func (h *History) doubtful(ctx context.Context, m transport.Message) (bool, error) {
	// A send is forgotten keptSent after it was asked for, which is a while before its message.
	if m.SentAt.Before(h.now().Add(time.Hour - keptSent)) {
		return true, nil
	}
	// The records of sends go with a deleted source, and when another account takes one.
	var doubt bool
	err := h.store.db.QueryRowContext(ctx, `SELECT
		EXISTS (SELECT 1 FROM sources WHERE id = ?1 AND created_at > ?5)
		OR EXISTS (SELECT 1 FROM integration_log
			WHERE source_id = ?1 AND action = 'grant_removed' AND reason = ?6 AND at > ?5)
		OR EXISTS (SELECT 1 FROM integration_messages
			WHERE source_id = ?1 AND chat_ref = ?2 AND state IN ('sending', 'sent', 'unknown')
				AND (message_id IS NULL OR guessed = 1) AND COALESCE(began_at, created_at) <= ?3 AND updated_at >= ?4)`,
		m.SourceID, m.ChatRef, m.SentAt.Add(clockSkew).Unix(), m.SentAt.Add(-echoFor).Unix(), m.SentAt.Unix(),
		sources.AccountSwitched).Scan(&doubt)
	return doubt, err
}

// eventOf is the id of the event in which the integration received m, "" when there is none. The same test as
// Received's, so that the ids of its files work.
func (h *History) eventOf(ctx context.Context, integrationID int64, m transport.Message) (string, error) {
	rows, err := h.store.db.QueryContext(ctx, `SELECT public_id, payload FROM integration_events
		WHERE integration_id = ? AND source_id = ? AND chat_ref = ? AND message_id = ? AND type <> 'gap' AND by_owner = ?
			AND state IN ('handed', 'taken') AND payload IS NOT NULL AND created_at > ?`,
		integrationID, m.SourceID, m.ChatRef, m.ID, m.FromOwner, h.now().Add(-keptFor).Unix())
	if err != nil {
		return "", err
	}
	defer rows.Close()
	for rows.Next() {
		e := Event{IntegrationID: integrationID}
		var sealed []byte
		if err := rows.Scan(&e.ID, &sealed); err != nil {
			return "", err
		}
		// Others choose their message ids on some platforms, so who sent it is part of which message it is.
		if !m.FromOwner {
			// One that cannot be opened is left out, as the event list leaves it.
			if err := h.hub.open(&e, sealed); err != nil || e.Message.SenderRef != m.SenderRef {
				continue
			}
		}
		return e.ID, nil
	}
	return "", rows.Err()
}

// sent says whether an integration sent m, with the id of the send when it was this one. Unlike recognise it
// changes nothing, and does not wait.
func (h *History) sent(ctx context.Context, integrationID int64, m transport.Message) (bool, string, error) {
	// Others choose their message ids on some platforms, so theirs can only come from another linked account.
	if !m.FromOwner {
		found, err := h.hub.fromLinked(ctx, m, m.SentAt.Add(clockSkew))
		return found != notEcho, "", err
	}
	var by sql.NullInt64
	var public string
	err := h.store.db.QueryRowContext(ctx, `SELECT integration_id, public_id FROM integration_messages
		WHERE source_id = ?1 AND message_id = ?2 AND (message_id = send_id OR chat_ref = ?3)
		UNION ALL SELECT integration_id, '' FROM integration_messages WHERE source_id = ?1 AND second_id = ?2 AND chat_ref = ?3
		LIMIT 1`, m.SourceID, m.ID, m.ChatRef).Scan(&by, &public)
	switch {
	case err == nil:
		if !by.Valid || by.Int64 != integrationID {
			public = ""
		}
		return true, public, nil
	case !errors.Is(err, sql.ErrNoRows):
		return false, "", err
	}
	// A send with no id yet may be this one, and must not pass for the owner's words.
	list, err := h.hub.unsettled(ctx, m)
	written := cmp.Or(m.Written, m.Text)
	if err != nil || strings.TrimSpace(written) == "" {
		return false, "", err
	}
	// Only a send that had begun by then can be it.
	beganBy := m.SentAt.Add(clockSkew).Unix()
	return slices.ContainsFunc(list, func(c candidate) bool {
		return c.open && c.began <= beganBy && h.hub.says(c.public, c.sealed, written)
	}), "", nil
}
