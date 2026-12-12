// Package ingest turns messages from a source into suggestions: it filters chats, drops what was already read,
// asks the source's agent and keeps only suggestions that pass the guards.
package ingest

import (
	"context"
	"database/sql"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Gabo-div/n8n-assistant/server/internal/agents"
	"github.com/Gabo-div/n8n-assistant/server/internal/memory"
	"github.com/Gabo-div/n8n-assistant/server/internal/providers"
	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
	"github.com/Gabo-div/n8n-assistant/server/internal/tasks"
)

const (
	BatchSize   = 40
	MaxTasks    = 10
	MaxFacts    = 10
	maxBody     = 4000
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
}

type Result struct {
	New   int
	Tasks int
	Facts int
}

// ClientFor builds the agent client for a provider and its decrypted key.
type ClientFor func(p providers.Provider, key string) agents.Client

type Pipeline struct {
	db        *sql.DB
	sources   *sources.Store
	tasks     *tasks.Store
	memory    *memory.Store
	providers *providers.Store
	client    ClientFor
	now       func() time.Time
}

func New(db *sql.DB, s *sources.Store, t *tasks.Store, m *memory.Store, p *providers.Store, client ClientFor, now func() time.Time) *Pipeline {
	return &Pipeline{db: db, sources: s, tasks: t, memory: m, providers: p, client: client, now: now}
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
	provider, err := p.providers.Get(ctx, *src.ProviderID)
	if err != nil {
		return res, err
	}
	key, err := p.providers.APIKey(ctx, provider.ID)
	if err != nil {
		return res, err
	}
	client := p.client(provider, key)
	for start := 0; start < len(fresh); start += BatchSize {
		batch := fresh[start:min(start+BatchSize, len(fresh))]
		made, err := p.process(ctx, src, client, batch)
		res.Tasks += made.Tasks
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
		if m.ExternalID == "" || seen[m.ExternalID] || strings.TrimSpace(m.Body+m.Subject) == "" {
			continue
		}
		if (src.FilterMode == sources.FilterAllow && !selected[m.ChatRef]) || (src.FilterMode == sources.FilterBlock && selected[m.ChatRef]) {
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

// lane decides which existing tasks and facts an agent may see: items from sources routed to the same agent,
// and items the owner made by hand unless their area belongs only to sources of other agents.
func (p *Pipeline) lane(ctx context.Context, src sources.Source) (func(sourceID *int64, area string) bool, error) {
	list, err := p.sources.List(ctx)
	if err != nil {
		return nil, err
	}
	agentOf := map[int64]int64{}
	mine, others := map[string]bool{}, map[string]bool{}
	for _, s := range list {
		if s.ProviderID == nil {
			continue
		}
		agentOf[s.ID] = *s.ProviderID
		if s.Area == "" {
			continue
		}
		if *s.ProviderID == *src.ProviderID {
			mine[s.Area] = true
		} else {
			others[s.Area] = true
		}
	}
	return func(sourceID *int64, area string) bool {
		if sourceID != nil {
			agent, ok := agentOf[*sourceID]
			return ok && agent == *src.ProviderID
		}
		return mine[area] || !others[area]
	}, nil
}

func (p *Pipeline) context(ctx context.Context, src sources.Source) (open []string, known map[string]bool, confirmed []string, err error) {
	visible, err := p.lane(ctx, src)
	if err != nil {
		return nil, nil, nil, err
	}
	all, err := p.tasks.List(ctx, tasks.Filter{})
	if err != nil {
		return nil, nil, nil, err
	}
	for _, t := range all {
		if t.Status != tasks.StatusDone && len(open) < 200 && visible(t.SourceID, t.Area) {
			open = append(open, t.Title)
		}
	}
	facts, err := p.memory.List(ctx, memory.Filter{})
	if err != nil {
		return nil, nil, nil, err
	}
	known = map[string]bool{}
	for _, f := range facts {
		if !visible(f.SourceID, f.Area) {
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
func author(m Message) string {
	if !m.FromOwner && strings.EqualFold(strings.TrimSpace(m.Author), "me") {
		return "Someone else calling themselves Me"
	}
	return m.Author
}

var urlPattern = regexp.MustCompile(`https?://[^\s<>"')\]]+`)

// keepLinks removes URLs the agent wrote that do not appear in the messages it was given.
func keepLinks(text string, batch []Message) string {
	return urlPattern.ReplaceAllStringFunc(text, func(u string) string {
		for _, m := range batch {
			if strings.Contains(m.Body, u) || strings.Contains(m.Subject, u) || m.Link == u {
				return u
			}
		}
		return "[link removed]"
	})
}

func (p *Pipeline) process(ctx context.Context, src sources.Source, client agents.Client, batch []Message) (Result, error) {
	open, known, confirmed, err := p.context(ctx, src)
	if err != nil {
		return Result{}, err
	}
	req := agents.Request{Today: p.now(), Instructions: src.Instructions, Source: src.Name, Area: src.Area, Facts: confirmed, OpenTasks: open}
	for _, m := range batch {
		req.Messages = append(req.Messages, agents.Message{Owner: m.FromOwner, Author: author(m), Chat: m.ChatName, Subject: m.Subject, Body: clip(m.Body, maxBody), SentAt: m.SentAt})
	}
	proposal, err := client.Propose(ctx, req)
	if err != nil {
		return Result{}, fmt.Errorf("agent for %s: %w", src.Name, err)
	}

	var res Result
	titles := map[string]bool{}
	for _, t := range open {
		titles[strings.ToLower(strings.TrimSpace(t))] = true
	}
	for _, t := range proposal.Tasks {
		if res.Tasks == MaxTasks {
			break
		}
		n, ok := guardTask(t, src, batch, titles)
		if !ok {
			continue
		}
		if _, err := p.tasks.Create(ctx, n); err != nil {
			return res, err
		}
		titles[strings.ToLower(n.Title)] = true
		res.Tasks++
	}
	for _, f := range proposal.Facts {
		if res.Facts == MaxFacts {
			break
		}
		text := strings.TrimSpace(f.Text)
		if text == "" || utf8.RuneCountInString(text) > 500 || known[strings.ToLower(text)] || len(evidence(f.Evidence, len(batch))) == 0 {
			continue
		}
		area := clip(f.Area, 100)
		if area == "" {
			area = src.Area
		}
		if _, err := p.memory.Create(ctx, memory.New{Text: text, Area: area, Status: memory.StatusProposed, Source: src.Name, SourceID: &src.ID}); err != nil {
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
func guardTask(t agents.Task, src sources.Source, batch []Message, titles map[string]bool) (tasks.New, bool) {
	title := strings.TrimSpace(t.Title)
	ev := evidence(t.Evidence, len(batch))
	if title == "" || utf8.RuneCountInString(title) > 200 || titles[strings.ToLower(title)] || len(ev) == 0 {
		return tasks.New{}, false
	}
	priority := t.Priority
	if priority != "low" && priority != "medium" && priority != "high" {
		priority = ""
	}
	area := clip(t.Area, 100)
	if area == "" {
		area = src.Area
	}
	n := tasks.New{Title: title, Notes: clip(keepLinks(t.Notes, batch), 2000), Status: tasks.StatusReview, Area: area, Priority: priority, Due: parseDue(t.Due), SourceID: &src.ID}
	for _, i := range ev {
		m := batch[i]
		n.Context = append(n.Context, tasks.Context{Kind: m.Kind, Author: clip(m.Author, 200), Subject: clip(m.Subject, 300), Body: clip(m.Body, maxBody), Link: m.Link, SentAt: m.SentAt})
	}
	return n, true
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
