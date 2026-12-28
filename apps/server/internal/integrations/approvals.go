package integrations

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"slices"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
	"github.com/Gabo-div/n8n-assistant/server/internal/transport"
)

// What waits for the owner's click: held sends and confirmations. A held send keeps its job, and so its file, in
// memory only; what Fidus stored says whether it still waits.

const (
	approveFor = 10 * time.Minute
	keptAsked  = 24 * time.Hour
	// maxAsked and maxRefusals keep a program from tiring the owner into a click.
	maxAsked       = 5
	maxRefusals    = 3
	pausedRefusals = "you refused three requests in a row"

	tooManyAsked Reason = "approvals"

	deniedByOwner = "the owner said no"
	unanswered    = "the owner did not answer in time"

	actionConfirmation = "confirmation"
)

var (
	ErrDecided = errors.New("integrations: it was decided already")
	ErrExpired = errors.New("integrations: it expired")
)

type ApprovalKind string

const (
	ApprovalSend         ApprovalKind = "send"
	ApprovalConfirmation ApprovalKind = "confirmation"
)

// Approval is one thing that waits, with all the owner has to see of it.
type Approval struct {
	ID                 int64
	Kind               ApprovalKind
	IntegrationID      int64
	IntegrationName    string
	SourceID           *int64 // nil for a confirmation
	SourceName         string
	ChatName           string           // as Fidus knows it; the ref when it has no name
	ChatKind           sources.ChatKind // "" where Fidus does not know it
	Text               string           // the message, or what the program wants to do
	Quoted             *QuotedMessage   // nil when it quotes nothing
	File               *ApprovalFile
	FileHead           []byte // the file's first bytes, which tell what it is whatever the program called it
	AskedAt, ExpiresAt time.Time
}

// QuotedMessage is what a held message answers, which is sent along with it.
type QuotedMessage struct {
	By    string // "owner", "other" or "unknown", as the event's trigger says
	Text  string
	Files []transport.Kind
}

func quotedMessage(e Event) *QuotedMessage {
	q := &QuotedMessage{By: e.By, Text: e.Message.Text, Files: []transport.Kind{}}
	for _, f := range e.Message.Files {
		q.Files = append(q.Files, f.Kind)
	}
	return q
}

type ApprovalFile struct {
	Kind       transport.Kind
	MIME, Name string
	Size       int64
}

// void ends requests that are worth nothing since something changed, and the messages that were approved and
// have not left yet.
func void(ctx context.Context, tx *sql.Tx, at time.Time, why Reason, which string, args ...any) error {
	queued := `id IN (SELECT message_row FROM integration_approvals WHERE kind = 'send' AND state = 'approved' AND (` + which + `))`
	if err := failQueued(ctx, tx, at, refusals[why], queued, args...); err != nil {
		return err
	}
	return sources.DropAsked(ctx, tx, at,
		sources.Dropped{State: string(ConfirmationExpired), Told: refusals[why], Result: resultExpired, Why: string(why)},
		which, args...)
}

// expireAsked ends what the owner did not answer, or the program did not collect, in time.
func expireAsked(ctx context.Context, tx *sql.Tx, at time.Time) error {
	return sources.DropAsked(ctx, tx, at,
		sources.Dropped{State: string(ConfirmationExpired), Told: unanswered, Result: resultExpired}, `expires_at <= ?`, at.Unix())
}

// How what waits ends when Fidus stops, and when it finds it left behind by a run that did not.
var (
	shutDown   = sources.Dropped{State: string(ConfirmationExpired), Told: stoppedFirst, Result: "failed", Why: "shutdown"}
	leftBehind = sources.Dropped{State: string(ConfirmationExpired), Told: stoppedFirst, Result: "failed", Why: "restart"}
)

// tidyAsked forgets the words of what was decided a while ago, and later the request.
func tidyAsked(ctx context.Context, tx *sql.Tx, at time.Time) error {
	if err := expireAsked(ctx, tx, at); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE integration_approvals SET content = NULL WHERE content IS NOT NULL AND decided_at <= ?`,
		at.Add(-echoFor).Unix()); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `DELETE FROM integration_approvals WHERE asked_at <= ?`, at.Add(-keptAsked).Unix())
	return err
}

// waitingFor counts what the owner is being asked by one integration.
func waitingFor(ctx context.Context, tx *sql.Tx, integrationID int64, at time.Time) (n int, err error) {
	err = tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM integration_approvals
		WHERE integration_id = ? AND state = 'waiting' AND expires_at > ?`, integrationID, at.Unix()).Scan(&n)
	return n, err
}

// insertAsked records a new request and returns its id.
func insertAsked(ctx context.Context, tx *sql.Tx, at time.Time, publicID string, integrationID int64, kind ApprovalKind,
	messageRow *int64, sealed []byte) (id int64, err error) {
	err = tx.QueryRowContext(ctx, `INSERT INTO integration_approvals
		(public_id, integration_id, kind, message_row, content, asked_at, expires_at) VALUES (?, ?, ?, ?, ?, ?, ?) RETURNING id`,
		publicID, integrationID, kind, messageRow, sealed, at.Unix(), at.Add(approveFor).Unix()).Scan(&id)
	return id, err
}

// recordDecision logs what was asked or answered, never what it said.
func recordDecision(ctx context.Context, tx *sql.Tx, at time.Time, integrationID int64, sourceID *int64, chatRef, action, result string) error {
	var name string
	if err := tx.QueryRowContext(ctx, `SELECT name FROM integrations WHERE id = ?`, integrationID).Scan(&name); err != nil {
		return err
	}
	_, err := record(ctx, tx, at, Entry{IntegrationID: &integrationID, IntegrationName: name, SourceID: sourceID,
		ChatRef: chatRef, Action: action, Result: result})
	return err
}

// hold leaves a send the gate allowed waiting for the owner, with all it will send fixed in its job.
func (o *Outbox) hold(ctx context.Context, j *job) error {
	id, err := newID("appr_")
	if err != nil {
		return err
	}
	// The owner's click is what the gate asked for, so no later check asks again.
	j.call.Approved = true
	tx, err := o.store.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	at := o.now()
	// What changed since the gate allowed it would not be seen by those who drop what already waits.
	refused, err := recheck(ctx, tx, j.call, at)
	if err != nil {
		return err
	}
	var waits int64
	if refused == "" {
		done, err := tx.ExecContext(ctx, `UPDATE integration_messages SET state = ?
			WHERE id = ? AND state = ? AND integration_id IS NOT NULL`, StateWaiting, j.row, StateQueued)
		if err != nil {
			return err
		}
		if waits, err = done.RowsAffected(); err != nil {
			return err
		}
	}
	// It is no longer allowed, or a pause in between has dropped it: it ends without ever waiting.
	if waits == 0 {
		if err := tx.Rollback(); err != nil {
			return err
		}
		o.finish(ctx, j, StateFailed, cmp.Or(refusals[refused], refusals["capability"]), "", false)
		return nil
	}
	if j.approval, err = insertAsked(ctx, tx, at, id, j.integrationID, ApprovalSend, &j.row, nil); err != nil {
		return err
	}
	if err := recordDecision(ctx, tx, at, j.integrationID, &j.call.SourceID, j.call.ChatRef, string(OpSend), resultAsked); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	o.mu.Lock()
	o.asked[j.approval] = j
	stopped := o.stopped
	o.mu.Unlock()
	// Fidus began to stop while this was being stored.
	if stopped {
		o.dropHeld(ctx)
	}
	return nil
}

// heldJobs is what waits for a click, by the request's id.
func (o *Outbox) heldJobs() map[int64]*job {
	o.mu.Lock()
	defer o.mu.Unlock()
	return maps.Clone(o.asked)
}

func (o *Outbox) heldJob(id int64) *job {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.asked[id]
}

// abandon gives up a held send that will never go out: its files go, and its log entry ends if it has not.
func (o *Outbox) abandon(ctx context.Context, id int64) {
	o.mu.Lock()
	j := o.asked[id]
	if j != nil {
		delete(o.asked, id)
		o.give(j.integrationID, j.size)
	}
	o.mu.Unlock()
	if j == nil {
		return
	}
	// The entry is ended with the request, unless the request went away with the account.
	if err := o.store.Finish(ctx, j.entry, "failed"); err != nil && !errors.Is(err, ErrNotReserved) {
		slog.Warn("integrations: finish a send", "integration", j.integrationID, "err", err)
	}
}

// review ends what expired or is no longer allowed, and gives up the held sends that no longer wait.
func (o *Outbox) review(ctx context.Context) error {
	held := o.heldJobs()
	tx, err := o.store.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	at := o.now()
	if err := expireAsked(ctx, tx, at); err != nil {
		return err
	}
	if err := voidLapsed(ctx, tx, at); err != nil {
		return err
	}
	var gone []int64
	for _, id := range slices.Sorted(maps.Keys(held)) {
		var state ConfirmationState
		err := tx.QueryRowContext(ctx, `SELECT state FROM integration_approvals WHERE id = ?`, id).Scan(&state)
		switch {
		// Gone with its account or its integration.
		case errors.Is(err, sql.ErrNoRows), state == ConfirmationRejected, state == ConfirmationExpired:
			gone = append(gone, id)
		case err != nil:
			return err
		case state == ConfirmationWaiting:
			refused, err := recheck(ctx, tx, held[id].call, at)
			if err != nil {
				return err
			}
			if refused == "" {
				continue
			}
			if err := void(ctx, tx, at, refused, `id = ?`, id); err != nil {
				return err
			}
			gone = append(gone, id)
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	for _, id := range gone {
		o.abandon(ctx, id)
	}
	return nil
}

// changed follows something of the owner's that may have ended requests: their files go at once, and the programs
// waiting for an answer look again.
func (o *Outbox) changed() {
	if err := o.review(context.Background()); err != nil {
		slog.Warn("integrations: review what waits", "err", err)
	}
	o.announce()
}

// decisions is closed when a request is next decided or dropped.
func (o *Outbox) decisions() <-chan struct{} {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.decided
}

func (o *Outbox) announce() {
	o.mu.Lock()
	defer o.mu.Unlock()
	close(o.decided)
	o.decided = make(chan struct{})
}

// Approvals lists what waits for the owner, the oldest first.
func (o *Outbox) Approvals(ctx context.Context) ([]Approval, error) {
	if err := o.review(ctx); err != nil {
		return nil, err
	}
	rows, err := o.store.db.QueryContext(ctx, `
		SELECT a.id, a.public_id, a.kind, a.integration_id, i.name, a.content, a.asked_at, a.expires_at,
			m.source_id, COALESCE(s.name, ''), COALESCE(NULLIF(c.name, ''), m.chat_ref, ''),
			COALESCE(c.kind, '')
		FROM integration_approvals a
		JOIN integrations i ON i.id = a.integration_id
		LEFT JOIN integration_messages m ON m.id = a.message_row
		LEFT JOIN sources s ON s.id = m.source_id
		LEFT JOIN source_chats c ON c.source_id = m.source_id AND c.ref = m.chat_ref
		WHERE a.state = 'waiting' AND a.expires_at > ? ORDER BY a.id`, o.now().Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Approval{}
	for rows.Next() {
		var a Approval
		var public string
		var sealed []byte
		var asked, expires int64
		if err := rows.Scan(&a.ID, &public, &a.Kind, &a.IntegrationID, &a.IntegrationName, &sealed, &asked, &expires,
			&a.SourceID, &a.SourceName, &a.ChatName, &a.ChatKind); err != nil {
			return nil, err
		}
		a.AskedAt, a.ExpiresAt = time.Unix(asked, 0).UTC(), time.Unix(expires, 0).UTC()
		if a.Kind == ApprovalConfirmation {
			if a.Text, err = o.description(public, sealed); err != nil {
				return nil, err
			}
			out = append(out, a)
			continue
		}
		// One without its job cannot be sent, so it is not offered.
		j := o.heldJob(a.ID)
		if j == nil {
			continue
		}
		a.Text, a.Quoted = j.out.Text, j.quoted
		if f := j.out.File; f != nil {
			meta := fileOf(f)
			a.File, a.FileHead = &meta, slices.Clone(f.Data[:min(len(f.Data), 512)])
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func fileOf(f *transport.OutFile) ApprovalFile {
	return ApprovalFile{Kind: f.Kind, MIME: f.MIME, Name: f.Name, Size: int64(len(f.Data))}
}

// description opens what a confirmation says; "" once it is forgotten.
func (o *Outbox) description(publicID string, sealed []byte) (string, error) {
	if sealed == nil {
		return "", nil
	}
	body, err := o.box.Open(sealed, confirmationContext(publicID))
	if err != nil {
		return "", err
	}
	var text string
	return text, json.Unmarshal(body, &text)
}

// ApprovalFile is a copy of the file of a held send, as it will be sent.
func (o *Outbox) ApprovalFile(ctx context.Context, id int64) (ApprovalFile, []byte, error) {
	if err := o.review(ctx); err != nil {
		return ApprovalFile{}, nil, err
	}
	j := o.heldJob(id)
	if j == nil || j.out.File == nil {
		return ApprovalFile{}, nil, ErrNotFound
	}
	return fileOf(j.out.File), slices.Clone(j.out.File.Data), nil
}

// request is one that the owner may still decide.
type request struct {
	id, integrationID int64
	kind              ApprovalKind
}

// undecidedRequest finds a request that waits, on the caller's transaction.
func (o *Outbox) undecidedRequest(ctx context.Context, tx *sql.Tx, id int64) (request, error) {
	r := request{id: id}
	var state ConfirmationState
	var expires int64
	err := tx.QueryRowContext(ctx, `SELECT integration_id, kind, state, expires_at FROM integration_approvals WHERE id = ?`, id).
		Scan(&r.integrationID, &r.kind, &state, &expires)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return request{}, ErrNotFound
	case err != nil:
		return request{}, err
	case state == ConfirmationExpired || (state == ConfirmationWaiting && expires <= o.now().Unix()):
		return request{}, ErrExpired
	case state != ConfirmationWaiting:
		return request{}, ErrDecided
	}
	return r, nil
}

// Approve sends a held message, or says yes to a confirmation, if it is still allowed.
func (o *Outbox) Approve(ctx context.Context, id int64) error {
	ctx = context.WithoutCancel(ctx)
	tx, err := o.store.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	r, err := o.undecidedRequest(ctx, tx, id)
	if err != nil {
		return err
	}
	at := o.now()
	var j *job
	var refused Reason
	if r.kind == ApprovalSend {
		if j = o.heldJob(id); j == nil {
			return ErrNotFound
		}
		refused, err = recheck(ctx, tx, j.call, at)
	} else {
		refused, err = lapsed(ctx, tx, r.integrationID, at)
	}
	if err != nil {
		return err
	}
	if refused != "" {
		if err := void(ctx, tx, at, refused, `id = ?`, id); err != nil {
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
		o.abandon(ctx, id)
		o.announce()
		return RefusedError{refused}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE integration_approvals SET state = ?, decided_at = ? WHERE id = ?`,
		ConfirmationApproved, at.Unix(), id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE integrations SET rejections = 0 WHERE id = ?`, r.integrationID); err != nil {
		return err
	}
	if j == nil {
		err = recordDecision(ctx, tx, at, r.integrationID, nil, "", actionConfirmation, resultApproved)
	} else {
		if _, err := tx.ExecContext(ctx, `UPDATE integration_messages SET state = ?, approved = 1, updated_at = ?
			WHERE id = ? AND state = ?`, StateQueued, at.Unix(), j.row, StateWaiting); err != nil {
			return err
		}
		err = recordDecision(ctx, tx, at, r.integrationID, &j.call.SourceID, j.call.ChatRef, string(OpSend), resultApproved)
	}
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	o.announce()
	if j != nil {
		o.push(ctx, j)
	}
	return nil
}

// Reject drops a request. Three in a row pause the integration.
func (o *Outbox) Reject(ctx context.Context, id int64) error {
	ctx = context.WithoutCancel(ctx)
	tx, err := o.store.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	r, err := o.undecidedRequest(ctx, tx, id)
	if err != nil {
		return err
	}
	at := o.now()
	no := sources.Dropped{State: string(ConfirmationRejected), Told: deniedByOwner, Result: resultRejected}
	if err := sources.DropAsked(ctx, tx, at, no, `id = ?`, id); err != nil {
		return err
	}
	if r.kind == ApprovalConfirmation {
		if err := recordDecision(ctx, tx, at, r.integrationID, nil, "", actionConfirmation, resultRejected); err != nil {
			return err
		}
	}
	var refusals int
	if err := tx.QueryRowContext(ctx, `UPDATE integrations SET rejections = rejections + 1 WHERE id = ? RETURNING rejections`,
		r.integrationID).Scan(&refusals); err != nil {
		return err
	}
	// In this transaction, so that nothing is approved between the third refusal and the pause.
	pause := refusals >= maxRefusals
	if pause {
		i, err := scan(tx.QueryRowContext(ctx, `SELECT `+columns+` FROM integrations WHERE id = ?`, r.integrationID))
		if err != nil {
			return err
		}
		e, err := pausing(ctx, pausedRefusals)(tx, i, at)
		if err != nil {
			return err
		}
		if e.action != "" {
			if err := apply(ctx, tx, at, i, e); err != nil {
				return err
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	o.abandon(ctx, id)
	o.announce()
	if pause {
		o.store.stopped(r.integrationID)
	}
	return nil
}
