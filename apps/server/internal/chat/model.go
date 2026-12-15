package chat

import "time"

type Conversation struct {
	ID         int64     `json:"id"`
	ProviderID int64     `json:"provider_id"`
	Title      string    `json:"title"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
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
	ID        int64     `json:"id"`
	Role      Role      `json:"role"`
	Text      string    `json:"text"`
	Actions   []Action  `json:"actions,omitempty"`
	CreatedAt time.Time `json:"created_at"`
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
