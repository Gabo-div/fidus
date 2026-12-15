package tasks

import "time"

type Status string

const (
	StatusReview  Status = "review"
	StatusTodo    Status = "todo"
	StatusDoing   Status = "doing"
	StatusWaiting Status = "waiting"
	// StatusLikelyDone is set when an agent reads that a task was finished; only the owner moves it to done.
	StatusLikelyDone Status = "likely_done"
	StatusDone       Status = "done"
)

type Task struct {
	ID       int64      `json:"id"`
	Title    string     `json:"title"`
	Notes    string     `json:"notes"`
	Status   Status     `json:"status"`
	Area     string     `json:"area"`
	Priority string     `json:"priority"`
	Due      *time.Time `json:"due,omitempty"`
	// ProposedDue is a new date an agent read in later messages; only the owner moves it to Due.
	ProposedDue *time.Time `json:"proposed_due,omitempty"`
	Position    float64    `json:"position"`
	SourceID    *int64     `json:"source_id" tstype:"number | null"`
	// AgentID is the agent of the deleted source that made the task, which keeps it in that agent's lane.
	AgentID   *int64    `json:"agent_id,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

type ContextKind string

const (
	ContextEmail   ContextKind = "email"
	ContextMessage ContextKind = "message"
)

// Context is a snippet of the original message a proposed task came from.
type Context struct {
	ID       int64       `json:"id"`
	Kind     ContextKind `json:"kind"`
	Author   string      `json:"author"`
	Subject  string      `json:"subject"`
	Body     string      `json:"body"`
	Link     string      `json:"link"`
	SentAt   time.Time   `json:"sent_at"`
	SourceID *int64      `json:"source_id" tstype:"number | null"`
}
