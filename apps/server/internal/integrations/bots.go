package integrations

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
)

// An integration may speak through a Telegram bot of its own. The bot is an account like a source, for grants,
// limits and the log, but no agent reads it. Its owner is the Telegram user id that pressed Start with a code.

// ErrBotTaken is a bot someone else reads: Telegram gives each update to one reader only.
var ErrBotTaken = errors.New("integrations: another integration or an output already uses this bot")

const (
	// startFor is how long a code of Start works.
	startFor   = time.Hour
	botRemoved = "the bot was removed"
	// maxStrangers is how many chats without a grant a bot's account lists; the newest stay.
	maxStrangers = 100
)

// Bot is an integration's bot account. Its token is never part of it.
type Bot struct {
	SourceID, IntegrationID int64
	Username                string // "@name", as Telegram gave it
	OwnerID                 int64  // 0 until the owner pressed Start
	OwnerName               string
	Status                  sources.Status
	LastError               string
}

// BotIdentity is who a token belongs to, as the Bot API says.
type BotIdentity struct {
	ID       int64
	Username string
}

// BotStart is the code to press Start with. It works once.
type BotStart struct {
	Code    string
	Expires time.Time
}

// ownerRef is the private chat of a Telegram user with a bot.
func ownerRef(userID int64) string { return "user:" + strconv.FormatInt(userID, 10) }

const botOf = `SELECT b.source_id, b.integration_id, s.account, b.owner_id, b.owner_name, s.status, s.last_error
	FROM integration_bots b JOIN sources s ON s.id = b.source_id WHERE b.integration_id = ?`

func scanBot(row scanner) (Bot, error) {
	var b Bot
	err := row.Scan(&b.SourceID, &b.IntegrationID, &b.Username, &b.OwnerID, &b.OwnerName, &b.Status, &b.LastError)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return b, err
}

// Bot returns the integration's bot account.
func (s *Store) Bot(ctx context.Context, integrationID int64) (Bot, error) {
	return scanBot(s.db.QueryRowContext(ctx, botOf, integrationID))
}

// SetBot gives the integration this bot, or a new token for it. seal keeps the token for the account it is given,
// and must not use the database. Another bot than before starts with no owner, chats, grants or waiting work.
// While the bot has no owner it also returns the code to press Start with, under the same authenticator code.
func (s *Store) SetBot(ctx context.Context, integrationID int64, who BotIdentity,
	seal func(sourceID int64) ([]byte, error), code Code) (Bot, BotStart, error) {
	var out Bot
	var start BotStart
	var switched bool
	err := s.change(ctx, integrationID, func(tx *sql.Tx, _ Integration, at time.Time) (edit, error) {
		account, name := strconv.FormatInt(who.ID, 10), "@"+strings.TrimPrefix(who.Username, "@")
		var taken bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM sources s JOIN integration_bots b ON b.source_id = s.id
			WHERE s.kind = ? AND s.account_id = ? AND b.integration_id <> ?)`,
			sources.KindTelegramBot, account, integrationID).Scan(&taken); err != nil {
			return edit{}, err
		}
		if taken {
			return edit{}, ErrBotTaken
		}
		if code == NoCode {
			return edit{}, ErrNeedsCode
		}
		var source int64
		var old string
		err := tx.QueryRowContext(ctx, `SELECT s.id, s.account_id FROM integration_bots b JOIN sources s ON s.id = b.source_id
			WHERE b.integration_id = ?`, integrationID).Scan(&source, &old)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			// No agent reads it, so it keeps no messages for one.
			if err := tx.QueryRowContext(ctx, `INSERT INTO sources (name, kind, enabled, account_id, archive_days, created_at, updated_at)
				VALUES (?, ?, 1, ?, 0, ?, ?) RETURNING id`, name, sources.KindTelegramBot, account, at.Unix(), at.Unix()).Scan(&source); err != nil {
				return edit{}, err
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO integration_bots (source_id, integration_id) VALUES (?, ?)`,
				source, integrationID); err != nil {
				return edit{}, err
			}
		case err != nil:
			return edit{}, err
		case old != account:
			switched = true
			if err := sources.ForgetAccount(ctx, tx, at, source, sources.AccountSwitched); err != nil {
				return edit{}, err
			}
			if err := sources.ClearBotOwner(ctx, tx, source); err != nil {
				return edit{}, err
			}
		}
		sealed, err := seal(source)
		if err != nil {
			return edit{}, err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE sources SET name = ?, account = ?, account_id = ?, credentials = ?, status = ?,
			last_error = '', updated_at = ? WHERE id = ?`,
			name, name, account, sealed, sources.StatusConnected, at.Unix(), source); err != nil {
			return edit{}, err
		}
		if out, err = scanBot(tx.QueryRowContext(ctx, botOf, integrationID)); err != nil {
			return edit{}, err
		}
		if out.OwnerID == 0 {
			if start, err = newStart(ctx, tx, at, source); err != nil {
				return edit{}, err
			}
		}
		return edit{action: "bot_set", sourceID: &source}, nil
	})
	if err != nil {
		return Bot{}, BotStart{}, err
	}
	if switched {
		s.accountStopped()
	}
	return out, start, nil
}

// RemoveBot takes the integration's bot away, with its token and all that hung from it. It needs no code.
func (s *Store) RemoveBot(ctx context.Context, integrationID int64) error {
	err := s.change(ctx, integrationID, func(tx *sql.Tx, _ Integration, at time.Time) (edit, error) {
		b, err := scanBot(tx.QueryRowContext(ctx, botOf, integrationID))
		if err != nil {
			return edit{}, err
		}
		// Before the row goes, so that what waited on it gets an end in the log.
		if err := sources.ForgetAccount(ctx, tx, at, b.SourceID, botRemoved); err != nil {
			return edit{}, err
		}
		return edit{action: "bot_removed", sourceID: &b.SourceID,
			query: `DELETE FROM sources WHERE id = ?`, args: []any{b.SourceID}}, nil
	})
	if err == nil {
		s.accountStopped()
	}
	return err
}

// BotStartCode makes another code to press Start with, which ends the one before. Whoever presses Start with it
// becomes "me" for the bot, so it takes an authenticator code.
func (s *Store) BotStartCode(ctx context.Context, integrationID int64, code Code) (BotStart, error) {
	var start BotStart
	err := s.change(ctx, integrationID, func(tx *sql.Tx, _ Integration, at time.Time) (edit, error) {
		b, err := scanBot(tx.QueryRowContext(ctx, botOf, integrationID))
		if err != nil {
			return edit{}, err
		}
		if code == NoCode {
			return edit{}, ErrNeedsCode
		}
		if start, err = newStart(ctx, tx, at, b.SourceID); err != nil {
			return edit{}, err
		}
		return edit{action: "bot_start_code", sourceID: &b.SourceID}, nil
	})
	if err != nil {
		return BotStart{}, err
	}
	return start, nil
}

// newStart stores the digest of a fresh start code for the bot of this account.
func newStart(ctx context.Context, tx *sql.Tx, at time.Time, sourceID int64) (BotStart, error) {
	raw := make([]byte, 24)
	if _, err := rand.Read(raw); err != nil {
		return BotStart{}, err
	}
	// The alphabet and length Telegram takes in a start link.
	start := BotStart{Code: base64.RawURLEncoding.EncodeToString(raw), Expires: time.Unix(at.Add(startFor).Unix(), 0).UTC()}
	_, err := tx.ExecContext(ctx, `UPDATE integration_bots SET start_hash = ?, start_expires = ? WHERE source_id = ?`,
		hashKey(start.Code), start.Expires.Unix(), sourceID)
	return start, err
}

// LinkBotOwner is what the transport calls for a private "/start <code>". False leaves everything as it was. A
// right code makes userID the owner and grants their private chat.
func (s *Store) LinkBotOwner(ctx context.Context, sourceID int64, code string, userID int64, name string) (bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var integrationID, owner int64
	var hash []byte
	var expires sql.NullInt64
	err = tx.QueryRowContext(ctx, `SELECT integration_id, owner_id, start_hash, start_expires FROM integration_bots WHERE source_id = ?`,
		sourceID).Scan(&integrationID, &owner, &hash, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	at := s.now()
	if userID <= 0 || at.Unix() >= expires.Int64 || subtle.ConstantTimeCompare(hashKey(code), hash) != 1 {
		return false, nil
	}
	i, err := scan(tx.QueryRowContext(ctx, `SELECT `+columns+` FROM integrations WHERE id = ?`, integrationID))
	if err != nil {
		return false, err
	}
	replaced := owner != 0 && owner != userID
	// What the former owner's private chat was granted, for the new one.
	var former *Grant
	if replaced {
		// Losing the former owner's chat narrows the grant, or ends it, as when the owner does that.
		g, err := grantFor(ctx, tx, i.ID, sourceID)
		if err != nil {
			return false, err
		}
		if g != nil && (g.Covers(ownerRef(owner)) || slices.Contains(g.People, ownerRef(owner))) {
			if err := voidOn(ctx, tx, at, i.ID, sourceID); err != nil {
				return false, err
			}
		}
		if g != nil && g.Covers(ownerRef(owner)) {
			former = withoutOwner(*g, ownerRef(owner))
		}
		if err := sources.ForgetBotOwner(ctx, tx, at, `source_id = ?`, sourceID); err != nil {
			return false, err
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE integration_bots SET owner_id = ?, owner_name = ?, start_hash = NULL,
		start_expires = NULL WHERE source_id = ?`, userID, name, sourceID); err != nil {
		return false, err
	}
	if _, err := record(ctx, tx, at, Entry{IntegrationID: &i.ID, IntegrationName: i.Name, SourceID: &sourceID,
		Action: "bot_linked", Result: resultOK}); err != nil {
		return false, err
	}
	// Someone who takes over gets the chat only if the former owner's was granted: nothing returns by itself.
	chat := sources.Chat{Ref: ownerRef(userID), Name: name, Kind: sources.ChatPerson}
	if err := sources.PutChat(ctx, tx, sourceID, chat); err != nil {
		return false, err
	}
	if !replaced || former != nil {
		if err := grantOwner(ctx, tx, at, i, sourceID, chat.Ref, former); err != nil {
			return false, err
		}
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	if replaced {
		s.narrowed()
	}
	return true, nil
}

// withoutOwner is g as it passes to someone else: with no chats, and without ref among the chosen people.
func withoutOwner(g Grant, ref string) *Grant {
	g.Chats = nil
	g.People = slices.DeleteFunc(slices.Clone(g.People), func(p string) bool { return p == ref })
	if g.CommandsFrom == FromPeople && len(g.People) == 0 {
		g.CommandsFrom = FromOwner
	}
	return &g
}

// grantOwner grants the owner's private chat. A grant that is there already keeps what the owner chose for it and
// gains the chat; with none, former is what to choose, or else what the integration asks. Either way only a grant
// SetGrant would take is written.
func grantOwner(ctx context.Context, tx *sql.Tx, at time.Time, i Integration, sourceID int64, ref string, former *Grant) error {
	old, err := grantFor(ctx, tx, i.ID, sourceID)
	if err != nil {
		return err
	}
	if old == nil {
		old = former
	}
	in := GrantInput{SourceID: sourceID, Chats: []string{ref}, Capabilities: i.Manifest.Capabilities}
	if old != nil {
		if old.Covers(ref) {
			return nil
		}
		in = GrantInput{SourceID: sourceID, Chats: append(old.Chats, ref), Capabilities: old.Capabilities,
			CommandsFrom: old.CommandsFrom, People: old.People, AskFirst: &old.AskFirst}
	}
	if in.Capabilities = botCapabilities(in.Capabilities, i.Manifest); len(in.Capabilities) == 0 {
		return nil
	}
	g, err := in.normalize()
	if err == nil {
		g, err = putGrant(ctx, tx, i, g)
	}
	// A grant that cannot be saved is left as it was; the owner is linked all the same. Every such refusal comes
	// before anything is written: the one that does not adds a group, which a private chat is not.
	var refused GrantError
	if errors.As(err, &refused) {
		return nil
	}
	if err != nil {
		return err
	}
	return apply(ctx, tx, at, i, granted(g))
}

// botCapabilities is what of want a bot's grant can hold: no history, only what the approved manifest asks, and
// nothing that lacks another capability it needs.
func botCapabilities(want []Capability, approved Manifest) []Capability {
	out := slices.DeleteFunc(slices.Clone(want), func(c Capability) bool {
		return c == HistoryRead || !slices.Contains(approved.Capabilities, c)
	})
	has := func(c Capability) bool { return slices.Contains(out, c) }
	if !has(EventsCommands) && !has(EventsMine) && !has(EventsMessages) {
		out = slices.DeleteFunc(out, func(c Capability) bool { return c == SendReply || c == React || c == MediaRead })
	}
	if !has(SendReply) && !has(SendStart) {
		out = slices.DeleteFunc(out, func(c Capability) bool { return c == SendMedia })
	}
	return out
}

// MeetBotChat lists a chat somebody wrote from among those the owner can grant, and says whether a grant covers
// it. Anyone can write to a bot, so of the chats without a grant only the newest are kept. No text comes here.
func (s *Store) MeetBotChat(ctx context.Context, sourceID int64, c sources.Chat) (granted bool, err error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var bot bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM integration_bots WHERE source_id = ?)`, sourceID).Scan(&bot); err != nil {
		return false, err
	}
	if !bot {
		return false, ErrNotFound
	}
	if err := sources.PutChat(ctx, tx, sourceID, c); err != nil {
		return false, err
	}
	// Never dropped: what a grant names, its people included, or it could not be saved again, and the owner's chat.
	if _, err := tx.ExecContext(ctx, `
		DELETE FROM source_chats WHERE source_id = ?1 AND ref IN (
			SELECT ref FROM source_chats WHERE source_id = ?1 AND ref NOT IN (
				SELECT c.chat_ref FROM integration_grant_chats c JOIN integration_grants g ON g.id = c.grant_id WHERE g.source_id = ?1
				UNION SELECT p.sender_ref FROM integration_grant_people p JOIN integration_grants g ON g.id = p.grant_id WHERE g.source_id = ?1
				UNION SELECT 'user:' || owner_id FROM integration_bots WHERE source_id = ?1)
			ORDER BY last_message_at DESC, ref LIMIT -1 OFFSET ?2)`, sourceID, maxStrangers); err != nil {
		return false, err
	}
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM integration_grant_chats c
		JOIN integration_grants g ON g.id = c.grant_id WHERE g.source_id = ? AND c.chat_ref = ?)`, sourceID, c.Ref).Scan(&granted); err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	return granted, nil
}

// BotHearsOwner says whether what the owner of the bot on this account writes reaches its integration.
func (s *Store) BotHearsOwner(ctx context.Context, sourceID int64) (bool, error) {
	var column string
	var owner int64
	g, err := scanGrant(s.db.QueryRowContext(ctx, `SELECT `+grantColumns+`, i.manifest, b.owner_id
		FROM integration_bots b
		JOIN integrations i ON i.id = b.integration_id
		JOIN integration_grants g ON g.integration_id = i.id AND g.source_id = b.source_id
		WHERE b.source_id = ?`, sourceID), &column, &owner)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var approved Manifest
	if err := json.Unmarshal([]byte(column), &approved); err != nil {
		return false, err
	}
	return g.Covers(ownerRef(owner)) && (Allows(g, approved, EventsCommands) || mayRead(g, approved, true)), nil
}

// BotOwner is the Telegram user id of the owner of the bot on this account, or 0 before anyone pressed Start.
func (s *Store) BotOwner(ctx context.Context, sourceID int64) (int64, error) {
	var owner int64
	err := s.db.QueryRowContext(ctx, `SELECT owner_id FROM integration_bots WHERE source_id = ?`, sourceID).Scan(&owner)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return owner, err
}

// botOwnersChat says whether a chat of a bot account is its owner's private one.
func botOwnersChat(ctx context.Context, tx *sql.Tx, sourceID int64, chatRef string) (bool, error) {
	var theirs bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM integration_bots
		WHERE source_id = ? AND owner_id <> 0 AND 'user:' || owner_id = ?)`, sourceID, chatRef).Scan(&theirs)
	return theirs, err
}
