// Package ingest turns messages from a source into suggestions: it filters chats, drops what was already read,
// asks the source's agent and keeps only suggestions that pass the guards. Updates to existing tasks only add
// context and may ask the owner to confirm a task is done; nothing an agent says closes or changes a task.
package ingest

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Gabo-div/n8n-assistant/server/internal/agents"
	"github.com/Gabo-div/n8n-assistant/server/internal/archive"
	"github.com/Gabo-div/n8n-assistant/server/internal/links"
	"github.com/Gabo-div/n8n-assistant/server/internal/media"
	"github.com/Gabo-div/n8n-assistant/server/internal/memory"
	"github.com/Gabo-div/n8n-assistant/server/internal/modes"
	"github.com/Gabo-div/n8n-assistant/server/internal/providers"
	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
	"github.com/Gabo-div/n8n-assistant/server/internal/tasks"
)

const (
	BatchSize   = 40
	MaxTasks    = 10
	MaxFacts    = 10
	MaxUpdates  = 10
	maxBody     = 4000
	maxQuote    = 1000
	maxEvidence = 5
)

type Message struct {
	ExternalID string
	ChatRef    string
	ChatName   string
	ChatKind   sources.ChatKind
	Author     string
	Subject    string
	Body       string
	Link       string
	SentAt     time.Time
	Kind       tasks.ContextKind
	// FromOwner comes from the source's own flag for messages the owner sent.
	FromOwner bool
	ReplyTo   *Reply
	// Media is read into Body just before the agent sees the message; its bytes are never stored with a task.
	Media []media.File
}

// Reply is the earlier message a message answers.
type Reply struct {
	Author    string
	Body      string
	FromOwner bool
}

type Result struct {
	New     int
	Tasks   int
	Updates int
	Facts   int
}

// ClientFor builds the agent client for a provider and its decrypted key.
type ClientFor func(p providers.Provider, key string) agents.Client

type Pipeline struct {
	// Archive keeps what each source read for its agent's chat; nil keeps nothing.
	Archive *archive.Store

	db        *sql.DB
	sources   *sources.Store
	tasks     *tasks.Store
	memory    *memory.Store
	providers *providers.Store
	client    ClientFor
	modes     *modes.Store
	media     *media.Reader
	now       func() time.Time

	// readToday and bySender count the attachments each source and each of its senders had read on day; they live in
	// memory, so a restart resets them.
	readMu    sync.Mutex
	day       string
	readToday map[int64]int
	bySender  map[string]int
}

// AgentError is a batch the source's agent did not answer; the source itself read fine.
type AgentError struct {
	AgentID int64
	Source  string
	Err     error
}

func (e *AgentError) Error() string { return "agent for " + e.Source + ": " + e.Err.Error() }
func (e *AgentError) Unwrap() error { return e.Err }

// RecordAnswer keeps an agent's last failure with the status and reason its provider gave, or clears it, so Health
// can name the agent instead of its sources. It is written even when the call ran out of time.
func RecordAnswer(ctx context.Context, store *providers.Store, agentID int64, failure error) error {
	ctx = context.WithoutCancel(ctx)
	if failure == nil {
		return store.Answered(ctx, agentID)
	}
	if refused, ok := errors.AsType[*agents.Refused](failure); ok {
		return store.Failed(ctx, agentID, refused.Status, refused.Message)
	}
	return store.Failed(ctx, agentID, 0, failure.Error())
}

func New(db *sql.DB, s *sources.Store, t *tasks.Store, m *memory.Store, p *providers.Store, client ClientFor, now func() time.Time) *Pipeline {
	return &Pipeline{db: db, sources: s, tasks: t, memory: m, providers: p, client: client, now: now}
}

func (p *Pipeline) WithModes(m *modes.Store) *Pipeline {
	p.modes = m
	return p
}

func (p *Pipeline) WithMedia(r media.Reader) *Pipeline {
	p.media = &r
	return p
}

func clip(s string, n int) string {
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n]) + "…"
}

func (p *Pipeline) Ingest(ctx context.Context, sourceID int64, msgs []Message) (Result, error) {
	src, err := p.sources.Get(ctx, sourceID)
	if err != nil {
		return Result{}, err
	}
	if err := p.recordChats(ctx, src, msgs); err != nil {
		return Result{}, err
	}
	if !src.Enabled || src.ProviderID == nil {
		return Result{}, nil
	}
	fresh, err := p.unread(ctx, src, msgs)
	if err != nil {
		return Result{}, err
	}
	res := Result{New: len(fresh)}
	if len(fresh) == 0 {
		return res, p.sources.MarkRead(ctx, src.ID, p.now())
	}
	provider, key, err := p.providers.WithKey(ctx, *src.ProviderID)
	if err != nil {
		return res, err
	}
	client := p.client(provider, key)
	for start := 0; start < len(fresh); start += BatchSize {
		batch := fresh[start:min(start+BatchSize, len(fresh))]
		made, err := p.process(ctx, src, provider, client, batch)
		res.Tasks += made.Tasks
		res.Updates += made.Updates
		res.Facts += made.Facts
		if err != nil {
			return res, err
		}
	}
	return res, p.sources.MarkRead(ctx, src.ID, p.now())
}

func (p *Pipeline) recordChats(ctx context.Context, src sources.Source, msgs []Message) error {
	if src.Kind == sources.KindGmail {
		return nil
	}
	latest := map[string]sources.Chat{}
	for _, m := range msgs {
		if m.ChatRef == "" {
			continue
		}
		at := m.SentAt
		if c, ok := latest[m.ChatRef]; ok && c.LastMessageAt.After(at) {
			continue
		}
		latest[m.ChatRef] = sources.Chat{Ref: m.ChatRef, Name: m.ChatName, Kind: m.ChatKind, LastMessageAt: &at}
	}
	chats := make([]sources.Chat, 0, len(latest))
	for _, c := range latest {
		chats = append(chats, c)
	}
	return p.sources.UpsertChats(ctx, src.ID, chats)
}

// unread applies the chat filter and drops messages already processed, keeping their order.
func (p *Pipeline) unread(ctx context.Context, src sources.Source, msgs []Message) ([]Message, error) {
	selected := map[string]bool{}
	if src.FilterMode != sources.FilterAll {
		chats, err := p.sources.Chats(ctx, src.ID)
		if err != nil {
			return nil, err
		}
		for _, c := range chats {
			selected[c.Ref] = c.Selected
		}
	}
	out := []Message{}
	seen := map[string]bool{}
	for _, m := range msgs {
		if m.ExternalID == "" || seen[m.ExternalID] || (strings.TrimSpace(m.Body+m.Subject) == "" && len(m.Media) == 0) {
			continue
		}
		if !sources.Passes(src.FilterMode, selected[m.ChatRef]) {
			continue
		}
		var done bool
		if err := p.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM seen_messages WHERE source_id = ? AND external_id = ?)`, src.ID, m.ExternalID).Scan(&done); err != nil {
			return nil, err
		}
		if !done {
			seen[m.ExternalID] = true
			out = append(out, m)
		}
	}
	return out, nil
}

// lane decides which existing tasks and facts an agent may see: items from sources routed to it (also once the
// source is deleted), and items the owner made by hand in one of its areas or with no area. A hand-made item in an
// area no agent owns reaches no agent.
func (p *Pipeline) lane(ctx context.Context, src sources.Source, areas []string) (func(sourceID, agentID *int64, area string) bool, error) {
	list, err := p.sources.List(ctx)
	if err != nil {
		return nil, err
	}
	return Visible(list, *src.ProviderID, areas), nil
}

// Visible is the lane rule: what an agent may see is what its own sources brought, what was kept for it, and
// hand-made items in one of its areas or with no area. Ingest and the chat both use it.
func Visible(list []sources.Source, agent int64, areas []string) func(sourceID, agentID *int64, area string) bool {
	agentOf := map[int64]int64{}
	for _, s := range list {
		if s.ProviderID != nil {
			agentOf[s.ID] = *s.ProviderID
		}
	}
	return func(sourceID, agentID *int64, area string) bool {
		if sourceID != nil {
			owner, ok := agentOf[*sourceID]
			return ok && owner == agent
		}
		if agentID != nil {
			return *agentID == agent
		}
		area = strings.TrimSpace(area)
		return area == "" || slices.ContainsFunc(areas, func(a string) bool { return strings.EqualFold(a, area) })
	}
}

// pickArea maps the area an agent wrote to one of its own: the same name in any case, the only one it abbreviates
// (at least 3 letters), or the only one it starts with as a whole word. An agent with a single area always uses it;
// otherwise an unknown area is left empty.
func pickArea(written string, areas []string) string {
	written = strings.TrimSpace(written)
	var close []string
	for _, a := range areas {
		if strings.EqualFold(a, written) {
			return a
		}
		w, l := strings.ToLower(written), strings.ToLower(a)
		abbreviates := utf8.RuneCountInString(w) >= 3 && strings.HasPrefix(l, w)
		rest, startsWith := strings.CutPrefix(w, l)
		if abbreviates || (startsWith && !unicode.IsLetter(firstRune(rest)) && !unicode.IsDigit(firstRune(rest))) {
			close = append(close, a)
		}
	}
	switch {
	case len(close) == 1:
		return close[0]
	case len(areas) == 1:
		return areas[0]
	}
	return ""
}

func firstRune(s string) rune {
	r, _ := utf8.DecodeRuneInString(s)
	return r
}

func (p *Pipeline) context(ctx context.Context, src sources.Source, areas []string) (open []agents.OpenTask, known map[string]bool, confirmed []string, err error) {
	visible, err := p.lane(ctx, src, areas)
	if err != nil {
		return nil, nil, nil, err
	}
	all, err := p.tasks.List(ctx, tasks.Filter{})
	if err != nil {
		return nil, nil, nil, err
	}
	for _, t := range all {
		if t.Status != tasks.StatusDone && len(open) < 200 && visible(t.SourceID, t.AgentID, t.Area) {
			open = append(open, agents.OpenTask{ID: t.ID, Title: t.Title, Status: string(t.Status), Due: t.Due})
		}
	}
	facts, err := p.memory.List(ctx, memory.Filter{})
	if err != nil {
		return nil, nil, nil, err
	}
	known = map[string]bool{}
	for _, f := range facts {
		if !visible(f.SourceID, f.AgentID, f.Area) {
			continue
		}
		known[strings.ToLower(strings.TrimSpace(f.Text))] = true
		if f.Status == memory.StatusConfirmed && len(confirmed) < 100 {
			confirmed = append(confirmed, f.Text)
		}
	}
	return open, known, confirmed, nil
}

// author keeps "Me" for the owner only; anyone else who calls themselves that is relabelled.
func author(name string, owner bool) string {
	if !owner && strings.EqualFold(strings.TrimSpace(name), "me") {
		return "Someone else calling themselves Me"
	}
	return name
}

func toAgent(m Message) agents.Message {
	out := agents.Message{Owner: m.FromOwner, Author: author(m.Author, m.FromOwner), Chat: m.ChatName, Subject: m.Subject, Body: clip(m.Body, maxBody), SentAt: m.SentAt}
	if r := m.ReplyTo; r != nil && strings.TrimSpace(r.Body) != "" {
		out.ReplyTo = &agents.Quote{Owner: r.FromOwner, Author: author(r.Author, r.FromOwner), Body: clip(r.Body, maxQuote)}
	}
	return out
}

// keepLinks removes links the agent wrote, with or without a scheme, that do not appear in the messages it was given.
func keepLinks(text string, batch []Message) string {
	seen := make([]string, 0, 3*len(batch))
	for _, m := range batch {
		seen = append(seen, m.Body, m.Subject, m.Link)
	}
	return links.Keep(text, seen)
}

// allow grants up to want attachment reads to a sender of a source within the daily caps of both and returns how
// many it may read.
func (p *Pipeline) allow(sourceID int64, sender string, want int) int {
	p.readMu.Lock()
	defer p.readMu.Unlock()
	if day := p.now().Format(time.DateOnly); day != p.day || p.readToday == nil {
		p.day, p.readToday, p.bySender = day, map[int64]int{}, map[string]int{}
	}
	key := strconv.FormatInt(sourceID, 10) + "\x00" + sender
	n := min(want, max(media.MaxPerDay-p.readToday[sourceID], 0), max(media.MaxPerSenderPerDay-p.bySender[key], 0))
	p.readToday[sourceID] += n
	p.bySender[key] += n
	return n
}

// read appends a line of text for each picture, voice note and document, and drops the bytes.
func (p *Pipeline) read(ctx context.Context, sourceID int64, client agents.Client, batch []Message) []Message {
	d, _ := client.(agents.Describer)
	out := make([]Message, len(batch))
	for i, m := range batch {
		keep := min(len(m.Media), media.MaxPerMessage)
		if len(m.Media) > 0 {
			keep = p.allow(sourceID, m.ChatRef+"\x00"+m.Author, keep)
		}
		if extra := len(m.Media) - keep; extra > 0 {
			m.Media = m.Media[:keep]
			m.Body = strings.TrimSpace(m.Body + "\n" + media.NotRead(extra))
		}
		for _, f := range m.Media {
			var text string
			if p.media != nil {
				text = p.media.Text(ctx, d, f)
			} else {
				text = "[" + string(f.Kind) + " not read]"
			}
			if m.Body = strings.TrimSpace(m.Body); m.Body == "" {
				m.Body = text
			} else {
				m.Body += "\n" + text
			}
		}
		m.Media = nil
		out[i] = m
	}
	return out
}

func (p *Pipeline) process(ctx context.Context, src sources.Source, agent providers.Provider, client agents.Client, batch []Message) (Result, error) {
	batch = p.read(ctx, src.ID, client, batch)
	if p.Archive != nil {
		entries := make([]archive.Entry, len(batch))
		for i, m := range batch {
			entries[i] = archive.Entry{ExternalID: m.ExternalID, ChatRef: m.ChatRef, ChatName: m.ChatName, Author: m.Author, Subject: m.Subject, Body: m.Body, Link: m.Link, SentAt: m.SentAt, FromOwner: m.FromOwner}
		}
		if err := p.Archive.Add(ctx, src.ID, src.ArchiveDays, entries); err != nil {
			return Result{}, err
		}
	}
	open, known, confirmed, err := p.context(ctx, src, agent.Areas)
	if err != nil {
		return Result{}, err
	}
	req := agents.Request{
		Today: p.now(), Instructions: src.Instructions, Source: src.Name, Areas: agent.Areas, Facts: confirmed, OpenTasks: open,
		AgentInstructions: agent.Instructions, SystemTemplate: agent.SystemPrompt, ContextTemplate: agent.ContextTemplate,
	}
	if req.Discarded, err = p.discarded(ctx, *src.ProviderID); err != nil {
		return Result{}, err
	}
	if p.modes != nil {
		if req.Modes, err = p.modes.Active(ctx, *src.ProviderID); err != nil {
			return Result{}, err
		}
	}
	for _, m := range batch {
		req.Messages = append(req.Messages, toAgent(m))
	}
	proposal, err := client.Propose(ctx, req)
	if err := RecordAnswer(ctx, p.providers, agent.ID, err); err != nil {
		return Result{}, err
	}
	if err != nil {
		return Result{}, &AgentError{AgentID: agent.ID, Source: src.Name, Err: err}
	}

	var res Result
	titles := map[string]bool{}
	offered := map[int64]bool{}
	for _, t := range open {
		titles[strings.ToLower(strings.TrimSpace(t.Title))] = true
		offered[t.ID] = true
	}
	autoAccept, err := p.tasks.AutoAccept(ctx)
	if err != nil {
		return res, err
	}
	for _, t := range proposal.Tasks {
		if res.Tasks == MaxTasks {
			break
		}
		n, ok := guardTask(t, src, agent.Areas, batch, titles)
		if !ok {
			continue
		}
		// The confidence is the agent's own, and a message can argue for it; the threshold is the owner's choice.
		n.AutoAccepted = autoAccept != nil && *n.Confidence >= *autoAccept
		if _, err := p.tasks.Create(ctx, n); err != nil {
			return res, err
		}
		titles[strings.ToLower(n.Title)] = true
		res.Tasks++
	}
	for _, u := range proposal.Updates {
		if res.Updates == MaxUpdates {
			break
		}
		update, ok := guardUpdate(u, src, batch, offered)
		if !ok {
			continue
		}
		if _, err := p.tasks.AddUpdate(ctx, u.Task, update); err != nil {
			if errors.Is(err, tasks.ErrClosed) || errors.Is(err, tasks.ErrNotFound) {
				continue
			}
			return res, err
		}
		delete(offered, u.Task)
		res.Updates++
	}
	for _, f := range proposal.Facts {
		if res.Facts == MaxFacts {
			break
		}
		text := strings.TrimSpace(keepLinks(f.Text, batch))
		if text == "" || utf8.RuneCountInString(text) > 500 || known[strings.ToLower(text)] || len(evidence(f.Evidence, len(batch))) == 0 {
			continue
		}
		if _, err := p.memory.Create(ctx, memory.New{Text: text, Area: pickArea(f.Area, agent.Areas), Status: memory.StatusProposed, Source: src.Name, SourceID: &src.ID}); err != nil {
			return res, err
		}
		known[strings.ToLower(text)] = true
		res.Facts++
	}
	return res, p.markSeen(ctx, src.ID, batch)
}

func evidence(idx []int, n int) []int {
	seen := map[int]bool{}
	out := []int{}
	for _, i := range idx {
		if i >= 0 && i < n && !seen[i] && len(out) < maxEvidence {
			seen[i] = true
			out = append(out, i)
		}
	}
	return out
}

// ParseDue reads a date an agent wrote, as for a task's due; a bare date means 17:00.
func ParseDue(s string) *time.Time { return parseDue(s) }

// PickArea maps an area an agent wrote to one of its own, or empty.
func PickArea(written string, areas []string) string { return pickArea(written, areas) }

func parseDue(s string) *time.Time {
	s = strings.TrimSpace(s)
	for _, layout := range []string{time.RFC3339, "2006-01-02T15:04", time.DateOnly} {
		if t, err := time.Parse(layout, s); err == nil {
			if layout == time.DateOnly {
				t = t.Add(17 * time.Hour)
			}
			return &t
		}
	}
	return nil
}

// guardTask keeps a suggestion only if it is a new, well-formed task backed by messages from this batch.
func guardTask(t agents.Task, src sources.Source, areas []string, batch []Message, titles map[string]bool) (tasks.New, bool) {
	title := strings.TrimSpace(keepLinks(t.Title, batch))
	ev := evidence(t.Evidence, len(batch))
	if title == "" || utf8.RuneCountInString(title) > 200 || titles[strings.ToLower(title)] || len(ev) == 0 {
		return tasks.New{}, false
	}
	priority := t.Priority
	if priority != "low" && priority != "medium" && priority != "high" {
		priority = ""
	}
	confidence := min(max(t.Confidence, 0), 100)
	n := tasks.New{Title: title, Notes: clip(keepLinks(t.Notes, batch), 2000), Status: tasks.StatusReview, Area: pickArea(t.Area, areas), Priority: priority, Due: parseDue(t.Due), SourceID: &src.ID, Confidence: &confidence}
	n.Context = contextOf(batch, ev)
	return n, true
}

func contextOf(batch []Message, ev []int) []tasks.Context {
	out := make([]tasks.Context, 0, len(ev))
	for _, i := range ev {
		m := batch[i]
		out = append(out, tasks.Context{Kind: m.Kind, Author: clip(author(m.Author, m.FromOwner), 200), Subject: clip(m.Subject, 300), Body: clip(m.Body, maxBody), Link: m.Link, SentAt: m.SentAt})
	}
	return out
}

// guardUpdate keeps news only about a task the agent was shown, once per batch, backed by messages from it.
// Done becomes a request for the owner to confirm; the task's fields never change.
func guardUpdate(u agents.Update, src sources.Source, batch []Message, offered map[int64]bool) (tasks.Update, bool) {
	note := clip(keepLinks(u.Note, batch), 500)
	ev := evidence(u.Evidence, len(batch))
	if !offered[u.Task] || note == "" || len(ev) == 0 {
		return tasks.Update{}, false
	}
	return tasks.Update{Note: note, LikelyDone: u.Done, ProposedDue: parseDue(u.Due), SourceID: &src.ID, Context: contextOf(batch, ev)}, true
}

func (p *Pipeline) markSeen(ctx context.Context, sourceID int64, batch []Message) error {
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, m := range batch {
		if _, err := tx.ExecContext(ctx, `INSERT INTO seen_messages (source_id, external_id, seen_at) VALUES (?, ?, ?) ON CONFLICT DO NOTHING`, sourceID, m.ExternalID, p.now().Unix()); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ShownDiscards is how many of its latest discards an agent is shown with each batch.
const ShownDiscards = 15

func (p *Pipeline) discarded(ctx context.Context, agent int64) ([]agents.Discarded, error) {
	list, err := p.tasks.Discards(ctx, agent, ShownDiscards)
	if err != nil {
		return nil, err
	}
	out := make([]agents.Discarded, len(list))
	for i, d := range list {
		out[i] = agents.Discarded{Title: d.Title, Reason: string(d.Reason), Note: d.Note}
	}
	return out, nil
}
