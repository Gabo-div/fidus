package memory

import "time"

type Status string

const (
	StatusProposed  Status = "proposed"
	StatusConfirmed Status = "confirmed"
)

type Fact struct {
	ID       int64  `json:"id"`
	Text     string `json:"text"`
	Area     string `json:"area"`
	Status   Status `json:"status"`
	Source   string `json:"source"`
	SourceID *int64 `json:"source_id" tstype:"number | null"`
	// AgentID is the agent of the deleted source that made the fact, which keeps it in that agent's lane.
	AgentID *int64 `json:"agent_id,omitempty"`
	// Replaces lists the confirmed facts a proposed merge deletes once the owner confirms it.
	Replaces  []int64   `json:"replaces"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}
