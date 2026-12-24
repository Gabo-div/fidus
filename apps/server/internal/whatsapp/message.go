// Package whatsapp links WhatsApp accounts as an extra device and copies incoming messages to the inbox.
// It sends only what an integration was allowed to, and never sends read receipts or presence.
package whatsapp

import (
	"strings"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"

	"github.com/Gabo-div/n8n-assistant/server/internal/ingest"
	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
	"github.com/Gabo-div/n8n-assistant/server/internal/tasks"
)

func body(m *waE2E.Message) string {
	if m == nil {
		return ""
	}
	for _, s := range []string{
		m.GetConversation(),
		m.GetExtendedTextMessage().GetText(),
		m.GetImageMessage().GetCaption(),
		m.GetVideoMessage().GetCaption(),
		m.GetDocumentMessage().GetCaption(),
	} {
		if s = strings.TrimSpace(s); s != "" {
			return s
		}
	}
	return ""
}

func toMessage(evt *events.Message, chatName string) (ingest.Message, bool) {
	chat := evt.Info.Chat.ToNonAD()
	if chat.Server == types.BroadcastServer {
		return ingest.Message{}, false
	}
	text := body(evt.Message)
	if _, _, media := wanted(evt.Message); text == "" && !media {
		return ingest.Message{}, false
	}
	m := ingest.Message{
		ExternalID: chat.String() + "/" + evt.Info.ID,
		ChatRef:    chat.String(),
		ChatName:   chatName,
		ChatKind:   sources.ChatPerson,
		Author:     evt.Info.PushName,
		Body:       text,
		SentAt:     evt.Info.Timestamp,
		Kind:       tasks.ContextMessage,
	}
	if chat.Server == types.NewsletterServer {
		// A channel post comes from the channel itself; whoever administers it is not named.
		m.Author, m.ChatKind = chatName, sources.ChatChannel
		return m, true
	}
	if evt.Info.IsFromMe {
		m.Author, m.FromOwner = "Me", true
	} else if m.Author == "" {
		m.Author = fallbackName(evt.Info.Sender.ToNonAD(), "")
	}
	switch chat.Server {
	case types.GroupServer:
		m.ChatKind = sources.ChatGroup
	case types.DefaultUserServer:
		m.Link = "https://wa.me/" + chat.User
	}
	return m, true
}

// fallbackName names a person with no saved contact. A LID is an opaque id, never shown as if it were a number.
func fallbackName(jid types.JID, pushName string) string {
	return displayName(jid, "", pushName)
}

// onPhone files a chat that arrived by LID under its phone number, the ref contacts and the allow list use.
// The external id stays the same so the message is never read twice.
func onPhone(m ingest.Message, pn types.JID) ingest.Message {
	if pn.IsEmpty() || pn.Server != types.DefaultUserServer {
		return m
	}
	m.ChatRef = pn.ToNonAD().String()
	m.Link = "https://wa.me/" + pn.User
	return m
}

type Status string

const (
	StatusIdle      Status = "idle"
	StatusWaiting   Status = "waiting"
	StatusConnected Status = "connected"
	StatusExpired   Status = "expired"
	StatusFailed    Status = "failed"
)

// Pairing is what the owner sees while linking: the current QR code or how the attempt ended.
type Pairing struct {
	Status Status
	Code   string
	Error  string
}

func (p Pairing) next(item whatsmeow.QRChannelItem) Pairing {
	switch item.Event {
	case whatsmeow.QRChannelEventCode:
		return Pairing{Status: StatusWaiting, Code: item.Code}
	case whatsmeow.QRChannelTimeout.Event:
		return Pairing{Status: StatusExpired}
	case whatsmeow.QRChannelEventError:
		return Pairing{Status: StatusFailed, Error: item.Error.Error()}
	case whatsmeow.QRChannelClientOutdated.Event:
		return Pairing{Status: StatusFailed, Error: "WhatsApp rejected this client version; update the server"}
	case whatsmeow.QRChannelScannedWithoutMultidevice.Event:
		return Pairing{Status: StatusFailed, Error: "Turn on linked devices on the phone and try again"}
	case whatsmeow.QRChannelErrUnexpectedEvent.Event:
		return Pairing{Status: StatusFailed, Error: "WhatsApp answered unexpectedly; try again"}
	}
	return p
}
