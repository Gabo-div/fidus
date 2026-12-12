package providers

import "time"

type Kind string

const (
	KindOpenAI     Kind = "openai"
	KindClaudeCode Kind = "claude_code"
)

type Provider struct {
	ID        int64     `json:"id"`
	Name      string    `json:"name"`
	Kind      Kind      `json:"kind"`
	BaseURL   string    `json:"base_url"`
	Model     string    `json:"model"`
	HasAPIKey bool      `json:"has_api_key"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}
