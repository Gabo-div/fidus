package telegram

import (
	"context"
	"strconv"

	"github.com/gotd/td/tg"

	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
)

// knownChats lists people, groups, supergroups and channels from the account's dialogs so chats can be allowed in advance.
func knownChats(users []tg.UserClass, chats []tg.ChatClass) []sources.Chat {
	var out []sources.Chat
	e := tg.Entities{Users: map[int64]*tg.User{}}
	for _, u := range users {
		if user, ok := u.(*tg.User); ok && !user.Self && !user.Bot {
			e.Users[user.ID] = user
			out = append(out, sources.Chat{Ref: "user:" + strconv.FormatInt(user.ID, 10), Name: userName(e, user.ID), Kind: sources.ChatPerson})
		}
	}
	for _, c := range chats {
		switch c := c.(type) {
		case *tg.Chat:
			out = append(out, sources.Chat{Ref: "chat:" + strconv.FormatInt(c.ID, 10), Name: c.Title, Kind: sources.ChatGroup})
		case *tg.Channel:
			kind := sources.ChatGroup
			if c.Broadcast {
				kind = sources.ChatChannel
			}
			out = append(out, sources.Chat{Ref: "channel:" + strconv.FormatInt(c.ID, 10), Name: c.Title, Kind: kind})
		}
	}
	return out
}

func (m *Manager) loadChats(ctx context.Context, id int64, api *tg.Client) error {
	res, err := api.MessagesGetDialogs(ctx, &tg.MessagesGetDialogsRequest{OffsetPeer: &tg.InputPeerEmpty{}, Limit: 100})
	if err != nil {
		return err
	}
	d, ok := res.AsModified()
	if !ok {
		return nil
	}
	return m.sources.UpsertChats(ctx, id, knownChats(d.GetUsers(), d.GetChats()))
}
