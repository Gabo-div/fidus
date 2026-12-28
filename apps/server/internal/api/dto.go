package api

import (
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/activity"
	"github.com/Gabo-div/n8n-assistant/server/internal/chat"
	"github.com/Gabo-div/n8n-assistant/server/internal/integrations"
	"github.com/Gabo-div/n8n-assistant/server/internal/memory"
	"github.com/Gabo-div/n8n-assistant/server/internal/modes"
	"github.com/Gabo-div/n8n-assistant/server/internal/outputs"
	"github.com/Gabo-div/n8n-assistant/server/internal/providers"
	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
	"github.com/Gabo-div/n8n-assistant/server/internal/tasks"
)

type ErrorResponse struct {
	Error string `json:"error"`
	// CodeRequired asks for the request again with a fresh authenticator code.
	CodeRequired bool `json:"code_required,omitempty"`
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
	// Closed lists the refs no integration may be given, whatever it is granted.
	Closed []string `json:"closed,omitempty"`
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

type SettleChatRequest struct {
	Settled bool `json:"settled"`
}

// SendChatRequest is the owner's message: text, pictures (base64) or both.
type SendChatRequest struct {
	Text   string   `json:"text" binding:"max=8000"`
	Images []string `json:"images,omitempty" binding:"max=4"`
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

// AccessToken is one outside agent's MCP access; ProviderID null means it sees everything.
type AccessToken struct {
	ID         int64      `json:"id"`
	Name       string     `json:"name"`
	ProviderID *int64     `json:"provider_id" tstype:"number | null"`
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt *time.Time `json:"last_used_at" tstype:"string | null"`
}

type AccessTokenList struct {
	Tokens []AccessToken `json:"tokens"`
}

type CreateAccessTokenRequest struct {
	Name       string `json:"name" binding:"required,max=60"`
	ProviderID *int64 `json:"provider_id" binding:"omitempty,min=1" tstype:"number | null"`
}

// CreatedAccessToken is the only answer that carries the secret.
type CreatedAccessToken struct {
	Token  AccessToken `json:"token"`
	Secret string      `json:"secret"`
}

type IntegrationList struct {
	// Enabled is false when the server runs without integrations; nothing else about them answers then.
	Enabled bool `json:"enabled"`
	// Paused stops every integration, whatever each one's own pause says.
	Paused       bool          `json:"paused"`
	Integrations []Integration `json:"integrations"`
}

type Integration struct {
	ID       int64                 `json:"id"`
	Name     string                `json:"name"`
	Manifest integrations.Manifest `json:"manifest"`
	// Pending is what the program asks for now, waiting for the owner.
	Pending     *integrations.Manifest `json:"pending" tstype:"integrations.Manifest | null"`
	Paused      bool                   `json:"paused"`
	PauseReason string                 `json:"pause_reason"`
	Limits      IntegrationLimits      `json:"limits"`
	Grants      []IntegrationGrant     `json:"grants"`
	Keys        []IntegrationKey       `json:"keys"`
	// LastSeenAt is the last time one of the keys that still work was used.
	LastSeenAt *time.Time `json:"last_seen_at" tstype:"string | null"`
	CreatedAt  time.Time  `json:"created_at"`
	// Bot is the Telegram bot account the integration speaks as, apart from the owner's accounts.
	Bot *IntegrationBot `json:"bot" tstype:"IntegrationBot | null"`
}

// IntegrationBot is an integration's own bot account; its token is never part of an answer.
type IntegrationBot struct {
	SourceID int64  `json:"source_id"`
	Username string `json:"username"`
	// OwnerName is empty until the owner pressed Start.
	OwnerName string         `json:"owner_name"`
	Status    sources.Status `json:"status"`
	LastError string         `json:"last_error"`
}

// SetBotRequest is a token from @BotFather and, to be allowed, an authenticator code.
type SetBotRequest struct {
	Token string `json:"token" binding:"required,max=200"`
	Code  string `json:"code,omitempty" binding:"max=10"`
}

// BotStartRequest asks for another link to press Start with.
type BotStartRequest struct {
	Code string `json:"code,omitempty" binding:"max=10"`
}

// BotStartLink opens the bot's chat with the code to press Start with. It works once.
type BotStartLink struct {
	URL       string    `json:"url"`
	ExpiresAt time.Time `json:"expires_at"`
}

// SetBotAnswer is the integration with a new link to press Start with, or null when the bot kept its owner.
type SetBotAnswer struct {
	Integration `tstype:",extends"`
	Start       *BotStartLink `json:"start" tstype:"BotStartLink | null"`
}

type IntegrationLimits struct {
	PerMinute       int `json:"per_minute"`
	PerDay          int `json:"per_day"`
	PerChatMinute   int `json:"per_chat_minute"`
	NewChatsPerHour int `json:"new_chats_per_hour"`
}

type IntegrationGrant struct {
	SourceID     int64                     `json:"source_id"`
	AllChats     bool                      `json:"all_chats"`
	Chats        []string                  `json:"chats"`
	Capabilities []integrations.Capability `json:"capabilities"`
	CommandsFrom integrations.CommandsFrom `json:"commands_from" tstype:"'owner' | 'people' | 'anyone'"`
	People       []string                  `json:"people"`
	AskFirst     bool                      `json:"ask_first"`
}

// IntegrationKey is what is known about a key; the secret is not kept.
type IntegrationKey struct {
	ID         int64      `json:"id"`
	CreatedAt  time.Time  `json:"created_at"`
	ExpiresAt  *time.Time `json:"expires_at" tstype:"string | null"`
	LastUsedAt *time.Time `json:"last_used_at" tstype:"string | null"`
}

// GrantChoice is what the owner chose for one account; ask_first is on unless it is sent as false.
type GrantChoice struct {
	AllChats     bool                      `json:"all_chats"`
	Chats        []string                  `json:"chats,omitempty" binding:"max=2000,dive,max=256"`
	Capabilities []integrations.Capability `json:"capabilities" binding:"max=50"`
	CommandsFrom integrations.CommandsFrom `json:"commands_from,omitempty" tstype:"'owner' | 'people' | 'anyone'"`
	People       []string                  `json:"people,omitempty" binding:"max=2000,dive,max=256"`
	AskFirst     *bool                     `json:"ask_first,omitempty"`
}

type SetupGrant struct {
	SourceID    int64 `json:"source_id" binding:"required,min=1"`
	GrantChoice `tstype:",extends"`
}

// CreateIntegrationRequest and the other requests with a code need one only when they give more access; the first
// answer to one that does says code_required.
type CreateIntegrationRequest struct {
	Name     string                `json:"name"`
	Manifest integrations.Manifest `json:"manifest"`
	Grants   []SetupGrant          `json:"grants,omitempty" binding:"max=100,dive"`
	Code     string                `json:"code,omitempty" binding:"max=10"`
}

// IntegrationSecret is the only kind of answer that carries a key's secret.
type IntegrationSecret struct {
	Integration Integration `json:"integration"`
	Secret      string      `json:"secret"`
}

type PauseIntegrationsRequest struct {
	Paused *bool `json:"paused" binding:"required" tstype:"boolean,required"`
}

type SetLimitsRequest struct {
	IntegrationLimits `tstype:",extends"`
	Code              string `json:"code,omitempty" binding:"max=10"`
}

// GrantRequest replaces what an integration has on one account.
type GrantRequest struct {
	GrantChoice `tstype:",extends"`
	Code        string `json:"code,omitempty" binding:"max=10"`
}

type IssueKeyRequest struct {
	// KeepOldHours is how long the current key keeps working.
	KeepOldHours *int   `json:"keep_old_hours" binding:"required,min=0,max=24" tstype:"number,required"`
	Code         string `json:"code,omitempty" binding:"max=10"`
}

// DecideChangeRequest answers a change request; seen is the manifest the owner read.
type DecideChangeRequest struct {
	Seen *integrations.Manifest `json:"seen" binding:"required" tstype:"integrations.Manifest,required"`
	Code string                 `json:"code,omitempty" binding:"max=10"`
}

type IntegrationLog struct {
	Entries []IntegrationLogEntry `json:"entries"`
}

type IntegrationLogEntry struct {
	ID       int64     `json:"id"`
	At       time.Time `json:"at"`
	Action   string    `json:"action"`
	Result   string    `json:"result"`
	Reason   string    `json:"reason"`
	SourceID *int64    `json:"source_id" tstype:"number | null"`
	ChatRef  string    `json:"chat_ref"`
	ChatName string    `json:"chat_name"`
}

// ApprovalList is what waits for the owner's click, the oldest first.
type ApprovalList struct {
	Approvals []Approval `json:"approvals"`
}

// Approval is one message or action a program asks the owner to allow. Its text is the program's own.
type Approval struct {
	ID              int64                     `json:"id"`
	Kind            integrations.ApprovalKind `json:"kind" tstype:"'send' | 'confirmation'"`
	IntegrationID   int64                     `json:"integration_id"`
	IntegrationName string                    `json:"integration_name"`
	SourceName      string                    `json:"source_name"`
	ChatName        string                    `json:"chat_name"`
	ChatKind        string                    `json:"chat_kind" tstype:"'' | 'person' | 'group' | 'channel'"`
	Text            string                    `json:"text"`
	Quoted          *ApprovalQuote            `json:"quoted" tstype:"ApprovalQuote | null,required"`
	File            *ApprovalFile             `json:"file" tstype:"ApprovalFile | null,required"`
	AskedAt         time.Time                 `json:"asked_at"`
	ExpiresAt       time.Time                 `json:"expires_at"`
}

// ApprovalFile describes the file of a message that waits.
type ApprovalFile struct {
	Kind string `json:"kind"`
	MIME string `json:"mime"` // what the program said it is
	Name string `json:"name"`
	Size int64  `json:"size"`
	// Preview says the file route shows it in place, as a picture, rather than saving it.
	Preview bool `json:"preview"`
}

// ApprovalQuote is the message a waiting one answers.
type ApprovalQuote struct {
	By    string   `json:"by" tstype:"'owner' | 'other' | 'unknown'"`
	Text  string   `json:"text"`
	Files []string `json:"files"`
}
