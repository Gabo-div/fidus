package chat

import (
	"context"
	"errors"
	"regexp"
	"strconv"

	"github.com/Gabo-div/n8n-assistant/server/internal/archive"
	"github.com/Gabo-div/n8n-assistant/server/internal/tasks"
)

var citation = regexp.MustCompile(`\[([mt])(\d+)\]`)

func (s *Service) keepFound(ctx context.Context, message int64, found []int64) error {
	for _, id := range found {
		if _, err := s.db.ExecContext(ctx, `INSERT OR IGNORE INTO chat_found (message_id, archive_id) VALUES (?, ?)`, message, id); err != nil {
			return err
		}
	}
	return nil
}

// cited lists the ids a reply cites with one kind of ref, in order and once each.
func cited(text, kind string) []int64 {
	var out []int64
	seen := map[int64]bool{}
	for _, m := range citation.FindAllStringSubmatch(text, -1) {
		id, err := strconv.ParseInt(m[2], 10, 64)
		if m[1] != kind || err != nil || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}

// withCards gives each agent reply the kept messages and tasks it cites, checked against the conversation's agent as
// it is now, so a card never outlives the archive or crosses into another lane.
func (s *Service) withCards(ctx context.Context, conversation int64, msgs []Message) error {
	var messages, taskIDs []int64
	for _, m := range msgs {
		if m.Role == RoleAgent {
			messages = append(messages, cited(m.Text, "m")...)
			taskIDs = append(taskIDs, cited(m.Text, "t")...)
		}
	}
	if len(messages) == 0 && len(taskIDs) == 0 {
		return nil
	}
	c, err := s.conversation(ctx, conversation)
	if err != nil {
		return err
	}
	agent, err := s.providers.Get(ctx, c.ProviderID)
	if err != nil {
		return err
	}
	l, err := s.laneOf(ctx, agent)
	if err != nil {
		return err
	}
	kept, err := s.keptCards(ctx, conversation, l, messages)
	if err != nil {
		return err
	}
	shown, err := s.taskCards(ctx, l, taskIDs)
	if err != nil {
		return err
	}
	for i := range msgs {
		if msgs[i].Role != RoleAgent {
			continue
		}
		for _, id := range cited(msgs[i].Text, "m") {
			if card, ok := kept[id]; ok {
				msgs[i].Cards = append(msgs[i].Cards, card)
			}
		}
		for _, id := range cited(msgs[i].Text, "t") {
			if card, ok := shown[id]; ok {
				msgs[i].Tasks = append(msgs[i].Tasks, card)
			}
		}
	}
	return nil
}

// keptCards opens the cited messages that a read in this conversation found, from the agent's own sources.
func (s *Service) keptCards(ctx context.Context, conversation int64, l lane, ids []int64) (map[int64]Card, error) {
	if s.Archive == nil || len(ids) == 0 {
		return nil, nil
	}
	want := map[int64]bool{}
	for _, id := range ids {
		want[id] = true
	}
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT f.archive_id FROM chat_found f JOIN chat_messages m ON m.id = f.message_id
		WHERE m.conversation_id = ?`, conversation)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var found []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		if want[id] {
			found = append(found, id)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	scopes := make([]archive.Scope, 0, len(l.sources))
	names, kinds := map[int64]string{}, map[int64]string{}
	for _, src := range l.sources {
		scopes = append(scopes, archive.Scope{SourceID: src.ID, Days: src.ArchiveDays})
		names[src.ID], kinds[src.ID] = src.Name, string(src.Kind)
	}
	opened, err := s.Archive.Get(ctx, scopes, found)
	if err != nil {
		return nil, err
	}
	out := map[int64]Card{}
	for _, f := range opened {
		out[f.ID] = Card{
			Ref: "m" + strconv.FormatInt(f.ID, 10), Source: names[f.SourceID], SourceKind: kinds[f.SourceID], Chat: f.ChatName,
			Author: f.Author, FromOwner: f.FromOwner, Subject: f.Subject, Body: f.Body, Link: f.Link, SentAt: f.SentAt,
		}
	}
	return out, nil
}

func (s *Service) taskCards(ctx context.Context, l lane, ids []int64) (map[int64]TaskCard, error) {
	out := map[int64]TaskCard{}
	for _, id := range ids {
		t, err := s.tasks.Get(ctx, id)
		if errors.Is(err, tasks.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if l.task(t) {
			out[id] = TaskCard{Ref: "t" + strconv.FormatInt(id, 10), ID: id, Title: t.Title, Status: t.Status, Area: t.Area, Priority: t.Priority, Due: t.Due}
		}
	}
	return out, nil
}
