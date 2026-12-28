package telegram

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"math"
	"math/big"
	"slices"
	"strconv"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/telegram"
	"github.com/gotd/td/telegram/updates/hook"
	"github.com/gotd/td/telegram/uploader"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"

	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
	"github.com/Gabo-div/n8n-assistant/server/internal/transport"
)

var (
	_ transport.Sender = (*Manager)(nil)

	// errUnsure stands for every error after which the message may have been sent. The library's own text is
	// dropped, since no platform error may reach a log or a program.
	errUnsure = errors.New("telegram: it may not have been sent")
	// errNotApplied is for an answer that arrived but could not be applied to the updates.
	errNotApplied = errors.New("telegram: the answer could not be applied")
)

// ResolveTo sets who is told the id of each sent message; call it before Start.
func (m *Manager) ResolveTo(r transport.Resolver) { m.resolver = r }

// middlewares are what every request of a run goes through. The first is the outermost, so the resolver sees an
// answer before the updates do, and is told a sent message's id before that message is handled.
func (m *Manager) middlewares(id int64, updates hook.UpdateHook) []telegram.Middleware {
	// The request succeeded by then: the error must not read as Telegram refusing it.
	apply := hook.UpdateHook(func(ctx context.Context, u tg.UpdatesClass) error {
		if updates(ctx, u) != nil {
			return errNotApplied
		}
		return nil
	})
	return []telegram.Middleware{apply, m.resolving(id)}
}

func (m *Manager) resolving(id int64) telegram.MiddlewareFunc {
	return func(next tg.Invoker) telegram.InvokeFunc {
		return func(ctx context.Context, input bin.Encoder, output bin.Decoder) error {
			if err := next.Invoke(ctx, input, output); err != nil {
				return err
			}
			var randomID int64
			switch req := input.(type) {
			case *tg.MessagesSendMessageRequest:
				randomID = req.RandomID
			case *tg.MessagesSendMediaRequest:
				randomID = req.RandomID
			default:
				return nil
			}
			if box, ok := output.(*tg.UpdatesBox); ok {
				if msg := sentID(box.Updates, randomID); msg != "" {
					m.tell(ctx, id, randomID, msg)
				}
			}
			return nil
		}
	}
}

// tell reports the id a sent message got. The message is out by now, so the request's end does not stop it.
func (m *Manager) tell(ctx context.Context, id, randomID int64, messageID string) {
	if m.resolver == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), publishTimeout)
	defer cancel()
	if err := m.resolver.Resolve(ctx, id, strconv.FormatInt(randomID, 10), messageID); err != nil {
		slog.Warn("telegram: record a sent message", "source", id, "err", err)
	}
}

// sentID is the id of the message sent with randomID, or "" when the answer does not say it.
func sentID(u tg.UpdatesClass, randomID int64) string {
	var list []tg.UpdateClass
	switch u := u.(type) {
	case *tg.UpdateShortSentMessage:
		return strconv.Itoa(u.ID)
	case *tg.Updates:
		list = u.Updates
	case *tg.UpdatesCombined:
		list = u.Updates
	}
	for _, update := range list {
		if m, ok := update.(*tg.UpdateMessageID); ok && m.RandomID == randomID {
			return strconv.Itoa(m.ID)
		}
	}
	return ""
}

// NewSendID chooses the random id of a message; the message gets another one from Telegram.
func (m *Manager) NewSendID(int64) (string, bool, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(math.MaxInt64))
	if err != nil {
		return "", false, err
	}
	return strconv.FormatInt(max(1, n.Int64()), 10), false, nil
}

func (m *Manager) Kinds() []transport.Kind {
	return []transport.Kind{transport.KindImage, transport.KindVideo, transport.KindGIF, transport.KindAudio, transport.KindVoice,
		transport.KindSticker, transport.KindDocument}
}

// Takes says whether a file of this kind can be sent. A sticker carries no text, which would be lost without
// anyone knowing.
func (m *Manager) Takes(k transport.Kind, text bool) bool {
	return slices.Contains(m.Kinds(), k) && (!text || k != transport.KindSticker)
}

func (m *Manager) Send(ctx context.Context, sourceID int64, o transport.Outgoing) (string, error) {
	if f := o.File; f != nil && !m.Takes(f.Kind, o.Text != "") {
		return "", transport.ErrUnsupported
	}
	randomID, err := strconv.ParseInt(o.SendID, 10, 64)
	if err != nil || randomID <= 0 {
		return "", transport.ErrRefused
	}
	var replyTo tg.InputReplyToClass
	if o.Quote != nil {
		id, err := msgID(o.Quote.MessageID)
		if err != nil {
			return "", err
		}
		replyTo = &tg.InputReplyToMessage{ReplyToMsgID: id}
	}
	api, c, peer, err := m.peer(ctx, sourceID, o.ChatRef, o.Peer)
	if err != nil {
		return "", err
	}
	var res tg.UpdatesClass
	var failed func(error) error
	if o.File == nil {
		// Fidus is stopping, and nothing of the message has been written.
		if ctx.Err() != nil {
			return "", transport.ErrNotSent
		}
		failed = c.watch()
		res, err = api.MessagesSendMessage(ctx, &tg.MessagesSendMessageRequest{
			Peer: peer, Message: o.Text, RandomID: randomID, ReplyTo: replyTo, NoWebpage: true,
		})
	} else {
		name := fileName(*o.File)
		file, uploadErr := uploader.NewUploader(api).FromBytes(ctx, name, o.File.Data)
		if uploadErr != nil {
			return "", unsent(uploadErr)
		}
		if ctx.Err() != nil {
			return "", transport.ErrNotSent
		}
		failed = c.watch()
		res, err = api.MessagesSendMedia(ctx, &tg.MessagesSendMediaRequest{
			Peer: peer, Media: inputMedia(file, name, *o.File), Message: o.Text, RandomID: randomID, ReplyTo: replyTo,
		})
	}
	if err != nil {
		return "", failed(err)
	}
	if id := sentID(res, randomID); id != "" {
		return id, nil
	}
	return "", errUnsure
}

// sendError says nothing was sent only when Telegram refused the request. A repeated random id is not such a
// case: the library asks again after losing a connection, and this answers a message that had arrived.
func sendError(err error) error {
	if rpcErr, ok := tgerr.As(err); ok && !rpcErr.IsType("RANDOM_ID_DUPLICATE") {
		switch rpcErr.Code {
		case 401:
			return transport.ErrNotConnected
		case 400, 403, 406, 420:
			return transport.ErrRefused
		}
	}
	return errUnsure
}

// unsent is why a file did not get there, before its message was ever asked for.
func unsent(err error) error {
	if told := sendError(err); !errors.Is(told, errUnsure) {
		return told
	}
	return transport.ErrNotSent
}

// watch gives how to read the error of a request made from now on. Once the connection was lost meanwhile the
// library has asked again, and a refusal of that second copy proves nothing about the first.
func (c *conn) watch() func(error) error {
	before := c.drops.Load()
	return func(err error) error {
		if c.drops.Load() != before {
			return errUnsure
		}
		return sendError(err)
	}
}

// changeError reads the error of a change to a sent message, where finding it already made is success.
func changeError(err error, failed func(error) error) error {
	if err == nil || tgerr.Is(err, "MESSAGE_NOT_MODIFIED") {
		return nil
	}
	return failed(err)
}

func msgID(s string) (int, error) {
	id, err := strconv.Atoi(s)
	if err != nil || id <= 0 {
		return 0, transport.ErrRefused
	}
	return id, nil
}

func fileName(f transport.OutFile) string {
	if f.Name != "" {
		return f.Name
	}
	switch f.Kind {
	case transport.KindImage:
		return "photo.jpg"
	case transport.KindVideo:
		return "video.mp4"
	case transport.KindGIF:
		return "animation.mp4"
	case transport.KindAudio:
		return "audio.ogg"
	case transport.KindVoice:
		return "voice.ogg"
	case transport.KindSticker:
		return "sticker.webp"
	}
	return "file"
}

func mimeType(f transport.OutFile) string {
	if f.MIME != "" {
		return f.MIME
	}
	switch f.Kind {
	case transport.KindVideo, transport.KindGIF:
		return "video/mp4"
	case transport.KindAudio, transport.KindVoice:
		return "audio/ogg"
	case transport.KindSticker:
		return "image/webp"
	}
	return "application/octet-stream"
}

// whole is a length in whole seconds that fits the wire; a negative one or no number counts as none.
func whole(seconds float64) float64 {
	if !(seconds > 0) {
		return 0
	}
	return min(math.Round(seconds), math.MaxInt32)
}

func inputMedia(file tg.InputFileClass, name string, f transport.OutFile) tg.InputMediaClass {
	if f.Kind == transport.KindImage {
		return &tg.InputMediaUploadedPhoto{File: file}
	}
	doc := &tg.InputMediaUploadedDocument{
		File: file, MimeType: mimeType(f), Attributes: []tg.DocumentAttributeClass{&tg.DocumentAttributeFilename{FileName: name}},
	}
	seconds := max(1, whole(f.Seconds))
	video := &tg.DocumentAttributeVideo{Duration: seconds, W: int(min(f.Width, math.MaxInt32)), H: int(min(f.Height, math.MaxInt32))}
	switch f.Kind {
	case transport.KindVideo:
		video.SupportsStreaming = true
		doc.Attributes = append(doc.Attributes, video)
	case transport.KindGIF:
		doc.Attributes = append(doc.Attributes, &tg.DocumentAttributeAnimated{}, video)
	case transport.KindAudio, transport.KindVoice:
		doc.Attributes = append(doc.Attributes, &tg.DocumentAttributeAudio{Voice: f.Kind == transport.KindVoice, Duration: int(seconds)})
	case transport.KindSticker:
		doc.Attributes = append(doc.Attributes, &tg.DocumentAttributeSticker{Alt: "🙂", Stickerset: &tg.InputStickerSetEmpty{}})
	case transport.KindDocument:
		// Otherwise Telegram shows a picture or a video as such.
		doc.ForceFile = true
	}
	return doc
}

func (m *Manager) conn(id int64) *conn {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.conns[id]
}

// peer is the API and the address of a chat of a signed-in source: as last seen, as raw holds it, or else after
// listing the chats once.
func (m *Manager) peer(ctx context.Context, id int64, ref string, raw []byte) (*tg.Client, *conn, tg.InputPeerClass, error) {
	// Everything that reaches a chat for an integration comes through here.
	if transport.Closed(sources.KindTelegram, ref) {
		return nil, nil, nil, transport.ErrUnknownChat
	}
	api, c := m.connected(id), m.conn(id)
	if api == nil || c == nil {
		return nil, nil, nil, transport.ErrNotConnected
	}
	if p := c.peer(ref); p != nil {
		return api, c, p, nil
	}
	if p := rawPeer(raw, ref); p != nil {
		return api, c, p, nil
	}
	err := m.loadChats(ctx, id, c, api)
	if err != nil {
		slog.Warn("telegram: chats not listed before sending", "source", id)
	}
	if p := c.peer(ref); p != nil {
		return api, c, p, nil
	}
	// Without the list there is no telling whether the chat is there.
	if err != nil {
		return nil, nil, nil, transport.ErrNotSent
	}
	return nil, nil, nil, transport.ErrUnknownChat
}

// rawPeer reads the address of chat ref out of a message's reference, if it is that chat and says enough.
func rawPeer(raw []byte, ref string) tg.InputPeerClass {
	var r msgRef
	if json.Unmarshal(raw, &r) != nil || r.Peer+":"+strconv.FormatInt(r.ID, 10) != ref {
		return nil
	}
	switch {
	case r.Peer == "chat":
		return &tg.InputPeerChat{ChatID: r.ID}
	case r.Peer == "user" && r.Hash != 0:
		return &tg.InputPeerUser{UserID: r.ID, AccessHash: r.Hash}
	case r.Peer == "channel" && r.Hash != 0:
		return &tg.InputPeerChannel{ChannelID: r.ID, AccessHash: r.Hash}
	}
	return nil
}

func (c *conn) peer(ref string) tg.InputPeerClass {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.peers[ref]
}

func (c *conn) learn(peers map[string]tg.InputPeerClass) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.peers == nil {
		c.peers = map[string]tg.InputPeerClass{}
	}
	maps.Copy(c.peers, peers)
}

// inputPeers are the addresses of the listed chats. Telegram's short forms carry a hash that cannot be written to.
func inputPeers(users []tg.UserClass, chats []tg.ChatClass) map[string]tg.InputPeerClass {
	out := map[string]tg.InputPeerClass{}
	for _, u := range users {
		if user, ok := u.(*tg.User); ok && !user.Min {
			ref := "user:" + strconv.FormatInt(user.ID, 10)
			if user.Self {
				out[ref] = &tg.InputPeerSelf{}
			} else {
				out[ref] = &tg.InputPeerUser{UserID: user.ID, AccessHash: user.AccessHash}
			}
		}
	}
	for _, c := range chats {
		switch c := c.(type) {
		case *tg.Chat:
			out["chat:"+strconv.FormatInt(c.ID, 10)] = &tg.InputPeerChat{ChatID: c.ID}
		case *tg.Channel:
			if !c.Min {
				out["channel:"+strconv.FormatInt(c.ID, 10)] = &tg.InputPeerChannel{ChannelID: c.ID, AccessHash: c.AccessHash}
			}
		}
	}
	return out
}

// seenPeer is the address of the chat of a received message, when its entities name it.
func seenPeer(e tg.Entities, peer tg.PeerClass) map[string]tg.InputPeerClass {
	switch p := peer.(type) {
	case *tg.PeerUser:
		if u, ok := e.Users[p.UserID]; ok {
			return inputPeers([]tg.UserClass{u}, nil)
		}
	case *tg.PeerChat:
		if c, ok := e.Chats[p.ChatID]; ok {
			return inputPeers(nil, []tg.ChatClass{c})
		}
	case *tg.PeerChannel:
		if c, ok := e.Channels[p.ChannelID]; ok {
			return inputPeers(nil, []tg.ChatClass{c})
		}
	}
	return nil
}

func (m *Manager) React(ctx context.Context, sourceID int64, chatRef string, t transport.Target, emoji string) error {
	id, err := msgID(t.MessageID)
	if err != nil {
		return err
	}
	api, c, peer, err := m.peer(ctx, sourceID, chatRef, t.Raw)
	if err != nil {
		return err
	}
	req := &tg.MessagesSendReactionRequest{Peer: peer, MsgID: id}
	if emoji != "" {
		req.Reaction = []tg.ReactionClass{&tg.ReactionEmoji{Emoticon: emoji}}
	}
	failed := c.watch()
	_, err = api.MessagesSendReaction(ctx, req)
	return changeError(err, failed)
}

// Edit changes the text of a sent message, or the caption when it has a file.
func (m *Manager) Edit(ctx context.Context, sourceID int64, chatRef string, own transport.Own, text string) error {
	id, err := msgID(own.MessageID)
	if err != nil {
		return err
	}
	api, c, peer, err := m.peer(ctx, sourceID, chatRef, nil)
	if err != nil {
		return err
	}
	req := &tg.MessagesEditMessageRequest{Peer: peer, ID: id, NoWebpage: true}
	req.SetMessage(text) // an empty text removes the caption, so it must be sent too
	failed := c.watch()
	_, err = api.MessagesEditMessage(ctx, req)
	return changeError(err, failed)
}

// Delete removes a sent message for everyone.
func (m *Manager) Delete(ctx context.Context, sourceID int64, chatRef string, own transport.Own) error {
	id, err := msgID(own.MessageID)
	if err != nil {
		return err
	}
	api, c, peer, err := m.peer(ctx, sourceID, chatRef, nil)
	if err != nil {
		return err
	}
	failed := c.watch()
	if channel, ok := peer.(*tg.InputPeerChannel); ok {
		_, err = api.ChannelsDeleteMessages(ctx, &tg.ChannelsDeleteMessagesRequest{
			Channel: &tg.InputChannel{ChannelID: channel.ChannelID, AccessHash: channel.AccessHash}, ID: []int{id},
		})
	} else {
		_, err = api.MessagesDeleteMessages(ctx, &tg.MessagesDeleteMessagesRequest{Revoke: true, ID: []int{id}})
	}
	return changeError(err, failed)
}
