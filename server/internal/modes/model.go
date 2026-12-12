package modes

import "time"

// Mode is a situation the owner switches on and off, like a support rotation or exam week.
// While active, its instructions go to its agent, or to every agent when ProviderID is nil.
type Mode struct {
	ID           int64     `json:"id"`
	Name         string    `json:"name"`
	Instructions string    `json:"instructions"`
	Active       bool      `json:"active"`
	ProviderID   *int64    `json:"provider_id" tstype:"number | null"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}
