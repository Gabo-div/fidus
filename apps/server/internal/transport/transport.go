// Package transport is what a live connection and the integrations say to each other, so that neither knows
// the other.
package transport

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode"

	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
)

// Closed says whether no integration may reach a chat, whatever it was granted: Telegram's own account is where
// the login codes arrive. A sender's ref is asked the same way, being in the form of a person's chat.
func Closed(kind sources.Kind, chatRef string) bool {
	return kind == sources.KindTelegram && chatRef == "user:777000"
}

// OwnCommand takes a bot's own name off a leading command, as Telegram's apps write it in groups:
// "/ping@helper_bot" is "/ping". Nothing else of the text changes, and a command named for another bot stays as
// written, matching nothing.
func OwnCommand(text, bot string) string {
	end := strings.IndexFunc(text, unicode.IsSpace)
	if end < 0 {
		end = len(text)
	}
	name, to, named := strings.Cut(text[:end], "@")
	if !named || bot == "" || !strings.HasPrefix(name, "/") || !strings.EqualFold(to, bot) {
		return text
	}
	return name + text[end:]
}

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
	// KindSoundSticker takes two files, the picture and its sound. It is only sent.
	KindSoundSticker Kind = "sound_sticker"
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
	Text                        string // only what the sender typed or captioned
	// Written is Text as its sender wrote it, when a transport changed Text; "" otherwise. What was sent is
	// compared with this.
	Written  string
	Mentions []string // parts of Text that stand for a person's number, as written ("@5491100000000")
	Files    []File
	Quoted   *Quoted
	Raw      []byte // what its own transport needs later to answer or react to it
}

type Publisher interface {
	// Publish hands a message to whoever may receive it, and reports whether the owner's command was taken.
	Publish(ctx context.Context, m Message) (claimed bool, err error)
}

// Historian reads what the platform session still holds, the oldest first. It marks nothing as read.
type Historian interface {
	History(ctx context.Context, sourceID int64, chatRef string, limit int) ([]Message, error)
}

type Downloader interface {
	Download(ctx context.Context, sourceID int64, f File, max int64) ([]byte, error)
}

// Target is a message being answered, quoted or reacted to.
type Target struct {
	MessageID string
	FromOwner bool
	Raw       []byte // Message.Raw as its transport gave it
}

// Own is a message sent earlier through Send.
type Own struct {
	MessageID string
	HasFile   bool
	SentAt    time.Time // when sending began; zero counts as too old
}

type OutFile struct {
	Kind          Kind
	MIME, Name    string
	Data          []byte
	Audio         []byte  // the sound of KindSoundSticker
	Seconds       float64 // 0 when the program did not say
	Width, Height uint32
}

type Outgoing struct {
	ChatRef string
	SendID  string // from NewSendID, stored before sending
	Text    string // the caption when there is a file
	File    *OutFile
	Quote   *Target
	Peer    []byte // Raw of a message received in the chat, or nil: helps find the chat again
}

// Sender writes from the owner's account. Only the outbox of integrations calls it, for what the gate allowed.
type Sender interface {
	// NewSendID chooses the id a message goes out with; fixed says it is also the id the message will have.
	NewSendID(sourceID int64) (id string, fixed bool, err error)
	// Send returns the message's id. After ErrRefused, ErrUnsupported, ErrNotConnected, ErrUnknownChat or
	// ErrNotSent nothing was sent; after any other error it may have been.
	Send(ctx context.Context, sourceID int64, m Outgoing) (messageID string, err error)
	React(ctx context.Context, sourceID int64, chatRef string, t Target, emoji string) error // "" clears
	// Edit and Delete answer ErrUnsupported when the platform would ignore them, e.g. because m is too old.
	Edit(ctx context.Context, sourceID int64, chatRef string, m Own, text string) error
	Delete(ctx context.Context, sourceID int64, chatRef string, m Own) error
	Kinds() []Kind
	// Takes says whether a file of this kind can be sent, with text or without. Send refuses one it does not take.
	Takes(kind Kind, text bool) bool
}

// Resolver is told the id a message got as early as the platform says it.
type Resolver interface {
	Resolve(ctx context.Context, sourceID int64, sendID, messageID string) error
}

var (
	ErrTooLarge     = errors.New("transport: the file is too large")
	ErrGone         = errors.New("transport: the file is no longer available")
	ErrNotConnected = errors.New("transport: the account is not connected")
	ErrRefused      = errors.New("transport: the platform refused it")
	ErrUnsupported  = errors.New("transport: this platform cannot do that")
	ErrUnknownChat  = errors.New("transport: the chat is not known")
	// ErrNotSent is a failure before anything was sent that the platform did not refuse.
	ErrNotSent = errors.New("transport: it could not be sent")
)
