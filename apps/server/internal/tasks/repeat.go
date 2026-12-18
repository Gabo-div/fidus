package tasks

import (
	"context"
	"database/sql"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/activity"
)

func (r Repeat) valid() bool {
	switch r {
	case RepeatNone, RepeatDaily, RepeatWeekly, RepeatMonthly, RepeatYearly:
		return true
	}
	return false
}

func repeatValue(r Repeat) any {
	if r == RepeatNone {
		return nil
	}
	return string(r)
}

// step is the k-th date after anchor, counted in loc; a monthly or yearly date on a day the month lacks falls on its
// last day.
func (r Repeat) step(anchor time.Time, k int, loc *time.Location) time.Time {
	a := anchor.In(loc)
	switch r {
	case RepeatDaily:
		return a.AddDate(0, 0, k)
	case RepeatWeekly:
		return a.AddDate(0, 0, 7*k)
	}
	months := k
	if r == RepeatYearly {
		months = 12 * k
	}
	first := time.Date(a.Year(), a.Month()+time.Month(months), 1, a.Hour(), a.Minute(), a.Second(), 0, loc)
	last := first.AddDate(0, 1, -1).Day()
	return first.AddDate(0, 0, min(a.Day(), last)-1)
}

// repeat hands a finished task's repeat on to the next one, in To do, at the first date after both its own date and now.
func (s *Store) repeat(ctx context.Context, tx *sql.Tx, done Task, now time.Time) error {
	var anchorUnix sql.NullInt64
	if err := tx.QueryRowContext(ctx, `SELECT repeat_anchor FROM tasks WHERE id = ?`, done.ID).Scan(&anchorUnix); err != nil {
		return err
	}
	anchor := *done.Due
	if anchorUnix.Valid {
		anchor = time.Unix(anchorUnix.Int64, 0)
	}
	next := anchor
	for k := 1; !next.After(*done.Due) || !next.After(now); k++ {
		next = done.Repeat.step(anchor, k, s.loc)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE tasks SET repeat_every = NULL, repeat_anchor = NULL WHERE id = ?`, done.ID); err != nil {
		return err
	}
	var id int64
	err := tx.QueryRowContext(ctx, `
		INSERT INTO tasks (title, notes, status, area, priority, due_at, position, source_id, agent_id, created_at, updated_at, repeat_every, repeat_anchor)
		VALUES (?, ?, ?, ?, ?, ?, (SELECT COALESCE(MAX(position), 0) + 1 FROM tasks WHERE status = ?), ?, ?, ?, ?, ?, ?)
		RETURNING id`,
		done.Title, done.Notes, StatusTodo, done.Area, done.Priority, next.Unix(), StatusTodo, done.SourceID, done.AgentID, now.Unix(), now.Unix(),
		string(done.Repeat), anchor.Unix()).Scan(&id)
	if err != nil {
		return err
	}
	return activity.Record(ctx, tx, now, activity.Entry{Kind: activity.KindTaskCreated, Subject: done.Title, Detail: "repeats " + string(done.Repeat), TaskID: &id, SourceID: done.SourceID})
}
