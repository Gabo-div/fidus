package activity

import "time"

type Kind string

const (
	KindTaskProposed Kind = "task_proposed"
	KindTaskCreated  Kind = "task_created"
	KindTaskAccepted Kind = "task_accepted"
	// KindTaskAutoAccepted follows the proposal of a task the agent was sure enough of to skip review.
	KindTaskAutoAccepted Kind = "task_auto_accepted"
	KindTaskDiscarded    Kind = "task_discarded"
	KindTaskMoved        Kind = "task_moved"
	KindTaskUpdated      Kind = "task_updated"
	KindFactProposed     Kind = "fact_proposed"
	KindFactConfirmed    Kind = "fact_confirmed"
	KindMCPMessageSent   Kind = "mcp_message_sent"
)

type Entry struct {
	ID       int64     `json:"id"`
	At       time.Time `json:"at"`
	Kind     Kind      `json:"kind"`
	Subject  string    `json:"subject"`
	Detail   string    `json:"detail"`
	TaskID   *int64    `json:"task_id" tstype:"number | null"`
	FactID   *int64    `json:"fact_id" tstype:"number | null"`
	SourceID *int64    `json:"source_id" tstype:"number | null"`
}

type Day struct {
	Date  string `json:"date"`
	Count int    `json:"count"`
}

type SourceCount struct {
	SourceID int64 `json:"source_id"`
	Tasks    int   `json:"tasks"`
	Facts    int   `json:"facts"`
}

type Proposals struct {
	Days    []Day         `json:"days"`
	Sources []SourceCount `json:"sources"`
}
