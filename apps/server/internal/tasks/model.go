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

// Repeat is how often a task comes back once the owner finishes it.
type Repeat string

const (
	RepeatNone    Repeat = ""
	RepeatDaily   Repeat = "daily"
	RepeatWeekly  Repeat = "weekly"
	RepeatMonthly Repeat = "monthly"
	RepeatYearly  Repeat = "yearly"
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
	AgentID *int64 `json:"agent_id,omitempty"`
	// Confidence is how sure the agent was, 0 to 100; AutoAccepted means it skipped review for it, until the owner moves
	// or edits the task.
	Confidence   *int `json:"confidence,omitempty"`
	AutoAccepted bool `json:"auto_accepted,omitempty"`
	// Repeat brings the next one into To do, with the next date, when the owner moves this one to done.
	Repeat Repeat `json:"repeat,omitempty"`
	// SnoozedUntil hides the task from the board and the summaries until then; it is never cleared when it passes.
	SnoozedUntil *time.Time `json:"snoozed_until,omitempty"`
	CreatedAt    time.Time  `json:"created_at"`
	UpdatedAt    time.Time  `json:"updated_at"`
}

// Snoozed is true while the owner wants the task out of sight.
func (t Task) Snoozed(now time.Time) bool { return t.SnoozedUntil != nil && t.SnoozedUntil.After(now) }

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

// Reason is why the owner discarded a proposal.
type Reason string

const (
	ReasonNone      Reason = ""
	ReasonNotMine   Reason = "not_mine"
	ReasonNoise     Reason = "noise"
	ReasonDone      Reason = "done"
	ReasonDuplicate Reason = "duplicate"
)

// Discarded is a proposal the owner discarded, kept for the agent that made it.
type Discarded struct {
	ID        int64     `json:"id"`
	AgentID   int64     `json:"agent_id"`
	Title     string    `json:"title"`
	Reason    Reason    `json:"reason"`
	Note      string    `json:"note"`
	CreatedAt time.Time `json:"created_at"`
}
