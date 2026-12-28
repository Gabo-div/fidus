// Package telegram signs in to Telegram accounts as a client and copies incoming messages to the inbox.
// It sends only what an integration was allowed to, and never marks anything as read.
package telegram

import (
	"strconv"
	"strings"
	"time"

	"github.com/gotd/td/tg"

	"github.com/Gabo-div/n8n-assistant/server/internal/ingest"
	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
	"github.com/Gabo-div/n8n-assistant/server/internal/tasks"
)

func userName(e tg.Entities, id int64) string {
	u, ok := e.Users[id]
	if !ok {
		return strconv.FormatInt(id, 10)
	}
	if name := strings.TrimSpace(u.FirstName + " " + u.LastName); name != "" {
		return name
	}
	if u.Username != "" {
		return "@" + u.Username
	}
	return strconv.FormatInt(id, 10)
}

// chatTitle names a person's chat: as saved in the owner's contacts, otherwise their number first when it is visible.
func chatTitle(e tg.Entities, id int64) string {
	name := userName(e, id)
	if u, ok := e.Users[id]; ok && !u.Contact && u.Phone != "" {
		return "+" + u.Phone + " (" + name + ")"
	}
	return name
}

func toMessage(e tg.Entities, msg *tg.Message) (ingest.Message, bool) {
	text := strings.TrimSpace(msg.Message)
	if _, _, media := wanted(msg.Media); text == "" && !media {
		return ingest.Message{}, false
	}
	m, ok := inChat(e, msg)
	if !ok {
		return ingest.Message{}, false
	}
	m.Body, m.SentAt, m.Kind = text, time.Unix(int64(msg.Date), 0).UTC(), tasks.ContextMessage
	m.ExternalID = m.ChatRef + "/" + strconv.Itoa(msg.ID)
	if msg.Out {
		m.Author, m.FromOwner = "Me", true
	} else if from, ok := msg.GetFromID(); ok {
		if u, ok := from.(*tg.PeerUser); ok {
			m.Author = userName(e, u.UserID)
		}
	}
	if m.Author == "" {
		m.Author = m.ChatName
	}
	return m, true
}

// inChat says which chat msg is in; false for the chats that are never read.
func inChat(e tg.Entities, msg *tg.Message) (ingest.Message, bool) {
	m := ingest.Message{ChatKind: sources.ChatGroup}
	id := strconv.Itoa(msg.ID)
	switch peer := msg.PeerID.(type) {
	case *tg.PeerUser:
		u, known := e.Users[peer.UserID]
		// Bots, the owner's own Fidus bot among them, post automated text that must not loop back as news.
		if known && u.Bot {
			return ingest.Message{}, false
		}
		m.ChatRef = "user:" + strconv.FormatInt(peer.UserID, 10)
		m.ChatName = chatTitle(e, peer.UserID)
		m.ChatKind = sources.ChatPerson
		if known && u.Username != "" {
			m.Link = "https://t.me/" + u.Username
		}
	case *tg.PeerChat:
		m.ChatRef = "chat:" + strconv.FormatInt(peer.ChatID, 10)
		m.ChatName = strconv.FormatInt(peer.ChatID, 10)
		if c, ok := e.Chats[peer.ChatID]; ok {
			m.ChatName = c.Title
		}
	case *tg.PeerChannel:
		c, ok := e.Channels[peer.ChannelID]
		if !ok {
			return ingest.Message{}, false
		}
		m.ChatRef = "channel:" + strconv.FormatInt(peer.ChannelID, 10)
		m.ChatName = c.Title
		if c.Broadcast {
			m.ChatKind = sources.ChatChannel
		}
		if c.Username != "" {
			m.Link = "https://t.me/" + c.Username + "/" + id
		} else {
			m.Link = "https://t.me/c/" + strconv.FormatInt(peer.ChannelID, 10) + "/" + id
		}
	default:
		return ingest.Message{}, false
	}
	return m, true
}
