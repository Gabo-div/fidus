// Package notion brings the tasks and memory the n8n workflow kept in Notion into Fidus, once.
package notion

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/memory"
	"github.com/Gabo-div/n8n-assistant/server/internal/tasks"
)

const (
	API = "https://api.notion.com/v1"
	// Version is the one the n8n workflow used; it addresses data sources, not databases.
	Version = "2025-09-03"
)

type Client struct {
	HTTP  *http.Client
	Base  string
	Token string
}

type Page struct {
	ID         string                     `json:"id"`
	Properties map[string]json.RawMessage `json:"properties"`
}

// Query lists every page of a data source, following the cursor and waiting out rate limits.
func (c Client) Query(ctx context.Context, dataSource string) ([]Page, error) {
	var all []Page
	cursor := ""
	for {
		body := map[string]any{"page_size": 100}
		if cursor != "" {
			body["start_cursor"] = cursor
		}
		var res struct {
			Results    []Page `json:"results"`
			HasMore    bool   `json:"has_more"`
			NextCursor string `json:"next_cursor"`
		}
		if err := c.post(ctx, "/data_sources/"+dataSource+"/query", body, &res); err != nil {
			return nil, err
		}
		all = append(all, res.Results...)
		if !res.HasMore || res.NextCursor == "" {
			return all, nil
		}
		cursor = res.NextCursor
	}
}

func (c Client) post(ctx context.Context, path string, body, out any) error {
	raw, err := json.Marshal(body)
	if err != nil {
		return err
	}
	for attempt := 0; ; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.Base+path, bytes.NewReader(raw))
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+c.Token)
		req.Header.Set("Notion-Version", Version)
		req.Header.Set("Content-Type", "application/json")
		res, err := c.HTTP.Do(req)
		if err != nil {
			return err
		}
		if res.StatusCode == http.StatusTooManyRequests && attempt < 5 {
			res.Body.Close()
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Duration(1<<attempt) * time.Second):
			}
			continue
		}
		defer res.Body.Close()
		if res.StatusCode/100 != 2 {
			return fmt.Errorf("notion answered %d", res.StatusCode)
		}
		return json.NewDecoder(res.Body).Decode(out)
	}
}

func (p Page) text(name string) string {
	var v struct {
		Title []struct {
			PlainText string `json:"plain_text"`
		} `json:"title"`
		RichText []struct {
			PlainText string `json:"plain_text"`
		} `json:"rich_text"`
		Select *struct {
			Name string `json:"name"`
		} `json:"select"`
	}
	if json.Unmarshal(p.Properties[name], &v) != nil {
		return ""
	}
	if v.Select != nil {
		return v.Select.Name
	}
	var b strings.Builder
	for _, t := range append(v.Title, v.RichText...) {
		b.WriteString(t.PlainText)
	}
	return strings.TrimSpace(b.String())
}

// due reads a date property; a date without a time becomes 17:00 UTC, the same default as proposals.
func (p Page) due(name string) *time.Time {
	var v struct {
		Date *struct {
			Start string `json:"start"`
		} `json:"date"`
	}
	if json.Unmarshal(p.Properties[name], &v) != nil || v.Date == nil {
		return nil
	}
	if t, err := time.Parse(time.RFC3339, v.Date.Start); err == nil {
		return &t
	}
	if t, err := time.Parse(time.DateOnly, v.Date.Start); err == nil {
		t = t.Add(17 * time.Hour)
		return &t
	}
	return nil
}

var taskStatus = map[string]tasks.Status{
	"To do": tasks.StatusTodo, "In progress": tasks.StatusDoing, "Waiting": tasks.StatusWaiting, "To review": tasks.StatusReview,
	"Pendiente": tasks.StatusTodo, "En curso": tasks.StatusDoing, "En espera": tasks.StatusWaiting, "Por revisar": tasks.StatusReview,
}

var factStatus = map[string]memory.Status{
	"Confirmed": memory.StatusConfirmed, "Proposed": memory.StatusProposed, "Confirmado": memory.StatusConfirmed, "Propuesto": memory.StatusProposed,
}

type Importer struct {
	Client Client
	DB     *sql.DB
	Tasks  *tasks.Store
	Memory *memory.Store
}

type Result struct {
	Tasks, Facts, Skipped int
}

func (im Importer) imported(ctx context.Context, id string) (bool, error) {
	var done bool
	err := im.DB.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM import_keys WHERE key = ?)`, "notion:"+id).Scan(&done)
	return done, err
}

// record runs after the item exists, so a failed create is retried by the next import.
func (im Importer) record(ctx context.Context, id string) error {
	_, err := im.DB.ExecContext(ctx, `INSERT INTO import_keys (key) VALUES (?) ON CONFLICT DO NOTHING`, "notion:"+id)
	return err
}

// Run imports open tasks and kept facts. Done tasks and rejected facts stay in Notion.
func (im Importer) Run(ctx context.Context, tasksSource, memorySource string) (Result, error) {
	var res Result
	pages, err := im.Client.Query(ctx, tasksSource)
	if err != nil {
		return res, fmt.Errorf("tasks: %w", err)
	}
	for _, p := range pages {
		status, ok := taskStatus[p.text("Status")]
		title := p.text("Task")
		if !ok || title == "" {
			res.Skipped++
			continue
		}
		if done, err := im.imported(ctx, p.ID); err != nil {
			return res, err
		} else if done {
			continue
		}
		var notes []string
		for _, field := range []string{"Counterpart", "Chat", "Type"} {
			if v := p.text(field); v != "" {
				notes = append(notes, field+": "+v)
			}
		}
		if _, err := im.Tasks.Create(ctx, tasks.New{Title: title, Status: status, Area: p.text("Area"), Due: p.due("Due"), Notes: strings.Join(notes, "\n")}); err != nil {
			return res, err
		}
		if err := im.record(ctx, p.ID); err != nil {
			return res, err
		}
		res.Tasks++
	}
	pages, err = im.Client.Query(ctx, memorySource)
	if err != nil {
		return res, fmt.Errorf("memory: %w", err)
	}
	for _, p := range pages {
		status, ok := factStatus[p.text("Status")]
		text := p.text("Fact")
		if !ok || text == "" {
			res.Skipped++
			continue
		}
		if done, err := im.imported(ctx, p.ID); err != nil {
			return res, err
		} else if done {
			continue
		}
		if _, err := im.Memory.Create(ctx, memory.New{Text: text, Area: p.text("Area"), Status: status, Source: "Notion"}); err != nil {
			return res, err
		}
		if err := im.record(ctx, p.ID); err != nil {
			return res, err
		}
		res.Facts++
	}
	return res, nil
}
