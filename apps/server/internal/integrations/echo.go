package integrations

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
	"github.com/Gabo-div/n8n-assistant/server/internal/transport"
)

// What an integration sends goes through the owner's account, so it can come back looking like the owner wrote
// it, on that account or on another linked one. This is how it is known again.

const (
	// echoWait is how long a message of the owner waits for a send in flight; Publish itself has 5 s.
	echoWait = 3 * time.Second
	// echoFor is how long after a send is settled its text still tells it.
	echoFor = 10 * time.Minute
)

type echo int

const (
	notEcho echo = iota
	// ours is a send of Fidus coming back: nobody receives it, ingest included.
	ours
	// perhapsOurs may be a send whose result is not known: ingest reads it, no integration receives it.
	perhapsOurs
)

// content is what is kept sealed of a message until it can no longer be told by it.
type content struct {
	Text string
}

func contentContext(publicID string) string { return "integration:message:" + publicID }

func (h *Hub) says(publicID string, sealed []byte, text string) bool {
	body, err := h.box.Open(sealed, contentContext(publicID))
	if err != nil {
		return false
	}
	var c content
	return json.Unmarshal(body, &c) == nil && strings.TrimSpace(c.Text) == strings.TrimSpace(text)
}

// Resolve implements transport.Resolver.
func (h *Hub) Resolve(ctx context.Context, sourceID int64, sendID, messageID string) error {
	if sendID == "" || messageID == "" {
		return nil
	}
	// The platform has it, even if the call that sent it gave up.
	if _, err := h.store.db.ExecContext(ctx, `UPDATE integration_messages SET message_id = ?, guessed = 0,
			reason = CASE state WHEN 'unknown' THEN '' ELSE reason END, state = CASE state WHEN 'unknown' THEN 'sent' ELSE state END
		WHERE source_id = ? AND send_id = ? AND state IN ('sending', 'sent', 'unknown')`, messageID, sourceID, sendID); err != nil {
		return err
	}
	h.stir()
	return nil
}

// signal is closed when a send next gets its id or its result.
func (h *Hub) signal() <-chan struct{} {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.stirred
}

func (h *Hub) stir() {
	h.mu.Lock()
	defer h.mu.Unlock()
	close(h.stirred)
	h.stirred = make(chan struct{})
}

// recognise says whether m is one of the sends. Only the owner's own messages and those of another linked account
// can be: others choose their message ids on some platforms, and must not be able to hide what they write.
func (h *Hub) recognise(ctx context.Context, m transport.Message) (echo, error) {
	// What a bot of Fidus says is its integration's, whether or not the outbox knows the message.
	if bot, err := h.fromBot(ctx, m); err != nil || bot {
		return ours, err
	}
	mine := m.FromOwner
	if mine {
		// A bot never gets its own messages back, and what the owner's linked account sends reaches it as its
		// owner's words: that is looked for among the sends of the other accounts, like anyone's.
		bot, err := h.isBot(ctx, m.SourceID)
		if err != nil {
			return notEcho, err
		}
		mine = !bot
	}
	if !mine {
		return h.fromLinked(ctx, m, h.now())
	}
	patience := time.NewTimer(h.patience)
	defer patience.Stop()
	for waited := false; ; {
		changed := h.signal()
		found, inFlight, err := h.fromHere(ctx, m, waited)
		if err != nil || !inFlight {
			return found, err
		}
		select {
		case <-changed:
		case <-patience.C:
			waited = true
		case <-ctx.Done():
			return notEcho, ctx.Err()
		}
	}
}

// fromBot says whether one of the bots wrote m, as another account on Telegram sees it: by its user id.
func (h *Hub) fromBot(ctx context.Context, m transport.Message) (bool, error) {
	id, user := strings.CutPrefix(m.SenderRef, "user:")
	if !user {
		return false, nil
	}
	var found bool
	err := h.store.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM sources b JOIN sources r ON r.id = ?1
		WHERE b.kind = ?2 AND b.account_id = ?3 AND r.kind IN (?4, ?2))`,
		m.SourceID, sources.KindTelegramBot, id, sources.KindTelegram).Scan(&found)
	return found, err
}

func (h *Hub) isBot(ctx context.Context, sourceID int64) (bool, error) {
	var bot bool
	err := h.store.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM sources WHERE id = ? AND kind = ?)`,
		sourceID, sources.KindTelegramBot).Scan(&bot)
	return bot, err
}

// candidate is a send that m could be.
type candidate struct {
	id      int64
	public  string
	waiting bool // being sent, with no id the platform has confirmed
	settled bool // sent, under an id its text told: the real one may still arrive
	open    bool // its text may tell it
	began   int64
	sealed  []byte
}

// fromHere matches a message of the account that sends. inFlight asks to wait for a send that has no id yet.
func (h *Hub) fromHere(ctx context.Context, m transport.Message, waited bool) (found echo, inFlight bool, err error) {
	var id int64
	// An id the platform fixes is unique wherever it shows up; another only within its chat.
	err = h.store.db.QueryRowContext(ctx, `SELECT id FROM integration_messages
		WHERE source_id = ?1 AND message_id = ?2 AND (message_id = send_id OR chat_ref = ?3)
		UNION ALL SELECT id FROM integration_messages WHERE source_id = ?1 AND second_id = ?2 AND chat_ref = ?3
		LIMIT 1`, m.SourceID, m.ID, m.ChatRef).Scan(&id)
	if err == nil {
		_, err = h.store.db.ExecContext(ctx, `UPDATE integration_messages SET state = 'sent', reason = ''
			WHERE id = ? AND state = 'unknown'`, id)
		return ours, false, err
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return notEcho, false, err
	}
	list, err := h.unsettled(ctx, m)
	if err != nil || len(list) == 0 {
		return notEcho, false, err
	}
	if !waited && slices.ContainsFunc(list, func(c candidate) bool { return c.waiting }) {
		return notEcho, true, nil
	}
	found = notEcho
	// A file without a caption says nothing that could tell it.
	written := cmp.Or(m.Written, m.Text)
	said := strings.TrimSpace(written) != ""
	for _, c := range list {
		if said && c.open && h.says(c.public, c.sealed, written) {
			claimed, err := h.guess(ctx, c.id, m.ID)
			if err != nil || claimed {
				return ours, false, err
			}
			// Two messages count as it already. A third is the owner's, and runs nothing while the doubt lasts.
			found = perhapsOurs
		}
		if !c.settled {
			found = perhapsOurs
		}
	}
	return found, false, nil
}

// guess takes a message for a send by its text. The id is only a guess, since the owner may have typed the same
// words, so one more may be the send itself, and no third.
func (h *Hub) guess(ctx context.Context, row int64, messageID string) (bool, error) {
	done, err := h.store.db.ExecContext(ctx, `UPDATE integration_messages SET
			second_id = IIF(message_id IS NULL, second_id, ?1), message_id = COALESCE(message_id, ?1), guessed = 1,
			reason = '', state = CASE state WHEN 'unknown' THEN 'sent' ELSE state END
		WHERE id = ?2 AND (message_id IS NULL OR (guessed = 1 AND second_id IS NULL))`, messageID, row)
	if err != nil {
		return false, err
	}
	if n, err := done.RowsAffected(); err != nil || n > 0 {
		return n > 0, err
	}
	// Its real id may have been stored since the message was looked up.
	var known bool
	err = h.store.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM integration_messages
		WHERE id = ?1 AND (message_id = ?2 OR second_id = ?2))`, row, messageID).Scan(&known)
	return known, err
}

// unsettled lists the sends in this chat that are on their way or ended without a known result, and those only
// their text has told, which come last.
func (h *Hub) unsettled(ctx context.Context, m transport.Message) ([]candidate, error) {
	at := h.now()
	rows, err := h.store.db.QueryContext(ctx, `
		SELECT id, public_id, state = 'sending' AND updated_at > ?1, state = 'sent',
			(message_id IS NULL OR guessed = 1) AND (file_kind <> '') = ?2, COALESCE(began_at, created_at), content
		FROM integration_messages
		WHERE source_id = ?3 AND chat_ref = ?4 AND updated_at > ?5
			AND (state = 'unknown' OR (state = 'sending' AND (message_id IS NULL OR guessed = 1)) OR (state = 'sent' AND guessed = 1))
		ORDER BY state = 'sent', id`,
		at.Add(-stuckAfter).Unix(), len(m.Files) > 0, m.SourceID, m.ChatRef, at.Add(-echoFor).Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []candidate
	for rows.Next() {
		var c candidate
		if err := rows.Scan(&c.id, &c.public, &c.waiting, &c.settled, &c.open, &c.began, &c.sealed); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// linked is another account of Fidus that wrote a message, as the account receiving it knows both.
type linked struct {
	sender int64
	// inPrivate is what the sender calls its chat with the receiver.
	inPrivate []string
}

// senders finds the linked accounts of the same platform that are the sender of m. A bot is on Telegram too, and
// sees the owner's linked account there.
func (h *Hub) senders(ctx context.Context, m transport.Message) ([]linked, error) {
	rows, err := h.store.db.QueryContext(ctx, `
		SELECT s.id, r.account, r.account_id FROM sources r
		JOIN sources s ON s.id <> r.id AND (s.kind = r.kind OR (r.kind = ?4 AND s.kind = ?5))
		WHERE r.id = ?1 AND ((s.account <> '' AND s.account = ?2) OR (s.account_id <> '' AND 'user:' || s.account_id = ?3))`,
		m.SourceID, m.SenderPhone, m.SenderRef, sources.KindTelegramBot, sources.KindTelegram)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []linked
	for rows.Next() {
		var l linked
		var account, accountID string
		if err := rows.Scan(&l.sender, &account, &accountID); err != nil {
			return nil, err
		}
		l.inPrivate = []string{"user:" + accountID, strings.TrimPrefix(account, "+") + "@s.whatsapp.net"}
		out = append(out, l)
	}
	return out, rows.Err()
}

// fromLinked matches a message another linked account sent. It changes nothing of the send: the ids of the two
// accounts may differ, and the sending one still has to recognise its own. Only its text tells a send that had
// begun by beganBy.
func (h *Hub) fromLinked(ctx context.Context, m transport.Message, beganBy time.Time) (echo, error) {
	list, err := h.senders(ctx, m)
	if err != nil {
		return notEcho, err
	}
	// Telegram numbers the messages of private chats and basic groups for each account, linked or bot, so a number
	// read there says nothing of what another account sent: only the text does.
	byNumber := true
	if len(list) > 0 && !strings.HasPrefix(m.ChatRef, "channel:") {
		var whatsApp bool
		if err := h.store.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM sources WHERE id = ? AND kind = ?)`,
			m.SourceID, sources.KindWhatsApp).Scan(&whatsApp); err != nil {
			return notEcho, err
		}
		byNumber = whatsApp
	}
	found := notEcho
	for _, l := range list {
		var known bool
		if err := h.store.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM integration_messages
			WHERE ? AND source_id = ? AND message_id = ? AND (message_id = send_id OR chat_ref = ?))`,
			byNumber, l.sender, m.ID, m.ChatRef).Scan(&known); err != nil {
			return notEcho, err
		}
		if known {
			return ours, nil
		}
		told, err := h.saidBy(ctx, l, m, beganBy)
		if err != nil || told == ours {
			return told, err
		}
		if told == perhapsOurs {
			found = perhapsOurs
		}
	}
	return found, nil
}

// saidBy tells a send by its text, where the two accounts have their own ids for one message. A file without a
// caption can only be told by its kind, which is not enough to keep it from ingest.
func (h *Hub) saidBy(ctx context.Context, l linked, m transport.Message, beganBy time.Time) (echo, error) {
	chats := []string{m.ChatRef}
	if m.ChatKind == sources.ChatPerson {
		chats = l.inPrivate
	}
	refs, err := json.Marshal(chats)
	if err != nil {
		return notEcho, err
	}
	rows, err := h.store.db.QueryContext(ctx, `
		SELECT public_id, file_kind, content FROM integration_messages
		WHERE source_id = ? AND (message_id IS NULL OR message_id <> send_id)
			AND state IN ('sending', 'sent', 'unknown') AND updated_at > ? AND COALESCE(began_at, created_at) <= ?
			AND chat_ref IN (SELECT value FROM json_each(?))`,
		l.sender, h.now().Add(-echoFor).Unix(), beganBy.Unix(), string(refs))
	if err != nil {
		return notEcho, err
	}
	defer rows.Close()
	written := cmp.Or(m.Written, m.Text)
	said, found := strings.TrimSpace(written) != "", notEcho
	for rows.Next() {
		var public string
		var kind transport.Kind
		var sealed []byte
		if err := rows.Scan(&public, &kind, &sealed); err != nil {
			return notEcho, err
		}
		switch {
		case said:
			if (kind != "") == (len(m.Files) > 0) && h.says(public, sealed, written) {
				return ours, nil
			}
		case slices.ContainsFunc(m.Files, func(f transport.File) bool { return f.Kind == kind }) && h.says(public, sealed, ""):
			found = perhapsOurs
		}
	}
	return found, rows.Err()
}
