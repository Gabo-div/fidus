package memory

import "time"

type Status string

const (
	StatusProposed  Status = "proposed"
	StatusConfirmed Status = "confirmed"
)

type Fact struct {
	ID        int64     `json:"id"`
	Text      string    `json:"text"`
	Area      string    `json:"area"`
	Status    Status    `json:"status"`
	Source    string    `json:"source"`
	SourceID  *int64    `json:"source_id" tstype:"number | null"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}
