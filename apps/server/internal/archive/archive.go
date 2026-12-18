// Package archive keeps the messages each source read, sealed per source, for as many days as the owner chose, so
// the source's agent can search them in a chat. What it keeps is untrusted text, like any message.
package archive

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/secretbox"
)

const (
	defaultLimit = 20
	maxLimit     = 50
	// maxScanned bounds the messages one search opens; they are sealed, so the words are matched after opening them.
	maxScanned = 5000
	day        = 24 * time.Hour
)

// Entry is one message as a source read it, with what points back to the original.
type Entry struct {
	ExternalID string
	ChatRef    string
	ChatName   string
	Author     string
	Subject    string
	Body       string
	Link       string
	SentAt     time.Time
	FromOwner  bool
}

// Found is a kept message that matched a search.
type Found struct {
	Entry
	ID       int64
	SourceID int64
}

// Scope is one source to search and the days it keeps.
type Scope struct {
	SourceID int64
	Days     int
}

type Query struct {
	// Words must all appear in the author, chat, subject or text, in any case.
	Words string
	// Chat narrows to chats whose name contains it.
	Chat string
	// Days narrows to the last days; zero means all that is kept.
	Days  int
	Limit int
}

type Store struct {
	db  *sql.DB
	box *secretbox.Box
	now func() time.Time
}

func New(db *sql.DB, box *secretbox.Box, now func() time.Time) *Store {
	return &Store{db: db, box: box, now: now}
}

func sealContext(sourceID int64) string {
	return "source:" + strconv.FormatInt(sourceID, 10) + ":message"
}

type sealed struct {
	ChatRef   string `json:"chat_ref"`
	ChatName  string `json:"chat_name"`
	Author    string `json:"author"`
	Subject   string `json:"subject,omitempty"`
	Body      string `json:"body"`
	Link      string `json:"link,omitempty"`
	FromOwner bool   `json:"from_owner,omitempty"`
}

// Add keeps what a source read for its days, once per message, and lets go of what is older; zero days keeps nothing.
func (s *Store) Add(ctx context.Context, sourceID int64, days int, entries []Entry) error {
	if err := s.prune(ctx, sourceID, days); err != nil {
		return err
	}
	if days <= 0 || len(entries) == 0 {
		return nil
	}
	cutoff := s.now().Add(-time.Duration(days) * day)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := s.now().Unix()
	for _, e := range entries {
		if e.ExternalID == "" || e.SentAt.Before(cutoff) {
			continue
		}
		raw, err := json.Marshal(sealed{ChatRef: e.ChatRef, ChatName: e.ChatName, Author: e.Author, Subject: e.Subject, Body: e.Body, Link: e.Link, FromOwner: e.FromOwner})
		if err != nil {
			return err
		}
		blob, err := s.box.Seal(raw, sealContext(sourceID))
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO archived_messages (source_id, external_id, sent_at, sealed, created_at) VALUES (?, ?, ?, ?, ?)
			ON CONFLICT (source_id, external_id) DO NOTHING`, sourceID, e.ExternalID, e.SentAt.Unix(), blob, now); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) prune(ctx context.Context, sourceID int64, days int) error {
	cutoff := s.now().Add(-time.Duration(max(days, 0)) * day).Unix()
	if days <= 0 {
		cutoff = s.now().Add(day).Unix()
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM archived_messages WHERE source_id = ? AND sent_at < ?`, sourceID, cutoff)
	return err
}

// Count is how many messages the sources keep.
func (s *Store) Count(ctx context.Context, sourceIDs []int64) (int, error) {
	if len(sourceIDs) == 0 {
		return 0, nil
	}
	args := make([]any, len(sourceIDs))
	for i, id := range sourceIDs {
		args[i] = id
	}
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM archived_messages WHERE source_id IN (?`+strings.Repeat(", ?", len(sourceIDs)-1)+`)`, args...).Scan(&n)
	return n, err
}

func matches(e Entry, words []string, chat string) bool {
	if chat != "" && !strings.Contains(strings.ToLower(e.ChatName), chat) {
		return false
	}
	hay := strings.ToLower(e.Author + "\n" + e.ChatName + "\n" + e.Subject + "\n" + e.Body)
	for _, w := range words {
		if !strings.Contains(hay, w) {
			return false
		}
	}
	return true
}

// Search finds the newest kept messages of these sources that match, within each source's own days, and lets go of
// what a source no longer keeps.
func (s *Store) Search(ctx context.Context, scopes []Scope, q Query) ([]Found, error) {
	limit := q.Limit
	if limit <= 0 {
		limit = defaultLimit
	}
	limit = min(limit, maxLimit)
	words := strings.Fields(strings.ToLower(q.Words))
	chat := strings.ToLower(strings.TrimSpace(q.Chat))
	var out []Found
	for _, sc := range scopes {
		if err := s.prune(ctx, sc.SourceID, sc.Days); err != nil {
			return nil, err
		}
	}
	var all []Found
	for _, sc := range scopes {
		days := sc.Days
		if q.Days > 0 && q.Days < days {
			days = q.Days
		}
		found, err := s.open(ctx, sc.SourceID, s.now().Add(-time.Duration(days)*day))
		if err != nil {
			return nil, err
		}
		all = append(all, found...)
	}
	sort.SliceStable(all, func(i, j int) bool {
		if !all[i].SentAt.Equal(all[j].SentAt) {
			return all[i].SentAt.After(all[j].SentAt)
		}
		return all[i].ID > all[j].ID
	})
	for _, f := range all {
		if len(out) == limit {
			break
		}
		if matches(f.Entry, words, chat) {
			out = append(out, f)
		}
	}
	return out, nil
}

// Get opens the kept messages with these ids, only from the given sources and within the days each keeps.
func (s *Store) Get(ctx context.Context, scopes []Scope, ids []int64) ([]Found, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	list, err := json.Marshal(ids)
	if err != nil {
		return nil, err
	}
	var out []Found
	for _, sc := range scopes {
		rows, err := s.db.QueryContext(ctx, `SELECT id, external_id, sent_at, sealed FROM archived_messages
			WHERE source_id = ? AND sent_at >= ? AND id IN (SELECT value FROM json_each(?))`,
			sc.SourceID, s.now().Add(-time.Duration(sc.Days)*day).Unix(), string(list))
		if err != nil {
			return nil, err
		}
		found, err := s.scan(rows, sc.SourceID)
		if err != nil {
			return nil, err
		}
		out = append(out, found...)
	}
	return out, nil
}

// open reads one source's newest kept messages since a time.
func (s *Store) open(ctx context.Context, sourceID int64, since time.Time) ([]Found, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, external_id, sent_at, sealed FROM archived_messages
		WHERE source_id = ? AND sent_at >= ? ORDER BY sent_at DESC, id DESC LIMIT ?`, sourceID, since.Unix(), maxScanned)
	if err != nil {
		return nil, err
	}
	return s.scan(rows, sourceID)
}

func (s *Store) scan(rows *sql.Rows, sourceID int64) ([]Found, error) {
	defer rows.Close()
	var out []Found
	for rows.Next() {
		f := Found{SourceID: sourceID}
		var at int64
		var blob []byte
		if err := rows.Scan(&f.ID, &f.ExternalID, &at, &blob); err != nil {
			return nil, err
		}
		raw, err := s.box.Open(blob, sealContext(sourceID))
		if err != nil {
			return nil, fmt.Errorf("archive: a kept message cannot be opened: %w", err)
		}
		var m sealed
		if err := json.Unmarshal(raw, &m); err != nil {
			return nil, err
		}
		f.ChatRef, f.ChatName, f.Author, f.Subject, f.Body, f.Link, f.FromOwner = m.ChatRef, m.ChatName, m.Author, m.Subject, m.Body, m.Link, m.FromOwner
		f.SentAt = time.Unix(at, 0).UTC()
		out = append(out, f)
	}
	return out, rows.Err()
}
