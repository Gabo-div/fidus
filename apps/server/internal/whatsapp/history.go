package whatsapp

import (
	"context"
	"slices"
	"strings"
	"time"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"

	"github.com/Gabo-div/n8n-assistant/server/internal/transport"
)

// WhatsApp gives a linked device no way to ask for old messages, so what arrives, and what is sent from here, is
// kept in memory for the integrations that may read a chat back, and is gone after a restart.
const (
	maxHeard      = 200     // messages of one account
	maxHeardBytes = 2 << 20 // of all accounts together
)

var _ transport.Historian = (*Manager)(nil)

type heard struct {
	msg     transport.Message
	expires time.Time // when its chat makes it disappear; zero for never
}

// History is what the session received and sent of a chat since it started, the oldest first.
func (m *Manager) History(_ context.Context, sourceID int64, chatRef string, limit int) ([]transport.Message, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.clients[sourceID] == nil {
		return nil, transport.ErrNotConnected
	}
	now := time.Now()
	m.kept = slices.DeleteFunc(m.kept, func(h heard) bool { return !h.expires.IsZero() && !h.expires.After(now) })
	out := []transport.Message{}
	for _, h := range m.kept {
		if h.msg.SourceID == sourceID && h.msg.ChatRef == chatRef {
			out = append(out, h.msg)
		}
	}
	// What waited while offline can arrive after newer messages.
	slices.SortStableFunc(out, func(a, b transport.Message) int { return a.SentAt.Compare(b.SentAt) })
	return out[max(0, len(out)-limit):], nil
}

// rememberSent keeps what was sent from here, which WhatsApp does not hand back to the device that sent it.
func (m *Manager) rememberSent(ctx context.Context, sourceID int64, cli *whatsmeow.Client, chat types.JID, id string, msg *waE2E.Message) {
	if m.publisher == nil {
		return
	}
	// An account that is off keeps nothing, of what is sent from it too.
	if on, err := m.sources.Enabled(context.WithoutCancel(ctx), sourceID); err != nil || !on {
		return
	}
	// Described as a received message would be, wrappers and all.
	evt := (&events.Message{Info: types.MessageInfo{
		MessageSource: types.MessageSource{Chat: chat, IsFromMe: true}, ID: id, Timestamp: time.Now(),
	}, RawMessage: msg}).UnwrapRaw()
	sent, ok := describe(evt, own(cli))
	if !ok {
		return
	}
	sent.SourceID, sent.ChatRef = sourceID, phoneOf(ctx, cli, chat).String()
	m.remember(cli, evt, sent)
}

// sameAuthor tells whether two messages have one author. The owner's carry the platform's own flag.
func sameAuthor(a transport.Message, fromOwner bool, senderRef string) bool {
	return a.FromOwner == fromOwner && (fromOwner || a.SenderRef == senderRef)
}

// reword follows an edit of a message sent from here, which only a text can have.
func (m *Manager) reword(ctx context.Context, sourceID int64, cli *whatsmeow.Client, chat types.JID, id, text string) {
	ref := phoneOf(ctx, cli, chat).String()
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.kept {
		if old := &m.kept[i].msg; old.SourceID == sourceID && old.ChatRef == ref && old.ID == id && old.FromOwner {
			old.Text, old.Mentions, old.Raw, old.Edited = strings.TrimSpace(text), nil, nil, true
		}
	}
	m.trim(sourceID)
}

// remember keeps a message of the session cli.
func (m *Manager) remember(cli *whatsmeow.Client, evt *events.Message, msg transport.Message) {
	h := heard{msg: msg}
	for _, ci := range contextInfos(evt.Message) {
		if timer := ci.GetExpiration(); timer > 0 {
			h.expires = msg.SentAt.Add(time.Duration(timer) * time.Second)
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	// A session disconnected or replaced meanwhile must leave nothing behind.
	if m.clients[msg.SourceID] != cli {
		return
	}
	// The same message can be delivered again. Others choose their ids, so the author is part of which it is.
	i := slices.IndexFunc(m.kept, func(old heard) bool {
		return old.msg.SourceID == msg.SourceID && old.msg.ChatRef == msg.ChatRef && old.msg.ID == msg.ID &&
			sameAuthor(old.msg, msg.FromOwner, msg.SenderRef)
	})
	if i < 0 {
		m.kept = append(m.kept, h)
	} else {
		// It keeps its place: a copy may carry another time than the one it was sent or first seen at.
		h.msg.SentAt = m.kept[i].msg.SentAt
		m.kept[i] = h
	}
	m.trim(msg.SourceID)
}

// trim drops the oldest past either limit; the caller holds mu.
func (m *Manager) trim(sourceID int64) {
	of := func(h heard) bool { return h.msg.SourceID == sourceID }
	count, total := 0, 0
	for _, h := range m.kept {
		if of(h) {
			count++
		}
		total += weight(h.msg)
	}
	for ; count > maxHeard; count-- {
		i := slices.IndexFunc(m.kept, of)
		total -= weight(m.kept[i].msg)
		m.kept = slices.Delete(m.kept, i, i+1)
	}
	for total > maxHeardBytes && len(m.kept) > 0 {
		total -= weight(m.kept[0].msg)
		m.kept = slices.Delete(m.kept, 0, 1)
	}
}

// weight is what a message holds that its sender chose the size of.
func weight(m transport.Message) int {
	n := len(m.ID) + len(m.ChatRef) + len(m.ChatName) + len(m.SenderRef) + len(m.SenderName) + len(m.SenderPhone) +
		len(m.SenderUsername) + len(m.Text) + len(m.Raw)
	for _, mention := range m.Mentions {
		n += len(mention)
	}
	files := m.Files
	if q := m.Quoted; q != nil {
		n += len(q.MessageID) + len(q.Text)
		files = slices.Concat(files, q.Files)
	}
	for _, f := range files {
		n += len(f.Ref) + len(f.Name) + len(f.MIME)
	}
	return n
}

// forget drops all an account holds; the caller holds mu.
func (m *Manager) forget(sourceID int64) {
	m.kept = slices.DeleteFunc(m.kept, func(h heard) bool { return h.msg.SourceID == sourceID })
}

// unhear drops the kept messages of a chat that match.
func (m *Manager) unhear(ctx context.Context, sourceID int64, cli *whatsmeow.Client, chat types.JID, match func(transport.Message) bool) {
	ref := phoneOf(ctx, cli, chat.ToNonAD()).String()
	m.mu.Lock()
	defer m.mu.Unlock()
	m.kept = slices.DeleteFunc(m.kept, func(h heard) bool {
		return h.msg.SourceID == sourceID && h.msg.ChatRef == ref && match(h.msg)
	})
}

// amend applies to what is kept a message that edits or takes back an earlier one. Anyone in a chat can send one
// naming any message, so it counts only from its author.
func (m *Manager) amend(ctx context.Context, sourceID int64, cli *whatsmeow.Client, evt *events.Message) {
	change, secret := evt.Message.GetProtocolMessage(), evt.Message.GetSecretEncryptedMessage()
	var target string
	revoke := false
	switch {
	// REVOKE is the zero value, so it counts only when there is such a message.
	case change != nil && change.GetType() == waE2E.ProtocolMessage_REVOKE:
		target, revoke = change.GetKey().GetID(), true
	case change.GetType() == waE2E.ProtocolMessage_MESSAGE_EDIT:
		m.edit(ctx, sourceID, cli, evt, change.GetKey().GetID(), change.GetEditedMessage())
		return
	// An edit that cannot be read leaves no last state to show.
	case secret.GetSecretEncType() == waE2E.SecretEncryptedMessage_MESSAGE_EDIT:
		target = secret.GetTargetMessageKey().GetID()
	// A channel takes a post back under the post's own id.
	case evt.Info.Edit == types.EditAttributeSenderRevoke || evt.Info.Edit == types.EditAttributeAdminRevoke:
		target, revoke = evt.Info.ID, true
	default:
		return
	}
	author, _, _ := sender(ctx, cli, evt)
	// The platform lets only an admin mark a deletion as one, and only a channel speaks for its posts.
	allowed := evt.Info.Chat.Server == types.NewsletterServer ||
		revoke && evt.Info.Chat.Server == types.GroupServer && evt.Info.Edit == types.EditAttributeAdminRevoke
	m.unhear(ctx, sourceID, cli, evt.Info.Chat, func(old transport.Message) bool {
		return old.ID == target && (allowed || sameAuthor(old, evt.Info.IsFromMe, author))
	})
}

// edit changes a kept message, only for its own author: anyone in a chat can send an edit naming any message.
func (m *Manager) edit(ctx context.Context, sourceID int64, cli *whatsmeow.Client, evt *events.Message, target string, content *waE2E.Message) {
	chat := phoneOf(ctx, cli, evt.Info.Chat.ToNonAD()).String()
	author, _, _ := sender(ctx, cli, evt)
	now, ok := describe(&events.Message{Info: evt.Info, Message: content}, own(cli))
	m.mu.Lock()
	defer m.mu.Unlock()
	i := slices.IndexFunc(m.kept, func(h heard) bool {
		old := h.msg
		return old.SourceID == sourceID && old.ChatRef == chat && old.ID == target && sameAuthor(old, evt.Info.IsFromMe, author)
	})
	if i < 0 {
		return
	}
	if !ok {
		m.kept = slices.Delete(m.kept, i, i+1)
		return
	}
	old := &m.kept[i].msg
	old.Text, old.Mentions, old.Raw, old.Edited = now.Text, now.Mentions, now.Raw, true
	if len(now.Files) > 0 {
		old.Files = now.Files
	}
	m.trim(sourceID)
}
