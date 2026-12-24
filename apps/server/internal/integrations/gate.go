package integrations

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
	"github.com/Gabo-div/n8n-assistant/server/internal/transport"
)

// Inbound is a message that arrived on one of the owner's accounts, as its platform reports it.
type Inbound struct {
	SourceID  int64
	ChatRef   string
	ChatKind  sources.ChatKind
	MessageID string
	// SenderRef is written as the refs of person chats are, so that it can be found among the chosen people.
	SenderRef string
	// FromOwner is the platform's own flag, never worked out from a name or the text.
	FromOwner bool
	// FromIntegration is also set when what an integration sent is seen through another linked account.
	FromIntegration bool
	Edited          bool
	// Forwarded is set for a forwarded message and for one sent through an inline bot.
	Forwarded bool
	SentAt    time.Time
	// Text is only what the sender typed or captioned, never quoted text or a transcript.
	Text string
}

const (
	typeCommand = "command"
	typeMessage = "message"
	// typeGap stands for events that were lost before the program fetched them.
	typeGap = "gap"
)

type Delivery struct {
	IntegrationID, GrantID int64
	Type                   string // "command" or "message"
	Command, Args          string
	By                     string // "owner" or "other"
	Forwarded              bool   // the sender passed it on, so the words may be someone else's
}

type Routing struct {
	Deliveries []Delivery
	Claimed    bool // the owner's command was taken by an integration, so ingest must not read it
}

// MaxAge is how far from now a command may have been sent and still run.
const MaxAge = 10 * time.Minute

// Gate is what stands between the owner's accounts and the integrations.
type Gate struct {
	store *Store
	now   func() time.Time
}

func NewGate(s *Store, now func() time.Time) *Gate {
	return &Gate{store: s, now: now}
}

// Route decides which integrations receive a message. On an error nothing is delivered or claimed.
func (g *Gate) Route(ctx context.Context, in Inbound) (Routing, error) {
	// What an integration sent, or changed afterwards, must never set one off.
	if in.Edited || in.FromIntegration {
		return Routing{}, nil
	}
	// One query, so that the whole answer comes from one state.
	rows, err := g.store.db.QueryContext(ctx, `SELECT `+grantColumns+`, i.manifest, s.kind
		FROM integration_grants g
		JOIN integrations i ON i.id = g.integration_id
		JOIN sources s ON s.id = g.source_id
		WHERE g.source_id = ? AND s.enabled AND s.status = ? AND NOT i.paused
			AND (SELECT paused FROM integration_settings WHERE id = 1) = 0
		ORDER BY g.integration_id`, in.SourceID, sources.StatusConnected)
	if err != nil {
		return Routing{}, err
	}
	defer rows.Close()
	// A clock that is off either way makes a command as doubtful as an old one.
	fresh := g.now().Sub(in.SentAt).Abs() <= MaxAge
	var out Routing
	for rows.Next() {
		var column string
		var kind sources.Kind
		grant, err := scanGrant(rows, &column, &kind)
		if err != nil {
			return Routing{}, err
		}
		// Asked of the sender too: what Telegram's own account writes elsewhere is just as closed.
		if transport.Closed(kind, in.ChatRef) || transport.Closed(kind, in.SenderRef) {
			continue
		}
		var approved Manifest
		if err := json.Unmarshal([]byte(column), &approved); err != nil {
			return Routing{}, err
		}
		d, ok := deliver(grant, approved, in, fresh)
		if !ok {
			continue
		}
		out.Deliveries = append(out.Deliveries, d)
		out.Claimed = out.Claimed || (d.Type == typeCommand && in.FromOwner)
	}
	if err := rows.Err(); err != nil {
		return Routing{}, err
	}
	return out, nil
}

// botsTake says whether a message that a linked Telegram account sees is for a bot of Fidus, and so is neither
// handed out again nor left for the agents: a command that a bot runs in a group, and all of the private chat
// with a bot, which is talk with a program.
func (g *Gate) botsTake(ctx context.Context, in Inbound) (bool, error) {
	var account string
	var private bool
	err := g.store.db.QueryRowContext(ctx, `SELECT account_id,
			EXISTS (SELECT 1 FROM sources WHERE kind = ?3 AND 'user:' || account_id = ?2)
		FROM sources WHERE id = ?1 AND kind = ?4`,
		in.SourceID, in.ChatRef, sources.KindTelegramBot, sources.KindTelegram).Scan(&account, &private)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	// A bot's private chats are its own, under refs that mean other chats to this account.
	if private || !in.FromOwner || in.ChatKind != sources.ChatGroup || g.now().Sub(in.SentAt).Abs() > MaxAge {
		return private, nil
	}
	rows, err := g.store.db.QueryContext(ctx, `SELECT `+grantColumns+`, i.manifest, b.owner_id, s.account
		FROM integration_grants g
		JOIN integrations i ON i.id = g.integration_id
		JOIN sources s ON s.id = g.source_id
		JOIN integration_bots b ON b.source_id = s.id AND b.integration_id = i.id
		WHERE s.enabled AND s.status = ? AND NOT i.paused
			AND (SELECT paused FROM integration_settings WHERE id = 1) = 0
			AND i.id IN (SELECT integration_id FROM integration_keys WHERE `+live+`)`,
		sources.StatusConnected, g.now().Unix())
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var column, bot string
		var owner int64
		grant, err := scanGrant(rows, &column, &owner, &bot)
		if err != nil {
			return false, err
		}
		var approved Manifest
		if err := json.Unmarshal([]byte(column), &approved); err != nil {
			return false, err
		}
		// As the bot sees it: the account that wrote is its "me" only if it is the one that pressed Start.
		seen := in
		seen.FromOwner = account == strconv.FormatInt(owner, 10)
		seen.Text = transport.OwnCommand(in.Text, strings.TrimPrefix(bot, "@"))
		if _, _, ok := commandOf(grant, approved, seen); ok && grant.Covers(in.ChatRef) {
			return true, nil
		}
	}
	return false, rows.Err()
}

// deliver is what one grant gets of a message: its command, the message, or nothing.
func deliver(g Grant, approved Manifest, in Inbound, fresh bool) (Delivery, bool) {
	if !g.Covers(in.ChatRef) {
		return Delivery{}, false
	}
	d := Delivery{IntegrationID: g.IntegrationID, GrantID: g.ID, By: "other", Forwarded: in.Forwarded}
	if in.FromOwner {
		d.By = "owner"
	}
	if fresh {
		if name, args, ok := commandOf(g, approved, in); ok {
			d.Type, d.Command, d.Args = typeCommand, name, args
			return d, true
		}
	}
	if mayRead(g, approved, in.FromOwner) {
		d.Type = typeMessage
		return d, true
	}
	return Delivery{}, false
}

// commandOf is the command the message runs on this grant, however long ago it was sent.
func commandOf(g Grant, approved Manifest, in Inbound) (name, args string, ok bool) {
	// Named one by one, so that a kind of chat added later takes no commands until someone decides.
	talk := in.ChatKind == sources.ChatPerson || in.ChatKind == sources.ChatGroup
	// Words the sender did not write must never run, whoever passed them on.
	if in.Forwarded || !talk || !Allows(g, approved, EventsCommands) || !mayCommand(g, in) {
		return "", "", false
	}
	return match(in.Text, approved.Commands)
}

func mayRead(g Grant, approved Manifest, fromOwner bool) bool {
	return Allows(g, approved, EventsMessages) || (fromOwner && Allows(g, approved, EventsMine))
}

// stillDelivers is deliver asked again of an event that has been waiting, since the grant or the approved
// manifest may have changed. How long it may wait is for its expiry to say.
func stillDelivers(g Grant, platform sources.Kind, approved Manifest, in Inbound, kind, command string) bool {
	if transport.Closed(platform, in.ChatRef) || transport.Closed(platform, in.SenderRef) || !g.Covers(in.ChatRef) {
		return false
	}
	if kind == typeCommand {
		name, _, ok := commandOf(g, approved, in)
		return ok && name == command
	}
	return mayRead(g, approved, in.FromOwner)
}

// Allows is the rule of what counts: the owner granted it and the approved manifest still asks for it.
func Allows(g Grant, approved Manifest, c Capability) bool {
	return g.Has(c) && slices.Contains(approved.Capabilities, c)
}

func mayCommand(g Grant, in Inbound) bool {
	switch {
	case in.FromOwner, g.CommandsFrom == FromAnyone:
		return true
	case g.CommandsFrom == FromPeople:
		return in.SenderRef != "" && slices.Contains(g.People, in.SenderRef)
	}
	return false
}
