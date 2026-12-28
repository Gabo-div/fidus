// Package chat lets the owner talk to an agent from the app. The agent reads only its own lane, through tools Fidus
// runs, and every change it proposes waits as an action until the owner applies it.
package chat

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/Gabo-div/n8n-assistant/server/internal/agents"
	"github.com/Gabo-div/n8n-assistant/server/internal/archive"
	"github.com/Gabo-div/n8n-assistant/server/internal/ingest"
	"github.com/Gabo-div/n8n-assistant/server/internal/memory"
	"github.com/Gabo-div/n8n-assistant/server/internal/modes"
	"github.com/Gabo-div/n8n-assistant/server/internal/providers"
	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
	"github.com/Gabo-div/n8n-assistant/server/internal/tasks"
)

const (
	// maxRounds bounds the calls one message makes: reads, then a last call that must answer.
	maxRounds  = 4
	titleRunes = 60
	maxText    = 8000
)

var (
	ErrNotFound   = errors.New("chat: not found")
	ErrSettled    = errors.New("chat: the action was already applied or dismissed")
	ErrCannotChat = errors.New("chat: this agent cannot chat")
	ErrEmpty      = errors.New("chat: empty message")
	ErrBusy       = errors.New("chat: the agent is still answering in this conversation")
	ErrImage      = fmt.Errorf("chat: attach at most %d PNG, JPEG, GIF or WebP pictures of up to %d MB each", MaxImages, MaxImageBytes>>20)
)

const (
	MaxImages     = 4
	MaxImageBytes = 2 << 20
)

// Image is a picture the owner attaches to a message; its type is read from its bytes.
type Image struct {
	Data []byte
}

var imageTypes = map[string]bool{"image/png": true, "image/jpeg": true, "image/gif": true, "image/webp": true}

// CheckImages tells whether the pictures may be sent, before anything is kept.
func CheckImages(images []Image) error {
	_, err := checkImages(images)
	return err
}

func checkImages(images []Image) ([]agents.Picture, error) {
	if len(images) > MaxImages {
		return nil, ErrImage
	}
	out := make([]agents.Picture, len(images))
	for i, img := range images {
		mime := http.DetectContentType(img.Data)
		if len(img.Data) > MaxImageBytes || !imageTypes[mime] {
			return nil, ErrImage
		}
		out[i] = agents.Picture{MIME: mime, Data: img.Data}
	}
	return out, nil
}

type Service struct {
	// Archive holds the messages the agent's sources read; nil means the chat cannot search them.
	Archive *archive.Store

	db        *sql.DB
	tasks     *tasks.Store
	memory    *memory.Store
	sources   *sources.Store
	providers *providers.Store
	modes     *modes.Store
	clients   ingest.ClientFor
	now       func() time.Time

	// working holds when each running turn began; a turn ends with the process, so it is not kept.
	mu      sync.Mutex
	working map[int64]time.Time
}

func New(db *sql.DB, t *tasks.Store, m *memory.Store, s *sources.Store, p *providers.Store, md *modes.Store, clients ingest.ClientFor, now func() time.Time) *Service {
	return &Service{db: db, tasks: t, memory: m, sources: s, providers: p, modes: md, clients: clients, now: now, working: map[int64]time.Time{}}
}

func scanConversation(row interface{ Scan(...any) error }) (Conversation, error) {
	var c Conversation
	var created, updated int64
	err := row.Scan(&c.ID, &c.ProviderID, &c.Title, &created, &updated, &c.Settled, &c.Unread)
	if errors.Is(err, sql.ErrNoRows) {
		return Conversation{}, ErrNotFound
	}
	c.CreatedAt, c.UpdatedAt = time.Unix(created, 0).UTC(), time.Unix(updated, 0).UTC()
	return c, err
}

const conversationColumns = `id, provider_id, title, created_at, updated_at, settled_at IS NOT NULL,
	(SELECT COALESCE(MAX(m.id), 0) FROM chat_messages m WHERE m.conversation_id = conversations.id AND m.role = 'agent') > seen_message_id`

func (s *Service) withWorking(c Conversation) Conversation {
	s.mu.Lock()
	defer s.mu.Unlock()
	if since, ok := s.working[c.ID]; ok {
		c.WorkingSince = &since
	}
	return c
}

// begin marks a turn as running in the conversation; only one runs at a time.
func (s *Service) begin(id int64) (func(), error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.working[id]; ok {
		return nil, ErrBusy
	}
	s.working[id] = s.now().UTC()
	return func() {
		s.mu.Lock()
		delete(s.working, id)
		s.mu.Unlock()
	}, nil
}

// Settle moves a conversation out of the main list, or back.
func (s *Service) Settle(ctx context.Context, id int64, settled bool) (Conversation, error) {
	var at any
	if settled {
		at = s.now().Unix()
	}
	res, err := s.db.ExecContext(ctx, `UPDATE conversations SET settled_at = ? WHERE id = ?`, at, id)
	if err != nil {
		return Conversation{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return Conversation{}, ErrNotFound
	}
	return s.conversation(ctx, id)
}

// Seen marks the conversation's answers as read.
func (s *Service) Seen(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `UPDATE conversations SET seen_message_id =
		(SELECT COALESCE(MAX(id), 0) FROM chat_messages WHERE conversation_id = ? AND role = 'agent') WHERE id = ?`, id, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Service) List(ctx context.Context) ([]Conversation, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+conversationColumns+` FROM conversations ORDER BY updated_at DESC, id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Conversation{}
	for rows.Next() {
		c, err := scanConversation(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, s.withWorking(c))
	}
	return out, rows.Err()
}

func (s *Service) Create(ctx context.Context, providerID int64) (Conversation, error) {
	if _, err := s.providers.Get(ctx, providerID); err != nil {
		return Conversation{}, err
	}
	now := s.now().Unix()
	var id int64
	if err := s.db.QueryRowContext(ctx, `INSERT INTO conversations (provider_id, title, created_at, updated_at) VALUES (?, '', ?, ?) RETURNING id`,
		providerID, now, now).Scan(&id); err != nil {
		return Conversation{}, err
	}
	return s.conversation(ctx, id)
}

func (s *Service) conversation(ctx context.Context, id int64) (Conversation, error) {
	c, err := scanConversation(s.db.QueryRowContext(ctx, `SELECT `+conversationColumns+` FROM conversations WHERE id = ?`, id))
	return s.withWorking(c), err
}

func (s *Service) Get(ctx context.Context, id int64) (Conversation, []Message, error) {
	c, err := s.conversation(ctx, id)
	if err != nil {
		return Conversation{}, nil, err
	}
	msgs, err := s.messages(ctx, id)
	return c, msgs, err
}

func (s *Service) Rename(ctx context.Context, id int64, title string) (Conversation, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE conversations SET title = ?, updated_at = ? WHERE id = ?`, strings.TrimSpace(title), s.now().Unix(), id)
	if err != nil {
		return Conversation{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return Conversation{}, ErrNotFound
	}
	return s.conversation(ctx, id)
}

func (s *Service) Delete(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM conversations WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Service) messages(ctx context.Context, conversation int64) ([]Message, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, role, text, created_at FROM chat_messages WHERE conversation_id = ? ORDER BY id`, conversation)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Message{}
	index := map[int64]int{}
	for rows.Next() {
		var m Message
		var created int64
		if err := rows.Scan(&m.ID, &m.Role, &m.Text, &created); err != nil {
			return nil, err
		}
		m.CreatedAt = time.Unix(created, 0).UTC()
		index[m.ID] = len(out)
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	actions, err := s.db.QueryContext(ctx, `
		SELECT a.id, a.message_id, a.tool, a.args, a.summary, a.status, a.error FROM chat_actions a
		JOIN chat_messages m ON m.id = a.message_id WHERE m.conversation_id = ? ORDER BY a.id`, conversation)
	if err != nil {
		return nil, err
	}
	defer actions.Close()
	for actions.Next() {
		var a Action
		var message int64
		var args string
		if err := actions.Scan(&a.ID, &message, &a.Tool, &args, &a.Summary, &a.Status, &a.Error); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(args), &a.Args)
		if i, ok := index[message]; ok {
			out[i].Actions = append(out[i].Actions, a)
		}
	}
	if err := actions.Err(); err != nil {
		return nil, err
	}
	actions.Close()
	images, err := s.db.QueryContext(ctx, `
		SELECT i.id, i.message_id, i.mime FROM chat_images i
		JOIN chat_messages m ON m.id = i.message_id WHERE m.conversation_id = ? ORDER BY i.id`, conversation)
	if err != nil {
		return nil, err
	}
	defer images.Close()
	for images.Next() {
		var img ImageRef
		var message int64
		if err := images.Scan(&img.ID, &message, &img.MIME); err != nil {
			return nil, err
		}
		if i, ok := index[message]; ok {
			out[i].Images = append(out[i].Images, img)
		}
	}
	if err := images.Err(); err != nil {
		return nil, err
	}
	images.Close()
	return out, s.withCards(ctx, conversation, out)
}

// Image is one picture of the conversation, with its type.
func (s *Service) Image(ctx context.Context, conversation, id int64) (string, []byte, error) {
	var mime string
	var data []byte
	err := s.db.QueryRowContext(ctx, `
		SELECT i.mime, i.data FROM chat_images i JOIN chat_messages m ON m.id = i.message_id
		WHERE i.id = ? AND m.conversation_id = ?`, id, conversation).Scan(&mime, &data)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil, ErrNotFound
	}
	return mime, data, err
}

// pictures are the ones kept with each message, oldest first.
func (s *Service) pictures(ctx context.Context, conversation int64) (map[int64][]agents.Picture, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT i.message_id, i.mime, i.data FROM chat_images i
		JOIN chat_messages m ON m.id = i.message_id WHERE m.conversation_id = ? ORDER BY i.id`, conversation)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64][]agents.Picture{}
	for rows.Next() {
		var message int64
		var p agents.Picture
		if err := rows.Scan(&message, &p.MIME, &p.Data); err != nil {
			return nil, err
		}
		out[message] = append(out[message], p)
	}
	return out, rows.Err()
}

func (s *Service) add(ctx context.Context, conversation int64, role Role, text string, actions []agents.ToolCall, pictures ...agents.Picture) (int64, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	now := s.now().Unix()
	var id int64
	if err := tx.QueryRowContext(ctx, `INSERT INTO chat_messages (conversation_id, role, text, created_at) VALUES (?, ?, ?, ?) RETURNING id`,
		conversation, role, text, now).Scan(&id); err != nil {
		return 0, err
	}
	for _, p := range pictures {
		if _, err := tx.ExecContext(ctx, `INSERT INTO chat_images (message_id, mime, data) VALUES (?, ?, ?)`, id, p.MIME, p.Data); err != nil {
			return 0, err
		}
	}
	for _, a := range actions {
		args, err := json.Marshal(a.Args)
		if err != nil {
			return 0, err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO chat_actions (message_id, tool, args, summary, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?)`,
			id, a.Tool, string(args), a.Summary, now, now); err != nil {
			return 0, err
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE conversations SET updated_at = ? WHERE id = ?`, now, conversation); err != nil {
		return 0, err
	}
	return id, tx.Commit()
}

// lane is what one conversation's agent may see and change.
type lane struct {
	agent   providers.Provider
	visible func(sourceID, agentID *int64, area string) bool
	// sources are the agent's own, with the days each keeps what it reads.
	sources []sources.Source
}

func (s *Service) laneOf(ctx context.Context, agent providers.Provider) (lane, error) {
	list, err := s.sources.List(ctx)
	if err != nil {
		return lane{}, err
	}
	var own []sources.Source
	for _, src := range list {
		if src.ProviderID != nil && *src.ProviderID == agent.ID {
			own = append(own, src)
		}
	}
	return lane{agent: agent, visible: ingest.Visible(list, agent.ID, agent.Areas), sources: own}, nil
}

func (l lane) task(t tasks.Task) bool { return l.visible(t.SourceID, t.AgentID, t.Area) }

func title(text string) string {
	text = strings.Join(strings.Fields(text), " ")
	if utf8.RuneCountInString(text) <= titleRunes {
		return text
	}
	return strings.TrimRight(string([]rune(text)[:titleRunes]), " ") + "…"
}

type EventType string

const (
	// EventMessage is a message once it is kept: the owner's, a tool result or the agent's answer.
	EventMessage EventType = "message"
	EventReading EventType = "reading"
	// EventDelta is the next piece of the reply the agent is writing.
	EventDelta EventType = "delta"
	// EventReset drops the reply written so far: the agent stopped to read before answering.
	EventReset EventType = "reset"
)

// Event tells how a turn goes while it runs.
type Event struct {
	Type    EventType `json:"type"`
	Message *Message  `json:"message,omitempty"`
	Tools   []string  `json:"tools,omitempty"`
	Text    string    `json:"text,omitempty"`
}

// Send adds the owner's message and lets the agent answer: it may read its lane a few times, then it replies and
// may propose actions, which wait for the owner. It returns the messages this turn added.
func (s *Service) Send(ctx context.Context, id int64, text string, images ...Image) ([]Message, error) {
	return s.SendStream(ctx, id, text, nil, images...)
}

// SendStream is Send telling each step to emit as it happens, the reply piece by piece when the agent can stream.
func (s *Service) SendStream(ctx context.Context, id int64, text string, emit func(Event), images ...Image) ([]Message, error) {
	if emit == nil {
		emit = func(Event) {}
	}
	text = strings.TrimSpace(text)
	pictures, err := checkImages(images)
	if err != nil {
		return nil, err
	}
	if text == "" && len(pictures) == 0 {
		return nil, ErrEmpty
	}
	if utf8.RuneCountInString(text) > maxText {
		text = string([]rune(text)[:maxText])
	}
	c, err := s.conversation(ctx, id)
	if err != nil {
		return nil, err
	}
	end, err := s.begin(id)
	if err != nil {
		return nil, err
	}
	defer end()
	agent, key, err := s.providers.WithKey(ctx, c.ProviderID)
	if err != nil {
		return nil, err
	}
	chatter, ok := s.clients(agent, key).(agents.Chatter)
	if !ok {
		return nil, ErrCannotChat
	}
	l, err := s.laneOf(ctx, agent)
	if err != nil {
		return nil, err
	}
	before, err := s.messages(ctx, id)
	if err != nil {
		return nil, err
	}
	kept, err := s.pictures(ctx, id)
	if err != nil {
		return nil, err
	}
	first, err := s.add(ctx, id, RoleOwner, text, nil, pictures...)
	if err != nil {
		return nil, err
	}
	s.emitStored(ctx, id, first, emit)
	if c.Title == "" {
		name := title(text)
		if name == "" {
			name = "Picture"
		}
		if _, err := s.db.ExecContext(ctx, `UPDATE conversations SET title = ? WHERE id = ?`, name, id); err != nil {
			return nil, err
		}
	}
	if c.Settled {
		if _, err := s.db.ExecContext(ctx, `UPDATE conversations SET settled_at = NULL WHERE id = ?`, id); err != nil {
			return nil, err
		}
	}
	var modesOn []string
	if s.modes != nil {
		if modesOn, err = s.modes.Active(ctx, agent.ID); err != nil {
			return nil, err
		}
	}
	turns := append(turnsOf(before, kept), agents.ChatTurn{Role: agents.TurnOwner, Text: text, Pictures: pictures})
	for round := 1; ; round++ {
		req := agents.ChatRequest{Today: s.now(), Agent: agent.Name, Areas: agent.Areas, Instructions: agent.Instructions, Modes: modesOn, Turns: turns}
		var reply agents.ChatReply
		if streamer, ok := chatter.(agents.StreamChatter); ok {
			reply, err = streamer.ChatStream(ctx, req, func(piece string) { emit(Event{Type: EventDelta, Text: piece}) })
		} else {
			reply, err = chatter.Chat(ctx, req)
		}
		if err := ingest.RecordAnswer(ctx, s.providers, agent.ID, err); err != nil {
			return nil, err
		}
		if err != nil {
			return nil, fmt.Errorf("chat: %w", err)
		}
		if len(reply.Reads) > 0 && round < maxRounds {
			tools := make([]string, len(reply.Reads))
			for i, r := range reply.Reads {
				tools[i] = r.Tool
			}
			emit(Event{Type: EventReading, Tools: tools})
			emit(Event{Type: EventReset})
			result, found, err := s.read(ctx, l, reply.Reads)
			if err != nil {
				return nil, err
			}
			tool, err := s.add(ctx, id, RoleTool, result, nil)
			if err != nil {
				return nil, err
			}
			if err := s.keepFound(ctx, tool, found); err != nil {
				return nil, err
			}
			s.emitStored(ctx, id, tool, emit)
			turns = append(turns, agents.ChatTurn{Role: agents.TurnTool, Text: result})
			continue
		}
		answer := strings.TrimSpace(reply.Reply)
		if answer == "" && len(reply.Reads) > 0 {
			answer = "I looked up as much as one message allows; ask again to go on."
		}
		var offered []agents.ToolCall
		for _, a := range reply.Actions {
			if a, ok := s.offer(ctx, l, a); ok {
				offered = append(offered, a)
			}
		}
		if answer == "" && len(offered) == 0 {
			answer = "…"
		}
		final, err := s.add(ctx, id, RoleAgent, answer, offered)
		if err != nil {
			return nil, err
		}
		s.emitStored(ctx, id, final, emit)
		break
	}
	all, err := s.messages(ctx, id)
	if err != nil {
		return nil, err
	}
	for i, m := range all {
		if m.ID == first {
			return all[i:], nil
		}
	}
	return all, nil
}

func (s *Service) emitStored(ctx context.Context, conversation, id int64, emit func(Event)) {
	msgs, err := s.messages(ctx, conversation)
	if err != nil {
		return
	}
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].ID == id {
			emit(Event{Type: EventMessage, Message: &msgs[i]})
			return
		}
	}
}

func turnsOf(msgs []Message, pictures map[int64][]agents.Picture) []agents.ChatTurn {
	out := make([]agents.ChatTurn, 0, len(msgs))
	for _, m := range msgs {
		switch m.Role {
		case RoleOwner:
			out = append(out, agents.ChatTurn{Role: agents.TurnOwner, Text: m.Text, Pictures: pictures[m.ID]})
		case RoleTool:
			out = append(out, agents.ChatTurn{Role: agents.TurnTool, Text: m.Text})
		case RoleAgent:
			text := m.Text
			for _, a := range m.Actions {
				text += fmt.Sprintf("\n[proposed action %q: %s]", a.Summary, a.Status)
			}
			out = append(out, agents.ChatTurn{Role: agents.TurnAgent, Text: text})
		}
	}
	return out
}

func (s *Service) action(ctx context.Context, conversation, id int64) (Action, error) {
	var a Action
	var args string
	err := s.db.QueryRowContext(ctx, `
		SELECT a.id, a.tool, a.args, a.summary, a.status, a.error FROM chat_actions a
		JOIN chat_messages m ON m.id = a.message_id WHERE a.id = ? AND m.conversation_id = ?`, id, conversation).
		Scan(&a.ID, &a.Tool, &args, &a.Summary, &a.Status, &a.Error)
	if errors.Is(err, sql.ErrNoRows) {
		return Action{}, ErrNotFound
	}
	if err != nil {
		return Action{}, err
	}
	return a, json.Unmarshal([]byte(args), &a.Args)
}

func (s *Service) settle(ctx context.Context, conversation int64, a Action, status ActionStatus, failure, note string) (Action, error) {
	if _, err := s.db.ExecContext(ctx, `UPDATE chat_actions SET status = ?, error = ?, updated_at = ? WHERE id = ?`, status, failure, s.now().Unix(), a.ID); err != nil {
		return Action{}, err
	}
	if _, err := s.add(ctx, conversation, RoleTool, note, nil); err != nil {
		return Action{}, err
	}
	return s.action(ctx, conversation, a.ID)
}

// Apply runs an action the owner confirmed, checking the agent's lane again, since the task may have moved since.
func (s *Service) Apply(ctx context.Context, conversation, id int64) (Action, error) {
	a, err := s.action(ctx, conversation, id)
	if err != nil {
		return Action{}, err
	}
	if a.Status != ActionPending {
		return Action{}, ErrSettled
	}
	c, err := s.conversation(ctx, conversation)
	if err != nil {
		return Action{}, err
	}
	agent, err := s.providers.Get(ctx, c.ProviderID)
	if err != nil {
		return Action{}, err
	}
	l, err := s.laneOf(ctx, agent)
	if err != nil {
		return Action{}, err
	}
	if err := s.run(ctx, l, a); err != nil {
		return s.settle(ctx, conversation, a, ActionFailed, err.Error(), fmt.Sprintf("Could not apply %q: %s", a.Summary, err))
	}
	return s.settle(ctx, conversation, a, ActionApplied, "", fmt.Sprintf("Applied %q.", a.Summary))
}

func (s *Service) Dismiss(ctx context.Context, conversation, id int64) (Action, error) {
	a, err := s.action(ctx, conversation, id)
	if err != nil {
		return Action{}, err
	}
	if a.Status != ActionPending {
		return Action{}, ErrSettled
	}
	return s.settle(ctx, conversation, a, ActionDismissed, "", fmt.Sprintf("The person dismissed %q.", a.Summary))
}

// Context gathers what the conversation's agent works with, counted in its lane.
func (s *Service) Context(ctx context.Context, id int64) (Context, error) {
	c, msgs, err := s.Get(ctx, id)
	if err != nil {
		return Context{}, err
	}
	agent, err := s.providers.Get(ctx, c.ProviderID)
	if err != nil {
		return Context{}, err
	}
	out := Context{
		Agent: ContextAgent{
			ID: agent.ID, Name: agent.Name, Kind: string(agent.Kind), Model: agent.Model,
			HasInstructions: agent.Instructions != "", CustomPrompt: agent.SystemPrompt != "" || agent.ContextTemplate != "",
		},
		Areas: agent.Areas, Sources: []ContextSource{}, Modes: []string{},
	}
	list, err := s.sources.List(ctx)
	if err != nil {
		return Context{}, err
	}
	var own []int64
	for _, src := range list {
		if src.ProviderID != nil && *src.ProviderID == agent.ID {
			out.Sources = append(out.Sources, ContextSource{ID: src.ID, Name: src.Name, Kind: string(src.Kind), Enabled: src.Enabled, Status: string(src.Status)})
			own = append(own, src.ID)
		}
	}
	if s.Archive != nil {
		if out.Lane.Messages, err = s.Archive.Count(ctx, own); err != nil {
			return Context{}, err
		}
	}
	if s.modes != nil {
		active, err := s.modes.Active(ctx, agent.ID)
		if err != nil {
			return Context{}, err
		}
		out.Modes = append(out.Modes, active...)
	}
	visible := ingest.Visible(list, agent.ID, agent.Areas)
	all, err := s.tasks.List(ctx, tasks.Filter{})
	if err != nil {
		return Context{}, err
	}
	for _, t := range all {
		if t.Status == tasks.StatusDone || !visible(t.SourceID, t.AgentID, t.Area) {
			continue
		}
		out.Lane.Open++
		switch t.Status {
		case tasks.StatusReview:
			out.Lane.Review++
		case tasks.StatusLikelyDone:
			out.Lane.LikelyDone++
		}
		if t.ProposedDue != nil {
			out.Lane.ProposedDates++
		}
	}
	facts, err := s.memory.List(ctx, memory.Filter{})
	if err != nil {
		return Context{}, err
	}
	for _, f := range facts {
		if !visible(f.SourceID, f.AgentID, f.Area) {
			continue
		}
		if f.Status == memory.StatusConfirmed {
			out.Lane.Facts++
		} else {
			out.Lane.ProposedFacts++
		}
	}
	for _, m := range msgs {
		if m.Role != RoleTool {
			out.Talk.Messages++
		}
		for _, a := range m.Actions {
			switch a.Status {
			case ActionPending:
				out.Talk.Pending++
			case ActionApplied:
				out.Talk.Applied++
			case ActionDismissed:
				out.Talk.Dismissed++
			}
		}
	}
	return out, nil
}
