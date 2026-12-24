// Package transport is what a live connection and the integrations say to each other, so that neither knows
// the other.
package transport

import (
	"context"
	"errors"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
)

// Kind is what sort of file a message carries.
type Kind string

const (
	KindImage    Kind = "image"
	KindVideo    Kind = "video"
	KindGIF      Kind = "gif"
	KindAudio    Kind = "audio"
	KindVoice    Kind = "voice"
	KindSticker  Kind = "sticker"
	KindDocument Kind = "document"
)

type File struct {
	Kind       Kind
	MIME, Name string
	Size       int64  // as declared by whoever sent it
	Ref        []byte // what the platform needs to download it; only its own transport reads it
}

// By is who wrote a quoted message.
type By string

const (
	ByOwner By = "owner"
	ByOther By = "other"
	// ByUnknown is for when the platform does not vouch for the author.
	ByUnknown By = "unknown"
)

type Quoted struct {
	MessageID string
	By        By
	Text      string
	Files     []File
}

type Message struct {
	SourceID                    int64
	ChatRef, ChatName           string
	ChatKind                    sources.ChatKind
	ID                          string // the platform's id, unique within the chat
	SenderRef                   string // same form as the refs of person chats; "" when unknown
	SenderName                  string
	SenderPhone, SenderUsername string // "" when the platform does not show them
	FromOwner, Edited           bool
	Forwarded                   bool
	SentAt                      time.Time
	Text                        string   // only what the sender typed or captioned
	Mentions                    []string // parts of Text that stand for a person's number, as written ("@5491100000000")
	Files                       []File
	Quoted                      *Quoted
	Raw                         []byte // what its own transport needs later to answer or react to it
}

type Publisher interface {
	// Publish hands a message to whoever may receive it, and reports whether the owner's command was taken.
	Publish(ctx context.Context, m Message) (claimed bool, err error)
}

type Downloader interface {
	Download(ctx context.Context, sourceID int64, f File, max int64) ([]byte, error)
}

var (
	ErrTooLarge     = errors.New("transport: the file is too large")
	ErrGone         = errors.New("transport: the file is no longer available")
	ErrNotConnected = errors.New("transport: the account is not connected")
)
