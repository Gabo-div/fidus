package integrations

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	maxDescribed  = 500
	maxAskedAHour = 30
)

// ConfirmationState is also the state a held send's request is stored in.
type ConfirmationState string

const (
	ConfirmationWaiting  ConfirmationState = "waiting"
	ConfirmationApproved ConfirmationState = "approved"
	ConfirmationRejected ConfirmationState = "rejected"
	ConfirmationExpired  ConfirmationState = "expired"
	ConfirmationUsed     ConfirmationState = "used"
)

// Confirmation is the owner's answer about something a program wants to do outside Fidus.
type Confirmation struct {
	ID, Description string
	State           ConfirmationState
	ExpiresAt       time.Time
}

func confirmationContext(publicID string) string { return "integration:confirmation:" + publicID }

// lapsed says why an integration's confirmations are worth nothing now, or "".
func lapsed(ctx context.Context, tx *sql.Tx, integrationID int64, at time.Time) (Reason, error) {
	st, err := standingOf(ctx, tx, integrationID)
	if err != nil {
		return "", err
	}
	if st.paused {
		return "paused", nil
	}
	var keyed bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM integration_keys WHERE integration_id = ? AND `+live+`)`,
		integrationID, at.Unix()).Scan(&keyed); err != nil {
		return "", err
	}
	if !keyed || len(st.grants) == 0 {
		return "capability", nil
	}
	return "", nil
}

// voidLapsed is lapsed asked of every confirmation that is still open.
func voidLapsed(ctx context.Context, tx *sql.Tx, at time.Time) error {
	if err := void(ctx, tx, at, "paused", `kind = 'confirmation' AND (
		(SELECT paused FROM integration_settings WHERE id = 1) = 1
		OR integration_id IN (SELECT id FROM integrations WHERE paused))`); err != nil {
		return err
	}
	return void(ctx, tx, at, "capability", `kind = 'confirmation' AND (
		integration_id NOT IN (SELECT integration_id FROM integration_grants)
		OR integration_id NOT IN (SELECT integration_id FROM integration_keys WHERE `+live+`))`, at.Unix())
}

// Confirm asks the owner whether the program may do what it describes.
func (o *Outbox) Confirm(ctx context.Context, integrationID int64, description string) (Confirmation, error) {
	switch {
	case strings.TrimSpace(description) == "":
		return Confirmation{}, InputError{"Say what you want to do"}
	case utf8.RuneCountInString(description) > maxDescribed:
		return Confirmation{}, InputError{"The description is longer than 500 characters"}
	case misleading(description):
		return Confirmation{}, InputError{"The description has control or invisible characters"}
	}
	id, err := newID("conf_")
	if err != nil {
		return Confirmation{}, err
	}
	body, err := json.Marshal(description)
	if err != nil {
		return Confirmation{}, err
	}
	sealed, err := o.box.Seal(body, confirmationContext(id))
	if err != nil {
		return Confirmation{}, err
	}
	expires, refused, err := o.ask(ctx, integrationID, id, sealed)
	if err != nil {
		return Confirmation{}, err
	}
	if refused != "" {
		o.gate.strike(ctx, integrationID, refused)
		return Confirmation{}, RefusedError{refused}
	}
	return Confirmation{ID: id, Description: description, State: ConfirmationWaiting, ExpiresAt: expires}, nil
}

// ask stores a confirmation, unless it is refused, in which case the refusal is logged.
func (o *Outbox) ask(ctx context.Context, integrationID int64, publicID string,
	sealed []byte) (expires time.Time, refused Reason, err error) {
	// So that it does not pass the count of what waits together with a send being accepted.
	o.accepting.Lock()
	defer o.accepting.Unlock()
	tx, err := o.store.db.BeginTx(ctx, nil)
	if err != nil {
		return expires, "", err
	}
	defer tx.Rollback()
	at := o.now()
	refused, err = lapsed(ctx, tx, integrationID, at)
	if err != nil {
		return expires, "", err
	}
	if refused == "" {
		var hour int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM integration_approvals
			WHERE integration_id = ? AND kind = 'confirmation' AND asked_at > ?`,
			integrationID, at.Add(-time.Hour).Unix()).Scan(&hour); err != nil {
			return expires, "", err
		}
		waiting, err := waitingFor(ctx, tx, integrationID, at)
		if err != nil {
			return expires, "", err
		}
		switch {
		case hour >= maxAskedAHour:
			refused = "rate"
		case waiting >= maxAsked:
			refused = tooManyAsked
		}
	}
	if refused != "" {
		var name string
		if err := tx.QueryRowContext(ctx, `SELECT name FROM integrations WHERE id = ?`, integrationID).Scan(&name); err != nil {
			return expires, "", err
		}
		if err := recordRefused(ctx, tx, at, Entry{IntegrationID: &integrationID, IntegrationName: name,
			Action: actionConfirmation, Reason: string(refused)}); err != nil {
			return expires, "", err
		}
		return expires, refused, tx.Commit()
	}
	if _, err := insertAsked(ctx, tx, at, publicID, integrationID, ApprovalConfirmation, nil, sealed); err != nil {
		return expires, "", err
	}
	if err := recordDecision(ctx, tx, at, integrationID, nil, "", actionConfirmation, resultAsked); err != nil {
		return expires, "", err
	}
	return time.Unix(at.Add(approveFor).Unix(), 0).UTC(), "", tx.Commit()
}

// Confirmation waits up to wait for the owner. The first answer that says "approved" makes it "used".
func (o *Outbox) Confirmation(ctx context.Context, integrationID int64, id string, wait time.Duration,
	alive func(context.Context) error) (Confirmation, error) {
	timer := time.NewTimer(wait)
	defer timer.Stop()
	for last := wait <= 0; ; {
		// Taken before the look, so that no decision after it goes unnoticed.
		decided := o.decisions()
		// Asked before each look: a look hands over an "approved" only once, and not to a key that has since
		// stopped working.
		if alive != nil {
			if err := alive(ctx); err != nil {
				return Confirmation{}, err
			}
		}
		c, err := o.collect(ctx, integrationID, id)
		if alive != nil && err == nil && c.State != ConfirmationWaiting && c.State != ConfirmationApproved {
			// Revoking the key ends the request too, and may have done both since the check.
			err = alive(ctx)
		}
		if err != nil || c.State != ConfirmationWaiting || last {
			return c, err
		}
		select {
		case <-decided:
		case <-timer.C:
			last = true
		case <-o.hub.closed:
			last = true
		case <-ctx.Done():
			return Confirmation{}, ctx.Err()
		}
	}
}

// collect looks once. It runs on the caller's context: an approval is not used up by one who has hung up.
func (o *Outbox) collect(ctx context.Context, integrationID int64, id string) (Confirmation, error) {
	tx, err := o.store.db.BeginTx(ctx, nil)
	if err != nil {
		return Confirmation{}, err
	}
	defer tx.Rollback()
	at := o.now()
	if err := expireAsked(ctx, tx, at); err != nil {
		return Confirmation{}, err
	}
	if err := voidLapsed(ctx, tx, at); err != nil {
		return Confirmation{}, err
	}
	c := Confirmation{ID: id}
	var row, expires int64
	var sealed []byte
	err = tx.QueryRowContext(ctx, `SELECT id, state, content, expires_at FROM integration_approvals
		WHERE public_id = ? AND integration_id = ? AND kind = 'confirmation'`, id, integrationID).
		Scan(&row, &c.State, &sealed, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return Confirmation{}, ErrNotFound
	}
	if err != nil {
		return Confirmation{}, err
	}
	c.ExpiresAt = time.Unix(expires, 0).UTC()
	st, err := standingOf(ctx, tx, integrationID)
	if err != nil {
		return Confirmation{}, err
	}
	if st.paused {
		if err := recordRefused(ctx, tx, at, Entry{IntegrationID: &integrationID, IntegrationName: st.name,
			Action: actionConfirmation, Reason: "paused"}); err != nil {
			return Confirmation{}, err
		}
		if err := tx.Commit(); err != nil {
			return Confirmation{}, err
		}
		return Confirmation{}, RefusedError{"paused"}
	}
	if c.State == ConfirmationApproved {
		if _, err := tx.ExecContext(ctx, `UPDATE integration_approvals SET state = ? WHERE id = ?`, ConfirmationUsed, row); err != nil {
			return Confirmation{}, err
		}
	}
	if c.Description, err = o.description(id, sealed); err != nil {
		return Confirmation{}, err
	}
	return c, tx.Commit()
}
