package sources

import "time"

type Kind string

const (
	KindGmail    Kind = "gmail"
	KindTelegram Kind = "telegram"
	KindWhatsApp Kind = "whatsapp"
)

type FilterMode string

const (
	FilterAll   FilterMode = "all"
	FilterAllow FilterMode = "allow"
	FilterBlock FilterMode = "block"
)

type Status string

const (
	StatusDisconnected Status = "disconnected"
	StatusConnected    Status = "connected"
	StatusError        Status = "error"
)

type ChatKind string

const (
	ChatPerson ChatKind = "person"
	ChatGroup  ChatKind = "group"
	// ChatChannel is a broadcast channel: only its admins post.
	ChatChannel ChatKind = "channel"
)

// Chat is a conversation a connector discovered; Selected means it is on the allow or block list.
type Chat struct {
	Ref           string     `json:"ref"`
	Name          string     `json:"name"`
	Kind          ChatKind   `json:"kind"`
	Selected      bool       `json:"selected"`
	LastMessageAt *time.Time `json:"last_message_at,omitempty"`
}

type Source struct {
	ID            int64      `json:"id"`
	Name          string     `json:"name"`
	Kind          Kind       `json:"kind"`
	Enabled       bool       `json:"enabled"`
	ProviderID    *int64     `json:"provider_id" tstype:"number | null"`
	Area          string     `json:"area"`
	SyncMinutes   *int       `json:"sync_minutes" tstype:"number | null"`
	Instructions  string     `json:"instructions"`
	FilterMode    FilterMode `json:"filter_mode"`
	SelectedChats int        `json:"selected_chats"`
	Status        Status     `json:"status"`
	LastReadAt    *time.Time `json:"last_read_at,omitempty"`
	Account       string     `json:"account"`
	LastError     string     `json:"last_error"`
	CreatedAt     time.Time  `json:"created_at"`
	UpdatedAt     time.Time  `json:"updated_at"`
}
