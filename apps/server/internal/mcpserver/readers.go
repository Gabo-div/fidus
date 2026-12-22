package mcpserver

import (
	"context"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/activity"
	"github.com/Gabo-div/n8n-assistant/server/internal/memory"
	"github.com/Gabo-div/n8n-assistant/server/internal/modes"
	"github.com/Gabo-div/n8n-assistant/server/internal/providers"
	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
	"github.com/Gabo-div/n8n-assistant/server/internal/tasks"
)

// These interfaces are the only way this package reaches the data. They hold reads only, so no tool can call a
// store's Create, Move or Delete. The stores satisfy them.

type TaskReader interface {
	List(ctx context.Context, f tasks.Filter) ([]tasks.Task, error)
	Detail(ctx context.Context, id int64) (tasks.Task, []tasks.Context, error)
}

type FactReader interface {
	List(ctx context.Context, f memory.Filter) ([]memory.Fact, error)
}

// SourceReader reads what Fidus stored about the sources; it never reaches a connector.
type SourceReader interface {
	List(ctx context.Context) ([]sources.Source, error)
	Chats(ctx context.Context, id int64) ([]sources.Chat, error)
}

type AgentReader interface {
	List(ctx context.Context) ([]providers.Provider, error)
}

type ModeReader interface {
	List(ctx context.Context) ([]modes.Mode, error)
}

type ActivityReader interface {
	List(ctx context.Context, limit int) ([]activity.Entry, error)
	OfTask(ctx context.Context, taskID int64) ([]activity.Entry, error)
	Proposals(ctx context.Context, days int, loc *time.Location) (activity.Proposals, error)
}

// ActivityWriter records audited write actions performed through MCP.
type ActivityWriter interface {
	Record(ctx context.Context, e activity.Entry) error
}

// PlatformMessage is one recent message in an allowlisted chat, without raw JIDs or phone numbers.
type PlatformMessage struct {
	ID              string
	Author          string
	FromMe          bool
	SentAt          time.Time
	Text            string
	ReplyToID       string
	MediaKind       string
	MediaMime       string
	MediaSize       int64
	MediaFilename   string
	QuotedMediaKind string
	QuotedMediaMime string
	QuotedMediaSize int64
}

// PlatformMediaDownload holds raw bytes downloaded on demand from a message in an allowlisted chat.
type PlatformMediaDownload struct {
	Kind     string
	MimeType string
	Filename string
	Data     []byte
}

// PlatformMediaUpload describes media to upload and send to an allowlisted chat.
type PlatformMediaUpload struct {
	Kind      string
	Data      []byte
	MimeType  string
	Filename  string
	Caption   string
	AudioData []byte
	Seconds   float64
	Animated  *bool
	Width     uint32
	Height    uint32
	ReplyToID string
}

// Messenger sends text, media, and reactions and reads recent messages/media for allowlisted chats on one platform.
// Kept as an interface here so mcpserver never imports any connector package directly.
type Messenger interface {
	SendText(ctx context.Context, sourceID int64, chatRef, text, replyToID string) (messageID string, err error)
	SendMedia(ctx context.Context, sourceID int64, chatRef string, media PlatformMediaUpload) (messageID string, err error)
	React(ctx context.Context, sourceID int64, chatRef, messageID, emoji string) error
	RecentMessages(ctx context.Context, sourceID int64, chatRef string, limit int) ([]PlatformMessage, error)
	DownloadMedia(ctx context.Context, sourceID int64, chatRef, messageID string, quoted bool) (PlatformMediaDownload, error)
}
