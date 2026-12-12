package whatsapp

import (
	"context"
	"log/slog"
	"time"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"

	"github.com/Gabo-div/n8n-assistant/server/internal/ingest"
	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
)

// newsletterChats lists the channels the account follows.
func newsletterChats(list []*types.NewsletterMetadata) []sources.Chat {
	var out []sources.Chat
	for _, n := range list {
		if n == nil || n.ThreadMeta.Name.Text == "" {
			continue
		}
		out = append(out, sources.Chat{Ref: n.ID.ToNonAD().String(), Name: n.ThreadMeta.Name.Text, Kind: sources.ChatChannel})
	}
	return out
}

// fromNewsletter turns a fetched channel post into the same message a live one becomes, so it is read once.
func fromNewsletter(channel types.JID, name string, post *types.NewsletterMessage) (ingest.Message, bool) {
	if post == nil || post.Message == nil {
		return ingest.Message{}, false
	}
	return toMessage(&events.Message{
		Info: types.MessageInfo{
			MessageSource: types.MessageSource{Chat: channel, Sender: channel},
			ID:            post.MessageID,
			Timestamp:     post.Timestamp,
		},
		Message: post.Message,
	}, name)
}

// after returns the posts newer than since, oldest first, and the newest time seen.
func after(posts []*types.NewsletterMessage, since time.Time) ([]*types.NewsletterMessage, time.Time) {
	var fresh []*types.NewsletterMessage
	newest := since
	for _, p := range posts {
		if p == nil || !p.Timestamp.After(since) {
			continue
		}
		fresh = append(fresh, p)
		if p.Timestamp.After(newest) {
			newest = p.Timestamp
		}
	}
	for i := 1; i < len(fresh); i++ {
		for j := i; j > 0 && fresh[j].Timestamp.Before(fresh[j-1].Timestamp); j-- {
			fresh[j], fresh[j-1] = fresh[j-1], fresh[j]
		}
	}
	return fresh, newest
}

const (
	channelPoll  = 15 * time.Minute
	channelPosts = 20
)

// followChannels fetches recent posts of the channels this source reads, in case the live ones were not delivered.
// Fetching posts marks nothing as viewed. It stops when the client is replaced or disconnected.
func (m *Manager) followChannels(id int64, cli *whatsmeow.Client) {
	since := map[string]time.Time{}
	start := time.Now()
	if src, err := m.sources.Get(m.base, id); err == nil && src.LastReadAt != nil {
		start = *src.LastReadAt
	}
	defer func() {
		m.mu.Lock()
		delete(m.following, cli)
		m.mu.Unlock()
	}()
	tick := time.NewTicker(channelPoll)
	defer tick.Stop()
	for {
		if !m.current(id, cli) {
			return
		}
		m.pollChannels(id, cli, since, start)
		select {
		case <-m.base.Done():
			return
		case <-tick.C:
		}
	}
}

func (m *Manager) current(id int64, cli *whatsmeow.Client) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.clients[id] == cli && cli.IsConnected()
}

func (m *Manager) pollChannels(id int64, cli *whatsmeow.Client, since map[string]time.Time, start time.Time) {
	ctx, cancel := context.WithTimeout(m.base, 2*time.Minute)
	defer cancel()
	chats, err := m.sources.Chats(ctx, id)
	if err != nil {
		return
	}
	for _, c := range chats {
		if c.Kind != sources.ChatChannel {
			continue
		}
		if reads, err := m.sources.Reads(ctx, id, c.Ref); err != nil || !reads {
			continue
		}
		jid, err := types.ParseJID(c.Ref)
		if err != nil {
			continue
		}
		posts, err := cli.GetNewsletterMessages(ctx, jid, &whatsmeow.GetNewsletterMessagesParams{Count: channelPosts})
		if err != nil {
			slog.Warn("whatsapp: read channel", "source", id, "err", err)
			continue
		}
		mark, ok := since[c.Ref]
		if !ok {
			mark = start
		}
		fresh, newest := after(posts, mark)
		for _, p := range fresh {
			if msg, ok := fromNewsletter(jid, c.Name, p); ok {
				if err := m.inbox.Add(ctx, id, msg); err != nil {
					slog.Warn("whatsapp: buffer channel post", "source", id, "err", err)
					return
				}
			}
		}
		since[c.Ref] = newest
	}
}
