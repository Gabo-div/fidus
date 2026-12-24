package integrations

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
	"github.com/Gabo-div/n8n-assistant/server/internal/transport"
)

const maxGrantChats = 200

// CommandsFrom is whose messages may run an integration's commands.
type CommandsFrom string

const (
	FromOwner  CommandsFrom = "owner"
	FromPeople CommandsFrom = "people"
	FromAnyone CommandsFrom = "anyone"
)

// reach orders them; an empty value ranks with the owner, the default.
var reach = map[CommandsFrom]int{FromOwner: 0, FromPeople: 1, FromAnyone: 2}

// GrantInput is what the owner chose for one integration on one source.
type GrantInput struct {
	SourceID     int64
	AllChats     bool
	Chats        []string
	Capabilities []Capability
	CommandsFrom CommandsFrom
	People       []string
	AskFirst     *bool // nil means true
}

// Grant is what one integration may do on one source.
type Grant struct {
	ID, IntegrationID, SourceID int64
	AllChats                    bool
	Chats                       []string
	Capabilities                []Capability
	CommandsFrom                CommandsFrom
	People                      []string
	AskFirst                    bool
}

func (g Grant) Covers(chatRef string) bool { return g.AllChats || slices.Contains(g.Chats, chatRef) }

// Has reports what the owner granted; the integration's approved manifest must ask for it too.
func (g Grant) Has(c Capability) bool { return slices.Contains(g.Capabilities, c) }

// GrantError is why a grant is refused, shown to the owner as written.
type GrantError struct{ Msg string }

func (e GrantError) Error() string { return e.Msg }

func deny(format string, args ...any) error {
	return GrantError{Msg: fmt.Sprintf(format, args...)}
}

// ClashError says another integration already answers a command where this one would.
type ClashError struct{ Command, Integration string }

func (e ClashError) Error() string {
	return fmt.Sprintf("%q already answers %q in one of these chats", e.Integration, e.Command)
}

// Widens reports whether next lets the integration do or reach anything old did not.
func Widens(old *Grant, next GrantInput) bool {
	if old == nil || next.SourceID != old.SourceID {
		return true
	}
	switch {
	case next.AllChats && !old.AllChats,
		!old.AllChats && slices.ContainsFunc(next.Chats, func(ref string) bool { return !old.Covers(ref) }),
		slices.ContainsFunc(next.Capabilities, func(c Capability) bool { return !old.Has(c) }),
		reach[next.CommandsFrom] > reach[old.CommandsFrom],
		// Naming people after "anyone" narrows it, however new the names are.
		old.CommandsFrom != FromAnyone && slices.ContainsFunc(next.People, func(ref string) bool { return !slices.Contains(old.People, ref) }),
		old.AskFirst && next.AskFirst != nil && !*next.AskFirst:
		return true
	}
	return false
}

// unique returns the values sorted and without repeats, never nil.
func unique[T ~string](values []T) []T {
	out := append([]T{}, values...)
	slices.Sort(out)
	return slices.Compact(out)
}

// normalize checks what needs neither the database nor the manifest.
func (in GrantInput) normalize() (Grant, error) {
	g := Grant{
		SourceID: in.SourceID, AllChats: in.AllChats, Chats: unique(in.Chats),
		Capabilities: unique(in.Capabilities), CommandsFrom: in.CommandsFrom, People: unique(in.People),
		AskFirst: in.AskFirst == nil || *in.AskFirst,
	}
	if g.CommandsFrom == "" {
		g.CommandsFrom = FromOwner
	}
	events := g.Has(EventsCommands) || g.Has(EventsMine) || g.Has(EventsMessages)
	_, known := reach[g.CommandsFrom]
	switch {
	case g.AllChats && len(g.Chats) > 0:
		return Grant{}, deny("Choose every chat or some of them, not both")
	case !g.AllChats && len(g.Chats) == 0:
		return Grant{}, deny("Choose at least one chat")
	case len(g.Chats) > maxGrantChats:
		return Grant{}, deny("Choose at most %d chats", maxGrantChats)
	case len(g.Capabilities) == 0:
		return Grant{}, deny("Choose at least one capability")
	case g.Has(SendMedia) && !g.Has(SendReply) && !g.Has(SendStart):
		return Grant{}, deny("%q needs %q or %q", SendMedia, SendReply, SendStart)
	case !events && (g.Has(SendReply) || g.Has(React) || g.Has(MediaRead)):
		return Grant{}, deny("%q, %q and %q need a capability that receives messages", SendReply, React, MediaRead)
	case !known:
		return Grant{}, deny("Unknown choice of who may use the commands %q", g.CommandsFrom)
	case g.CommandsFrom == FromPeople && len(g.People) == 0:
		return Grant{}, deny("Choose who else may use the commands")
	case g.CommandsFrom != FromPeople && len(g.People) > 0:
		return Grant{}, deny("People are only chosen when the commands are for them")
	}
	return g, nil
}

// checkSource makes sure the source can be granted and that it has the chats and people named.
func checkSource(ctx context.Context, tx *sql.Tx, g Grant) error {
	var kind sources.Kind
	err := tx.QueryRowContext(ctx, `SELECT kind FROM sources WHERE id = ?`, g.SourceID).Scan(&kind)
	if errors.Is(err, sql.ErrNoRows) {
		return deny("That account does not exist")
	}
	if err != nil {
		return err
	}
	switch kind {
	case sources.KindWhatsApp, sources.KindTelegram:
	case sources.KindTelegramBot:
		if err := checkBot(ctx, tx, g); err != nil {
			return err
		}
	default:
		return deny("Only WhatsApp and Telegram accounts can be granted")
	}
	chat := func(ref string) (sources.ChatKind, error) {
		if transport.Closed(kind, ref) {
			return "", deny("That chat cannot be given to an integration")
		}
		var of sources.ChatKind
		err := tx.QueryRowContext(ctx, `SELECT kind FROM source_chats WHERE source_id = ? AND ref = ?`, g.SourceID, ref).Scan(&of)
		if errors.Is(err, sql.ErrNoRows) {
			return "", deny("The account has no chat %q", ref)
		}
		return of, err
	}
	for _, ref := range g.Chats {
		if _, err := chat(ref); err != nil {
			return err
		}
	}
	for _, ref := range g.People {
		kind, err := chat(ref)
		if err != nil {
			return err
		}
		if kind != sources.ChatPerson {
			return deny("The chat %q is not a person", ref)
		}
	}
	return nil
}

// checkBot keeps a bot to its own integration and to the chats the owner names; Telegram gives a bot no history.
func checkBot(ctx context.Context, tx *sql.Tx, g Grant) error {
	var own bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM integration_bots WHERE source_id = ? AND integration_id = ?)`,
		g.SourceID, g.IntegrationID).Scan(&own); err != nil {
		return err
	}
	switch {
	case !own:
		return deny("That account does not exist")
	case g.AllChats:
		return deny("A bot cannot be given every chat: choose the chats")
	case g.Has(HistoryRead):
		return deny("A bot cannot read history")
	}
	return nil
}

// sharedGroups pairs each grant on a bot with those on linked Telegram accounts that cover one of its groups,
// which Telegram names alike to every account.
const sharedGroups = `WITH shared(bot, linked) AS (
	SELECT b.id, l.id FROM integration_grant_chats c
	JOIN integration_grants b ON b.id = c.grant_id
	JOIN sources bs ON bs.id = b.source_id AND bs.kind = 'telegram_bot'
	JOIN sources ls ON ls.kind = 'telegram'
	JOIN integration_grants l ON l.source_id = ls.id
	WHERE (c.chat_ref GLOB 'chat:*' OR c.chat_ref GLOB 'channel:*')
		AND (l.all_chats OR EXISTS (SELECT 1 FROM integration_grant_chats o WHERE o.grant_id = l.id AND o.chat_ref = c.chat_ref))
) `

// clash refuses, on the caller's transaction, a state where the commands of m, held by one of this
// integration's grants, are already another's in a shared chat, on the same account or in a group that a bot and
// a linked account are both in. A paused integration keeps its commands.
func clash(ctx context.Context, tx *sql.Tx, integrationID int64, m Manifest) error {
	rows, err := tx.QueryContext(ctx, sharedGroups+`
		SELECT o.name, o.manifest FROM integration_grants mine
		JOIN integration_grants theirs ON theirs.integration_id <> mine.integration_id
		JOIN integrations o ON o.id = theirs.integration_id
		WHERE mine.integration_id = ?1
			AND EXISTS (SELECT 1 FROM json_each(mine.capabilities) WHERE value = ?2)
			AND EXISTS (SELECT 1 FROM json_each(theirs.capabilities) WHERE value = ?2)
			AND (theirs.source_id = mine.source_id AND (mine.all_chats OR theirs.all_chats OR EXISTS (
					SELECT 1 FROM integration_grant_chats a JOIN integration_grant_chats b ON b.chat_ref = a.chat_ref
					WHERE a.grant_id = mine.id AND b.grant_id = theirs.id))
				OR (mine.id, theirs.id) IN (SELECT bot, linked FROM shared)
				OR (theirs.id, mine.id) IN (SELECT bot, linked FROM shared))
		ORDER BY o.name, o.id`, integrationID, EventsCommands)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var name, column string
		if err := rows.Scan(&name, &column); err != nil {
			return err
		}
		var theirs Manifest
		if err := json.Unmarshal([]byte(column), &theirs); err != nil {
			return err
		}
		for _, c := range m.Commands {
			if slices.ContainsFunc(theirs.Commands, func(t Command) bool { return t.Name == c.Name }) {
				return ClashError{Command: c.Name, Integration: name}
			}
		}
	}
	return rows.Err()
}

func replaceRefs(ctx context.Context, tx *sql.Tx, grantID int64, refs []string, remove, insert string) error {
	if _, err := tx.ExecContext(ctx, remove, grantID); err != nil {
		return err
	}
	for _, ref := range refs {
		if _, err := tx.ExecContext(ctx, insert, grantID, ref); err != nil {
			return err
		}
	}
	return nil
}

// SetGrant gives the integration this on the source, replacing what it had there.
func (s *Store) SetGrant(ctx context.Context, integrationID int64, in GrantInput, code Code) (Grant, error) {
	g, err := in.normalize()
	if err != nil {
		return Grant{}, err
	}
	err = s.change(ctx, integrationID, func(tx *sql.Tx, i Integration, at time.Time) (edit, error) {
		// Read here and not taken from the caller: what they last saw may be wider than what is there now.
		old, err := grantFor(ctx, tx, i.ID, g.SourceID)
		if err != nil {
			return edit{}, err
		}
		if g, err = putGrant(ctx, tx, i, g); err != nil {
			return edit{}, err
		}
		if code == NoCode && Widens(old, in) {
			return edit{}, ErrNeedsCode
		}
		if old != nil && narrows(*old, g) {
			if err := voidOn(ctx, tx, at, i.ID, g.SourceID); err != nil {
				return edit{}, err
			}
		}
		return granted(g), nil
	})
	if err != nil {
		return Grant{}, err
	}
	s.narrowed()
	return g, nil
}

// narrows reports whether next lacks anything old had: the reverse of Widens.
func narrows(old, next Grant) bool {
	return Widens(&next, GrantInput{SourceID: old.SourceID, AllChats: old.AllChats, Chats: old.Chats,
		Capabilities: old.Capabilities, CommandsFrom: old.CommandsFrom, People: old.People, AskFirst: &old.AskFirst})
}

// voidOn ends what a narrowed or removed grant takes with it: the sends held for that account, and every
// confirmation, which no account is named in.
func voidOn(ctx context.Context, tx *sql.Tx, at time.Time, integrationID, sourceID int64) error {
	return void(ctx, tx, at, "capability", `integration_id = ? AND (kind = 'confirmation'
		OR message_row IN (SELECT id FROM integration_messages WHERE source_id = ?))`, integrationID, sourceID)
}

func granted(g Grant) edit { return edit{action: "granted", sourceID: &g.SourceID} }

// grantFor is what the integration has on the source, or nil.
func grantFor(ctx context.Context, tx *sql.Tx, integrationID, sourceID int64) (*Grant, error) {
	g, err := scanGrant(tx.QueryRowContext(ctx,
		`SELECT `+grantColumns+` FROM integration_grants g WHERE g.integration_id = ? AND g.source_id = ?`, integrationID, sourceID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &g, nil
}

// putGrant writes a normalized grant on the caller's transaction, unless it is refused; the caller logs it.
func putGrant(ctx context.Context, tx *sql.Tx, i Integration, g Grant) (Grant, error) {
	g.IntegrationID = i.ID
	for _, c := range g.Capabilities {
		if !slices.Contains(i.Manifest.Capabilities, c) {
			return Grant{}, deny("The integration does not ask for %q", c)
		}
	}
	if err := checkSource(ctx, tx, g); err != nil {
		return Grant{}, err
	}
	capabilities, err := json.Marshal(g.Capabilities)
	if err != nil {
		return Grant{}, err
	}
	if err := tx.QueryRowContext(ctx, `
		INSERT INTO integration_grants (integration_id, source_id, all_chats, capabilities, commands_from, ask_first)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT (integration_id, source_id) DO UPDATE SET all_chats = excluded.all_chats,
			capabilities = excluded.capabilities, commands_from = excluded.commands_from, ask_first = excluded.ask_first
		RETURNING id`,
		i.ID, g.SourceID, g.AllChats, string(capabilities), g.CommandsFrom, g.AskFirst).Scan(&g.ID); err != nil {
		return Grant{}, err
	}
	if err := replaceRefs(ctx, tx, g.ID, g.Chats,
		`DELETE FROM integration_grant_chats WHERE grant_id = ?`,
		`INSERT INTO integration_grant_chats (grant_id, chat_ref) VALUES (?, ?)`); err != nil {
		return Grant{}, err
	}
	if err := replaceRefs(ctx, tx, g.ID, g.People,
		`DELETE FROM integration_grant_people WHERE grant_id = ?`,
		`INSERT INTO integration_grant_people (grant_id, sender_ref) VALUES (?, ?)`); err != nil {
		return Grant{}, err
	}
	if err := clash(ctx, tx, i.ID, i.Manifest); err != nil {
		return Grant{}, err
	}
	if err := twice(ctx, tx, g.ID); err != nil {
		return Grant{}, err
	}
	return g, nil
}

// twice refuses a grant that has its integration receive one group through both its bot and a linked account:
// their copies of a message cannot be matched in every kind of group. It names the account that is not this one.
func twice(ctx context.Context, tx *sql.Tx, grantID int64) error {
	var account string
	err := tx.QueryRowContext(ctx, sharedGroups+`
		SELECT s.name FROM shared p
		JOIN integration_grants b ON b.id = p.bot
		JOIN integration_grants l ON l.id = p.linked AND l.integration_id = b.integration_id
		JOIN sources s ON s.id = IIF(b.id = ?1, l.source_id, b.source_id)
		WHERE ?1 IN (b.id, l.id)
			AND EXISTS (SELECT 1 FROM json_each(b.capabilities) WHERE value IN (?2, ?3, ?4))
			AND EXISTS (SELECT 1 FROM json_each(l.capabilities) WHERE value IN (?2, ?3, ?4))
		ORDER BY s.name LIMIT 1`, grantID, EventsCommands, EventsMine, EventsMessages).Scan(&account)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return deny("It already gets one of these groups through %s. Choose one of the two.", account)
}

// RemoveGrant takes away everything the integration had on the source.
func (s *Store) RemoveGrant(ctx context.Context, integrationID, sourceID int64) error {
	err := s.change(ctx, integrationID, func(tx *sql.Tx, _ Integration, at time.Time) (edit, error) {
		var found bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM integration_grants WHERE integration_id = ? AND source_id = ?)`,
			integrationID, sourceID).Scan(&found); err != nil {
			return edit{}, err
		}
		if !found {
			return edit{}, ErrNotFound
		}
		if err := voidOn(ctx, tx, at, integrationID, sourceID); err != nil {
			return edit{}, err
		}
		return edit{action: "grant_removed", sourceID: &sourceID,
			query: `DELETE FROM integration_grants WHERE integration_id = ? AND source_id = ?`,
			args:  []any{integrationID, sourceID}}, nil
	})
	if err == nil {
		s.narrowed()
	}
	return err
}

// grantColumns reads a grant of integration_grants g whole, for scanGrant.
const grantColumns = `g.id, g.integration_id, g.source_id, g.all_chats, g.capabilities, g.commands_from, g.ask_first,
	(SELECT json_group_array(chat_ref ORDER BY chat_ref) FROM integration_grant_chats WHERE grant_id = g.id),
	(SELECT json_group_array(sender_ref ORDER BY sender_ref) FROM integration_grant_people WHERE grant_id = g.id)`

// scanGrant reads grantColumns, then whatever the query selects after them.
func scanGrant(row scanner, after ...any) (Grant, error) {
	var g Grant
	var granted, chats, people string
	if err := row.Scan(append([]any{&g.ID, &g.IntegrationID, &g.SourceID, &g.AllChats, &granted, &g.CommandsFrom, &g.AskFirst,
		&chats, &people}, after...)...); err != nil {
		return Grant{}, err
	}
	err := errors.Join(json.Unmarshal([]byte(granted), &g.Capabilities),
		json.Unmarshal([]byte(chats), &g.Chats), json.Unmarshal([]byte(people), &g.People))
	return g, err
}

// Grants lists what the integration has, by source. It is one query so that it sees one state.
func (s *Store) Grants(ctx context.Context, integrationID int64) ([]Grant, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+grantColumns+` FROM integration_grants g WHERE g.integration_id = ? ORDER BY g.source_id`, integrationID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Grant{}
	for rows.Next() {
		g, err := scanGrant(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}
