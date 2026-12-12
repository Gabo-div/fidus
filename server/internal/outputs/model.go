package outputs

import "time"

type Kind string

const KindTelegram Kind = "telegram"

type Status string

const (
	// StatusPending waits for the owner to press Start in the bot chat.
	StatusPending   Status = "pending"
	StatusConnected Status = "connected"
	StatusError     Status = "error"
)

// Output is where Fidus sends the summary, and when: Times are "HH:MM" in the owner's timezone, Days are 0 (Sunday) to 6.
type Output struct {
	ID         int64      `json:"id"`
	Name       string     `json:"name"`
	Kind       Kind       `json:"kind"`
	Enabled    bool       `json:"enabled"`
	Times      []string   `json:"times"`
	Days       []int      `json:"days"`
	Status     Status     `json:"status"`
	Account    string     `json:"account"`
	LastSentAt *time.Time `json:"last_sent_at,omitempty"`
	LastError  string     `json:"last_error"`
	CreatedAt  time.Time  `json:"created_at"`
	UpdatedAt  time.Time  `json:"updated_at"`
}

// LinkStatus tells the owner how to finish linking: open URL and press Start.
type LinkStatus struct {
	Status Status `json:"status"`
	URL    string `json:"url,omitempty"`
}
