package integrations

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"maps"
	"slices"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
)

// Op is something an integration asks to do.
type Op string

const (
	OpSend     Op = "send"
	OpReact    Op = "react"
	OpEditOwn  Op = "edit_own"
	OpHistory  Op = "read_history"
	OpDownload Op = "read_file"
	// opListChats is only logged when refused; Chats decides it.
	opListChats Op = "list_chats"
)

// Received is an event Fidus delivered. The caller loads it; it is never taken from the request.
type Received struct {
	IntegrationID, SourceID int64
	ChatRef                 string
	At                      time.Time // when the message was sent, not when Fidus delivered it
}

type Call struct {
	IntegrationID, SourceID int64
	ChatRef                 string
	Op                      Op
	Media                   bool      // the send carries a file
	Event                   *Received // what it answers, or nil
}

// Reason is why a call is refused: "paused", "source_off", "chat_not_granted", "capability", "expired",
// "rate", "daily", "source_rate" or "new_chats".
type Reason string

// undecided comes with an error, so that the verdict next to it cannot be read as allowed.
const undecided Reason = "error"

type Verdict struct {
	Reason  Reason // "" means allowed
	Hold    bool   // allowed once the owner approves
	EntryID int64  // the log entry of an allowed call
}

// Allowed also asks for the entry, so that a verdict nobody filled in permits nothing.
func (v Verdict) Allowed() bool { return v.Reason == "" && v.EntryID != 0 }

const (
	// perSourceMinute protects the account from all the integrations together.
	perSourceMinute = 30
	// firstSend marks, in the reason of a send's log entry, one that started a chat.
	firstSend = "first"
)

// Authorize decides whether a call may go ahead, and logs it. A send it allows has taken its place in the
// limits and must be ended with Finish.
func (g *Gate) Authorize(ctx context.Context, c Call) (Verdict, error) {
	v, err := g.authorize(ctx, c)
	if err != nil {
		return Verdict{Reason: undecided}, err
	}
	return v, nil
}

// authorize does it all in one transaction, so that no other call comes between counting and reserving.
func (g *Gate) authorize(ctx context.Context, c Call) (Verdict, error) {
	tx, err := g.store.db.BeginTx(ctx, nil)
	if err != nil {
		return Verdict{}, err
	}
	defer tx.Rollback()
	i, err := scan(tx.QueryRowContext(ctx, `SELECT `+columns+` FROM integrations WHERE id = ?`, c.IntegrationID))
	if err != nil {
		return Verdict{}, err
	}
	var allPaused, on bool
	if err := tx.QueryRowContext(ctx, `SELECT paused FROM integration_settings WHERE id = 1`).Scan(&allPaused); err != nil {
		return Verdict{}, err
	}
	// The log cannot point at a source that is not there.
	sourceID := &c.SourceID
	err = tx.QueryRowContext(ctx, `SELECT enabled AND status = ? FROM sources WHERE id = ?`, sources.StatusConnected, c.SourceID).Scan(&on)
	if errors.Is(err, sql.ErrNoRows) {
		sourceID = nil
	} else if err != nil {
		return Verdict{}, err
	}

	at := g.now()
	e := Entry{IntegrationID: &i.ID, IntegrationName: i.Name, SourceID: sourceID, ChatRef: c.ChatRef, Action: string(c.Op), Result: resultOK}
	var v Verdict
	switch {
	case allPaused || i.Paused:
		v.Reason = "paused"
	case sourceID == nil:
		v.Reason = "chat_not_granted"
	case !on:
		v.Reason = "source_off"
	default:
		grant, err := grantFor(ctx, tx, i.ID, c.SourceID)
		if err != nil {
			return Verdict{}, err
		}
		if grant == nil || !grant.Covers(c.ChatRef) {
			v.Reason = "chat_not_granted"
			break
		}
		var starts bool
		v.Reason, starts = permit(*grant, i.Manifest, c, at)
		if v.Reason != "" || c.Op != OpSend {
			break
		}
		var first bool
		if v.Reason, first, err = limit(ctx, tx, i, c, starts, at); err != nil {
			return Verdict{}, err
		}
		v.Hold = v.Reason == "" && starts && grant.AskFirst
		e.Result = resultReserved
		if first {
			e.Reason = firstSend
		}
	}

	if v.Reason != "" {
		e.Reason = string(v.Reason)
		if err := recordRefused(ctx, tx, at, e); err != nil {
			return Verdict{}, err
		}
		return v, tx.Commit()
	}
	id, err := record(ctx, tx, at, e)
	if err != nil {
		return Verdict{}, err
	}
	if err := tx.Commit(); err != nil {
		return Verdict{}, err
	}
	v.EntryID = id
	return v, nil
}

// recordRefused logs a refusal, once a minute at most: a program that keeps asking must not fill the log.
func recordRefused(ctx context.Context, tx *sql.Tx, at time.Time, e Entry) error {
	e.Result = resultRefused
	var logged bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM integration_log
		WHERE source_id IS ? AND action = ? AND at > ? AND integration_id = ? AND chat_ref = ? AND result = ? AND reason = ?)`,
		e.SourceID, e.Action, at.Add(-time.Minute).Unix(), e.IntegrationID, e.ChatRef, e.Result, e.Reason).Scan(&logged); err != nil || logged {
		return err
	}
	_, err := record(ctx, tx, at, e)
	return err
}

// Listing is what an integration may list of one account it was granted.
type Listing struct {
	SourceID int64
	Identity bool // whether names may show who people are
	Chats    []sources.Chat
}

// Chats lists the chats an integration may see: those its grants cover, on accounts that are on and connected. A
// paused integration reaches none, and is told so. known reads the chats of an account.
func (g *Gate) Chats(ctx context.Context, integrationID int64,
	known func(context.Context, int64) ([]sources.Chat, error)) ([]Listing, Reason, error) {
	st, err := g.listing(ctx, integrationID)
	if err != nil {
		return nil, undecided, err
	}
	if st.paused {
		return nil, "paused", nil
	}
	grants := slices.SortedFunc(maps.Values(st.grants), func(a, b holding) int { return cmp.Compare(a.SourceID, b.SourceID) })
	var out []Listing
	// Read outside the transaction of listing, since the one connection is all known has.
	for _, held := range grants {
		if !held.on {
			continue
		}
		chats, err := known(ctx, held.SourceID)
		// Deleted since the grants were read.
		if errors.Is(err, sources.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, undecided, err
		}
		out = append(out, Listing{
			SourceID: held.SourceID, Identity: Allows(held.Grant, st.approved, IdentityRead),
			Chats: slices.DeleteFunc(chats, func(c sources.Chat) bool { return !held.Covers(c.Ref) }),
		})
	}
	return out, "", nil
}

// listing is the standing of an integration that asks for its chats, with the refusal of a paused one logged.
func (g *Gate) listing(ctx context.Context, integrationID int64) (standing, error) {
	tx, err := g.store.db.BeginTx(ctx, nil)
	if err != nil {
		return standing{}, err
	}
	defer tx.Rollback()
	st, err := standingOf(ctx, tx, integrationID)
	if err != nil || !st.paused {
		return st, err
	}
	if err := recordRefused(ctx, tx, g.now(), Entry{IntegrationID: &integrationID, IntegrationName: st.name,
		Action: string(opListChats), Reason: "paused"}); err != nil {
		return standing{}, err
	}
	return st, tx.Commit()
}

// permit is what the grant and the approved manifest say about a call. starts marks a send that
// opens a conversation instead of answering one.
func permit(g Grant, approved Manifest, c Call, now time.Time) (refused Reason, starts bool) {
	can := func(want Capability) bool { return Allows(g, approved, want) }
	// The same chat ref can exist on several accounts, so the ref alone does not say which chat it is.
	answers := c.Event != nil && c.Event.IntegrationID == c.IntegrationID && c.Event.SourceID == c.SourceID &&
		c.Event.ChatRef == c.ChatRef
	var ok bool
	switch c.Op {
	case OpSend:
		if c.Media && !can(SendMedia) {
			return "capability", false
		}
		replies := answers && can(SendReply)
		if replies {
			if age := now.Sub(c.Event.At); age >= 0 && age <= MaxAge {
				return "", false
			}
		}
		if can(SendStart) {
			return "", true
		}
		if replies {
			return "expired", false
		}
	case OpReact:
		ok = answers && can(React)
	case OpDownload:
		ok = answers && can(MediaRead)
	case OpEditOwn:
		ok = can(OwnEdit)
	case OpHistory:
		ok = can(HistoryRead)
	}
	if !ok {
		return "capability", false
	}
	return "", false
}

// limit names the limit that one more send would pass. It counts from the log, so a restart forgets
// nothing; refused calls take no room. first reports a send that starts a chat this integration never wrote to.
func limit(ctx context.Context, tx *sql.Tx, i Integration, c Call, starts bool, at time.Time) (refused Reason, first bool, err error) {
	var minute, chat, day, source, newChats int
	var known bool
	if err := tx.QueryRowContext(ctx, `
		SELECT
			COUNT(*) FILTER (WHERE integration_id = ?1 AND at > ?3),
			COUNT(*) FILTER (WHERE integration_id = ?1 AND at > ?3 AND source_id = ?2 AND chat_ref = ?4),
			COUNT(*) FILTER (WHERE integration_id = ?1),
			COUNT(*) FILTER (WHERE source_id = ?2 AND at > ?3),
			COUNT(*) FILTER (WHERE integration_id = ?1 AND at > ?5 AND reason = ?7),
			EXISTS (SELECT 1 FROM integration_log
				WHERE source_id = ?2 AND action = ?8 AND integration_id = ?1 AND chat_ref = ?4 AND result <> 'refused')
		FROM integration_log WHERE at > ?6 AND action = ?8 AND result <> 'refused'`,
		i.ID, c.SourceID, at.Add(-time.Minute).Unix(), c.ChatRef, at.Add(-time.Hour).Unix(), at.Add(-24*time.Hour).Unix(),
		firstSend, OpSend).Scan(&minute, &chat, &day, &source, &newChats, &known); err != nil {
		return "", false, err
	}
	first = starts && !known
	switch {
	case minute >= i.Limits.PerMinute || chat >= i.Limits.PerChatMinute:
		return "rate", false, nil
	case day >= i.Limits.PerDay:
		return "daily", false, nil
	case source >= perSourceMinute:
		return "source_rate", false, nil
	case first && newChats >= i.Limits.NewChatsPerHour:
		return "new_chats", false, nil
	}
	return "", first, nil
}
