package mcpserver

import (
	"unicode/utf8"

	"github.com/Gabo-div/n8n-assistant/server/internal/activity"
)

// The types in this file are everything a tool returns. Each field is listed on purpose: a store's model is never
// returned as is, so a field added to it later does not leave through MCP by default. Slices are never nil and
// times are RFC 3339 strings in the owner's time zone, because the SDK checks every result against its schema.

type Overview struct {
	Scope       Scope          `json:"scope"`
	Tasks       map[string]int `json:"tasks" jsonschema:"open tasks and done ones, by status"`
	Waiting     Waiting        `json:"waiting" jsonschema:"what waits for the owner"`
	Facts       map[string]int `json:"facts" jsonschema:"facts by status"`
	Sources     SourceSummary  `json:"sources"`
	ActiveModes []ModeRef      `json:"active_modes"`
	Notice      string         `json:"notice"`
}

type Scope struct {
	Kind    string `json:"kind" jsonschema:"everything, or lane for one agent's lane"`
	AgentID *int64 `json:"agent_id,omitempty"`
	Agent   string `json:"agent,omitempty"`
}

type Waiting struct {
	Review      int `json:"review" jsonschema:"tasks a source proposed"`
	LikelyDone  int `json:"likely_done" jsonschema:"tasks an agent thinks are finished"`
	ProposedDue int `json:"proposed_due" jsonschema:"open tasks with a new date an agent proposed"`
}

type SourceSummary struct {
	Total    int            `json:"total"`
	ByStatus map[string]int `json:"by_status"`
	Errors   []SourceError  `json:"errors"`
}

type SourceError struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	LastError string `json:"last_error"`
}

type ModeRef struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// Page says which part of a list a result holds.
type Page struct {
	Total  int  `json:"total" jsonschema:"how many there are in all"`
	Offset int  `json:"offset"`
	More   bool `json:"more" jsonschema:"whether more follow this page"`
}

type TaskSummary struct {
	ID          int64   `json:"id"`
	Title       string  `json:"title"`
	Status      string  `json:"status"`
	Area        string  `json:"area"`
	Priority    string  `json:"priority"`
	Due         *string `json:"due"`
	ProposedDue *string `json:"proposed_due" jsonschema:"a new date an agent read in later messages; only the owner accepts it"`
	SourceID    *int64  `json:"source_id"`
	UpdatedAt   string  `json:"updated_at"`
}

type TaskList struct {
	Tasks  []TaskSummary `json:"tasks"`
	Page   Page          `json:"page"`
	Notice string        `json:"notice"`
}

type TaskInfo struct {
	TaskSummary
	Notes     string `json:"notes"`
	CreatedAt string `json:"created_at"`
}

// Message is one of the original messages behind a task.
type Message struct {
	Kind     string `json:"kind"`
	Author   string `json:"author"`
	SentAt   string `json:"sent_at"`
	Subject  string `json:"subject"`
	Body     string `json:"body"`
	Link     string `json:"link"`
	SourceID *int64 `json:"source_id"`
}

type HistoryEntry struct {
	At       string        `json:"at"`
	Kind     activity.Kind `json:"kind"`
	Subject  string        `json:"subject"`
	Detail   string        `json:"detail"`
	SourceID *int64        `json:"source_id"`
}

type TaskDetail struct {
	Task             TaskInfo       `json:"task"`
	Messages         []Message      `json:"messages" jsonschema:"the newest first"`
	MessagesNotShown int            `json:"messages_not_shown" jsonschema:"older messages beyond the ones shown"`
	History          []HistoryEntry `json:"history" jsonschema:"the newest first"`
	LeftOut          int            `json:"left_out" jsonschema:"messages and history entries outside this connection's view"`
	Notice           string         `json:"notice"`
}

type FactSummary struct {
	ID       int64   `json:"id"`
	Text     string  `json:"text"`
	Area     string  `json:"area"`
	Status   string  `json:"status"`
	SourceID *int64  `json:"source_id"`
	Replaces []int64 `json:"replaces" jsonschema:"for a proposed merge, the facts it replaces once the owner confirms it"`
}

type FactList struct {
	Facts  []FactSummary `json:"facts"`
	Page   Page          `json:"page"`
	Notice string        `json:"notice"`
}

type ActivityEntry struct {
	At       string        `json:"at"`
	Kind     activity.Kind `json:"kind"`
	Subject  string        `json:"subject"`
	Detail   string        `json:"detail"`
	TaskID   *int64        `json:"task_id"`
	FactID   *int64        `json:"fact_id"`
	SourceID *int64        `json:"source_id"`
}

type ActivityList struct {
	Activity []ActivityEntry `json:"activity"`
	Page     Page            `json:"page"`
	Notice   string          `json:"notice"`
}

const cutMark = " […cut]"

// clip cuts s to max characters, between characters, and marks the cut.
func clip(s string, max int) string {
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	return string([]rune(s)[:max]) + cutMark
}

const (
	defaultLimit = 50
	maxLimit     = 200
)

var errNegative = refusal("limit and offset cannot be negative")

// paginate applies limit (0 means 50, above 200 means 200) and offset.
func paginate[T any](all []T, limit, offset int) ([]T, Page, error) {
	if limit < 0 || offset < 0 {
		return nil, Page{}, errNegative
	}
	if limit == 0 {
		limit = defaultLimit
	}
	limit = min(limit, maxLimit)
	p := Page{Total: len(all), Offset: offset}
	if offset >= len(all) {
		return []T{}, p, nil
	}
	end := min(offset+limit, len(all))
	p.More = end < len(all)
	return all[offset:end], p, nil
}

type SourceInfo struct {
	ID            int64   `json:"id"`
	Name          string  `json:"name"`
	Kind          string  `json:"kind"`
	Enabled       bool    `json:"enabled"`
	Status        string  `json:"status" jsonschema:"connected, disconnected or error"`
	AgentID       *int64  `json:"agent_id" jsonschema:"the agent this source's messages go to"`
	Account       string  `json:"account"`
	LastReadAt    *string `json:"last_read_at"`
	LastError     string  `json:"last_error"`
	FilterMode    string  `json:"filter_mode" jsonschema:"all chats, only the selected ones (allow), or all but them (block)"`
	SelectedChats int     `json:"selected_chats"`
	SyncMinutes   *int    `json:"sync_minutes" jsonschema:"how often it is read; null uses the server's default"`
	Instructions  string  `json:"instructions"`
}

type SourceList struct {
	Sources []SourceInfo `json:"sources"`
	Notice  string       `json:"notice"`
}

type ChatSummary struct {
	Name          string  `json:"name"`
	Kind          string  `json:"kind" jsonschema:"person, group or channel"`
	Selected      bool    `json:"selected" jsonschema:"on the source's allow or block list"`
	LastMessageAt *string `json:"last_message_at"`
}

type ChatList struct {
	Chats  []ChatSummary `json:"chats"`
	Page   Page          `json:"page"`
	Notice string        `json:"notice"`
}

type AgentSummary struct {
	ID              int64    `json:"id"`
	Name            string   `json:"name"`
	Kind            string   `json:"kind"`
	Model           string   `json:"model"`
	BaseURL         string   `json:"base_url"`
	Areas           []string `json:"areas"`
	HasAPIKey       bool     `json:"has_api_key"`
	Instructions    string   `json:"instructions"`
	SystemPrompt    string   `json:"system_prompt" jsonschema:"empty when the agent uses the default"`
	ContextTemplate string   `json:"context_template" jsonschema:"empty when the agent uses the default"`
	SourceIDs       []int64  `json:"source_ids" jsonschema:"the sources routed to this agent"`
}

type AgentList struct {
	Agents []AgentSummary `json:"agents"`
}

type ModeSummary struct {
	ID           int64  `json:"id"`
	Name         string `json:"name"`
	Instructions string `json:"instructions"`
	Active       bool   `json:"active"`
	AgentID      *int64 `json:"agent_id" jsonschema:"the agent it applies to; null for every agent"`
}

type ModeList struct {
	Modes []ModeSummary `json:"modes"`
}

type HealthIssue struct {
	Area     string `json:"area"`
	Severity string `json:"severity" jsonschema:"error, warning or info"`
	Subject  string `json:"subject"`
	Message  string `json:"message"`
	Fix      string `json:"fix"`
	Link     string `json:"link" jsonschema:"the page of the app where it is fixed"`
}

type HealthReport struct {
	Issues    []HealthIssue `json:"issues"`
	Errors    int           `json:"errors"`
	Warnings  int           `json:"warnings"`
	CheckedAt string        `json:"checked_at"`
	Notice    string        `json:"notice"`
}

type StatsDay struct {
	Date  string `json:"date"`
	Count int    `json:"count"`
}

type StatsSource struct {
	SourceID int64 `json:"source_id"`
	Tasks    int   `json:"tasks"`
	Facts    int   `json:"facts"`
}

type Stats struct {
	Days    []StatsDay    `json:"days" jsonschema:"proposals per day in the owner's time zone, oldest first"`
	Sources []StatsSource `json:"sources" jsonschema:"proposals per source, most first"`
}
