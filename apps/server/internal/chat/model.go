package chat

import (
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/tasks"
)

type Conversation struct {
	ID         int64     `json:"id"`
	ProviderID int64     `json:"provider_id"`
	Title      string    `json:"title"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
	// WorkingSince is when the turn the agent is answering began; nil when none runs.
	WorkingSince *time.Time `json:"working_since,omitempty"`
	// Settled conversations leave the main list until the owner writes in them again.
	Settled bool `json:"settled"`
	// Unread is an answer the owner has not opened yet.
	Unread bool `json:"unread"`
}

type Role string

const (
	RoleOwner Role = "owner"
	RoleAgent Role = "agent"
	// RoleTool is what a read returned or what happened to an action; the agent sees it as untrusted.
	RoleTool Role = "tool"
)

type ActionStatus string

const (
	ActionPending   ActionStatus = "pending"
	ActionApplied   ActionStatus = "applied"
	ActionDismissed ActionStatus = "dismissed"
	ActionFailed    ActionStatus = "failed"
)

// Action is a change an agent proposed; only the owner applies it.
type Action struct {
	ID      int64          `json:"id"`
	Tool    string         `json:"tool"`
	Args    map[string]any `json:"args" tstype:"{ [key: string]: unknown }"`
	Summary string         `json:"summary"`
	Status  ActionStatus   `json:"status"`
	Error   string         `json:"error,omitempty"`
}

type Message struct {
	ID      int64    `json:"id"`
	Role    Role     `json:"role"`
	Text    string   `json:"text"`
	Actions []Action `json:"actions,omitempty"`
	// Images are the pictures the owner attached; each is served from the conversation's images.
	Images []ImageRef `json:"images,omitempty"`
	// Cards are the kept messages an agent reply cites as [m12], in the order it cites them. Only messages a read in
	// the same conversation found, still kept and from the agent's own sources, become cards.
	Cards []Card `json:"cards,omitempty"`
	// Tasks are the tasks an agent reply cites as [t3], as they are now, only those in the agent's lane.
	Tasks     []TaskCard `json:"tasks,omitempty"`
	CreatedAt time.Time  `json:"created_at"`
}

type ImageRef struct {
	ID   int64  `json:"id"`
	MIME string `json:"mime"`
}

// TaskCard is a task an agent reply cites; it links to the task on the board.
type TaskCard struct {
	Ref      string       `json:"ref"`
	ID       int64        `json:"id"`
	Title    string       `json:"title"`
	Status   tasks.Status `json:"status"`
	Area     string       `json:"area,omitempty"`
	Priority string       `json:"priority,omitempty"`
	Due      *time.Time   `json:"due,omitempty"`
}

// Card is one kept message as the owner sees it under a reply. Its text is untrusted: it came from a source.
type Card struct {
	Ref        string    `json:"ref"`
	Source     string    `json:"source"`
	SourceKind string    `json:"source_kind"`
	Chat       string    `json:"chat"`
	Author     string    `json:"author"`
	FromOwner  bool      `json:"from_owner,omitempty"`
	Subject    string    `json:"subject,omitempty"`
	Body       string    `json:"body"`
	Link       string    `json:"link,omitempty"`
	SentAt     time.Time `json:"sent_at"`
}

// Context is what the panel beside a conversation shows: the agent, what it reads, and what it sees in its lane.
type Context struct {
	Agent   ContextAgent    `json:"agent"`
	Areas   []string        `json:"areas"`
	Sources []ContextSource `json:"sources"`
	Modes   []string        `json:"modes"`
	Lane    LaneCounts      `json:"lane"`
	Talk    TalkCounts      `json:"talk"`
}

type ContextAgent struct {
	ID              int64  `json:"id"`
	Name            string `json:"name"`
	Kind            string `json:"kind"`
	Model           string `json:"model"`
	HasInstructions bool   `json:"has_instructions"`
	CustomPrompt    bool   `json:"custom_prompt"`
}

type ContextSource struct {
	ID      int64  `json:"id"`
	Name    string `json:"name"`
	Kind    string `json:"kind"`
	Enabled bool   `json:"enabled"`
	Status  string `json:"status"`
}

// LaneCounts are what the agent can see: open tasks by kind of attention, and facts.
type LaneCounts struct {
	Open          int `json:"open"`
	Review        int `json:"review"`
	LikelyDone    int `json:"likely_done"`
	ProposedDates int `json:"proposed_dates"`
	Facts         int `json:"facts"`
	ProposedFacts int `json:"proposed_facts"`
	// Messages are what its sources keep for it to search.
	Messages int `json:"messages"`
}

type TalkCounts struct {
	Messages  int `json:"messages"`
	Pending   int `json:"pending"`
	Applied   int `json:"applied"`
	Dismissed int `json:"dismissed"`
}
