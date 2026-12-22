package telegram

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strconv"
	"time"

	"github.com/gotd/td/telegram/downloader"
	"github.com/gotd/td/tg"

	"github.com/Gabo-div/n8n-assistant/server/internal/pictures"
	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
)

// knownChats lists people, groups, supergroups and channels from the account's dialogs so chats can be allowed in advance.
func knownChats(users []tg.UserClass, chats []tg.ChatClass) []sources.Chat {
	var out []sources.Chat
	e := tg.Entities{Users: map[int64]*tg.User{}}
	for _, u := range users {
		if user, ok := u.(*tg.User); ok && !user.Self && !user.Bot {
			e.Users[user.ID] = user
			out = append(out, sources.Chat{Ref: "user:" + strconv.FormatInt(user.ID, 10), Name: chatTitle(e, user.ID), Kind: sources.ChatPerson})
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

func peerRef(p tg.PeerClass) string {
	switch p := p.(type) {
	case *tg.PeerUser:
		return "user:" + strconv.FormatInt(p.UserID, 10)
	case *tg.PeerChat:
		return "chat:" + strconv.FormatInt(p.ChatID, 10)
	case *tg.PeerChannel:
		return "channel:" + strconv.FormatInt(p.ChannelID, 10)
	}
	return ""
}

// dialogDates takes the time of each dialog's latest message, so the chat list can be sorted by recent activity.
func dialogDates(dialogs []tg.DialogClass, messages []tg.MessageClass) map[string]time.Time {
	top := map[string]int{}
	for _, d := range dialogs {
		if d, ok := d.(*tg.Dialog); ok {
			top[peerRef(d.Peer)] = d.TopMessage
		}
	}
	out := map[string]time.Time{}
	for _, m := range messages {
		msg, ok := m.(*tg.Message)
		if !ok {
			continue
		}
		ref := peerRef(msg.PeerID)
		if id, ok := top[ref]; ok && id == msg.ID {
			out[ref] = time.Unix(int64(msg.Date), 0).UTC()
		}
	}
	return out
}

// photoLocations says where each chat's small profile photo can be downloaded from.
func photoLocations(users []tg.UserClass, chats []tg.ChatClass) map[string]tg.InputFileLocationClass {
	out := map[string]tg.InputFileLocationClass{}
	for _, u := range users {
		if user, ok := u.(*tg.User); ok {
			if p, ok := user.Photo.(*tg.UserProfilePhoto); ok {
				out["user:"+strconv.FormatInt(user.ID, 10)] = &tg.InputPeerPhotoFileLocation{Peer: &tg.InputPeerUser{UserID: user.ID, AccessHash: user.AccessHash}, PhotoID: p.PhotoID}
			}
		}
	}
	for _, c := range chats {
		switch c := c.(type) {
		case *tg.Chat:
			if p, ok := c.Photo.(*tg.ChatPhoto); ok {
				out["chat:"+strconv.FormatInt(c.ID, 10)] = &tg.InputPeerPhotoFileLocation{Peer: &tg.InputPeerChat{ChatID: c.ID}, PhotoID: p.PhotoID}
			}
		case *tg.Channel:
			if p, ok := c.Photo.(*tg.ChatPhoto); ok {
				out["channel:"+strconv.FormatInt(c.ID, 10)] = &tg.InputPeerPhotoFileLocation{Peer: &tg.InputPeerChannel{ChannelID: c.ID, AccessHash: c.AccessHash}, PhotoID: p.PhotoID}
			}
		}
	}
	return out
}

// peerLocations maps each known dialog ref to the InputPeer (with AccessHash) needed to message it.
func peerLocations(users []tg.UserClass, chats []tg.ChatClass) map[string]tg.InputPeerClass {
	out := map[string]tg.InputPeerClass{}
	for _, u := range users {
		if user, ok := u.(*tg.User); ok && !user.Self && !user.Bot {
			out["user:"+strconv.FormatInt(user.ID, 10)] = &tg.InputPeerUser{UserID: user.ID, AccessHash: user.AccessHash}
		}
	}
	for _, c := range chats {
		switch c := c.(type) {
		case *tg.Chat:
			out["chat:"+strconv.FormatInt(c.ID, 10)] = &tg.InputPeerChat{ChatID: c.ID}
		case *tg.Channel:
			out["channel:"+strconv.FormatInt(c.ID, 10)] = &tg.InputPeerChannel{ChannelID: c.ID, AccessHash: c.AccessHash}
		}
	}
	return out
}

func (m *Manager) loadChats(ctx context.Context, id int64, c *conn, api *tg.Client) error {
	res, err := api.MessagesGetDialogs(ctx, &tg.MessagesGetDialogsRequest{OffsetPeer: &tg.InputPeerEmpty{}, Limit: 100})
	if err != nil {
		return err
	}
	d, ok := res.AsModified()
	if !ok {
		return nil
	}
	c.mu.Lock()
	c.api, c.photos, c.peers = api, photoLocations(d.GetUsers(), d.GetChats()), peerLocations(d.GetUsers(), d.GetChats())
	c.mu.Unlock()
	chats := knownChats(d.GetUsers(), d.GetChats())
	dates := dialogDates(d.GetDialogs(), d.GetMessages())
	for i := range chats {
		if at, ok := dates[chats[i].Ref]; ok {
			chats[i].LastMessageAt = &at
		}
	}
	return m.sources.UpsertChats(ctx, id, chats)
}

// Picture downloads the small profile photo of a chat listed when the source connected.
func (m *Manager) Picture(ctx context.Context, id int64, ref string) ([]byte, error) {
	m.mu.Lock()
	c := m.conns[id]
	m.mu.Unlock()
	if c == nil {
		return nil, errors.New("telegram: the source is not connected")
	}
	c.mu.Lock()
	api, loc := c.api, c.photos[ref]
	c.mu.Unlock()
	if api == nil {
		return nil, errors.New("telegram: the source is not connected")
	}
	if loc == nil {
		return nil, pictures.ErrNone
	}
	var buf bytes.Buffer
	if _, err := downloader.NewDownloader().Download(api, loc).Stream(ctx, &limited{w: &buf, left: pictures.MaxBytes}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// limited stops a download that grows past its limit.
type limited struct {
	w    io.Writer
	left int
}

func (l *limited) Write(p []byte) (int, error) {
	if len(p) > l.left {
		return 0, errors.New("telegram: picture too large")
	}
	l.left -= len(p)
	return l.w.Write(p)
}
