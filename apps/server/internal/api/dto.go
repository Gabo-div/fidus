package api

import (
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/activity"
	"github.com/Gabo-div/n8n-assistant/server/internal/chat"
	"github.com/Gabo-div/n8n-assistant/server/internal/memory"
	"github.com/Gabo-div/n8n-assistant/server/internal/modes"
	"github.com/Gabo-div/n8n-assistant/server/internal/outputs"
	"github.com/Gabo-div/n8n-assistant/server/internal/providers"
	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
	"github.com/Gabo-div/n8n-assistant/server/internal/tasks"
)

type ErrorResponse struct {
	Error string `json:"error"`
}

type Health struct {
	OK bool `json:"ok"`
}

type LoginRequest struct {
	Username string `json:"username" binding:"max=100"`
	Password string `json:"password" binding:"max=1024"`
	Code     string `json:"code" binding:"max=10"`
}

type Me struct {
	Username string `json:"username"`
}

type TaskList struct {
	Tasks []tasks.Task `json:"tasks"`
}

type CreateTaskRequest struct {
	Title    string       `json:"title" binding:"required,max=500"`
	Status   tasks.Status `json:"status,omitempty" binding:"omitempty,oneof=review todo doing waiting likely_done done"`
	Notes    string       `json:"notes,omitempty" binding:"max=20000"`
	Area     string       `json:"area,omitempty" binding:"max=100"`
	Priority string       `json:"priority,omitempty" binding:"omitempty,oneof=low medium high"`
	Due      *time.Time   `json:"due,omitempty"`
	// Repeat needs a date.
	Repeat tasks.Repeat `json:"repeat,omitempty" binding:"omitempty,oneof=daily weekly monthly yearly"`
}

type UpdateTaskRequest struct {
	Title    *string    `json:"title,omitempty" binding:"omitempty,min=1,max=500"`
	Notes    *string    `json:"notes,omitempty" binding:"omitempty,max=20000"`
	Area     *string    `json:"area,omitempty" binding:"omitempty,max=100"`
	Priority *string    `json:"priority,omitempty" binding:"omitempty,oneof=none low medium high"`
	Due      *time.Time `json:"due,omitempty"`
	ClearDue bool       `json:"clear_due,omitempty"`
	// Repeat "none" stops it; a repeating task needs a date.
	Repeat *string `json:"repeat,omitempty" binding:"omitempty,oneof=none daily weekly monthly yearly" tstype:"tasks.Repeat | 'none'"`
}

// SnoozeTaskRequest hides a task until a time in the future; null wakes it now.
type SnoozeTaskRequest struct {
	Until *time.Time `json:"until" tstype:"string | null"`
}

type MoveTaskRequest struct {
	Status tasks.Status `json:"status" binding:"required,oneof=review todo doing waiting likely_done done"`
	// AfterID places the task right after that one; omit it to place the task first.
	AfterID *int64 `json:"after_id,omitempty"`
}

type FactList struct {
	Facts []memory.Fact `json:"facts"`
}

type CreateFactRequest struct {
	Text string `json:"text" binding:"required,max=2000"`
	Area string `json:"area,omitempty" binding:"max=100"`
}

type UpdateFactRequest struct {
	Text *string `json:"text,omitempty" binding:"omitempty,min=1,max=2000"`
	Area *string `json:"area,omitempty" binding:"omitempty,max=100"`
}

type ProviderList struct {
	Providers []providers.Provider `json:"providers"`
}

type CreateProviderRequest struct {
	Name    string         `json:"name" binding:"required,max=100"`
	Kind    providers.Kind `json:"kind" binding:"required,oneof=openai claude_code"`
	BaseURL string         `json:"base_url" binding:"required,http_url,max=500"`
	Model   string         `json:"model" binding:"required,max=200"`
	APIKey  string         `json:"api_key,omitempty" binding:"max=4096"`
	Areas   []string       `json:"areas,omitempty" binding:"omitempty,max=50,dive,max=100"`

	Instructions    string `json:"instructions,omitempty" binding:"max=4000"`
	SystemPrompt    string `json:"system_prompt,omitempty" binding:"max=20000"`
	ContextTemplate string `json:"context_template,omitempty" binding:"max=20000"`
}

// ModelsRequest lists the models of an agent being set up; ProviderID lets an unchanged agent reuse its saved key.
type ModelsRequest struct {
	Kind       providers.Kind `json:"kind" binding:"required,oneof=openai claude_code"`
	BaseURL    string         `json:"base_url" binding:"required,http_url,max=500"`
	APIKey     string         `json:"api_key,omitempty" binding:"max=4096"`
	ProviderID *int64         `json:"provider_id,omitempty"`
}

type UpdateProviderRequest struct {
	Name        *string   `json:"name,omitempty" binding:"omitempty,min=1,max=100"`
	BaseURL     *string   `json:"base_url,omitempty" binding:"omitempty,http_url,max=500"`
	Model       *string   `json:"model,omitempty" binding:"omitempty,min=1,max=200"`
	APIKey      *string   `json:"api_key,omitempty" binding:"omitempty,max=4096"`
	ClearAPIKey bool      `json:"clear_api_key,omitempty"`
	Areas       *[]string `json:"areas,omitempty" binding:"omitempty,max=50,dive,max=100"`

	// An empty system_prompt or context_template restores the default.
	Instructions    *string `json:"instructions,omitempty" binding:"omitempty,max=4000"`
	SystemPrompt    *string `json:"system_prompt,omitempty" binding:"omitempty,max=20000"`
	ContextTemplate *string `json:"context_template,omitempty" binding:"omitempty,max=20000"`
}

// PromptDefaults are what an agent's prompts start from, and the placeholders its templates may use.
type PromptDefaults struct {
	System       string              `json:"system"`
	Context      string              `json:"context"`
	AnswerFormat string              `json:"answer_format"`
	Placeholders []PromptPlaceholder `json:"placeholders"`
}

type PromptPlaceholder struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

type SourceList struct {
	Sources []sources.Source `json:"sources"`
	// DefaultSyncMinutes applies to sources without their own sync_minutes.
	DefaultSyncMinutes int `json:"default_sync_minutes"`
}

type CreateSourceRequest struct {
	Name         string       `json:"name" binding:"required,max=100"`
	Kind         sources.Kind `json:"kind" binding:"required,oneof=gmail telegram whatsapp github jira bitbucket slack discord feed"`
	Enabled      bool         `json:"enabled,omitempty"`
	ProviderID   *int64       `json:"provider_id,omitempty" binding:"omitempty,min=1"`
	SyncMinutes  *int         `json:"sync_minutes,omitempty" binding:"omitempty,min=1,max=1440"`
	Instructions string       `json:"instructions,omitempty" binding:"max=2000"`
}

type UpdateSourceRequest struct {
	Name             *string `json:"name,omitempty" binding:"omitempty,min=1,max=100"`
	Enabled          *bool   `json:"enabled,omitempty"`
	ProviderID       *int64  `json:"provider_id,omitempty" binding:"omitempty,min=1"`
	ClearProvider    bool    `json:"clear_provider,omitempty"`
	SyncMinutes      *int    `json:"sync_minutes,omitempty" binding:"omitempty,min=1,max=1440"`
	ClearSyncMinutes bool    `json:"clear_sync_minutes,omitempty"`
	Instructions     *string `json:"instructions,omitempty" binding:"omitempty,max=2000"`
	// ArchiveDays is how long what the source reads is kept for its agent's chat; 0 keeps nothing.
	ArchiveDays *int `json:"archive_days,omitempty" binding:"omitempty,min=0,max=365"`
}

type TaskDetail struct {
	Task    tasks.Task      `json:"task"`
	Context []tasks.Context `json:"context"`
	// Updates are the notes agents added from later messages, newest first.
	Updates []activity.Entry `json:"updates"`
}

type ModeList struct {
	Modes []modes.Mode `json:"modes"`
}

type CreateModeRequest struct {
	Name         string `json:"name" binding:"required,max=60"`
	Instructions string `json:"instructions" binding:"required,max=2000"`
	ProviderID   *int64 `json:"provider_id,omitempty"`
}

type UpdateModeRequest struct {
	Name          *string `json:"name,omitempty" binding:"omitempty,min=1,max=60"`
	Instructions  *string `json:"instructions,omitempty" binding:"omitempty,min=1,max=2000"`
	ProviderID    *int64  `json:"provider_id,omitempty"`
	ClearProvider bool    `json:"clear_provider,omitempty"`
	Active        *bool   `json:"active,omitempty"`
}

type ActivityList struct {
	Activity []activity.Entry `json:"activity"`
}

type ChatList struct {
	Chats []sources.Chat `json:"chats"`
	// Syncing is true while a newly linked account is still sending its chats; Progress is 0 to 100.
	Syncing  bool `json:"syncing"`
	Progress int  `json:"progress"`
}

type SetFilterRequest struct {
	Mode  sources.FilterMode `json:"mode" binding:"required,oneof=all allow block"`
	Chats []string           `json:"chats,omitempty" binding:"max=2000,dive,min=1,max=256"`
}

// ConnectRequest carries what the owner pasted for a source that signs in with a token or key.
type ConnectRequest struct {
	Fields map[string]string `json:"fields" binding:"required,min=1,max=6,dive,keys,max=40,endkeys,max=65536"`
}

// TestRequest sends a source's request once with what the owner wrote, without keeping it. Cursor fills {{cursor}}.
type TestRequest struct {
	Fields map[string]string `json:"fields" binding:"required,min=1,max=6,dive,keys,max=40,endkeys,max=65536"`
	Cursor string            `json:"cursor,omitempty" binding:"max=4096"`
}

// TestResponse is the whole exchange: the answer as far as it got, how long it took, and what would be read from it.
type TestResponse struct {
	Status      int               `json:"status"`
	DurationMS  float64           `json:"duration_ms"`
	ContentType string            `json:"content_type"`
	Size        int               `json:"size"`
	Headers     map[string]string `json:"headers"`
	Body        string            `json:"body"`
	Clipped     bool              `json:"clipped"`
	Messages    []TestMessage     `json:"messages"`
	Cursor      string            `json:"cursor"`
	Logs        []string          `json:"logs"`
	Error       string            `json:"error"`
}

type TestMessage struct {
	ID       string    `json:"id"`
	Chat     string    `json:"chat"`
	ChatName string    `json:"chat_name"`
	From     string    `json:"from"`
	Subject  string    `json:"subject"`
	Text     string    `json:"text"`
	Link     string    `json:"link"`
	At       time.Time `json:"at"`
}

// ManifestResponse is the app definition the owner pastes into a service before connecting, such as Slack's.
type ManifestResponse struct {
	Manifest string `json:"manifest"`
}

type ConnectResponse struct {
	AuthURL string `json:"auth_url,omitempty"`
	Step    string `json:"step,omitempty"`
}

// LinkStatus is where linking a WhatsApp or Telegram source stands.
type LinkStatus struct {
	Step    string `json:"step"`
	QR      string `json:"qr,omitempty"`
	Hint    string `json:"hint,omitempty"`
	Message string `json:"message,omitempty"`
}

// LinkError is a sign-in answer the owner can correct, with the step the sign-in is now at.
type LinkError struct {
	Error string `json:"error"`
	Step  string `json:"step"`
}

type LinkRequest struct {
	Value string `json:"value" binding:"required,max=256"`
}

type OutputList struct {
	Outputs []outputs.Output `json:"outputs"`
}

type CreateOutputRequest struct {
	Name  string   `json:"name" binding:"required,max=100"`
	Token string   `json:"token" binding:"required,max=200"`
	Times []string `json:"times" binding:"required,max=8"`
	Days  []int    `json:"days" binding:"required,max=7"`
}

type UpdateOutputRequest struct {
	Name    *string  `json:"name,omitempty" binding:"omitempty,min=1,max=100"`
	Enabled *bool    `json:"enabled,omitempty"`
	Times   []string `json:"times,omitempty" binding:"omitempty,max=8"`
	Days    []int    `json:"days,omitempty" binding:"omitempty,max=7"`
}

type SyncResponse struct {
	New    int            `json:"new"`
	Tasks  int            `json:"tasks"`
	Facts  int            `json:"facts"`
	Source sources.Source `json:"source"`
}

type CreateChatRequest struct {
	ProviderID int64 `json:"provider_id" binding:"required,min=1"`
}

type RenameChatRequest struct {
	Title string `json:"title" binding:"max=120"`
}

type SendChatRequest struct {
	Text string `json:"text" binding:"required,max=8000"`
}

type ConversationList struct {
	Conversations []chat.Conversation `json:"conversations"`
}

type ConversationDetail struct {
	Conversation chat.Conversation `json:"conversation"`
	Messages     []chat.Message    `json:"messages"`
}

// SendChatResponse holds the messages one turn added: the owner's, what the agent read, and its answer.
type SendChatResponse struct {
	Messages []chat.Message `json:"messages"`
}

type ExplainDiscardRequest struct {
	Reason tasks.Reason `json:"reason" binding:"omitempty,oneof=not_mine noise done duplicate"`
	Note   string       `json:"note" binding:"max=300"`
}

type DiscardList struct {
	Discards []tasks.Discarded `json:"discards"`
}

// ReviewSettings is when an agent's task skips review: at or above AutoAccept, from 50 to 100; null keeps every task
// for review.
type ReviewSettings struct {
	AutoAccept *int `json:"auto_accept" binding:"omitempty,min=50,max=100" tstype:"number | null"`
}

// AccessTokenChat names one stored chat a write-enabled MCP token is allowed to message.
type AccessTokenChat struct {
	SourceID int64  `json:"source_id" binding:"required,min=1"`
	ChatRef  string `json:"chat_ref" binding:"required,min=1,max=256"`
}

// AccessToken is one outside agent's MCP access; ProviderID null means it sees everything.
type AccessToken struct {
	ID                int64             `json:"id"`
	Name              string            `json:"name"`
	ProviderID        *int64            `json:"provider_id" tstype:"number | null"`
	AllowWhatsAppSend bool              `json:"allow_whatsapp_send"`
	AllowTelegramSend bool              `json:"allow_telegram_send"`
	WriteChats        []AccessTokenChat `json:"write_chats"`
	CreatedAt         time.Time         `json:"created_at"`
	LastUsedAt        *time.Time        `json:"last_used_at" tstype:"string | null"`
}

type AccessTokenList struct {
	Tokens []AccessToken `json:"tokens"`
}

type CreateAccessTokenRequest struct {
	Name              string            `json:"name" binding:"required,max=60"`
	ProviderID        *int64            `json:"provider_id" binding:"omitempty,min=1" tstype:"number | null"`
	AllowWhatsAppSend bool              `json:"allow_whatsapp_send,omitempty"`
	AllowTelegramSend bool              `json:"allow_telegram_send,omitempty"`
	WriteChats        []AccessTokenChat `json:"write_chats,omitempty" binding:"omitempty,max=50,dive"`
}

// CreatedAccessToken is the only answer that carries the secret.
type CreatedAccessToken struct {
	Token  AccessToken `json:"token"`
	Secret string      `json:"secret"`
}
