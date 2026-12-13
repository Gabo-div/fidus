package providers

import "time"

type Kind string

const (
	KindOpenAI     Kind = "openai"
	KindClaudeCode Kind = "claude_code"
)

type Provider struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	Kind      Kind   `json:"kind"`
	BaseURL   string `json:"base_url"`
	Model     string `json:"model"`
	HasAPIKey bool   `json:"has_api_key"`
	// Areas are the ones this agent picks from, and the hand-made tasks and facts it is shown.
	Areas     []string  `json:"areas"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}
