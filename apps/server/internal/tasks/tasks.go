package tasks

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/activity"
)

var (
	ErrNotFound       = errors.New("tasks: not found")
	ErrInvalidMove    = errors.New("tasks: invalid move")
	ErrNotProposal    = errors.New("tasks: not a proposal")
	ErrClosed         = errors.New("tasks: already done")
	ErrNotLikelyDone  = errors.New("tasks: not marked as probably done")
	ErrNoProposedDue  = errors.New("tasks: no proposed date")
	ErrBadRepeat      = errors.New("tasks: unknown repeat")
	ErrRepeatNeedsDue = errors.New("tasks: a repeating task needs a date")
)

type New struct {
	Title    string
	Notes    string
	Status   Status
	Area     string
	Priority string
	Due      *time.Time
	SourceID *int64
	// AgentID keeps a task made without a source in one agent's lane, such as one it proposed in a chat.
	AgentID *int64
	Context []Context
	// Confidence is the agent's; AutoAccepted puts the task in To do instead of To review.
	Confidence   *int
	AutoAccepted bool
	Repeat       Repeat
}

type Patch struct {
	Title    *string
	Notes    *string
	Area     *string
	Priority *string
	Due      *time.Time
	ClearDue bool
	// Repeat set to RepeatNone stops the repeat.
	Repeat *Repeat
}

type Filter struct {
	Status Status
	Area   string
}

type Store struct {
	db  *sql.DB
	now func() time.Time
	loc *time.Location
}

func NewStore(db *sql.DB, now func() time.Time) *Store {
	return &Store{db: db, now: now, loc: time.UTC}
}

// In sets the owner's time zone, where a repeating task's next date is counted.
func (s *Store) In(loc *time.Location) *Store {
	s.loc = loc
	return s
}

const columns = `id, title, notes, status, area, priority, due_at, proposed_due_at, position, source_id, agent_id, created_at, updated_at, confidence, auto_accepted, repeat_every, snoozed_until`

type scanner interface{ Scan(...any) error }

func scan(row scanner) (Task, error) {
	var t Task
	var due, proposed, source, agent, confidence, snoozed sql.NullInt64
	var repeat sql.NullString
	var created, updated int64
	err := row.Scan(&t.ID, &t.Title, &t.Notes, &t.Status, &t.Area, &t.Priority, &due, &proposed, &t.Position, &source, &agent, &created, &updated, &confidence, &t.AutoAccepted, &repeat, &snoozed)
	if errors.Is(err, sql.ErrNoRows) {
		return Task{}, ErrNotFound
	}
	if err != nil {
		return Task{}, err
	}
	if due.Valid {
		d := time.Unix(due.Int64, 0).UTC()
		t.Due = &d
	}
	if proposed.Valid {
		p := time.Unix(proposed.Int64, 0).UTC()
		t.ProposedDue = &p
	}
	if source.Valid {
		t.SourceID = &source.Int64
	}
	if agent.Valid {
		t.AgentID = &agent.Int64
	}
	if confidence.Valid {
		c := int(confidence.Int64)
		t.Confidence = &c
	}
	t.Repeat = Repeat(repeat.String)
	if snoozed.Valid {
		u := time.Unix(snoozed.Int64, 0).UTC()
		t.SnoozedUntil = &u
	}
	t.CreatedAt = time.Unix(created, 0).UTC()
	t.UpdatedAt = time.Unix(updated, 0).UTC()
	return t, nil
}

func dueValue(d *time.Time) any {
	if d == nil {
		return nil
	}
	return d.Unix()
}

func (s *Store) Get(ctx context.Context, id int64) (Task, error) {
	return scan(s.db.QueryRowContext(ctx, `SELECT `+columns+` FROM tasks WHERE id = ?`, id))
}

func (s *Store) List(ctx context.Context, f Filter) ([]Task, error) {
	var where []string
	var args []any
	if f.Status != "" {
		where = append(where, "status = ?")
		args = append(args, f.Status)
	}
	if f.Area != "" {
		where = append(where, "area = ?")
		args = append(args, f.Area)
	}
	q := `SELECT ` + columns + ` FROM tasks`
	if len(where) > 0 {
		q += ` WHERE ` + strings.Join(where, " AND ")
	}
	rows, err := s.db.QueryContext(ctx, q+` ORDER BY status, position`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Task{}
	for rows.Next() {
		t, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Store) Create(ctx context.Context, n New) (Task, error) {
	if n.Status == "" {
		n.Status = StatusReview
	}
	if n.AutoAccepted {
		n.Status = StatusTodo
	}
	if !n.Repeat.valid() {
		return Task{}, ErrBadRepeat
	}
	if n.Repeat != RepeatNone && n.Due == nil {
		return Task{}, ErrRepeatNeedsDue
	}
	var anchor any
	if n.Repeat != RepeatNone {
		anchor = n.Due.Unix()
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Task{}, err
	}
	defer tx.Rollback()
	now := s.now()
	var id int64
	err = tx.QueryRowContext(ctx, `
		INSERT INTO tasks (title, notes, status, area, priority, due_at, position, source_id, agent_id, created_at, updated_at, confidence, auto_accepted, repeat_every, repeat_anchor)
		VALUES (?, ?, ?, ?, ?, ?, (SELECT COALESCE(MAX(position), 0) + 1 FROM tasks WHERE status = ?), ?, ?, ?, ?, ?, ?, ?, ?)
		RETURNING id`,
		n.Title, n.Notes, n.Status, n.Area, n.Priority, dueValue(n.Due), n.Status, n.SourceID, n.AgentID, now.Unix(), now.Unix(), n.Confidence, n.AutoAccepted,
		repeatValue(n.Repeat), anchor).Scan(&id)
	if err != nil {
		return Task{}, err
	}
	if err := insertContext(ctx, tx, id, n.SourceID, n.Context); err != nil {
		return Task{}, err
	}
	kind := activity.KindTaskCreated
	if n.Status == StatusReview || n.AutoAccepted {
		kind = activity.KindTaskProposed
	}
	if err := activity.Record(ctx, tx, now, activity.Entry{Kind: kind, Subject: n.Title, TaskID: &id, SourceID: n.SourceID}); err != nil {
		return Task{}, err
	}
	if n.AutoAccepted {
		sure := ""
		if n.Confidence != nil {
			sure = strconv.Itoa(*n.Confidence) + "% sure"
		}
		if err := activity.Record(ctx, tx, now, activity.Entry{Kind: activity.KindTaskAutoAccepted, Subject: n.Title, Detail: sure, TaskID: &id, SourceID: n.SourceID}); err != nil {
			return Task{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return Task{}, err
	}
	return s.Get(ctx, id)
}

// Update is what an agent read about an existing task: a note, the messages it comes from and,
// when they say the task was finished, a request for the owner to close it.
type Update struct {
	Note       string
	LikelyDone bool
	// ProposedDue asks the owner to move the task's date; it never moves it.
	ProposedDue *time.Time
	SourceID    *int64
	Context     []Context
}

func insertContext(ctx context.Context, tx *sql.Tx, id int64, sourceID *int64, items []Context) error {
	for _, c := range items {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO task_context (task_id, source_id, kind, author, subject, body, link, sent_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
			id, sourceID, c.Kind, c.Author, c.Subject, c.Body, c.Link, c.SentAt.Unix()); err != nil {
			return err
		}
	}
	return nil
}

// AddUpdate never changes the task's fields. A task the agent thinks is finished goes to likely_done, remembering
// where it was; proposals stay proposals and done tasks are left alone.
func (s *Store) AddUpdate(ctx context.Context, id int64, u Update) (Task, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Task{}, err
	}
	defer tx.Rollback()
	t, err := scan(tx.QueryRowContext(ctx, `SELECT `+columns+` FROM tasks WHERE id = ?`, id))
	if err != nil {
		return Task{}, err
	}
	if t.Status == StatusDone {
		return Task{}, ErrClosed
	}
	if err := insertContext(ctx, tx, id, u.SourceID, u.Context); err != nil {
		return Task{}, err
	}
	now := s.now()
	if u.LikelyDone && (t.Status == StatusTodo || t.Status == StatusDoing || t.Status == StatusWaiting) {
		position, err := placement(ctx, tx, id, StatusLikelyDone, nil)
		if err != nil {
			return Task{}, err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE tasks SET status = ?, previous_status = ?, position = ?, updated_at = ?, snoozed_until = NULL WHERE id = ?`,
			StatusLikelyDone, t.Status, position, now.Unix(), id); err != nil {
			return Task{}, err
		}
	}
	if p := u.ProposedDue; p != nil && (t.Due == nil || !t.Due.Equal(*p)) {
		if _, err := tx.ExecContext(ctx, `UPDATE tasks SET proposed_due_at = ?, updated_at = ? WHERE id = ?`, p.Unix(), now.Unix(), id); err != nil {
			return Task{}, err
		}
	}
	if err := activity.Record(ctx, tx, now, activity.Entry{Kind: activity.KindTaskUpdated, Subject: t.Title, Detail: u.Note, TaskID: &id, SourceID: u.SourceID}); err != nil {
		return Task{}, err
	}
	if err := tx.Commit(); err != nil {
		return Task{}, err
	}
	return s.Get(ctx, id)
}

// AcceptDue moves the task to the date an agent proposed; DismissDue keeps the current one. Both are the owner's.
func (s *Store) AcceptDue(ctx context.Context, id int64) (Task, error) {
	return s.settleDue(ctx, id, true)
}

func (s *Store) DismissDue(ctx context.Context, id int64) (Task, error) {
	return s.settleDue(ctx, id, false)
}

func (s *Store) settleDue(ctx context.Context, id int64, accept bool) (Task, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Task{}, err
	}
	defer tx.Rollback()
	t, err := scan(tx.QueryRowContext(ctx, `SELECT `+columns+` FROM tasks WHERE id = ?`, id))
	if err != nil {
		return Task{}, err
	}
	if t.ProposedDue == nil {
		return Task{}, ErrNoProposedDue
	}
	now := s.now()
	due, detail := dueValue(t.Due), "Kept the date"
	if accept {
		due, detail = t.ProposedDue.Unix(), "Moved the date to "+t.ProposedDue.Format("2006-01-02 15:04")
	}
	if _, err := tx.ExecContext(ctx, `UPDATE tasks SET due_at = ?, proposed_due_at = NULL, updated_at = ? WHERE id = ?`, due, now.Unix(), id); err != nil {
		return Task{}, err
	}
	if err := activity.Record(ctx, tx, now, activity.Entry{Kind: activity.KindTaskUpdated, Subject: t.Title, Detail: detail, TaskID: &id}); err != nil {
		return Task{}, err
	}
	if err := tx.Commit(); err != nil {
		return Task{}, err
	}
	return s.Get(ctx, id)
}

// Reopen puts a task the owner says is not finished back where it was before it was marked probably done.
func (s *Store) Reopen(ctx context.Context, id int64) (Task, error) {
	var previous sql.NullString
	var status Status
	err := s.db.QueryRowContext(ctx, `SELECT status, previous_status FROM tasks WHERE id = ?`, id).Scan(&status, &previous)
	if errors.Is(err, sql.ErrNoRows) {
		return Task{}, ErrNotFound
	}
	if err != nil {
		return Task{}, err
	}
	if status != StatusLikelyDone {
		return Task{}, ErrNotLikelyDone
	}
	to := StatusTodo
	if previous.Valid {
		to = Status(previous.String)
	}
	return s.Move(ctx, id, to, nil)
}

func (s *Store) Detail(ctx context.Context, id int64) (Task, []Context, error) {
	t, err := s.Get(ctx, id)
	if err != nil {
		return Task{}, nil, err
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, kind, author, subject, body, link, sent_at, source_id FROM task_context WHERE task_id = ? ORDER BY sent_at DESC, id`, id)
	if err != nil {
		return Task{}, nil, err
	}
	defer rows.Close()
	items := []Context{}
	for rows.Next() {
		var c Context
		var sent int64
		var source sql.NullInt64
		if err := rows.Scan(&c.ID, &c.Kind, &c.Author, &c.Subject, &c.Body, &c.Link, &sent, &source); err != nil {
			return Task{}, nil, err
		}
		c.SentAt = time.Unix(sent, 0).UTC()
		if source.Valid {
			c.SourceID = &source.Int64
		}
		items = append(items, c)
	}
	return t, items, rows.Err()
}

func proposal(ctx context.Context, tx *sql.Tx, id int64) (Task, error) {
	t, err := scan(tx.QueryRowContext(ctx, `SELECT `+columns+` FROM tasks WHERE id = ?`, id))
	if err != nil {
		return Task{}, err
	}
	if t.Status != StatusReview {
		return Task{}, ErrNotProposal
	}
	return t, nil
}

// Accept turns a proposal into a real task at the top of the to-do column.
func (s *Store) Accept(ctx context.Context, id int64) (Task, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Task{}, err
	}
	defer tx.Rollback()
	t, err := proposal(ctx, tx, id)
	if err != nil {
		return Task{}, err
	}
	position, err := placement(ctx, tx, id, StatusTodo, nil)
	if err != nil {
		return Task{}, err
	}
	now := s.now()
	if _, err := tx.ExecContext(ctx, `UPDATE tasks SET status = ?, position = ?, updated_at = ?, snoozed_until = NULL WHERE id = ?`,
		StatusTodo, position, now.Unix(), id); err != nil {
		return Task{}, err
	}
	if err := activity.Record(ctx, tx, now, activity.Entry{Kind: activity.KindTaskAccepted, Subject: t.Title, TaskID: &id, SourceID: t.SourceID}); err != nil {
		return Task{}, err
	}
	if err := tx.Commit(); err != nil {
		return Task{}, err
	}
	return s.Get(ctx, id)
}

// Discard deletes a proposal, or a task that skipped review and the owner has not touched, with its context, and keeps
// its title for the agent that proposed it; tasks the owner accepted are never discarded.
func (s *Store) Discard(ctx context.Context, id int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	t, err := scan(tx.QueryRowContext(ctx, `SELECT `+columns+` FROM tasks WHERE id = ?`, id))
	if err != nil {
		return err
	}
	untouched := t.AutoAccepted && t.Status == StatusTodo
	if t.Status != StatusReview && !untouched {
		return ErrNotProposal
	}
	if err := activity.Record(ctx, tx, s.now(), activity.Entry{Kind: activity.KindTaskDiscarded, Subject: t.Title, SourceID: t.SourceID}); err != nil {
		return err
	}
	if err := remember(ctx, tx, t, s.now()); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM tasks WHERE id = ?`, id); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) Update(ctx context.Context, id int64, p Patch) (Task, error) {
	current, err := s.Get(ctx, id)
	if err != nil {
		return Task{}, err
	}
	if p.Repeat != nil && !p.Repeat.valid() {
		return Task{}, ErrBadRepeat
	}
	before := current.Repeat
	if p.Title != nil {
		current.Title = *p.Title
	}
	if p.Notes != nil {
		current.Notes = *p.Notes
	}
	if p.Area != nil {
		current.Area = *p.Area
	}
	if p.Priority != nil {
		current.Priority = *p.Priority
	}
	if p.Due != nil {
		current.Due = p.Due
	}
	if p.ClearDue {
		current.Due = nil
	}
	// A date the owner sets answers any date an agent proposed.
	if p.Due != nil || p.ClearDue {
		current.ProposedDue = nil
	}
	if p.Repeat != nil {
		current.Repeat = *p.Repeat
	}
	if p.ClearDue {
		current.Repeat = RepeatNone
	}
	if current.Repeat != RepeatNone && current.Due == nil {
		return Task{}, ErrRepeatNeedsDue
	}
	// The repeat counts from the date it was set on, and from the new one when the owner moves it.
	var anchor any
	if current.Repeat != RepeatNone && (before == RepeatNone || p.Due != nil) {
		anchor = current.Due.Unix()
	}
	if _, err := s.db.ExecContext(ctx, `
		UPDATE tasks SET title = ?, notes = ?, area = ?, priority = ?, due_at = ?, proposed_due_at = ?, repeat_every = ?,
			repeat_anchor = CASE WHEN ? IS NULL THEN NULL ELSE COALESCE(?, repeat_anchor) END, updated_at = ?, auto_accepted = 0
		WHERE id = ?`,
		current.Title, current.Notes, current.Area, current.Priority, dueValue(current.Due), dueValue(current.ProposedDue), repeatValue(current.Repeat),
		repeatValue(current.Repeat), anchor, s.now().Unix(), id); err != nil {
		return Task{}, err
	}
	return s.Get(ctx, id)
}

// Move puts the task in status, right after afterID, or first in the column when afterID is nil.
func (s *Store) Move(ctx context.Context, id int64, status Status, afterID *int64) (Task, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Task{}, err
	}
	defer tx.Rollback()

	current, err := scan(tx.QueryRowContext(ctx, `SELECT `+columns+` FROM tasks WHERE id = ?`, id))
	if err != nil {
		return Task{}, err
	}
	position, err := placement(ctx, tx, id, status, afterID)
	if errors.Is(err, errCrowded) {
		if err = renumber(ctx, tx, status); err == nil {
			position, err = placement(ctx, tx, id, status, afterID)
		}
	}
	if err != nil {
		return Task{}, err
	}
	now := s.now()
	if _, err := tx.ExecContext(ctx, `
		UPDATE tasks SET status = ?, position = ?, updated_at = ?, auto_accepted = 0, snoozed_until = NULL,
			previous_status = CASE WHEN ? = 'likely_done' THEN previous_status END WHERE id = ?`,
		status, position, now.Unix(), status, id); err != nil {
		return Task{}, err
	}
	if current.Status != status {
		if err := activity.Record(ctx, tx, now, activity.Entry{Kind: activity.KindTaskMoved, Subject: current.Title, Detail: string(status), TaskID: &id, SourceID: current.SourceID}); err != nil {
			return Task{}, err
		}
		if status == StatusDone && current.Repeat != RepeatNone {
			if err := s.repeat(ctx, tx, current, now); err != nil {
				return Task{}, err
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return Task{}, err
	}
	return s.Get(ctx, id)
}

var errCrowded = errors.New("tasks: positions too close")

func placement(ctx context.Context, tx *sql.Tx, id int64, status Status, afterID *int64) (float64, error) {
	if afterID == nil {
		var first sql.NullFloat64
		if err := tx.QueryRowContext(ctx, `SELECT MIN(position) FROM tasks WHERE status = ? AND id != ?`, status, id).Scan(&first); err != nil {
			return 0, err
		}
		if !first.Valid {
			return 1, nil
		}
		return first.Float64 - 1, nil
	}
	if *afterID == id {
		return 0, ErrInvalidMove
	}
	var after float64
	err := tx.QueryRowContext(ctx, `SELECT position FROM tasks WHERE id = ? AND status = ?`, *afterID, status).Scan(&after)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrInvalidMove
	}
	if err != nil {
		return 0, err
	}
	var next sql.NullFloat64
	if err := tx.QueryRowContext(ctx, `SELECT MIN(position) FROM tasks WHERE status = ? AND id != ? AND position > ?`,
		status, id, after).Scan(&next); err != nil {
		return 0, err
	}
	if !next.Valid {
		return after + 1, nil
	}
	if next.Float64-after < 1e-6 {
		return 0, errCrowded
	}
	return (after + next.Float64) / 2, nil
}

func renumber(ctx context.Context, tx *sql.Tx, status Status) error {
	_, err := tx.ExecContext(ctx, `
		UPDATE tasks SET position = ranked.n FROM (
			SELECT id, ROW_NUMBER() OVER (ORDER BY position, id) AS n FROM tasks WHERE status = ?
		) AS ranked WHERE tasks.id = ranked.id`, status)
	return err
}

func (s *Store) Delete(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM tasks WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}
