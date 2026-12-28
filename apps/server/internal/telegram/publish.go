package telegram

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gotd/td/telegram/auth"
	"github.com/gotd/td/telegram/downloader"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"

	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
	"github.com/Gabo-div/n8n-assistant/server/internal/transport"
)

const (
	savedMessages  = "Saved messages"
	publishTimeout = 5 * time.Second
)

var errNotFile = errors.New("telegram: not a reference to a file")

// PublishTo sets who is told about each message; call it before Start.
func (m *Manager) PublishTo(p transport.Publisher) { m.publisher = p }

// publish reports whether the owner's command was taken. A failure never takes it from ingest. It has its own
// deadline, so that a slow publisher cannot hold up buffering the message.
func (m *Manager) publish(ctx context.Context, msg transport.Message) bool {
	ctx, cancel := context.WithTimeout(ctx, publishTimeout)
	defer cancel()
	claimed, err := m.publisher.Publish(ctx, msg)
	if err != nil {
		slog.Warn("telegram: publish message", "source", msg.SourceID, "err", err)
		return false
	}
	return claimed
}

// ownChat tells whether p is the account's chat with itself.
func ownChat(p tg.PeerClass, self int64) bool {
	u, ok := p.(*tg.PeerUser)
	return ok && u.UserID == self
}

// ownerWrote trusts Telegram's flag, which it leaves unset in the chat with oneself; there the message must not
// be forwarded or name another sender. What a guest bot posts on someone's behalf is never the owner's.
func ownerWrote(msg *tg.Message, self int64) bool {
	if _, guest := msg.GetGuestchatViaFrom(); guest {
		return false
	}
	if msg.Out {
		return true
	}
	_, forwarded := msg.GetFwdFrom()
	from, named := msg.GetFromID()
	return ownChat(msg.PeerID, self) && !forwarded && (!named || ownChat(from, self))
}

// relayed tells whether msg was forwarded or sent by a bot for someone, so nobody typed it there.
func relayed(msg *tg.Message) bool {
	_, forwarded := msg.GetFwdFrom()
	_, inline := msg.GetViaBotID()
	_, business := msg.GetViaBusinessBotID()
	_, guest := msg.GetGuestchatViaFrom()
	return forwarded || inline || business || guest
}

// fromService tells whether msg is of Telegram's service account: in its chat, written by it or passed on from it.
func fromService(msg *tg.Message) bool {
	from, _ := msg.GetFromID()
	peers := []tg.PeerClass{msg.PeerID, from}
	if fwd, ok := msg.GetFwdFrom(); ok {
		source, _ := fwd.GetFromID()
		chat, _ := fwd.GetSavedFromPeer()
		author, _ := fwd.GetSavedFromID()
		peers = append(peers, source, chat, author)
	}
	return slices.ContainsFunc(peers, func(p tg.PeerClass) bool { return transport.Closed(sources.KindTelegram, peerRef(p)) })
}

// senderID is the person who wrote msg, or 0 when a chat or a channel did.
func senderID(msg *tg.Message, self int64) int64 {
	if from, ok := msg.GetFromID(); ok {
		if u, ok := from.(*tg.PeerUser); ok {
			return u.UserID
		}
		return 0
	}
	peer, ok := msg.PeerID.(*tg.PeerUser)
	switch {
	case !ok:
		return 0
	case msg.Out:
		return self
	}
	return peer.UserID
}

// describe puts a message in neutral terms; false when there is nothing to hand out.
func describe(e tg.Entities, msg *tg.Message, self int64) (transport.Message, bool) {
	chat, ok := inChat(e, msg)
	text, attached := strings.TrimSpace(msg.Message), files(e, msg)
	if !ok || fromService(msg) || (text == "" && len(attached) == 0) {
		return transport.Message{}, false
	}
	_, edited := msg.GetEditDate()
	m := transport.Message{
		ChatRef: chat.ChatRef, ChatName: chat.ChatName, ChatKind: chat.ChatKind, ID: strconv.Itoa(msg.ID),
		FromOwner: ownerWrote(msg, self), Edited: edited && !msg.EditHide, Forwarded: relayed(msg),
		SentAt: time.Unix(int64(msg.Date), 0).UTC(), Text: text, Files: attached, Raw: refOf(e, msg.PeerID, msg.ID, 0),
	}
	if ownChat(msg.PeerID, self) {
		m.ChatName = savedMessages
	}
	if id := senderID(msg, self); id != 0 {
		m.SenderRef = "user:" + strconv.FormatInt(id, 10)
		if u, ok := e.Users[id]; ok {
			m.SenderName, m.SenderUsername = userName(e, id), u.Username
			if u.Phone != "" {
				m.SenderPhone = "+" + u.Phone
			}
		}
	}
	return m, true
}

// quotedFrom describes old, the message msg replies to. A reply to another chat is left out: an id only finds
// the right message in its own chat, and that chat may not be one an integration was granted.
func quotedFrom(e tg.Entities, msg, old *tg.Message, self int64) *transport.Quoted {
	if old == nil || fromService(old) {
		return nil
	}
	chat := peerRef(msg.PeerID)
	if h, ok := msg.ReplyTo.(*tg.MessageReplyHeader); ok {
		if p, ok := h.GetReplyToPeerID(); ok && peerRef(p) != chat {
			return nil
		}
	}
	q := &transport.Quoted{MessageID: strconv.Itoa(old.ID), By: transport.ByOther, Text: strings.TrimSpace(old.Message), Files: files(e, old)}
	if peerRef(old.PeerID) != chat || (q.Text == "" && len(q.Files) == 0) {
		return nil
	}
	switch {
	case ownerWrote(old, self) && !relayed(old):
		q.By = transport.ByOwner
	case old.Out || ownChat(old.PeerID, self):
		// The owner's side sent it, but the words may be someone else's.
		q.By = transport.ByUnknown
	}
	return q
}

// msgRef finds a message again, and the file it held.
type msgRef struct {
	Peer string `json:"peer"`
	ID   int64  `json:"id"`
	Hash int64  `json:"hash,omitempty"`
	Msg  int    `json:"msg"`
	File int64  `json:"file,omitempty"`
}

func refOf(e tg.Entities, peer tg.PeerClass, msg int, file int64) []byte {
	r := msgRef{Msg: msg, File: file}
	switch p := peer.(type) {
	case *tg.PeerUser:
		r.Peer, r.ID = "user", p.UserID
		if u, ok := e.Users[p.UserID]; ok {
			r.Hash = u.AccessHash
		}
	case *tg.PeerChat:
		r.Peer, r.ID = "chat", p.ChatID
	case *tg.PeerChannel:
		r.Peer, r.ID = "channel", p.ChannelID
		if c, ok := e.Channels[p.ChannelID]; ok {
			r.Hash = c.AccessHash
		}
	}
	b, _ := json.Marshal(r) // strings and numbers always encode
	return b
}

// fileOf returns the file a message carries, of any type and size, and where to download it.
func fileOf(class tg.MessageMediaClass) (tg.InputFileLocationClass, transport.File, bool) {
	switch m := class.(type) {
	case *tg.MessageMediaPhoto:
		photo, ok := m.Photo.(*tg.Photo)
		if !ok {
			return nil, transport.File{}, false
		}
		best, size := "", 0
		for _, s := range photo.Sizes {
			switch s := s.(type) {
			case *tg.PhotoSize:
				if s.Size > size {
					best, size = s.Type, s.Size
				}
			case *tg.PhotoSizeProgressive:
				if len(s.Sizes) > 0 && slices.Max(s.Sizes) > size {
					best, size = s.Type, slices.Max(s.Sizes)
				}
			}
		}
		if best == "" {
			return nil, transport.File{}, false
		}
		return photo.AsInputPhotoFileLocation(best), transport.File{Kind: transport.KindImage, MIME: "image/jpeg", Size: int64(size)}, true
	case *tg.MessageMediaDocument:
		doc, ok := m.Document.(*tg.Document)
		if !ok {
			return nil, transport.File{}, false
		}
		f := transport.File{MIME: doc.MimeType, Size: doc.Size}
		var sticker, gif, video bool
		var audio *tg.DocumentAttributeAudio
		for _, a := range doc.Attributes {
			switch a := a.(type) {
			case *tg.DocumentAttributeFilename:
				f.Name = a.FileName
			case *tg.DocumentAttributeSticker:
				sticker = true
			case *tg.DocumentAttributeAnimated:
				gif = true
			case *tg.DocumentAttributeVideo:
				video = true
			case *tg.DocumentAttributeAudio:
				audio = a
			}
		}
		// A sticker or a gif may be a video too, so the narrower kind wins.
		switch {
		case sticker:
			f.Kind = transport.KindSticker
		case gif:
			f.Kind = transport.KindGIF
		case audio != nil && audio.Voice:
			f.Kind = transport.KindVoice
		case audio != nil:
			f.Kind = transport.KindAudio
		case video:
			f.Kind = transport.KindVideo
		default:
			f.Kind = transport.KindDocument
		}
		return doc.AsInputDocumentFileLocation(""), f, true
	}
	return nil, transport.File{}, false
}

func files(e tg.Entities, msg *tg.Message) []transport.File {
	loc, f, ok := fileOf(msg.Media)
	if !ok {
		return nil
	}
	f.Ref = refOf(e, msg.PeerID, msg.ID, mediaID(loc))
	return []transport.File{f}
}

// mediaID is Telegram's id of the photo or document at loc.
func mediaID(loc tg.InputFileLocationClass) int64 {
	switch l := loc.(type) {
	case *tg.InputPhotoFileLocation:
		return l.ID
	case *tg.InputDocumentFileLocation:
		return l.ID
	}
	return 0
}

// fetch reads one message by id, marking nothing as read; a channel's messages are only found through it.
// The message is nil when it is gone.
func fetch(ctx context.Context, api *tg.Client, channel tg.InputChannelClass, id int) (*tg.Message, []tg.UserClass, error) {
	ids := []tg.InputMessageClass{&tg.InputMessageID{ID: id}}
	var res tg.MessagesMessagesClass
	var err error
	if channel != nil {
		res, err = api.ChannelsGetMessages(ctx, &tg.ChannelsGetMessagesRequest{Channel: channel, ID: ids})
	} else {
		res, err = api.MessagesGetMessages(ctx, ids)
	}
	if err != nil {
		return nil, nil, err
	}
	list, ok := res.AsModified()
	if !ok {
		return nil, nil, nil
	}
	for _, class := range list.GetMessages() {
		if msg, ok := class.(*tg.Message); ok && msg.ID == id {
			return msg, list.GetUsers(), nil
		}
	}
	return nil, nil, nil
}

// connected is the API of a source that is signed in, or nil.
func (m *Manager) connected(id int64) *tg.Client {
	m.mu.Lock()
	c := m.conns[id]
	m.mu.Unlock()
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.login.Step != StepConnected {
		return nil
	}
	return c.files
}

// Download fetches a file this transport described. The message is read again first, since what Telegram needs
// to serve a file expires.
func (m *Manager) Download(ctx context.Context, sourceID int64, f transport.File, max int64) ([]byte, error) {
	api := m.connected(sourceID)
	if api == nil {
		return nil, transport.ErrNotConnected
	}
	var ref msgRef
	if err := json.Unmarshal(f.Ref, &ref); err != nil {
		return nil, errNotFile
	}
	var channel tg.InputChannelClass
	switch ref.Peer {
	case "user", "chat":
	case "channel":
		channel = &tg.InputChannel{ChannelID: ref.ID, AccessHash: ref.Hash}
	default:
		return nil, errNotFile
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	msg, _, err := fetch(ctx, api, channel, ref.Msg)
	if err != nil {
		return nil, downloadError(err)
	}
	if msg == nil || peerRef(msg.PeerID) != ref.Peer+":"+strconv.FormatInt(ref.ID, 10) {
		return nil, transport.ErrGone
	}
	loc, file, ok := fileOf(msg.Media)
	// An edit can put another file in the message; only the one that was described is handed out.
	if !ok || mediaID(loc) != ref.File {
		return nil, transport.ErrGone
	}
	if file.Size > max {
		return nil, transport.ErrTooLarge
	}
	var buf bytes.Buffer
	if _, err := downloader.NewDownloader().Download(api, loc).Stream(ctx, &limited{w: &buf, left: max}); err != nil {
		return nil, downloadError(err)
	}
	return buf.Bytes(), nil
}

func downloadError(err error) error {
	switch {
	case errors.Is(err, transport.ErrTooLarge):
		return transport.ErrTooLarge
	case auth.IsUnauthorized(err):
		return transport.ErrNotConnected
	case tgerr.Is(err, "CHANNEL_PRIVATE", "CHANNEL_INVALID", "MSG_ID_INVALID"):
		return transport.ErrGone
	}
	return fmt.Errorf("telegram: download: %w", err)
}
