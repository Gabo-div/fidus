package sources

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"sync"
	"time"
)

var (
	ErrNotFound        = errors.New("sources: not found")
	ErrNoProvider      = errors.New("sources: an enabled source needs a provider")
	ErrUnknownProvider = errors.New("sources: unknown provider")
	ErrUnknownChat     = errors.New("sources: unknown chat")
	ErrAccountInUse    = errors.New("sources: account already connected to another source")
	ErrBadInterval     = errors.New("sources: sync interval must be 1 to 1440 minutes")
)

type New struct {
	Name       string
	Kind       Kind
	Enabled    bool
	ProviderID *int64
	// SyncMinutes is how often the source is read; nil uses the server default.
	SyncMinutes *int
	// Instructions are the owner's own notes for this source's agent, such as a writing style or a priority.
	Instructions string
}

type Patch struct {
	Name          *string
	Enabled       *bool
	ProviderID    *int64
	ClearProvider bool
	SyncMinutes   *int
	// ClearSyncMinutes goes back to the server default.
	ClearSyncMinutes bool
	Instructions     *string
	ArchiveDays      *int
}

// DefaultArchiveDays is how long a new source keeps what it reads for the chat.
const DefaultArchiveDays = 30

var ErrBadArchive = errors.New("sources: keep messages between 0 and 365 days")

type Store struct {
	db  *sql.DB
	now func() time.Time

	mu       sync.Mutex
	watchers map[*func()]struct{}
}

func NewStore(db *sql.DB, now func() time.Time) *Store {
	return &Store{db: db, now: now}
}

const columns = `id, name, kind, enabled, provider_id, sync_minutes, archive_days, instructions, filter_mode, status, last_read_at, account, last_error,
	(SELECT COUNT(*) FROM source_chats c WHERE c.source_id = sources.id AND c.selected = 1), created_at, updated_at`

// shown leaves out the bot accounts, which the owner sees only with their integration. What takes a source by its
// id on behalf of a live connection or of integrations does reach them.
const shown = `kind <> '` + string(KindTelegramBot) + `'`

type scanner interface{ Scan(...any) error }

func scan(row scanner) (Source, error) {
	var s Source
	var provider, lastRead, every sql.NullInt64
	var created, updated int64
	err := row.Scan(&s.ID, &s.Name, &s.Kind, &s.Enabled, &provider, &every, &s.ArchiveDays, &s.Instructions, &s.FilterMode, &s.Status, &lastRead, &s.Account, &s.LastError, &s.SelectedChats, &created, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return Source{}, ErrNotFound
	}
	if err != nil {
		return Source{}, err
	}
	if provider.Valid {
		s.ProviderID = &provider.Int64
	}
	if every.Valid {
		m := int(every.Int64)
		s.SyncMinutes = &m
	}
	if lastRead.Valid {
		t := time.Unix(lastRead.Int64, 0).UTC()
		s.LastReadAt = &t
	}
	s.CreatedAt = time.Unix(created, 0).UTC()
	s.UpdatedAt = time.Unix(updated, 0).UTC()
	return s, nil
}

func (s *Store) check(ctx context.Context, enabled bool, provider *int64) error {
	if provider == nil {
		if enabled {
			return ErrNoProvider
		}
		return nil
	}
	var exists bool
	if err := s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM ai_providers WHERE id = ?)`, *provider).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		return ErrUnknownProvider
	}
	return nil
}

func (s *Store) Get(ctx context.Context, id int64) (Source, error) {
	return scan(s.db.QueryRowContext(ctx, `SELECT `+columns+` FROM sources WHERE id = ? AND `+shown, id))
}

// Account is Get for what takes a source by its id on behalf of integrations: it finds a bot account too.
func (s *Store) Account(ctx context.Context, id int64) (Source, error) {
	return scan(s.db.QueryRowContext(ctx, `SELECT `+columns+` FROM sources WHERE id = ?`, id))
}

func (s *Store) List(ctx context.Context) ([]Source, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+columns+` FROM sources WHERE `+shown+` ORDER BY name, id`)
	return list(rows, err)
}

// Bots lists the bot accounts of integrations, which List and Get leave out.
func (s *Store) Bots(ctx context.Context) ([]Source, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+columns+` FROM sources WHERE kind = ? ORDER BY id`, KindTelegramBot)
	return list(rows, err)
}

func list(rows *sql.Rows, err error) ([]Source, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Source{}
	for rows.Next() {
		src, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, src)
	}
	return out, rows.Err()
}

func (s *Store) Create(ctx context.Context, n New) (Source, error) {
	if err := s.check(ctx, n.Enabled, n.ProviderID); err != nil {
		return Source{}, err
	}
	if !validInterval(n.SyncMinutes) {
		return Source{}, ErrBadInterval
	}
	now := s.now().Unix()
	var id int64
	if err := s.db.QueryRowContext(ctx, `
		INSERT INTO sources (name, kind, enabled, provider_id, sync_minutes, instructions, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		RETURNING id`, n.Name, n.Kind, n.Enabled, n.ProviderID, n.SyncMinutes, n.Instructions, now, now).Scan(&id); err != nil {
		return Source{}, err
	}
	return s.Get(ctx, id)
}

func (s *Store) Update(ctx context.Context, id int64, p Patch) (Source, error) {
	current, err := s.Get(ctx, id)
	if err != nil {
		return Source{}, err
	}
	if p.Name != nil {
		current.Name = *p.Name
	}
	if p.Enabled != nil {
		current.Enabled = *p.Enabled
	}
	if p.ProviderID != nil {
		current.ProviderID = p.ProviderID
	}
	if p.ClearProvider {
		current.ProviderID = nil
	}
	if p.SyncMinutes != nil {
		current.SyncMinutes = p.SyncMinutes
	}
	if p.ClearSyncMinutes {
		current.SyncMinutes = nil
	}
	if p.Instructions != nil {
		current.Instructions = *p.Instructions
	}
	if p.ArchiveDays != nil {
		if *p.ArchiveDays < 0 || *p.ArchiveDays > 365 {
			return Source{}, ErrBadArchive
		}
		current.ArchiveDays = *p.ArchiveDays
	}
	if err := s.check(ctx, current.Enabled, current.ProviderID); err != nil {
		return Source{}, err
	}
	if !validInterval(current.SyncMinutes) {
		return Source{}, ErrBadInterval
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Source{}, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `
		UPDATE sources SET name = ?, enabled = ?, provider_id = ?, sync_minutes = ?, archive_days = ?, instructions = ?, updated_at = ? WHERE id = ?`,
		current.Name, current.Enabled, current.ProviderID, current.SyncMinutes, current.ArchiveDays, current.Instructions, s.now().Unix(), id); err != nil {
		return Source{}, err
	}
	// Nothing drains the buffer of a source that is off, so what live connections kept for it goes.
	if !current.Enabled {
		if _, err := tx.ExecContext(ctx, `DELETE FROM inbox WHERE source_id = ?`, id); err != nil {
			return Source{}, err
		}
		if err := s.dropStopped(ctx, tx, id); err != nil {
			return Source{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return Source{}, err
	}
	if !current.Enabled {
		s.Stopped()
	}
	return s.Get(ctx, id)
}

// Enabled reports whether the source is on, so live connections skip buffering and downloads for one that is off.
func (s *Store) Enabled(ctx context.Context, id int64) (bool, error) {
	var on bool
	err := s.db.QueryRowContext(ctx, `SELECT enabled FROM sources WHERE id = ? AND `+shown, id).Scan(&on)
	if errors.Is(err, sql.ErrNoRows) {
		return false, ErrNotFound
	}
	return on, err
}

func validInterval(m *int) bool {
	return m == nil || (*m >= 1 && *m <= 1440)
}

// Delete removes a source. Its tasks and facts stay, marked with its agent so they do not pass for hand-made.
func (s *Store) Delete(ctx context.Context, id int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// A bot goes with its integration, never from here.
	var there bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM sources WHERE id = ? AND `+shown+`)`, id).Scan(&there); err != nil {
		return err
	}
	if !there {
		return ErrNotFound
	}
	for _, q := range []string{
		`UPDATE tasks SET agent_id = COALESCE((SELECT provider_id FROM sources WHERE id = ?), 0) WHERE source_id = ?`,
		`UPDATE memory_facts SET agent_id = COALESCE((SELECT provider_id FROM sources WHERE id = ?), 0) WHERE source_id = ?`,
	} {
		if _, err := tx.ExecContext(ctx, q, id, id); err != nil {
			return err
		}
	}
	if err := logGrantsRemoved(ctx, tx, s.now(), id, "the source was deleted"); err != nil {
		return err
	}
	if err := dropRemoved(ctx, tx, s.now(), id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM sources WHERE id = ?`, id); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.Stopped()
	return nil
}

// AccountSwitched is the reason logged for what an integration loses when another account takes a source.
const AccountSwitched = "another account was connected"

func (s *Store) Chats(ctx context.Context, id int64) ([]Chat, error) {
	var there bool
	if err := s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM sources WHERE id = ?)`, id).Scan(&there); err != nil {
		return nil, err
	}
	if !there {
		return nil, ErrNotFound
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT ref, name, kind, selected, last_message_at FROM source_chats
		WHERE source_id = ? ORDER BY last_message_at IS NULL, last_message_at DESC, name`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Chat{}
	for rows.Next() {
		var c Chat
		var last sql.NullInt64
		if err := rows.Scan(&c.Ref, &c.Name, &c.Kind, &c.Selected, &last); err != nil {
			return nil, err
		}
		if last.Valid {
			t := time.Unix(last.Int64, 0).UTC()
			c.LastMessageAt = &t
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// UpsertChats records the conversations a connector sees, keeping the owner's selection. An empty name means the
// connector could not name the chat: it keeps the stored name, and a new chat shows its ref.
func (s *Store) UpsertChats(ctx context.Context, id int64, chats []Chat) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, c := range chats {
		if err := PutChat(ctx, tx, id, c); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// PutChat is UpsertChats for one chat, on the caller's transaction.
func PutChat(ctx context.Context, tx *sql.Tx, id int64, c Chat) error {
	var last any
	if c.LastMessageAt != nil {
		last = c.LastMessageAt.Unix()
	}
	_, err := tx.ExecContext(ctx, `
		INSERT INTO source_chats (source_id, ref, name, kind, last_message_at) VALUES (?, ?, COALESCE(NULLIF(?, ''), ?), ?, ?)
		ON CONFLICT (source_id, ref) DO UPDATE SET name = CASE WHEN ? = '' THEN source_chats.name ELSE excluded.name END,
			kind = excluded.kind, last_message_at = COALESCE(excluded.last_message_at, source_chats.last_message_at)`,
		id, c.Ref, c.Name, c.Ref, c.Kind, last, c.Name)
	return err
}

// SetFilter replaces the mode and the chat list in one transaction; every ref must be a known chat.
func (s *Store) SetFilter(ctx context.Context, id int64, mode FilterMode, refs []string) (Source, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Source{}, err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `UPDATE sources SET filter_mode = ?, updated_at = ? WHERE id = ? AND `+shown, mode, s.now().Unix(), id)
	if err != nil {
		return Source{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return Source{}, ErrNotFound
	}
	if _, err := tx.ExecContext(ctx, `UPDATE source_chats SET selected = 0 WHERE source_id = ?`, id); err != nil {
		return Source{}, err
	}
	for _, ref := range refs {
		res, err := tx.ExecContext(ctx, `UPDATE source_chats SET selected = 1 WHERE source_id = ? AND ref = ?`, id, ref)
		if err != nil {
			return Source{}, err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return Source{}, ErrUnknownChat
		}
	}
	if err := tx.Commit(); err != nil {
		return Source{}, err
	}
	return s.Get(ctx, id)
}

// MarkRead records when a connector last delivered messages for the source.
func (s *Store) MarkRead(ctx context.Context, id int64, at time.Time) error {
	_, err := s.db.ExecContext(ctx, `UPDATE sources SET last_read_at = ? WHERE id = ?`, at.Unix(), id)
	return err
}

// Identity is the stable id of the connected account, "" when there is none.
func (s *Store) Identity(ctx context.Context, id int64) (string, error) {
	var identity string
	err := s.db.QueryRowContext(ctx, `SELECT account_id FROM sources WHERE id = ?`, id).Scan(&identity)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return identity, err
}

// Connect stores the connected account and its sealed credentials; one account can back only one source of a kind.
func (s *Store) Connect(ctx context.Context, id int64, account string, sealed []byte) (Source, error) {
	return s.ConnectIdentity(ctx, id, "", account, sealed)
}

// ConnectIdentity is Connect for a connector that knows a stable id for the account besides its display name,
// so a renamed account keeps its chats and the owner's choices.
func (s *Store) ConnectIdentity(ctx context.Context, id int64, identity, account string, sealed []byte) (Source, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Source{}, err
	}
	defer tx.Rollback()
	var kind Kind
	var current, currentID, previous, previousID string
	if err := tx.QueryRowContext(ctx, `SELECT kind, account, account_id, previous_account, previous_account_id FROM sources WHERE id = ?`, id).
		Scan(&kind, &current, &currentID, &previous, &previousID); errors.Is(err, sql.ErrNoRows) {
		return Source{}, ErrNotFound
	} else if err != nil {
		return Source{}, err
	}
	var taken bool
	// With a stable identity only the identity counts: two places can show the same person under the same name.
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM sources WHERE kind = ? AND id != ? AND account != ''
		AND ((? = '' AND lower(account) = lower(?)) OR (account_id = ? AND account_id != '')))`,
		kind, id, identity, account, identity).Scan(&taken); err != nil {
		return Source{}, err
	}
	if taken {
		return Source{}, ErrAccountInUse
	}
	known, knownID := current, currentID
	if known == "" {
		known, knownID = previous, previousID
	}
	same := strings.EqualFold(known, account)
	if knownID != "" && identity != "" {
		same = knownID == identity
	}
	// Chats and the owner's choices belong to the account that listed them; another account starts clean,
	// and what integrations were granted on the old one goes with it.
	// An empty block list would read every chat, so it reads none until the owner picks them again.
	switched := known != "" && !same
	if switched {
		if err := ForgetAccount(ctx, tx, s.now(), id, AccountSwitched); err != nil {
			return Source{}, err
		}
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE sources SET status = ?, account = ?, account_id = ?, previous_account = '', previous_account_id = '', credentials = ?,
			last_error = '', updated_at = ? WHERE id = ?`,
		StatusConnected, account, identity, sealed, s.now().Unix(), id); err != nil {
		return Source{}, err
	}
	if err := tx.Commit(); err != nil {
		return Source{}, err
	}
	if switched {
		s.Stopped()
	}
	return s.Get(ctx, id)
}

func (s *Store) Disconnect(ctx context.Context, id int64) (Source, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Source{}, err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `
		UPDATE sources SET status = ?, previous_account = CASE WHEN account != '' THEN account ELSE previous_account END,
			previous_account_id = CASE WHEN account != '' THEN account_id ELSE previous_account_id END,
			account = '', account_id = '', credentials = NULL, cursor = '', last_error = '', updated_at = ? WHERE id = ?`,
		StatusDisconnected, s.now().Unix(), id)
	if err != nil {
		return Source{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return Source{}, ErrNotFound
	}
	if err := s.dropStopped(ctx, tx, id); err != nil {
		return Source{}, err
	}
	if err := tx.Commit(); err != nil {
		return Source{}, err
	}
	s.Stopped()
	return s.Get(ctx, id)
}

// dropEvents forgets what integrations had not yet fetched of a source that is stopping, on the caller's transaction.
// The states are those of integrations' waiting, which cannot be imported from here.
func dropEvents(ctx context.Context, tx *sql.Tx, id int64) error {
	_, err := tx.ExecContext(ctx, `UPDATE integration_events SET state = 'dropped', payload = NULL
		WHERE source_id = ? AND state IN ('queued', 'handed')`, id)
	return err
}

// SetCredentials replaces sealed credentials, for tokens a connector refreshed.
func (s *Store) SetCredentials(ctx context.Context, id int64, sealed []byte) error {
	_, err := s.db.ExecContext(ctx, `UPDATE sources SET credentials = ? WHERE id = ?`, sealed, id)
	return err
}

// SwapCredentials replaces the sealed credentials only while they are still old, so a disconnect or a reconnect
// that happened during a sync wins over the token that sync refreshed.
func (s *Store) SwapCredentials(ctx context.Context, id int64, old, fresh []byte) (bool, error) {
	return s.ifCurrent(ctx, `UPDATE sources SET credentials = ? WHERE id = ? AND status != ? AND credentials IS ?`,
		fresh, id, StatusDisconnected, old)
}

// AdvanceCursor moves the cursor only while the credentials are still the ones the sync read with.
func (s *Store) AdvanceCursor(ctx context.Context, id int64, current []byte, cursor string) (bool, error) {
	return s.ifCurrent(ctx, `UPDATE sources SET cursor = ? WHERE id = ? AND status != ? AND credentials IS ?`,
		cursor, id, StatusDisconnected, current)
}

// FailCurrent is Fail only while the credentials are still the ones that did not work, so that a connection which
// outlives them does not mark the new ones broken.
func (s *Store) FailCurrent(ctx context.Context, id int64, current []byte, reason string) (bool, error) {
	return s.ifCurrent(ctx, `UPDATE sources SET status = ?, last_error = ? WHERE id = ? AND status != ? AND credentials IS ?`,
		StatusError, reason, id, StatusDisconnected, current)
}

func (s *Store) ifCurrent(ctx context.Context, query string, args ...any) (bool, error) {
	res, err := s.db.ExecContext(ctx, query, args...)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

func (s *Store) Credentials(ctx context.Context, id int64) ([]byte, error) {
	var sealed []byte
	err := s.db.QueryRowContext(ctx, `SELECT credentials FROM sources WHERE id = ?`, id).Scan(&sealed)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return sealed, err
}

func (s *Store) Cursor(ctx context.Context, id int64) (string, error) {
	var c string
	err := s.db.QueryRowContext(ctx, `SELECT cursor FROM sources WHERE id = ?`, id).Scan(&c)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return c, err
}

func (s *Store) SetCursor(ctx context.Context, id int64, cursor string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE sources SET cursor = ? WHERE id = ?`, cursor, id)
	return err
}

// Fail marks a connection as broken with a reason the owner can read; credentials are kept so a retry can recover.
func (s *Store) Fail(ctx context.Context, id int64, reason string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE sources SET status = ?, last_error = ? WHERE id = ?`, StatusError, reason, id)
	return err
}

// Recover clears an error after a successful read.
func (s *Store) Recover(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE sources SET status = ?, last_error = '' WHERE id = ? AND status = ?`, StatusConnected, id, StatusError)
	return err
}

// Passes applies a source's chat filter to one chat.
func Passes(mode FilterMode, selected bool) bool {
	switch mode {
	case FilterAllow:
		return selected
	case FilterBlock:
		return !selected
	}
	return true
}

// Reads reports whether the filter lets a chat through, so connectors only download media that will be read.
func (s *Store) Reads(ctx context.Context, id int64, ref string) (bool, error) {
	var mode FilterMode
	var selected bool
	err := s.db.QueryRowContext(ctx, `
		SELECT s.filter_mode, COALESCE(c.selected, 0) FROM sources s
		LEFT JOIN source_chats c ON c.source_id = s.id AND c.ref = ? WHERE s.id = ?`, ref, id).Scan(&mode, &selected)
	if errors.Is(err, sql.ErrNoRows) {
		return false, ErrNotFound
	}
	if err != nil {
		return false, err
	}
	return Passes(mode, selected), nil
}

// TouchChat records one chat's latest activity, adding it if a connector had not listed it.
func (s *Store) TouchChat(ctx context.Context, id int64, c Chat) error {
	return s.UpsertChats(ctx, id, []Chat{c})
}

// HasChat reports whether a connector listed this chat for the source.
func (s *Store) HasChat(ctx context.Context, id int64, ref string) (bool, error) {
	var ok bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM source_chats WHERE source_id = ? AND ref = ?
		AND source_id IN (SELECT id FROM sources WHERE `+shown+`))`, id, ref).Scan(&ok)
	return ok, err
}

// AllowChat lets one chat be read: it is selected in allow mode and unselected in block mode.
func (s *Store) AllowChat(ctx context.Context, id int64, ref string) error {
	src, err := s.Get(ctx, id)
	if err != nil {
		return err
	}
	selected := src.FilterMode == FilterAllow
	res, err := s.db.ExecContext(ctx, `UPDATE source_chats SET selected = ? WHERE source_id = ? AND ref = ?`, selected, id, ref)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrUnknownChat
	}
	return nil
}

// ClearError marks the source connected again only if its error is reason, so a connector clears its own
// failures without hiding one the syncer recorded.
func (s *Store) ClearError(ctx context.Context, id int64, reason string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE sources SET status = ?, last_error = '' WHERE id = ? AND status = ? AND last_error = ?`,
		StatusConnected, id, StatusError, reason)
	return err
}
