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
	"github.com/Gabo-div/n8n-assistant/server/internal/transport"
)

// Op is something an integration asks to do.
type Op string

const (
	OpSend     Op = "send"
	OpReact    Op = "react"
	OpEditOwn  Op = "edit_own"
	OpHistory  Op = "read_history"
	OpDownload Op = "read_file"
	// opListChats and opUpload are only logged when refused; Chats and Uploads decide them.
	opListChats Op = "list_chats"
	opUpload    Op = "upload"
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
	Approved                bool      // the owner clicked yes to this very message
	Event                   *Received // what it answers, or nil
	// Rewrites is, for an edit, when the message whose words change was sent.
	Rewrites time.Time
}

// Reason is why a call is refused: "paused", "source_off", "chat_not_granted", "capability", "expired",
// "rate", "daily", "source_rate", "new_chats" or "approvals".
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
	firstSend       = sources.FirstSend
	// rewriteFor is how long a program that has to ask may still edit what it sent without asking.
	rewriteFor = 10 * time.Minute
)

// assessment is what the state of things says about a call, before any limit.
type assessment struct {
	integration Integration
	sourceID    *int64 // nil when there is no such source
	grant       *Grant
	refused     Reason
	starts      bool
}

// assess is what Authorize asks first, and what is asked again before a call is made.
func assess(ctx context.Context, tx *sql.Tx, c Call, at time.Time) (assessment, error) {
	i, err := scan(tx.QueryRowContext(ctx, `SELECT `+columns+` FROM integrations WHERE id = ?`, c.IntegrationID))
	if err != nil {
		return assessment{}, err
	}
	a := assessment{integration: i, sourceID: &c.SourceID}
	var allPaused, on bool
	var platform sources.Kind
	if err := tx.QueryRowContext(ctx, `SELECT paused FROM integration_settings WHERE id = 1`).Scan(&allPaused); err != nil {
		return assessment{}, err
	}
	// The log cannot point at a source that is not there.
	err = tx.QueryRowContext(ctx, `SELECT enabled AND status = ?, kind FROM sources WHERE id = ?`, sources.StatusConnected, c.SourceID).
		Scan(&on, &platform)
	if errors.Is(err, sql.ErrNoRows) {
		a.sourceID = nil
	} else if err != nil {
		return assessment{}, err
	}
	switch {
	case allPaused || i.Paused:
		a.refused = "paused"
	case a.sourceID == nil:
		a.refused = "chat_not_granted"
	case !on:
		a.refused = "source_off"
	default:
		if a.grant, err = grantFor(ctx, tx, i.ID, c.SourceID); err != nil {
			return assessment{}, err
		}
		if a.grant == nil || !a.grant.Covers(c.ChatRef) || transport.Closed(platform, c.ChatRef) {
			a.refused = "chat_not_granted"
			break
		}
		// What a bot says to its owner is not said in the owner's name to anyone, so it never waits.
		if platform == sources.KindTelegramBot {
			theirs, err := botOwnersChat(ctx, tx, c.SourceID, c.ChatRef)
			if err != nil {
				return assessment{}, err
			}
			a.grant.AskFirst = a.grant.AskFirst && !theirs
		}
		a.refused, a.starts = permit(*a.grant, i.Manifest, c, at)
		// With Ask me first on, no words change that the owner approved, nor any that are not just said.
		if a.refused == "" && !c.Rewrites.IsZero() && a.grant.AskFirst && (c.Approved || at.Sub(c.Rewrites) > rewriteFor) {
			a.refused = approval
		}
	}
	return a, nil
}

// recheck asks again about a call that was allowed and has waited since. It reserves nothing.
func recheck(ctx context.Context, tx *sql.Tx, c Call, at time.Time) (Reason, error) {
	a, err := assess(ctx, tx, c, at)
	if errors.Is(err, ErrNotFound) {
		return "capability", nil // the integration is gone
	}
	if err != nil {
		return "", err
	}
	// The key it asked with may have been revoked since.
	if a.refused == "" {
		var keyed bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM integration_keys WHERE integration_id = ? AND `+live+`)`,
			c.IntegrationID, at.Unix()).Scan(&keyed); err != nil {
			return "", err
		}
		if !keyed {
			return "capability", nil
		}
	}
	// A reply that has waited too long is a new conversation, which may have to ask first.
	if a.refused == "" && c.Op == OpSend && a.starts && a.grant.AskFirst && !c.Approved {
		return approval, nil
	}
	return a.refused, nil
}

// changeLimit allows as many reactions, edits and deletions together in a minute as there may be sends.
func changeLimit(ctx context.Context, tx *sql.Tx, i Integration, at time.Time) (Reason, error) {
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM integration_log
		WHERE action IN (?, ?) AND at > ? AND result <> 'refused' AND integration_id = ?`,
		OpReact, OpEditOwn, at.Add(-time.Minute).Unix(), i.ID).Scan(&n); err != nil {
		return "", err
	}
	if n >= i.Limits.PerMinute {
		return "rate", nil
	}
	return "", nil
}

// Authorize decides whether a call may go ahead, and logs it. A send, reaction or edit it allows has taken its
// place in the limits and must be ended with Finish.
func (g *Gate) Authorize(ctx context.Context, c Call) (Verdict, error) {
	v, err := g.authorize(ctx, c)
	if err != nil {
		return Verdict{Reason: undecided}, err
	}
	g.strike(ctx, c.IntegrationID, v.Reason)
	return v, nil
}

// authorize does it all in one transaction, so that no other call comes between counting and reserving.
func (g *Gate) authorize(ctx context.Context, c Call) (Verdict, error) {
	tx, err := g.store.db.BeginTx(ctx, nil)
	if err != nil {
		return Verdict{}, err
	}
	defer tx.Rollback()
	at := g.now()
	st, err := assess(ctx, tx, c, at)
	if err != nil {
		return Verdict{}, err
	}
	i := st.integration
	e := Entry{IntegrationID: &i.ID, IntegrationName: i.Name, SourceID: st.sourceID, ChatRef: c.ChatRef, Action: string(c.Op), Result: resultOK}
	v := Verdict{Reason: st.refused}
	switch {
	case v.Reason != "":
	case c.Op == OpSend:
		var first bool
		if v.Reason, first, err = limit(ctx, tx, i, c, st.starts, at); err != nil {
			return Verdict{}, err
		}
		v.Hold = v.Reason == "" && st.starts && st.grant.AskFirst
		if v.Hold {
			waiting, err := waitingFor(ctx, tx, i.ID, at)
			if err != nil {
				return Verdict{}, err
			}
			if waiting >= maxAsked {
				v.Reason, v.Hold = tooManyAsked, false
			}
		}
		e.Result = resultReserved
		if first {
			e.Reason = firstSend
		}
	case c.Op == OpReact || c.Op == OpEditOwn:
		if v.Reason, err = changeLimit(ctx, tx, i, at); err != nil {
			return Verdict{}, err
		}
		e.Result = resultReserved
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

// asksFirst says whether the owner asks to see what the integration of c starts saying in its chat.
func (g *Gate) asksFirst(ctx context.Context, c Call) (bool, error) {
	tx, err := g.store.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	st, err := assess(ctx, tx, c, g.now())
	return err == nil && st.refused == "" && st.grant.AskFirst, err
}

// recordRefused logs a refusal, once a minute at most: a program that keeps asking must not fill the log.
func recordRefused(ctx context.Context, tx *sql.Tx, at time.Time, e Entry) error {
	e.Result = resultRefused
	_, err := recordOnce(ctx, tx, at, e)
	return err
}

// recordOnce logs e unless the same was logged in the last minute, and returns the entry's id, or 0.
func recordOnce(ctx context.Context, tx *sql.Tx, at time.Time, e Entry) (int64, error) {
	var logged bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM integration_log
		WHERE source_id IS ? AND action = ? AND at > ? AND integration_id = ? AND chat_ref = ? AND result = ? AND reason = ?)`,
		e.SourceID, e.Action, at.Add(-time.Minute).Unix(), e.IntegrationID, e.ChatRef, e.Result, e.Reason).Scan(&logged); err != nil || logged {
		return 0, err
	}
	return record(ctx, tx, at, e)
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
			Chats: slices.DeleteFunc(chats, func(c sources.Chat) bool { return !held.Covers(c.Ref) || transport.Closed(held.kind, c.Ref) }),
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

// Uploads says whether the integration may hand Fidus a file to send: it is not paused and some account lets it
// send. A refusal is logged; which chat the file is for is decided when it is sent.
func (g *Gate) Uploads(ctx context.Context, integrationID int64) (Reason, error) {
	tx, err := g.store.db.BeginTx(ctx, nil)
	if err != nil {
		return undecided, err
	}
	defer tx.Rollback()
	st, err := standingOf(ctx, tx, integrationID)
	if err != nil {
		return undecided, err
	}
	var refused Reason
	switch {
	case st.paused:
		refused = "paused"
	case !slices.ContainsFunc(slices.Collect(maps.Values(st.grants)), func(h holding) bool {
		return Allows(h.Grant, st.approved, SendReply) || Allows(h.Grant, st.approved, SendStart)
	}):
		refused = "capability"
	default:
		return "", nil
	}
	if err := recordRefused(ctx, tx, g.now(), Entry{IntegrationID: &integrationID, IntegrationName: st.name,
		Action: string(opUpload), Reason: string(refused)}); err != nil {
		return undecided, err
	}
	if err := tx.Commit(); err != nil {
		return undecided, err
	}
	return refused, nil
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
			COUNT(*) FILTER (WHERE integration_id = ?1 AND at > ?5 AND (reason = ?7 OR reason LIKE ?7 || ' %')),
			EXISTS (SELECT 1 FROM integration_log
				WHERE source_id = ?2 AND action = ?8 AND integration_id = ?1 AND chat_ref = ?4 AND result <> 'refused')
		FROM integration_log WHERE at > ?6 AND action = ?8 AND result <> 'refused'
			-- A held send has its own entry; these only tell what was asked and answered.
			AND result NOT IN (?9, ?10)`,
		i.ID, c.SourceID, at.Add(-time.Minute).Unix(), c.ChatRef, at.Add(-time.Hour).Unix(), at.Add(-24*time.Hour).Unix(),
		firstSend, OpSend, resultAsked, resultApproved).Scan(&minute, &chat, &day, &source, &newChats, &known); err != nil {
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
