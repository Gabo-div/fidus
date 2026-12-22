package mcpserver

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Gabo-div/n8n-assistant/server/internal/activity"
	"github.com/Gabo-div/n8n-assistant/server/internal/auth"
	"github.com/Gabo-div/n8n-assistant/server/internal/memory"
	"github.com/Gabo-div/n8n-assistant/server/internal/tasks"
)

const (
	maxBody     = 2000
	maxNotes    = 4000
	maxMessages = 20
	// recentActivity is how far back list_activity looks.
	recentActivity = 1000
)

var (
	errNoTask        = refusal("no task with that id")
	errUnknownStatus = refusal("unknown status")
	errDueBefore     = refusal("due_before must be a date like 2026-12-31")
)

type pageArgs struct {
	Limit  int `json:"limit,omitempty" jsonschema:"how many to return: 50 when left out, at most 200"`
	Offset int `json:"offset,omitempty" jsonschema:"how many to skip"`
}

type listTasksArgs struct {
	Status    string `json:"status,omitempty" jsonschema:"review, todo, doing, waiting, likely_done or done"`
	Area      string `json:"area,omitempty"`
	Query     string `json:"query,omitempty" jsonschema:"words in the title or the notes, in any case"`
	SourceID  int64  `json:"source_id,omitempty" jsonschema:"only tasks a source brought in"`
	DueBefore string `json:"due_before,omitempty" jsonschema:"only tasks due before this day (YYYY-MM-DD) in the owner's time zone"`
	pageArgs
}

type getTaskArgs struct {
	ID int64 `json:"id"`
}

type listFactsArgs struct {
	Status string `json:"status,omitempty" jsonschema:"proposed or confirmed"`
	Area   string `json:"area,omitempty"`
	Query  string `json:"query,omitempty" jsonschema:"words in the fact, in any case"`
	pageArgs
}

func (s *Server) addItemTools(srv *mcp.Server, tok auth.Token) {
	add(srv, s, tok, "list_tasks",
		"Lists tasks: title, status, area, priority, date, a proposed date, the source that brought it in."+untrusted,
		s.listTasks)
	add(srv, s, tok, "get_task",
		"One task with its notes, the original messages behind it (newest first, at most 20) and its history. "+
			"left_out counts messages and history entries outside this connection's view."+untrusted,
		s.getTask)
	add(srv, s, tok, "list_facts",
		"Lists what Fidus remembers: confirmed facts and the ones waiting for the owner."+untrusted,
		s.listFacts)
	add(srv, s, tok, "list_activity",
		"Recent history, newest first, among the newest 1,000 entries: what sources proposed and what the owner did."+untrusted,
		s.listActivity)
}

func (s *Server) optStamp(t *time.Time) *string {
	if t == nil {
		return nil
	}
	v := s.stamp(*t)
	return &v
}

func (s *Server) summary(t tasks.Task) TaskSummary {
	return TaskSummary{
		ID: t.ID, Title: t.Title, Status: string(t.Status), Area: t.Area, Priority: t.Priority,
		Due: s.optStamp(t.Due), ProposedDue: s.optStamp(t.ProposedDue), SourceID: t.SourceID, UpdatedAt: s.stamp(t.UpdatedAt),
	}
}

func contains(text, query string) bool {
	return strings.Contains(strings.ToLower(text), strings.ToLower(strings.TrimSpace(query)))
}

func (s *Server) listTasks(ctx context.Context, v view, in listTasksArgs) (TaskList, error) {
	if in.Status != "" && !slices.Contains(taskStatuses, tasks.Status(in.Status)) {
		return TaskList{}, errUnknownStatus
	}
	var before time.Time
	if in.DueBefore != "" {
		day, err := time.ParseInLocation(time.DateOnly, in.DueBefore, s.d.Location)
		if err != nil {
			return TaskList{}, errDueBefore
		}
		before = day
	}
	list, err := s.d.Tasks.List(ctx, tasks.Filter{Status: tasks.Status(in.Status), Area: in.Area})
	if err != nil {
		return TaskList{}, err
	}
	out := []TaskSummary{}
	for _, t := range list {
		switch {
		case !v.item(taskItem(t)):
		case in.Query != "" && !contains(t.Title, in.Query) && !contains(t.Notes, in.Query):
		case in.SourceID != 0 && (t.SourceID == nil || *t.SourceID != in.SourceID):
		case !before.IsZero() && (t.Due == nil || !t.Due.Before(before)):
		default:
			out = append(out, s.summary(t))
		}
	}
	page, p, err := paginate(out, in.Limit, in.Offset)
	if err != nil {
		return TaskList{}, err
	}
	return TaskList{Tasks: page, Page: p, Notice: notice}, nil
}

func (s *Server) getTask(ctx context.Context, v view, in getTaskArgs) (TaskDetail, error) {
	t, msgs, err := s.d.Tasks.Detail(ctx, in.ID)
	if errors.Is(err, tasks.ErrNotFound) {
		return TaskDetail{}, errNoTask
	}
	if err != nil {
		return TaskDetail{}, err
	}
	about := taskItem(t)
	if !v.item(about) {
		return TaskDetail{}, errNoTask
	}
	entries, err := s.d.Activity.OfTask(ctx, t.ID)
	if err != nil {
		return TaskDetail{}, err
	}
	out := TaskDetail{
		Task:     TaskInfo{TaskSummary: s.summary(t), Notes: clip(t.Notes, maxNotes), CreatedAt: s.stamp(t.CreatedAt)},
		Messages: []Message{}, History: []HistoryEntry{}, Notice: notice,
	}
	for _, m := range msgs {
		switch {
		case !v.entry(m.SourceID, &about, true):
			out.LeftOut++
		case len(out.Messages) == maxMessages:
			out.MessagesNotShown++
		default:
			out.Messages = append(out.Messages, Message{
				Kind: string(m.Kind), Author: m.Author, SentAt: s.stamp(m.SentAt), Subject: m.Subject,
				Body: clip(m.Body, maxBody), Link: m.Link, SourceID: m.SourceID,
			})
		}
	}
	for _, e := range entries {
		if !v.entry(e.SourceID, &about, bySource(e.Kind)) {
			out.LeftOut++
			continue
		}
		out.History = append(out.History, HistoryEntry{
			At: s.stamp(e.At), Kind: e.Kind, Subject: e.Subject, Detail: clip(e.Detail, maxNotes), SourceID: e.SourceID,
		})
	}
	return out, nil
}

func (s *Server) listFacts(ctx context.Context, v view, in listFactsArgs) (FactList, error) {
	if in.Status != "" && !slices.Contains(factStatuses, memory.Status(in.Status)) {
		return FactList{}, errUnknownStatus
	}
	list, err := s.d.Facts.List(ctx, memory.Filter{Status: memory.Status(in.Status), Area: in.Area})
	if err != nil {
		return FactList{}, err
	}
	out := []FactSummary{}
	for _, f := range list {
		if !v.item(factItem(f)) || (in.Query != "" && !contains(f.Text, in.Query)) {
			continue
		}
		replaces := f.Replaces
		if replaces == nil {
			replaces = []int64{}
		}
		out = append(out, FactSummary{ID: f.ID, Text: f.Text, Area: f.Area, Status: string(f.Status), SourceID: f.SourceID, Replaces: replaces})
	}
	page, p, err := paginate(out, in.Limit, in.Offset)
	if err != nil {
		return FactList{}, err
	}
	return FactList{Facts: page, Page: p, Notice: notice}, nil
}

func (s *Server) listActivity(ctx context.Context, v view, in pageArgs) (ActivityList, error) {
	entries, err := s.d.Activity.List(ctx, recentActivity)
	if err != nil {
		return ActivityList{}, err
	}
	about := func(activity.Entry) *item { return nil }
	if !v.everything() {
		if about, err = s.items(ctx); err != nil {
			return ActivityList{}, err
		}
	}
	out := []ActivityEntry{}
	for _, e := range entries {
		if !v.entry(e.SourceID, about(e), bySource(e.Kind)) {
			continue
		}
		out = append(out, ActivityEntry{
			At: s.stamp(e.At), Kind: e.Kind, Subject: e.Subject, Detail: clip(e.Detail, maxNotes),
			TaskID: e.TaskID, FactID: e.FactID, SourceID: e.SourceID,
		})
	}
	page, p, err := paginate(out, in.Limit, in.Offset)
	if err != nil {
		return ActivityList{}, err
	}
	return ActivityList{Activity: page, Page: p, Notice: notice}, nil
}

// items returns a lookup of the task or fact an activity entry is about; nil when it is about neither, or about
// one that was deleted.
func (s *Server) items(ctx context.Context) (func(activity.Entry) *item, error) {
	taskList, err := s.d.Tasks.List(ctx, tasks.Filter{})
	if err != nil {
		return nil, err
	}
	factList, err := s.d.Facts.List(ctx, memory.Filter{})
	if err != nil {
		return nil, err
	}
	byTask := map[int64]item{}
	for _, t := range taskList {
		byTask[t.ID] = taskItem(t)
	}
	byFact := map[int64]item{}
	for _, f := range factList {
		byFact[f.ID] = factItem(f)
	}
	return func(e activity.Entry) *item {
		if e.TaskID != nil {
			if it, ok := byTask[*e.TaskID]; ok {
				return &it
			}
		}
		if e.FactID != nil {
			if it, ok := byFact[*e.FactID]; ok {
				return &it
			}
		}
		return nil
	}, nil
}
