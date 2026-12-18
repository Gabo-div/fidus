package outputs

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"html"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/activity"

	"github.com/Gabo-div/n8n-assistant/server/internal/memory"
	"github.com/Gabo-div/n8n-assistant/server/internal/modes"
	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
	"github.com/Gabo-div/n8n-assistant/server/internal/tasks"
)

const (
	remindBefore    = 2 * time.Hour
	maxPerNotify    = 10
	maxAllowMatches = 8
)

// Commands give the bot what it needs for /status, /run, /allow and /modes. Run must return quickly; reading happens in the background.
type Commands struct {
	Sources *sources.Store
	Modes   *modes.Store
	Run     func(context.Context)
}

func (s *Service) WithCommands(c Commands) *Service {
	s.commands = c
	return s
}

type target struct {
	token string
	chat  int64
}

// targets are the linked, enabled outputs; notices go to all of them.
func (s *Service) targets(ctx context.Context) []target {
	list, err := s.store.List(ctx)
	if err != nil {
		slog.Error("outputs: list", "err", err)
		return nil
	}
	var out []target
	for _, o := range list {
		if !o.Enabled || o.Status == StatusPending {
			continue
		}
		if c, err := s.open(ctx, o.ID); err == nil && c.ChatID != 0 {
			out = append(out, target{c.Token, c.ChatID})
		}
	}
	return out
}

// broadcast reports whether at least one chat received the message.
func broadcast(ctx context.Context, bot Bot, to []target, text string, rows [][]button) bool {
	delivered := false
	for _, t := range to {
		if err := bot.SendButtons(ctx, t.token, t.chat, text, rows); err != nil {
			slog.Warn("outputs: notice failed", "err", err)
			continue
		}
		delivered = true
	}
	return delivered
}

// once sends a notice unless it was already delivered; a notice nobody received is tried again next time.
func (s *Service) once(ctx context.Context, to []target, kind, ref, text string) {
	res, err := s.store.db.ExecContext(ctx, `INSERT INTO output_notices (kind, ref, at) VALUES (?, ?, ?) ON CONFLICT DO NOTHING`, kind, ref, s.now().Unix())
	if err != nil {
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return
	}
	if !broadcast(ctx, s.bot, to, text, nil) {
		s.exec(ctx, `DELETE FROM output_notices WHERE kind = ? AND ref = ?`, kind, ref)
	}
}

// exec runs bookkeeping whose failure only means a notice may repeat or be retried; it is logged, not returned.
func (s *Service) exec(ctx context.Context, query string, args ...any) {
	if _, err := s.store.db.ExecContext(ctx, query, args...); err != nil {
		slog.Warn("outputs: bookkeeping", "err", err)
	}
}

// Notify sends what happened since the last call: broken sources, deadlines in two hours and new proposals.
func (s *Service) Notify(ctx context.Context) {
	to := s.targets(ctx)
	if len(to) == 0 {
		return
	}
	s.alerts(ctx, to)
	s.reminders(ctx, to)
	s.proposals(ctx, to)
}

func (s *Service) alerts(ctx context.Context, to []target) {
	if s.commands.Sources == nil {
		return
	}
	list, err := s.commands.Sources.List(ctx)
	if err != nil {
		return
	}
	for _, src := range list {
		prefix := strconv.FormatInt(src.ID, 10) + ":"
		if src.Status != sources.StatusError {
			s.exec(ctx, `DELETE FROM output_notices WHERE kind = 'alert' AND substr(ref, 1, ?) = ?`, len(prefix), prefix)
			continue
		}
		s.once(ctx, to, "alert", prefix+src.LastError,
			fmt.Sprintf("⚠️ <b>%s</b> stopped working: %s\nOpen Fidus to reconnect it.", html.EscapeString(src.Name), html.EscapeString(src.LastError)))
	}
}

func (s *Service) reminders(ctx context.Context, to []target) {
	list, err := s.tasks.List(ctx, tasks.Filter{})
	if err != nil {
		return
	}
	now := s.now()
	for _, t := range list {
		if t.Due == nil || t.Snoozed(now) || t.Status == tasks.StatusDone || t.Status == tasks.StatusReview || t.Status == tasks.StatusLikelyDone || !t.Due.After(now) || t.Due.Sub(now) > remindBefore {
			continue
		}
		s.once(ctx, to, "remind", fmt.Sprintf("%d:%d", t.ID, t.Due.Unix()),
			fmt.Sprintf("⏰ <b>%s</b> is due at %s.", html.EscapeString(t.Title), t.Due.In(s.loc).Format("15:04")))
	}
}

func (s *Service) proposals(ctx context.Context, to []target) {
	db := s.store.db
	var mark int64
	err := db.QueryRowContext(ctx, `SELECT value FROM output_state WHERE key = 'activity'`).Scan(&mark)
	if errors.Is(err, sql.ErrNoRows) {
		s.exec(ctx, `INSERT INTO output_state (key, value) SELECT 'activity', COALESCE(MAX(id), 0) FROM activity`)
		return
	} else if err != nil {
		return
	}
	items, err := s.pending(ctx, mark)
	if err != nil {
		slog.Warn("outputs: read activity", "err", err)
		return
	}
	if len(items) == 0 {
		return
	}
	if len(items) > maxPerNotify {
		var latest int64
		if err := db.QueryRowContext(ctx, `SELECT COALESCE(MAX(id), 0) FROM activity`).Scan(&latest); err != nil {
			return
		}
		s.exec(ctx, `UPDATE output_state SET value = ? WHERE key = 'activity'`, latest)
		broadcast(ctx, s.bot, to, "Many new proposals arrived. Review them in Fidus.", nil)
		return
	}
	for _, it := range items {
		text, rows := "", [][]button(nil)
		switch {
		case it.kind == "task_updated":
			if t, err := s.tasks.Get(ctx, it.task); err == nil && t.Status == tasks.StatusLikelyDone {
				text = "✅ Probably done:\n<b>" + html.EscapeString(t.Title) + "</b>\n" + html.EscapeString(it.detail)
				rows = [][]button{{taskButton("Done", "l:d", t), taskButton("Not yet", "l:r", t)}}
			}
		case it.kind == string(activity.KindTaskAutoAccepted):
			if t, err := s.tasks.Get(ctx, it.task); err == nil && t.AutoAccepted && t.Status == tasks.StatusTodo {
				text = "➕ Added to To do (" + html.EscapeString(it.detail) + "):\n<b>" + html.EscapeString(t.Title) + "</b>"
				rows = [][]button{{taskButton("Discard", "t:d", t)}}
			}
		case it.task != 0:
			if t, err := s.tasks.Get(ctx, it.task); err == nil && t.Status == tasks.StatusReview {
				text = "📝 New task to review:\n<b>" + html.EscapeString(t.Title) + "</b>"
				rows = [][]button{{taskButton("Accept", "t:a", t), taskButton("Discard", "t:d", t)}}
			}
		case it.fact != 0:
			if f, err := s.memory.Get(ctx, it.fact); err == nil && f.Status == memory.StatusProposed {
				text = s.factText(ctx, f)
				rows = [][]button{{factButton("Confirm", "f:c", f), factButton("Reject", "f:r", f)}}
			}
		}
		// Undelivered proposals keep the bookmark where it is, so they go out on the next call.
		if text != "" && !broadcast(ctx, s.bot, to, text, rows) {
			return
		}
		s.exec(ctx, `UPDATE output_state SET value = ? WHERE key = 'activity'`, it.id)
	}
}

func (s *Service) factText(ctx context.Context, f memory.Fact) string {
	if len(f.Replaces) == 0 {
		return "🧠 New fact to confirm:\n<b>" + html.EscapeString(f.Text) + "</b>"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "🧠 Merge %d facts into:\n<b>%s</b>\nReplaces:", len(f.Replaces), html.EscapeString(f.Text))
	for _, id := range f.Replaces {
		if old, err := s.memory.Get(ctx, id); err == nil {
			b.WriteString("\n• " + html.EscapeString(old.Text))
		}
	}
	return b.String()
}

type pendingItem struct {
	id, task, fact int64
	kind, detail   string
}

// pending lists activity after mark worth a message: new proposals and tasks that are probably done.
func (s *Service) pending(ctx context.Context, mark int64) ([]pendingItem, error) {
	rows, err := s.store.db.QueryContext(ctx, `
		SELECT id, kind, detail, COALESCE(task_id, 0), COALESCE(fact_id, 0) FROM activity
		WHERE id > ? AND (kind IN ('task_proposed', 'task_auto_accepted', 'fact_proposed')
			OR (kind = 'task_updated' AND task_id IN (SELECT id FROM tasks WHERE status = 'likely_done')))
		ORDER BY id LIMIT ?`, mark, maxPerNotify+1)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var items []pendingItem
	for rows.Next() {
		var it pendingItem
		if err := rows.Scan(&it.id, &it.kind, &it.detail, &it.task, &it.fact); err != nil {
			return nil, err
		}
		items = append(items, it)
	}
	return items, rows.Err()
}

// Poll reads the linked chats' messages and button presses. Anything from another chat is ignored.
func (s *Service) Poll(ctx context.Context) {
	list, err := s.store.List(ctx)
	if err != nil {
		return
	}
	for _, o := range list {
		if o.Status == StatusPending {
			continue
		}
		creds, err := s.open(ctx, o.ID)
		if err != nil || creds.ChatID == 0 {
			continue
		}
		_, offset, err := s.store.pairing(ctx, o.ID)
		if err != nil {
			continue
		}
		updates, err := s.bot.updates(ctx, creds.Token, offset)
		if err != nil {
			continue
		}
		for _, u := range updates {
			offset = max(offset, u.ID+1)
			s.handle(ctx, creds, u)
		}
		if err := s.store.setOffset(ctx, o.ID, offset); err != nil {
			slog.Warn("outputs: save update offset", "output", o.ID, "err", err)
		}
	}
}

func (s *Service) handle(ctx context.Context, c credentials, u update) {
	if m := u.Message; m != nil && m.Chat.ID == c.ChatID && m.Chat.Type == "private" {
		text, rows := s.command(ctx, strings.TrimSpace(m.Text))
		if err := s.bot.SendButtons(ctx, c.Token, c.ChatID, text, rows); err != nil {
			slog.Warn("outputs: reply to a command", "err", err)
		}
		return
	}
	cb := u.Callback
	if cb == nil || cb.From.ID != c.ChatID || cb.Message == nil || cb.Message.Chat.ID != c.ChatID {
		return
	}
	var sent time.Time
	if cb.Message.Date > 0 {
		sent = time.Unix(cb.Message.Date, 0)
	}
	result := s.press(ctx, cb.Data, sent)
	if err := s.bot.answer(ctx, c.Token, cb.ID, result); err != nil {
		slog.Warn("outputs: answer a button", "err", err)
	}
	if err := s.bot.edit(ctx, c.Token, c.ChatID, cb.Message.MessageID, html.EscapeString(cb.Message.Text)+"\n\n<i>"+html.EscapeString(result)+"</i>"); err != nil {
		slog.Warn("outputs: update a button message", "err", err)
	}
}

// itemCheck binds a button to the exact task or fact it was sent for: SQLite can give a deleted row's id to a new one.
func itemCheck(kind string, id int64, created time.Time, text string) string {
	sum := sha256.Sum256([]byte(kind + "\x00" + strconv.FormatInt(id, 10) + "\x00" + strconv.FormatInt(created.Unix(), 10) + "\x00" + text))
	return base64.RawURLEncoding.EncodeToString(sum[:8])
}

func taskButton(text, action string, t tasks.Task) button {
	return button{Text: text, Data: action + ":" + strconv.FormatInt(t.ID, 10) + ":" + itemCheck("task", t.ID, t.CreatedAt, t.Title)}
}

func factButton(text, action string, f memory.Fact) button {
	return button{Text: text, Data: action + ":" + strconv.FormatInt(f.ID, 10) + ":" + itemCheck("fact", f.ID, f.CreatedAt, f.Text)}
}

// sameItem reports whether a button still points at the item it was sent for. A button without a check predates
// checks; it is trusted only for an item no newer than its message. A missing item is left to the action to report.
func (s *Service) sameItem(ctx context.Context, kind string, id int64, check string, checked bool, sent time.Time) bool {
	var name, text string
	var created time.Time
	switch kind {
	case "t", "l":
		t, err := s.tasks.Get(ctx, id)
		if err != nil {
			return true
		}
		name, text, created = "task", t.Title, t.CreatedAt
	case "f":
		f, err := s.memory.Get(ctx, id)
		if err != nil {
			return true
		}
		name, text, created = "fact", f.Text, f.CreatedAt
	default:
		return true
	}
	if checked {
		return subtle.ConstantTimeCompare([]byte(check), []byte(itemCheck(name, id, created, text))) == 1
	}
	return sent.IsZero() || !created.After(sent)
}

const goneAnswer = "This suggestion is no longer there"

func (s *Service) press(ctx context.Context, data string, sent time.Time) string {
	parts := strings.SplitN(data, ":", 3)
	if len(parts) != 3 {
		return "Unknown action"
	}
	raw, check, checked := strings.Cut(parts[2], ":")
	id, err := strconv.ParseInt(raw, 10, 64)
	if parts[0] != "c" && err != nil {
		return "Unknown action"
	}
	if parts[0] != "c" && !s.sameItem(ctx, parts[0], id, check, checked, sent) {
		return goneAnswer
	}
	switch parts[0] + ":" + parts[1] {
	case "t:a":
		if _, err := s.tasks.Accept(ctx, id); err != nil {
			return "Already handled"
		}
		return "✓ Accepted"
	case "t:d":
		if err := s.tasks.Discard(ctx, id); err != nil {
			return "Already handled"
		}
		return "✗ Discarded"
	case "f:c":
		if f, err := s.memory.Get(ctx, id); err != nil || f.Status != memory.StatusProposed {
			return "Already handled"
		}
		if _, err := s.memory.Confirm(ctx, id); err != nil {
			return "Could not confirm"
		}
		return "✓ Confirmed"
	case "l:d":
		if t, err := s.tasks.Get(ctx, id); err != nil || t.Status != tasks.StatusLikelyDone {
			return "Already handled"
		}
		if _, err := s.tasks.Move(ctx, id, tasks.StatusDone, nil); err != nil {
			return "Could not close it"
		}
		return "✓ Done"
	case "l:r":
		if _, err := s.tasks.Reopen(ctx, id); err != nil {
			return "Already handled"
		}
		return "↩ Back on the board"
	case "m:t":
		if s.commands.Modes == nil {
			return "Unknown action"
		}
		m, err := s.commands.Modes.Get(ctx, id)
		if err != nil {
			return "That mode no longer exists"
		}
		if _, err := s.commands.Modes.SetActive(ctx, id, !m.Active); err != nil {
			return "Could not switch it"
		}
		if m.Active {
			return "○ " + m.Name + " is off"
		}
		return "● " + m.Name + " is on"
	case "f:r":
		if f, err := s.memory.Get(ctx, id); err != nil || f.Status != memory.StatusProposed {
			return "Already handled"
		}
		if err := s.memory.Delete(ctx, id); err != nil {
			return "Could not reject"
		}
		return "✗ Rejected"
	}
	if parts[0] == "c" && s.commands.Sources != nil {
		src, err := strconv.ParseInt(parts[1], 10, 64)
		if err != nil || s.commands.Sources.AllowChat(ctx, src, parts[2]) != nil {
			return "Could not allow that chat"
		}
		return "✓ Allowed"
	}
	return "Unknown action"
}

const help = "<b>Fidus</b>\n/status — sources and what waits for you\n/run — read every source now\n/allow &lt;name&gt; — let a chat be read\n/modes — switch your modes on or off\n/help — this list"

func (s *Service) command(ctx context.Context, text string) (string, [][]button) {
	name, arg, _ := strings.Cut(text, " ")
	name, _, _ = strings.Cut(name, "@")
	switch strings.ToLower(name) {
	case "/status":
		return s.status(ctx), nil
	case "/run":
		if s.commands.Run == nil {
			return "Reading on demand is not available.", nil
		}
		s.commands.Run(context.WithoutCancel(ctx))
		return "Reading every source now. New proposals will arrive here.", nil
	case "/allow":
		return s.allow(ctx, strings.TrimSpace(arg))
	case "/modes":
		return s.modes(ctx)
	}
	return help, nil
}

func (s *Service) status(ctx context.Context) string {
	var b strings.Builder
	b.WriteString("<b>Sources</b>\n")
	if s.commands.Sources != nil {
		list, _ := s.commands.Sources.List(ctx)
		for _, src := range list {
			state := string(src.Status)
			if src.Status == sources.StatusError {
				state = "error: " + src.LastError
			}
			if !src.Enabled {
				state += ", off"
			}
			read := "never read"
			if src.LastReadAt != nil {
				read = "read " + src.LastReadAt.In(s.loc).Format("Jan 2 15:04")
			}
			fmt.Fprintf(&b, "• %s — %s, %s\n", html.EscapeString(src.Name), html.EscapeString(state), read)
		}
	}
	review, _ := s.tasks.List(ctx, tasks.Filter{Status: tasks.StatusReview})
	likely, _ := s.tasks.List(ctx, tasks.Filter{Status: tasks.StatusLikelyDone})
	facts, _ := s.memory.List(ctx, memory.Filter{Status: memory.StatusProposed})
	fmt.Fprintf(&b, "\nTo review: %s, %s, %s probably done", plural(len(review), "task", "tasks"), plural(len(facts), "fact", "facts"), strconv.Itoa(len(likely)))
	if s.commands.Modes != nil {
		list, _ := s.commands.Modes.List(ctx)
		var on []string
		for _, m := range list {
			if m.Active {
				on = append(on, html.EscapeString(m.Name))
			}
		}
		if len(on) > 0 {
			b.WriteString("\nModes on: " + strings.Join(on, ", "))
		}
	}
	return b.String()
}

func (s *Service) modes(ctx context.Context) (string, [][]button) {
	if s.commands.Modes == nil {
		return "Modes are not available.", nil
	}
	list, _ := s.commands.Modes.List(ctx)
	if len(list) == 0 {
		return "You have no modes yet. Add them in Fidus, under Modes.", nil
	}
	var b strings.Builder
	b.WriteString("<b>Modes</b>, tap one to switch it:")
	var rows [][]button
	for _, m := range list {
		mark, state := "○ ", "off"
		if m.Active {
			mark, state = "● ", "on"
		}
		fmt.Fprintf(&b, "\n%s%s — %s", mark, html.EscapeString(m.Name), state)
		rows = append(rows, []button{{Text: mark + m.Name, Data: "m:t:" + strconv.FormatInt(m.ID, 10)}})
	}
	return b.String(), rows
}

func (s *Service) allow(ctx context.Context, query string) (string, [][]button) {
	if query == "" {
		return "Write part of the chat's name, like /allow laura", nil
	}
	if s.commands.Sources == nil {
		return "No sources.", nil
	}
	list, _ := s.commands.Sources.List(ctx)
	var rows [][]button
	q := strings.ToLower(query)
	for _, src := range list {
		if src.Kind == sources.KindGmail {
			continue
		}
		chats, _ := s.commands.Sources.Chats(ctx, src.ID)
		for _, c := range chats {
			data := "c:" + strconv.FormatInt(src.ID, 10) + ":" + c.Ref
			if len(rows) == maxAllowMatches || len(data) > 64 || !strings.Contains(strings.ToLower(c.Name), q) {
				continue
			}
			rows = append(rows, []button{{Text: c.Name + " · " + src.Name, Data: data}})
		}
	}
	if len(rows) == 0 {
		return "No chat matches “" + html.EscapeString(query) + "”.", nil
	}
	return "Choose the chat to read:", rows
}
