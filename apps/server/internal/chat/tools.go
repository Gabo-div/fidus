package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/Gabo-div/n8n-assistant/server/internal/agents"
	"github.com/Gabo-div/n8n-assistant/server/internal/archive"
	"github.com/Gabo-div/n8n-assistant/server/internal/ingest"
	"github.com/Gabo-div/n8n-assistant/server/internal/memory"
	"github.com/Gabo-div/n8n-assistant/server/internal/tasks"
)

const (
	maxListed    = 60
	maxFacts     = 100
	maxContext   = 10
	maxQuoted    = 1200
	maxTitle     = 200
	maxFactRunes = 1000
)

var errOutOfLane = errors.New("that task is not in this agent's lane")

func text(args map[string]any, key string) (string, bool) {
	v, ok := args[key]
	if !ok || v == nil {
		return "", ok
	}
	s, isString := v.(string)
	return strings.TrimSpace(s), isString
}

func idOf(args map[string]any) (int64, bool) {
	switch v := args["id"].(type) {
	case float64:
		if v == math.Trunc(v) && v > 0 {
			return int64(v), true
		}
	case json.Number:
		n, err := v.Int64()
		return n, err == nil
	case string:
		n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
		return n, err == nil
	}
	return 0, false
}

func describe(t tasks.Task) string {
	line := fmt.Sprintf("id=%d %q (%s", t.ID, t.Title, t.Status)
	if t.Area != "" {
		line += ", area " + t.Area
	}
	if t.Priority != "" {
		line += ", " + t.Priority + " priority"
	}
	if t.Due != nil {
		line += ", due " + t.Due.Format("2006-01-02 15:04")
	}
	if t.ProposedDue != nil {
		line += ", new date proposed " + t.ProposedDue.Format("2006-01-02 15:04")
	}
	return line + ")"
}

func clip(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n]) + "…"
}

// read runs the reads an agent asked for, inside its lane, and writes their results as one tool turn.
// read runs the reads and returns what they found, with the ids of the kept messages among it.
func (s *Service) read(ctx context.Context, l lane, reads []agents.ToolCall) (string, []int64, error) {
	var b strings.Builder
	var found []int64
	for i, r := range reads {
		if i >= 5 {
			b.WriteString("(only five reads per turn)\n")
			break
		}
		args, _ := json.Marshal(r.Args)
		fmt.Fprintf(&b, "%s %s:\n", r.Tool, args)
		out, err := s.readOne(ctx, l, r, &found)
		if err != nil {
			return "", nil, err
		}
		b.WriteString(out + "\n")
	}
	return strings.TrimSpace(b.String()), found, nil
}

func (s *Service) readOne(ctx context.Context, l lane, r agents.ToolCall, found *[]int64) (string, error) {
	switch r.Tool {
	case "list_tasks":
		status, _ := text(r.Args, "status")
		query, _ := text(r.Args, "query")
		all, err := s.tasks.List(ctx, tasks.Filter{Status: tasks.Status(status)})
		if err != nil {
			return "", err
		}
		var lines []string
		for _, t := range all {
			if !l.task(t) || (query != "" && !strings.Contains(strings.ToLower(t.Title), strings.ToLower(query))) {
				continue
			}
			if len(lines) == maxListed {
				lines = append(lines, "(more not shown; narrow the query)")
				break
			}
			lines = append(lines, "- "+describe(t))
		}
		if len(lines) == 0 {
			return "no tasks", nil
		}
		return strings.Join(lines, "\n"), nil
	case "get_task":
		id, ok := idOf(r.Args)
		if !ok {
			return "id must be a task id", nil
		}
		t, items, err := s.tasks.Detail(ctx, id)
		if errors.Is(err, tasks.ErrNotFound) || (err == nil && !l.task(t)) {
			return "no task with that id in this lane", nil
		}
		if err != nil {
			return "", err
		}
		var b strings.Builder
		b.WriteString(describe(t))
		if t.Notes != "" {
			fmt.Fprintf(&b, "\nnotes: %s", clip(t.Notes, maxQuoted))
		}
		for i, c := range items {
			if i == maxContext {
				b.WriteString("\n(older messages not shown)")
				break
			}
			fmt.Fprintf(&b, "\nmessage from %s at %s: %s", c.Author, c.SentAt.Format("2006-01-02 15:04"), clip(c.Body, maxQuoted))
		}
		return b.String(), nil
	case "search_messages":
		if s.Archive == nil || len(l.sources) == 0 {
			return "no messages are kept for this agent's sources", nil
		}
		query, _ := text(r.Args, "query")
		chatName, _ := text(r.Args, "chat")
		days := 0
		if d, ok := r.Args["days"].(float64); ok && d > 0 {
			days = int(min(d, 365))
		}
		scopes := make([]archive.Scope, 0, len(l.sources))
		names := map[int64]string{}
		for _, src := range l.sources {
			scopes = append(scopes, archive.Scope{SourceID: src.ID, Days: src.ArchiveDays})
			names[src.ID] = src.Name
		}
		matched, err := s.Archive.Search(ctx, scopes, archive.Query{Words: query, Chat: chatName, Days: days, Limit: 30})
		if err != nil {
			return "", err
		}
		if len(matched) == 0 {
			return "no kept messages match", nil
		}
		lines := make([]string, len(matched))
		for i, f := range matched {
			*found = append(*found, f.ID)
			where := names[f.SourceID]
			if f.ChatName != "" {
				where += " · " + f.ChatName
			}
			origin := "id " + f.ExternalID
			if f.Link != "" {
				origin += ", link " + f.Link
			}
			author := f.Author
			if f.FromOwner {
				author += " (the person)"
			}
			body := f.Body
			if f.Subject != "" {
				body = f.Subject + ": " + body
			}
			lines[i] = fmt.Sprintf("- m%d [%s] %s, %s (%s): %s", f.ID, where, author, f.SentAt.Format("2006-01-02 15:04"), origin, clip(body, maxQuoted))
		}
		return strings.Join(lines, "\n"), nil
	case "list_facts":
		query, _ := text(r.Args, "query")
		facts, err := s.memory.List(ctx, memory.Filter{})
		if err != nil {
			return "", err
		}
		var lines []string
		for _, f := range facts {
			if !l.visible(f.SourceID, f.AgentID, f.Area) || (query != "" && !strings.Contains(strings.ToLower(f.Text), strings.ToLower(query))) {
				continue
			}
			if len(lines) == maxFacts {
				break
			}
			lines = append(lines, fmt.Sprintf("- id=%d [%s] %s (%s)", f.ID, f.Area, f.Text, f.Status))
		}
		if len(lines) == 0 {
			return "no facts", nil
		}
		return strings.Join(lines, "\n"), nil
	}
	return fmt.Sprintf("there is no read called %q", r.Tool), nil
}

var moves = map[string]tasks.Status{"todo": tasks.StatusTodo, "doing": tasks.StatusDoing, "waiting": tasks.StatusWaiting, "done": tasks.StatusDone}

var priorities = map[string]bool{"": true, "low": true, "medium": true, "high": true}

// check tells whether an action can run in this lane now, and returns the task it acts on, if any.
func (s *Service) check(ctx context.Context, l lane, tool string, args map[string]any) (tasks.Task, error) {
	switch tool {
	case "create_task":
		title, _ := text(args, "title")
		if title == "" || utf8.RuneCountInString(title) > maxTitle {
			return tasks.Task{}, errors.New("a task needs a title of at most 200 characters")
		}
		if p, _ := text(args, "priority"); !priorities[p] {
			return tasks.Task{}, errors.New("priority must be low, medium or high")
		}
		return tasks.Task{}, nil
	case "add_fact":
		if f, _ := text(args, "text"); f == "" || utf8.RuneCountInString(f) > maxFactRunes {
			return tasks.Task{}, errors.New("a fact needs text of at most 1000 characters")
		}
		return tasks.Task{}, nil
	case "update_task", "move_task", "delete_task", "accept_task", "discard_task", "accept_due", "dismiss_due":
	default:
		return tasks.Task{}, fmt.Errorf("there is no action called %q", tool)
	}
	id, ok := idOf(args)
	if !ok {
		return tasks.Task{}, errors.New("the action needs a task id")
	}
	t, err := s.tasks.Get(ctx, id)
	if errors.Is(err, tasks.ErrNotFound) {
		return tasks.Task{}, errors.New("that task no longer exists")
	}
	if err != nil {
		return tasks.Task{}, err
	}
	if !l.task(t) {
		return tasks.Task{}, errOutOfLane
	}
	switch tool {
	case "move_task":
		status, _ := text(args, "status")
		if _, ok := moves[status]; !ok {
			return tasks.Task{}, errors.New("a task moves to todo, doing, waiting or done")
		}
	case "accept_task", "discard_task":
		if t.Status != tasks.StatusReview {
			return tasks.Task{}, errors.New("only a proposal in To review can be accepted or discarded")
		}
	case "accept_due", "dismiss_due":
		if t.ProposedDue == nil {
			return tasks.Task{}, errors.New("no new date was proposed for that task")
		}
	case "update_task":
		if p, ok := text(args, "priority"); ok && !priorities[p] {
			return tasks.Task{}, errors.New("priority must be low, medium or high")
		}
		if title, ok := text(args, "title"); ok && (title == "" || utf8.RuneCountInString(title) > maxTitle) {
			return tasks.Task{}, errors.New("a task needs a title of at most 200 characters")
		}
	}
	return t, nil
}

// offer keeps an action the agent proposed only if it could run now; the owner never sees one that could not.
func (s *Service) offer(ctx context.Context, l lane, a agents.ToolCall) (agents.ToolCall, bool) {
	if a.Args == nil {
		a.Args = map[string]any{}
	}
	if _, err := s.check(ctx, l, a.Tool, a.Args); err != nil {
		return a, false
	}
	a.Summary = clip(strings.TrimSpace(a.Summary), 300)
	if a.Summary == "" {
		a.Summary = strings.ReplaceAll(a.Tool, "_", " ")
	}
	return a, true
}

func (s *Service) run(ctx context.Context, l lane, a Action) error {
	t, err := s.check(ctx, l, a.Tool, a.Args)
	if err != nil {
		return err
	}
	agentID := l.agent.ID
	switch a.Tool {
	case "create_task":
		title, _ := text(a.Args, "title")
		notes, _ := text(a.Args, "notes")
		area, _ := text(a.Args, "area")
		priority, _ := text(a.Args, "priority")
		due, _ := text(a.Args, "due")
		_, err = s.tasks.Create(ctx, tasks.New{
			Title: title, Notes: notes, Status: tasks.StatusTodo, Area: ingest.PickArea(area, l.agent.Areas),
			Priority: priority, Due: ingest.ParseDue(due), AgentID: &agentID,
		})
	case "update_task":
		var p tasks.Patch
		if v, ok := text(a.Args, "title"); ok {
			p.Title = &v
		}
		if v, ok := text(a.Args, "notes"); ok {
			p.Notes = &v
		}
		if v, ok := text(a.Args, "area"); ok {
			area := ingest.PickArea(v, l.agent.Areas)
			p.Area = &area
		}
		if v, ok := text(a.Args, "priority"); ok {
			p.Priority = &v
		}
		if v, ok := text(a.Args, "due"); ok {
			if v == "" {
				p.ClearDue = true
			} else if p.Due = ingest.ParseDue(v); p.Due == nil {
				return errors.New("the new date could not be read")
			}
		}
		_, err = s.tasks.Update(ctx, t.ID, p)
	case "move_task":
		status, _ := text(a.Args, "status")
		_, err = s.tasks.Move(ctx, t.ID, moves[status], nil)
	case "delete_task":
		err = s.tasks.Delete(ctx, t.ID)
	case "accept_task":
		_, err = s.tasks.Accept(ctx, t.ID)
	case "discard_task":
		err = s.tasks.Discard(ctx, t.ID)
	case "accept_due":
		_, err = s.tasks.AcceptDue(ctx, t.ID)
	case "dismiss_due":
		_, err = s.tasks.DismissDue(ctx, t.ID)
	case "add_fact":
		fact, _ := text(a.Args, "text")
		area, _ := text(a.Args, "area")
		_, err = s.memory.Create(ctx, memory.New{Text: fact, Area: ingest.PickArea(area, l.agent.Areas), Status: memory.StatusConfirmed, AgentID: &agentID})
	}
	return err
}
