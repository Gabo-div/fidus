package telegram

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strconv"

	"github.com/gotd/td/telegram/auth"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"

	"github.com/Gabo-div/n8n-assistant/server/internal/transport"
)

var _ transport.Historian = (*Manager)(nil)

// History asks Telegram for the last messages of a chat, which marks nothing as read. A reply quotes only a
// message of the same page.
func (m *Manager) History(ctx context.Context, sourceID int64, chatRef string, limit int) ([]transport.Message, error) {
	api, _, peer, err := m.peer(ctx, sourceID, chatRef, nil)
	if err != nil {
		return nil, err
	}
	identity, err := m.sources.Identity(ctx, sourceID)
	if err != nil {
		return nil, err
	}
	// Unknown is 0, and then only Telegram's own flag marks what the owner wrote.
	self, _ := strconv.ParseInt(identity, 10, 64)
	res, err := api.MessagesGetHistory(ctx, &tg.MessagesGetHistoryRequest{Peer: peer, Limit: limit})
	if err != nil {
		return nil, historyError(err)
	}
	out := []transport.Message{}
	page, ok := res.AsModified()
	if !ok {
		return out, nil
	}
	e := entitiesOf(page.GetUsers(), page.GetChats())
	byID := map[int]*tg.Message{}
	var found []*tg.Message
	// Service messages are of another type, and are left out.
	for _, class := range page.GetMessages() {
		if msg, ok := class.(*tg.Message); ok && peerRef(msg.PeerID) == chatRef {
			found = append(found, msg)
			byID[msg.ID] = msg
		}
	}
	slices.SortFunc(found, func(a, b *tg.Message) int { return cmp.Compare(a.ID, b.ID) })
	for _, msg := range found {
		d, ok := describe(e, msg, self)
		if !ok {
			continue
		}
		d.SourceID = sourceID
		if id, ok := repliesTo(msg); ok {
			d.Quoted = quotedFrom(e, msg, byID[id], self)
		}
		out = append(out, d)
	}
	return out, nil
}

func entitiesOf(users []tg.UserClass, chats []tg.ChatClass) tg.Entities {
	e := tg.Entities{Users: map[int64]*tg.User{}, Chats: map[int64]*tg.Chat{}, Channels: map[int64]*tg.Channel{}}
	for _, u := range users {
		if user, ok := u.(*tg.User); ok {
			e.Users[user.ID] = user
		}
	}
	for _, c := range chats {
		switch c := c.(type) {
		case *tg.Chat:
			e.Chats[c.ID] = c
		case *tg.Channel:
			e.Channels[c.ID] = c
		}
	}
	return e
}

func historyError(err error) error {
	switch {
	case auth.IsUnauthorized(err):
		return transport.ErrNotConnected
	case tgerr.Is(err, "CHANNEL_PRIVATE", "CHANNEL_INVALID", "CHAT_ID_INVALID", "PEER_ID_INVALID"):
		return transport.ErrUnknownChat
	}
	return fmt.Errorf("telegram: history: %w", err)
}
