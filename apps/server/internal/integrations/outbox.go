package integrations

import (
	"cmp"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/Gabo-div/n8n-assistant/server/internal/secretbox"
	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
	"github.com/Gabo-div/n8n-assistant/server/internal/transport"
)

const (
	maxKey  = 100
	maxText = 4096
	// sendTimeout ends a call to a platform that does not answer.
	sendTimeout = 90 * time.Second
	// changeTimeout is for a reaction, edit or deletion, whose answer the program waits for: less than the
	// 60 s the server has to write it.
	changeTimeout = 45 * time.Second
	// stuckAfter is longer than a send can take: one still being sent lost its result.
	stuckAfter = sendTimeout + 30*time.Second
	// storeTries is how often a result is written before it is given up.
	storeTries = 5
	keptSent   = 30 * 24 * time.Hour
)

// SendInput is one message a program asks to send.
type SendInput struct {
	Key     string // Idempotency-Key, 1-100 visible ASCII characters
	Chat    string // "chat_x"; may be "" when ReplyTo is set
	ReplyTo string // "msg_x" or "evt_x" it answers; what allows a reply
	Quote   bool   // show it as an answer to that message
	Text    string // the caption when there is a file
	File    string // "file_x" of an upload
	Audio   string // a second upload, for the kind that takes one
	Kind    transport.Kind
	Seconds float64
	Width   uint32
	Height  uint32
}

type SendState string

const (
	StateWaiting SendState = "waiting_approval"
	StateQueued  SendState = "queued"
	StateSending SendState = "sending"
	StateSent    SendState = "sent"
	StateFailed  SendState = "failed"
	// StateUnknown may or may not have been sent; Fidus never tries it again.
	StateUnknown SendState = "unknown"
)

type Sent struct {
	ID     string // "msg_x"
	State  SendState
	Reason string
	At     time.Time
}

// RefusedError is a call the gate does not allow.
type RefusedError struct{ Reason Reason }

func (e RefusedError) Error() string { return "integrations: refused: " + string(e.Reason) }

// InputError is what is wrong with a request, shown to the program as written.
type InputError struct{ Msg string }

func (e InputError) Error() string { return e.Msg }

var (
	ErrKeyReused = errors.New("integrations: the idempotency key was used for another request")
	// ErrNoAnswer is a reaction, edit or deletion that may or may not have happened.
	ErrNoAnswer = errors.New("integrations: no answer from the platform; it may have happened")
)

// approval is why a send that would have to wait for the owner, and cannot, is refused.
const approval Reason = "approval"

// The reasons a program is told. They name no chat, person or error of a platform.
const (
	noAnswer     = "no answer from the platform; it may have been sent"
	notSentHere  = "Fidus could not send it"
	stoppedFirst = "Fidus stopped before sending it"
	restarted    = "Fidus restarted while sending it; it may have been sent"
)

var refusals = map[Reason]string{
	"paused":           "it was paused",
	"source_off":       sources.OffReason,
	"chat_not_granted": "the chat is no longer granted",
	"capability":       "this is no longer allowed",
	"expired":          "it is too late to answer that message",
	approval:           "it needs the owner's approval",
}

// Outbox is the only thing that makes a transport write from the owner's accounts.
type Outbox struct {
	store   *Store
	gate    *Gate
	hub     *Hub
	box     *secretbox.Box
	senders map[sources.Kind]transport.Sender
	// accounts is the store through which sources are changed, asked to tell of one that stops.
	accounts *sources.Store
	now      func() time.Time

	// retryWait is the pause before a result that could not be stored is tried again.
	retryWait func()

	// accepting lets one request at a time take its key, its place in the limits and its files.
	accepting sync.Mutex

	mu      sync.Mutex
	ctx     context.Context // set by Start
	stopped bool
	queues  map[int64][]*job // by source: each account sends one message at a time, in order
	busy    map[int64]bool
	live    map[int64]*job // by row, until settled
	uploads map[string]upload
	held    int64           // bytes of files in memory
	heldBy  map[int64]int64 // the same bytes, by integration
	wg      sync.WaitGroup
	ready   chan struct{}
	asked   map[int64]*job // held sends, by the id of the request that waits
	decided chan struct{}  // closed, and replaced, when a request is decided or dropped
	// tick is how often what has expired is tidied; a field for tests.
	tick time.Duration
}

// job is one message on its way.
type job struct {
	row, integrationID, entry int64
	call                      Call
	sender                    transport.Sender
	out                       transport.Outgoing
	running                   bool           // its worker has it; guarded by mu
	size                      int64          // of its files
	kind                      transport.Kind // as its file comes back, "" without one
	done                      chan struct{}
	approval                  int64          // the request it waits or waited under, 0 if it never did
	quoted                    *QuotedMessage // what it quotes, for the owner to see
}

func NewOutbox(s *Store, g *Gate, h *Hub, box *secretbox.Box, senders map[sources.Kind]transport.Sender,
	accounts *sources.Store, now func() time.Time) *Outbox {
	o := &Outbox{store: s, gate: g, hub: h, box: box, senders: senders, accounts: accounts, now: now, retryWait: func() { time.Sleep(time.Second) },
		ready: make(chan struct{}), asked: map[int64]*job{}, decided: make(chan struct{}), tick: time.Minute,
		heldBy: map[int64]int64{},
		queues: map[int64][]*job{}, busy: map[int64]bool{}, live: map[int64]*job{}, uploads: map[string]upload{}}
	// A paused or deleted integration keeps no files.
	s.onStop = func(integrationID int64) {
		o.dropUploads(integrationID)
		o.changed()
	}
	s.onNarrow = o.changed
	s.onAccountStop = accounts.Stopped
	s.holding = o.holding
	return o
}

// Kinds is what an account of this platform can send as a file.
func (o *Outbox) Kinds(kind sources.Kind) []transport.Kind {
	if s, ok := o.senders[kind]; ok {
		return s.Kinds()
	}
	return nil
}

// Ready is closed once Start has settled what a restart left behind, and never if that failed.
func (o *Outbox) Ready() <-chan struct{} { return o.ready }

// Start settles what a restart left behind, then sends until ctx ends.
func (o *Outbox) Start(ctx context.Context) error {
	// Asked for here, so that an outbox that never runs leaves nothing behind.
	defer o.accounts.OnStop(o.changed)()
	if err := o.settle(ctx); err != nil {
		return err
	}
	o.mu.Lock()
	o.ctx = ctx
	for source := range o.queues {
		o.wake(source)
	}
	o.mu.Unlock()
	close(o.ready)
	tick := time.NewTicker(o.tick)
	defer tick.Stop()
	for ctx.Err() == nil {
		select {
		case <-ctx.Done():
		case <-tick.C:
			// So that texts and files do not outstay their ten minutes while nothing arrives.
			if err := o.store.Tidy(ctx); err != nil && ctx.Err() == nil {
				slog.Warn("integrations: tidy", "err", err)
			}
			o.mu.Lock()
			o.expire()
			o.mu.Unlock()
			// Whoever waits for an answer is told of one that expired.
			o.changed()
		}
	}
	o.mu.Lock()
	o.stopped = true
	var waiting []*job
	for _, q := range o.queues {
		waiting = append(waiting, q...)
	}
	clear(o.queues)
	o.mu.Unlock()
	for _, j := range waiting {
		o.finish(context.WithoutCancel(ctx), j, StateFailed, stoppedFirst, "", false)
	}
	o.dropHeld(context.WithoutCancel(ctx))
	o.wg.Wait()
	return nil
}

// dropHeld ends what waits for the owner when Fidus stops: the files of the held sends do not outlive it.
func (o *Outbox) dropHeld(ctx context.Context) {
	drop := func() error {
		tx, err := o.store.db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if err := sources.DropAsked(ctx, tx, o.now(), shutDown, `TRUE`); err != nil {
			return err
		}
		return tx.Commit()
	}
	if err := drop(); err != nil {
		slog.Warn("integrations: drop what waits", "err", err)
	}
	for id := range o.heldJobs() {
		o.abandon(ctx, id)
	}
}

// settle ends what an earlier run of Fidus left unfinished. What was queued or waited for the owner never went
// out; what was being sent may have.
func (o *Outbox) settle(ctx context.Context) error {
	o.mu.Lock()
	rows, entries := []int64{}, []int64{}
	for row, j := range o.live {
		rows, entries = append(rows, row), append(entries, j.entry)
	}
	requests := []int64{}
	for id, j := range o.asked {
		requests, entries = append(requests, id), append(entries, j.entry)
	}
	o.mu.Unlock()
	mine, err := json.Marshal(rows)
	if err != nil {
		return err
	}
	theirs, err := json.Marshal(entries)
	if err != nil {
		return err
	}
	waiting, err := json.Marshal(requests)
	if err != nil {
		return err
	}
	tx, err := o.store.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	const notMine = `id NOT IN (SELECT value FROM json_each(?))`
	// What ran out of time before now did not end for the restart.
	if err := expireAsked(ctx, tx, o.now()); err != nil {
		return err
	}
	// Confirmations too: the program asks again.
	if err := sources.DropAsked(ctx, tx, o.now(), leftBehind, notMine, string(waiting)); err != nil {
		return err
	}
	if err := failQueued(ctx, tx, o.now(), stoppedFirst, notMine, string(mine)); err != nil {
		return err
	}
	if err := endSending(ctx, tx, o.now(), restarted, notMine, string(mine)); err != nil {
		return err
	}
	// A reservation with no message to tell what became of it.
	if _, err := tx.ExecContext(ctx, `UPDATE integration_log SET result = 'unknown'
		WHERE result = ? AND id NOT IN (SELECT value FROM json_each(?))`,
		resultReserved, string(theirs)); err != nil {
		return err
	}
	return tx.Commit()
}

// holding tells the store which messages are still the outbox's to end: those a worker is sending, and those
// with a job, which includes the ones that wait.
func (o *Outbox) holding() (running, live []int64) {
	o.mu.Lock()
	defer o.mu.Unlock()
	// Never nil: json_each would read that as one null, which excludes every row.
	running, live = []int64{}, []int64{}
	for row, j := range o.live {
		live = append(live, row)
		if j.running {
			running = append(running, row)
		}
	}
	return running, live
}

// failQueued ends the messages matched by which that never went out.
//
//nolint:gosec // which is always a constant of this package
func failQueued(ctx context.Context, tx *sql.Tx, at time.Time, reason, which string, args ...any) error {
	left := ` FROM integration_messages WHERE state = 'queued' AND (` + which + `)`
	if _, err := tx.ExecContext(ctx, `UPDATE integration_log SET result = 'failed' WHERE result = ? AND id IN (SELECT entry_id`+left+`)`,
		append([]any{resultReserved}, args...)...); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `UPDATE integration_messages SET state = 'failed', reason = ?, updated_at = ?
		WHERE id IN (SELECT id`+left+`)`, append([]any{reason, at.Unix()}, args...)...)
	return err
}

// endSending ends the messages matched by which that are marked as being sent and whose call is over. One whose
// message has already shown up went out; of the others nothing is known. What their text still tells is counted
// from at.
//
//nolint:gosec // which is always a constant of this package
func endSending(ctx context.Context, tx *sql.Tx, at time.Time, reason, which string, args ...any) error {
	left := ` FROM integration_messages WHERE state = 'sending' AND (` + which + `)`
	const arrived = `COALESCE(message_id <> send_id, 0)`
	params := append(append(slices.Clone(args), resultReserved), args...)
	if _, err := tx.ExecContext(ctx, `UPDATE integration_log SET result = IIF(
			(SELECT `+arrived+left+` AND entry_id = integration_log.id), 'ok', 'unknown')
		WHERE result = ? AND id IN (SELECT entry_id`+left+`)`, params...); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `UPDATE integration_messages SET state = IIF(`+arrived+`, 'sent', 'unknown'),
		reason = IIF(`+arrived+`, '', ?), updated_at = ? WHERE id IN (SELECT id`+left+`)`, append([]any{reason, at.Unix()}, args...)...)
	return err
}

// settleStuck ends what was left long after any call has ended: sends still marked as being sent that no worker
// has, and messages still queued that nothing holds, whose result could not be stored.
func settleStuck(ctx context.Context, tx *sql.Tx, at time.Time, running, live []int64) error {
	sending, err := json.Marshal(running)
	if err != nil {
		return err
	}
	holding, err := json.Marshal(live)
	if err != nil {
		return err
	}
	const old = `updated_at <= ? AND id NOT IN (SELECT value FROM json_each(?))`
	before := at.Add(-stuckAfter).Unix()
	if err := failQueued(ctx, tx, at, notSentHere, old, before, string(holding)); err != nil {
		return err
	}
	return endSending(ctx, tx, at, noAnswer, old, before, string(sending))
}

func (in SendInput) check() error {
	visible := !strings.ContainsFunc(in.Key, func(r rune) bool { return r < '!' || r > '~' })
	switch {
	case in.Key == "" || len(in.Key) > maxKey || !visible:
		return InputError{"The idempotency key must be 1 to 100 visible ASCII characters"}
	case in.Chat == "" && in.ReplyTo == "":
		return InputError{"Name a chat, or the message to answer"}
	case in.Quote && in.ReplyTo == "":
		return InputError{"Quoting needs the message to answer"}
	case in.File == "" && strings.TrimSpace(in.Text) == "":
		return InputError{"Send a text or a file"}
	case utf8.RuneCountInString(in.Text) > maxText:
		return InputError{"The text is longer than 4096 characters"}
	case in.File != "" && in.Kind == "":
		return InputError{"Say what kind of file it is"}
	case in.File == "" && (in.Kind != "" || in.Audio != ""):
		return InputError{"A kind and an audio go with a file"}
	case in.File != "" && (in.Audio != "") != (in.Kind == transport.KindSoundSticker):
		return InputError{"An audio goes with a sound sticker, and only with it"}
	case in.Audio != "" && in.Audio == in.File:
		return InputError{"The audio must be another file"}
	}
	return nil
}

// Send queues a message the gate allows and waits up to wait for the result. The same key again returns the
// first Sent.
func (o *Outbox) Send(ctx context.Context, integrationID int64, in SendInput, wait time.Duration) (Sent, error) {
	if err := in.check(); err != nil {
		return Sent{}, err
	}
	// A program that hangs up must not leave the request half taken.
	keep := context.WithoutCancel(ctx)
	id, done, err := o.accept(keep, integrationID, in)
	if err != nil {
		return Sent{}, err
	}
	if done != nil && wait > 0 {
		timer := time.NewTimer(wait)
		defer timer.Stop()
		select {
		case <-done:
		case <-timer.C:
		case <-ctx.Done():
		}
	}
	return o.Get(keep, integrationID, id)
}

// Get is what became of a message of this integration.
func (o *Outbox) Get(ctx context.Context, integrationID int64, id string) (Sent, error) {
	s, err := o.stored(ctx, integrationID, id)
	if err != nil || s.State != StateWaiting {
		return s, err
	}
	// It may have expired, or lost its permission, since it was last looked at.
	if err := o.review(ctx); err != nil {
		return Sent{}, err
	}
	return o.stored(ctx, integrationID, id)
}

func (o *Outbox) stored(ctx context.Context, integrationID int64, id string) (Sent, error) {
	s := Sent{ID: id}
	var at int64
	err := o.store.db.QueryRowContext(ctx, `SELECT state, reason, updated_at FROM integration_messages
		WHERE public_id = ? AND integration_id = ?`, id, integrationID).Scan(&s.State, &s.Reason, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return Sent{}, ErrNotFound
	}
	if err != nil {
		return Sent{}, err
	}
	s.At = time.Unix(at, 0).UTC()
	return s, nil
}

func requestContext(publicID string) string { return contentContext(publicID) + ":request" }

// accept claims the key, has the gate allow the send and queues it. done is closed once it is settled, and nil
// when it already is.
func (o *Outbox) accept(ctx context.Context, integrationID int64, in SendInput) (id string, done <-chan struct{}, err error) {
	o.accepting.Lock()
	defer o.accepting.Unlock()
	key := in.Key
	in.Key = ""
	request, err := json.Marshal(in)
	if err != nil {
		return "", nil, err
	}
	digest := sha256.Sum256(request)

	var row int64
	var sealed []byte
	err = o.store.db.QueryRowContext(ctx, `SELECT id, public_id, fingerprint FROM integration_messages
		WHERE integration_id = ? AND idempotency_key = ?`, integrationID, key).Scan(&row, &id, &sealed)
	if err == nil {
		if first, err := o.box.Open(sealed, requestContext(id)); err != nil || string(first) != string(digest[:]) {
			return "", nil, ErrKeyReused
		}
		o.mu.Lock()
		defer o.mu.Unlock()
		if j := o.live[row]; j != nil {
			done = j.done
		}
		return id, done, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return "", nil, err
	}

	j, err := o.address(ctx, integrationID, in)
	if err != nil {
		return "", nil, err
	}
	if id, err = newID("msg_"); err != nil {
		return "", nil, err
	}
	if sealed, err = o.box.Seal(digest[:], requestContext(id)); err != nil {
		return "", nil, err
	}
	at := o.now().Unix()
	if err := o.store.db.QueryRowContext(ctx, `
		INSERT INTO integration_messages (public_id, integration_id, source_id, chat_ref, idempotency_key, state, file_kind,
			fingerprint, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?) RETURNING id`,
		id, integrationID, j.call.SourceID, j.call.ChatRef, key, StateQueued, j.kind, sealed, at, at).Scan(&j.row); err != nil {
		return "", nil, err
	}
	if err := o.enqueue(ctx, j, id, in); err != nil {
		// Nothing went out, so the key is free again.
		if _, gone := o.store.db.ExecContext(ctx, `DELETE FROM integration_messages WHERE id = ?`, j.row); gone != nil {
			return "", nil, errors.Join(err, gone)
		}
		return "", nil, err
	}
	// Nothing to wait for while the owner has not answered.
	if j.approval != 0 {
		return id, nil, nil
	}
	return id, j.done, nil
}

// address finds where a request goes and what it answers.
func (o *Outbox) address(ctx context.Context, integrationID int64, in SendInput) (*job, error) {
	j := &job{integrationID: integrationID, done: make(chan struct{}),
		call: Call{IntegrationID: integrationID, Op: OpSend, Media: in.File != ""}, out: transport.Outgoing{Text: in.Text}}
	if in.ReplyTo != "" {
		e, err := o.hub.Received(ctx, integrationID, in.ReplyTo)
		if err != nil {
			return nil, err
		}
		j.call.SourceID, j.call.ChatRef, j.call.Event = e.Message.SourceID, e.Message.ChatRef, e.Received()
		j.out.Peer = e.Message.Raw
		if in.Quote {
			j.out.Quote, j.quoted = target(e), quotedMessage(e)
		}
	}
	if in.Chat != "" {
		kind, sourceID, ref, err := o.hub.Ref(ctx, integrationID, in.Chat)
		if err != nil {
			return nil, err
		}
		if kind != RefChat {
			return nil, ErrNotFound
		}
		if in.ReplyTo != "" && (sourceID != j.call.SourceID || ref != j.call.ChatRef) {
			return nil, InputError{"The chat is not the one of the message being answered"}
		}
		j.call.SourceID, j.call.ChatRef = sourceID, ref
	}
	j.out.ChatRef = j.call.ChatRef
	var err error
	// What was received there tells the platform how the chat is: that its messages disappear, or where it is.
	if in.ReplyTo == "" {
		if j.out.Peer, err = o.hub.latest(ctx, integrationID, j.call.SourceID, j.call.ChatRef); err != nil {
			return nil, err
		}
	}
	if j.sender, err = o.senderOf(ctx, j.call.SourceID); err != nil {
		return nil, err
	}
	if in.File == "" {
		return j, nil
	}
	if !slices.Contains(j.sender.Kinds(), in.Kind) {
		return nil, InputError{"This account cannot send that kind of file"}
	}
	for _, id := range []string{in.File, in.Audio} {
		if id != "" && !o.waitingFile(integrationID, id) {
			return nil, ErrNotFound
		}
	}
	// A sticker with sound is only sent: the account that receives it sees a sticker.
	if j.kind = in.Kind; j.kind == transport.KindSoundSticker {
		j.kind = transport.KindSticker
	}
	return j, nil
}

func (o *Outbox) senderOf(ctx context.Context, sourceID int64) (transport.Sender, error) {
	var kind sources.Kind
	err := o.store.db.QueryRowContext(ctx, `SELECT kind FROM sources WHERE id = ?`, sourceID).Scan(&kind)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	sender, ok := o.senders[kind]
	if !ok {
		return nil, InputError{"This account cannot send"}
	}
	return sender, nil
}

func target(e Event) *transport.Target {
	return &transport.Target{MessageID: e.Message.ID, FromOwner: e.Message.FromOwner, Raw: e.Message.Raw}
}

// enqueue asks the gate, takes the files and hands the claimed row to the account's worker.
func (o *Outbox) enqueue(ctx context.Context, j *job, publicID string, in SendInput) (err error) {
	v, err := o.gate.Authorize(ctx, j.call)
	if err != nil {
		return err
	}
	if v.Reason != "" {
		return RefusedError{v.Reason}
	}
	j.entry = v.EntryID
	// From here on the send has its place in the limits and must end, whatever happens.
	withdrawn := false
	defer func() {
		if err != nil && !withdrawn {
			o.release(j.integrationID, j.size)
			if failed := o.store.Finish(ctx, j.entry, "failed"); failed != nil {
				err = errors.Join(err, failed)
			}
		}
	}()
	// What the owner is asked to approve must be all there to see. Nothing was taken, so nothing is counted.
	if r, found := hidden(in.Text); v.Hold && found {
		if err := o.store.unreserve(ctx, j.entry); err != nil {
			return err
		}
		withdrawn = true
		return unseenText(r)
	}
	// The owner is not asked about what could never be sent.
	if v.Hold && in.File != "" && !j.sender.Takes(in.Kind, in.Text != "") {
		if err := o.store.unreserve(ctx, j.entry); err != nil {
			return err
		}
		withdrawn = true
		return transport.ErrUnsupported
	}
	// The owner has to hear a sticker's sound before saying yes to it, and cannot be given it.
	if v.Hold && in.Audio != "" {
		if err := o.store.withdraw(ctx, j.entry, approval); err != nil {
			return err
		}
		withdrawn = true
		return RefusedError{approval}
	}
	if in.File != "" {
		ids := []string{in.File}
		if in.Audio != "" {
			ids = append(ids, in.Audio)
		}
		files, err := o.claimFiles(j.integrationID, ids...)
		if err != nil {
			return err
		}
		j.out.File = &transport.OutFile{Kind: in.Kind, MIME: files[0].mime, Name: files[0].name, Data: files[0].data,
			Seconds: in.Seconds, Width: in.Width, Height: in.Height}
		if in.Audio != "" {
			j.out.File.Audio = files[1].data
		}
		for _, f := range files {
			j.size += int64(len(f.data))
		}
	}
	if err := o.keep(ctx, j.row, publicID, in.Text); err != nil {
		return err
	}
	// The state is left alone: a pause in between has dropped it.
	if _, err := o.store.db.ExecContext(ctx, `UPDATE integration_messages SET entry_id = ? WHERE id = ?`, j.entry, j.row); err != nil {
		return err
	}
	if v.Hold {
		return o.hold(ctx, j)
	}
	o.push(ctx, j)
	return nil
}

// push hands a job to its account's worker.
func (o *Outbox) push(ctx context.Context, j *job) {
	o.mu.Lock()
	stopped := o.stopped
	delete(o.asked, j.approval)
	o.live[j.row] = j
	if !stopped {
		o.queues[j.call.SourceID] = append(o.queues[j.call.SourceID], j)
		o.wake(j.call.SourceID)
	}
	o.mu.Unlock()
	if stopped {
		o.finish(ctx, j, StateFailed, stoppedFirst, "", false)
	}
}

func (o *Outbox) seal(publicID, text string) ([]byte, error) {
	body, err := json.Marshal(content{Text: text})
	if err != nil {
		return nil, err
	}
	return o.box.Seal(body, contentContext(publicID))
}

// keep stores what a message says, from now on for as long as its text tells it.
func (o *Outbox) keep(ctx context.Context, row int64, publicID, text string) error {
	sealed, err := o.seal(publicID, text)
	if err != nil {
		return err
	}
	_, err = o.store.db.ExecContext(ctx, `UPDATE integration_messages SET content = ?, updated_at = ? WHERE id = ?`,
		sealed, o.now().Unix(), row)
	return err
}

// retell makes a message that its text still tells be told by a new one, and returns how to take that back.
// An older message is left alone, and so is the time the window is counted from.
func (o *Outbox) retell(ctx context.Context, row int64, publicID, text string) (undo func() error, err error) {
	undo = func() error { return nil }
	var old []byte
	err = o.store.db.QueryRowContext(ctx, `SELECT content FROM integration_messages WHERE id = ? AND updated_at > ?`,
		row, o.now().Add(-echoFor).Unix()).Scan(&old)
	if errors.Is(err, sql.ErrNoRows) {
		return undo, nil
	}
	if err != nil {
		return undo, err
	}
	sealed, err := o.seal(publicID, text)
	if err != nil {
		return undo, err
	}
	if _, err := o.store.db.ExecContext(ctx, `UPDATE integration_messages SET content = ? WHERE id = ?`, sealed, row); err != nil {
		return undo, err
	}
	return func() error {
		// Only while it is still this one: a later edit may have replaced it.
		_, err := o.store.db.ExecContext(context.WithoutCancel(ctx),
			`UPDATE integration_messages SET content = ? WHERE id = ? AND content = ?`, old, row, sealed)
		return err
	}, nil
}

// wake starts the worker of an account that has none; the caller holds mu.
func (o *Outbox) wake(sourceID int64) {
	if o.ctx == nil || o.stopped || o.busy[sourceID] {
		return
	}
	o.busy[sourceID] = true
	ctx := o.ctx
	o.wg.Go(func() { o.work(ctx, sourceID) })
}

func (o *Outbox) work(ctx context.Context, sourceID int64) {
	for {
		o.mu.Lock()
		q := o.queues[sourceID]
		// What is left when Fidus stops is failed by Start, untried.
		if len(q) == 0 || o.stopped || ctx.Err() != nil {
			delete(o.busy, sourceID)
			o.mu.Unlock()
			return
		}
		j := q[0]
		// Delete clears the slot, so that the files of a sent message are not held on to.
		o.queues[sourceID] = slices.Delete(q, 0, 1)
		j.running = true
		o.mu.Unlock()
		o.deliver(ctx, j)
	}
}

// deliver sends one queued message and settles it, whatever happens.
func (o *Outbox) deliver(ctx context.Context, j *job) {
	keep := context.WithoutCancel(ctx)
	// Asked before the transaction: a transport may be waiting for the database while it holds its own lock.
	var sendID string
	var fixed bool
	err := guarded(j.integrationID, func() (err error) {
		sendID, fixed, err = j.sender.NewSendID(j.call.SourceID)
		return err
	})
	if err != nil {
		o.finish(keep, j, StateFailed, whyNot(err), "", platformRefused(err))
		return
	}
	reason, err := o.begin(keep, j, sendID, fixed)
	if err != nil {
		slog.Warn("integrations: prepare a send", "integration", j.integrationID, "err", err)
		reason = notSentHere
	}
	if reason != "" {
		o.finish(keep, j, StateFailed, reason, "", false)
		return
	}
	j.out.SendID = sendID
	sending, cancel := context.WithTimeout(ctx, sendTimeout)
	defer cancel()
	var id string
	err = guarded(j.integrationID, func() (err error) {
		id, err = j.sender.Send(sending, j.call.SourceID, j.out)
		return err
	})
	switch {
	case err == nil:
		o.finish(keep, j, StateSent, "", id, false)
	case notDone(err):
		o.finish(keep, j, StateFailed, whyNot(err), "", platformRefused(err))
	default:
		o.finish(keep, j, StateUnknown, noAnswer, "", false)
	}
}

// errPanicked is a transport that panicked: what it was doing may have happened.
var errPanicked = errors.New("integrations: the transport panicked")

// guarded keeps a panic of a transport from taking Fidus down with it.
func guarded(integrationID int64, call func() error) (err error) {
	defer func() {
		if recover() != nil {
			// Not what it panicked with, which may hold what the message says.
			slog.Error("integrations: a transport panicked", "integration", integrationID, "stack", string(debug.Stack()))
			err = errPanicked
		}
	}()
	return call()
}

// begin checks once more what may have changed while the message waited, and marks it as being sent. It says why
// when it must not go.
func (o *Outbox) begin(ctx context.Context, j *job, sendID string, fixed bool) (string, error) {
	tx, err := o.store.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	var state SendState
	var reason string
	var owned bool
	err = tx.QueryRowContext(ctx, `SELECT state, reason, integration_id IS NOT NULL FROM integration_messages WHERE id = ?`,
		j.row).Scan(&state, &reason, &owned)
	// Gone with its source, or with the account that was on it.
	if errors.Is(err, sql.ErrNoRows) {
		return refusals["chat_not_granted"], nil
	}
	if err != nil {
		return "", err
	}
	// Dropped by a pause while it waited.
	if state != StateQueued {
		return cmp.Or(reason, notSentHere), nil
	}
	// Deleted: its id may be another integration's by now.
	if !owned {
		return refusals["capability"], nil
	}
	refused, err := recheck(ctx, tx, j.call, o.now())
	if err != nil {
		return "", err
	}
	if refused != "" {
		return refusals[refused], nil
	}
	// A fixed id is stored as the message's before it goes out, so that it is known however soon it returns.
	var message any
	if fixed {
		message = sendID
	}
	at := o.now().Unix()
	if _, err := tx.ExecContext(ctx, `UPDATE integration_messages SET state = ?, send_id = ?, message_id = ?, began_at = ?,
		updated_at = ? WHERE id = ?`, StateSending, sendID, message, at, at, j.row); err != nil {
		return "", err
	}
	return "", tx.Commit()
}

// finish stores how a message ended, ends its log entry and tells the breaker. refused marks a failure that was
// the platform's refusal, which is what the breaker counts.
func (o *Outbox) finish(ctx context.Context, j *job, state SendState, reason, messageID string, refused bool) {
	warn := func(what string, err error) {
		if err != nil {
			slog.Warn("integrations: "+what, "integration", j.integrationID, "err", err)
		}
	}
	// An unfixed send that already has an id is at the platform, whatever its call answered. One that is settled
	// already, by a pause or by the tidying, keeps what it was told, and is not counted again.
	owned, settled := true, false
	warn("store a result", o.again(func() error {
		err := o.store.db.QueryRowContext(ctx, `
			UPDATE integration_messages SET
				state = CASE WHEN ?1 = 'unknown' AND message_id <> send_id THEN 'sent' ELSE ?1 END,
				reason = CASE WHEN ?1 = 'unknown' AND message_id <> send_id THEN '' ELSE ?2 END,
				message_id = COALESCE(NULLIF(?3, ''), message_id), guessed = IIF(?3 = '', guessed, 0), updated_at = ?4
			WHERE id = ?5 AND state IN ('queued', 'sending') RETURNING state, integration_id IS NOT NULL`,
			state, reason, messageID, o.now().Unix(), j.row).Scan(&state, &owned)
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		err = o.store.db.QueryRowContext(ctx, `SELECT state, integration_id IS NOT NULL FROM integration_messages WHERE id = ?`,
			j.row).Scan(&state, &owned)
		// Gone with its source: there is nothing that was told.
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		settled = err == nil
		return err
	}))
	result := "failed"
	switch state {
	case StateSent:
		result = resultOK
	case StateUnknown:
		result = "unknown"
	}
	warn("finish a send", o.again(func() error {
		err := o.store.Finish(ctx, j.entry, result)
		// Whoever settled the message ended its entry too.
		if settled && errors.Is(err, ErrNotReserved) {
			return nil
		}
		return err
	}))
	switch {
	// The breaker must not count it against whoever has the id of a deleted integration.
	case !owned || settled:
	case state == StateSent || state == StateUnknown:
		warn("count a send", o.store.delivered(ctx, j.integrationID, j.call.SourceID, j.call.ChatRef, state == StateSent))
	case refused:
		warn("count a failure", o.store.undelivered(ctx, j.integrationID))
	}
	o.hub.stir()
	o.release(j.integrationID, j.size)
	o.mu.Lock()
	delete(o.live, j.row)
	o.mu.Unlock()
	close(j.done)
}

// again retries a write that failed: the worker has nothing better to do, and a lost result leaves a message
// being sent for good.
func (o *Outbox) again(write func() error) error {
	err := write()
	for try := 1; try < storeTries && err != nil && !errors.Is(err, ErrNotReserved); try++ {
		o.retryWait()
		err = write()
	}
	return err
}

// notDone says nothing reached the platform, or it did not take it, so it is safe to tell the program that
// nothing happened.
func notDone(err error) bool {
	return platformRefused(err) || errors.Is(err, transport.ErrNotConnected) ||
		errors.Is(err, transport.ErrUnknownChat) || errors.Is(err, transport.ErrNotSent)
}

// platformRefused says the platform had the request and would not do it: what the breaker counts.
func platformRefused(err error) bool {
	return errors.Is(err, transport.ErrRefused) || errors.Is(err, transport.ErrUnsupported)
}

// whyNot never passes on what a platform said.
func whyNot(err error) string {
	switch {
	case errors.Is(err, transport.ErrRefused):
		return "the platform refused it"
	case errors.Is(err, transport.ErrUnsupported):
		return "the platform cannot do that"
	case errors.Is(err, transport.ErrNotConnected):
		return "the account is not connected"
	case errors.Is(err, transport.ErrUnknownChat):
		return "the account does not know the chat"
	case errors.Is(err, transport.ErrNotSent):
		return "it could not be sent"
	}
	return notSentHere
}

// React puts an emoji on a message this integration received; "" clears it.
func (o *Outbox) React(ctx context.Context, integrationID int64, id, emoji string) error {
	if emoji != "" && !oneEmoji(emoji) {
		return InputError{"Send one emoji, or nothing to clear it"}
	}
	e, err := o.hub.Received(ctx, integrationID, id)
	if err != nil {
		return err
	}
	sender, err := o.senderOf(ctx, e.Message.SourceID)
	if err != nil {
		return err
	}
	call := Call{IntegrationID: integrationID, SourceID: e.Message.SourceID, ChatRef: e.Message.ChatRef, Op: OpReact, Event: e.Received()}
	return o.act(ctx, call, func(ctx context.Context) error {
		return sender.React(ctx, call.SourceID, call.ChatRef, *target(e), emoji)
	})
}

// posted is a message this integration sent.
type posted struct {
	row    int64
	call   Call
	own    transport.Own
	sender transport.Sender
}

// own finds a message the integration may still change: sent, under an id the platform confirmed.
func (o *Outbox) own(ctx context.Context, integrationID int64, id string) (posted, error) {
	m := posted{call: Call{IntegrationID: integrationID, Op: OpEditOwn}}
	var at int64
	err := o.store.db.QueryRowContext(ctx, `SELECT id, source_id, chat_ref, message_id, file_kind <> '', created_at, approved
		FROM integration_messages
		WHERE public_id = ? AND integration_id = ? AND state = ? AND message_id IS NOT NULL AND guessed = 0`,
		id, integrationID, StateSent).
		Scan(&m.row, &m.call.SourceID, &m.call.ChatRef, &m.own.MessageID, &m.own.HasFile, &at, &m.call.Approved)
	if errors.Is(err, sql.ErrNoRows) {
		return posted{}, ErrNotFound
	}
	if err != nil {
		return posted{}, err
	}
	m.own.SentAt = time.Unix(at, 0).UTC()
	m.sender, err = o.senderOf(ctx, m.call.SourceID)
	return m, err
}

// Edit changes the text of a message this integration sent.
func (o *Outbox) Edit(ctx context.Context, integrationID int64, id, text string) error {
	switch {
	case strings.TrimSpace(text) == "":
		return InputError{"Write a text"}
	case utf8.RuneCountInString(text) > maxText:
		return InputError{"The text is longer than 4096 characters"}
	}
	m, err := o.own(ctx, integrationID, id)
	if err != nil {
		return err
	}
	m.call.Rewrites = m.own.SentAt
	// An edit is never held, so where the owner is to see what is said first, it too must be all there to see.
	if r, found := hidden(text); found {
		asks, err := o.gate.asksFirst(ctx, m.call)
		if err != nil {
			return err
		}
		if asks {
			return unseenText(r)
		}
	}
	return o.act(ctx, m.call, func(ctx context.Context) error {
		warn := func(err error) {
			if err != nil {
				slog.Warn("integrations: keep an edit", "integration", integrationID, "err", err)
			}
		}
		// Stored first: another linked account may see the new text before the call returns.
		undo, err := o.retell(ctx, m.row, id, text)
		warn(err)
		if err = m.sender.Edit(ctx, m.call.SourceID, m.call.ChatRef, m.own, text); notDone(err) {
			warn(undo())
		}
		return err
	})
}

// Delete removes a message this integration sent.
func (o *Outbox) Delete(ctx context.Context, integrationID int64, id string) error {
	m, err := o.own(ctx, integrationID, id)
	if err != nil {
		return err
	}
	return o.act(ctx, m.call, func(ctx context.Context) error {
		return m.sender.Delete(ctx, m.call.SourceID, m.call.ChatRef, m.own)
	})
}

// act runs a reaction, edit or deletion through the gate, and logs how it ended.
func (o *Outbox) act(ctx context.Context, c Call, do func(context.Context) error) error {
	keep := context.WithoutCancel(ctx)
	v, err := o.gate.Authorize(keep, c)
	if err != nil {
		return err
	}
	if v.Reason != "" {
		return RefusedError{v.Reason}
	}
	result := "failed"
	// Whatever happens, the entry does not stay waiting.
	defer func() {
		if err := o.store.Finish(keep, v.EntryID, result); err != nil {
			slog.Warn("integrations: finish a call", "integration", c.IntegrationID, "err", err)
		}
	}()
	refused, err := o.lookAgain(keep, c)
	if err != nil {
		return err
	}
	if refused != "" {
		return RefusedError{refused}
	}
	doing, cancel := context.WithTimeout(keep, changeTimeout)
	defer cancel()
	err = guarded(c.IntegrationID, func() error { return do(doing) })
	switch {
	case err == nil:
		result = resultOK
		return nil
	case errors.Is(err, transport.ErrUnsupported):
		return transport.ErrUnsupported
	case errors.Is(err, transport.ErrNotConnected):
		return transport.ErrNotConnected
	case errors.Is(err, transport.ErrNotSent):
		return transport.ErrNotSent
	// The account no longer knows where the message is, which is no refusal of the platform's.
	case errors.Is(err, transport.ErrUnknownChat):
		return ErrNotFound
	case notDone(err):
		return transport.ErrRefused
	}
	result = "unknown"
	return ErrNoAnswer
}

// lookAgain checks the call once more just before it is made.
func (o *Outbox) lookAgain(ctx context.Context, c Call) (Reason, error) {
	tx, err := o.store.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	return recheck(ctx, tx, c, o.now())
}
