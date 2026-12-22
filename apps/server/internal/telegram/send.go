package telegram

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/gotd/td/telegram/downloader"
	"github.com/gotd/td/telegram/uploader"
	"github.com/gotd/td/tg"
)

const (
	// MaxMCPMediaBytes caps raw bytes uploaded or downloaded through MCP media tools.
	MaxMCPMediaBytes = 8 << 20

	defaultRecentLimit = 20
	maxRecentLimit     = 50
)

var (
	ErrNotConnected   = errors.New("telegram: the source is not connected")
	ErrUnknownChat    = errors.New("telegram: chat peer is not loaded in this session")
	ErrInvalidMedia   = errors.New("telegram: unsupported media kind or payload")
	ErrInvalidMsgID   = errors.New("telegram: invalid message id")
	ErrUnknownMessage = errors.New("telegram: message not found in chat")
	ErrNoMedia        = errors.New("telegram: message has no downloadable media")
	ErrMediaTooLarge  = errors.New("telegram: media exceeds size limit")
)

// ChatMessage is one recent Telegram message returned to allowlisted MCP tokens.
type ChatMessage struct {
	ID              string
	Author          string
	FromMe          bool
	SentAt          time.Time
	Text            string
	ReplyToID       string
	MediaKind       string
	MediaMime       string
	MediaSize       int64
	MediaFilename   string
	QuotedMediaKind string
	QuotedMediaMime string
	QuotedMediaSize int64
}

// MediaDownload holds raw bytes downloaded on demand from a Telegram message.
type MediaDownload struct {
	Kind     string
	MimeType string
	Filename string
	Data     []byte
}

// MediaUpload describes media to send to an allowlisted Telegram chat.
type MediaUpload struct {
	Kind      string // sticker, voice, audio, image, video, document
	Data      []byte
	MimeType  string
	Filename  string
	Caption   string
	Seconds   float64
	Width     uint32
	Height    uint32
	ReplyToID string
}

func randomMessageID() (int64, error) {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return 0, err
	}
	v := int64(binary.LittleEndian.Uint64(b[:]) & 0x7fffffffffffffff)
	if v == 0 {
		v = 1
	}
	return v, nil
}

func parseMsgID(s string) (int, error) {
	id, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil || id <= 0 {
		return 0, ErrInvalidMsgID
	}
	return id, nil
}

func sentMessageID(u tg.UpdatesClass) string {
	switch v := u.(type) {
	case *tg.UpdateShortSentMessage:
		return strconv.Itoa(v.ID)
	case *tg.Updates:
		for _, upd := range v.Updates {
			if m, ok := upd.(*tg.UpdateMessageID); ok {
				return strconv.Itoa(m.ID)
			}
			if nm, ok := upd.(*tg.UpdateNewMessage); ok {
				if msg, ok := nm.Message.(*tg.Message); ok {
					return strconv.Itoa(msg.ID)
				}
			}
			if nc, ok := upd.(*tg.UpdateNewChannelMessage); ok {
				if msg, ok := nc.Message.(*tg.Message); ok {
					return strconv.Itoa(msg.ID)
				}
			}
		}
	}
	return ""
}

func (m *Manager) resolvePeer(ctx context.Context, sourceID int64, chatRef string, allowNilAPI bool) (*tg.Client, tg.InputPeerClass, error) {
	m.mu.Lock()
	c := m.conns[sourceID]
	m.mu.Unlock()
	if c == nil {
		return nil, nil, ErrNotConnected
	}
	c.mu.Lock()
	api, peer := c.api, c.peers[chatRef]
	c.mu.Unlock()
	if api == nil && !allowNilAPI {
		return nil, nil, ErrNotConnected
	}
	if peer == nil && api != nil {
		_ = m.loadChats(ctx, sourceID, c, api)
		c.mu.Lock()
		peer = c.peers[chatRef]
		c.mu.Unlock()
	}
	if peer == nil {
		return nil, nil, ErrUnknownChat
	}
	return api, peer, nil
}

// SendText delivers a plain-text message (with optional reply) to an allowlisted Telegram chat.
// Link previews are disabled (NoWebpage) and it never marks messages as read, edits, or deletes anything.
func (m *Manager) SendText(ctx context.Context, sourceID int64, chatRef, text, replyToID string) (string, error) {
	var replyID int
	if strings.TrimSpace(replyToID) != "" {
		var err error
		if replyID, err = parseMsgID(replyToID); err != nil {
			return "", err
		}
	}
	m.mu.Lock()
	sendFn := m.sendText
	m.mu.Unlock()
	api, peer, err := m.resolvePeer(ctx, sourceID, chatRef, sendFn != nil)
	if err != nil {
		return "", err
	}
	rid, err := randomMessageID()
	if err != nil {
		return "", err
	}
	if sendFn != nil {
		return sendFn(ctx, api, peer, text, replyID, rid)
	}
	req := &tg.MessagesSendMessageRequest{
		Peer:      peer,
		Message:   text,
		RandomID:  rid,
		NoWebpage: true,
	}
	if replyID > 0 {
		req.ReplyTo = &tg.InputReplyToMessage{ReplyToMsgID: replyID}
	}
	res, err := api.MessagesSendMessage(ctx, req)
	if err != nil {
		return "", err
	}
	return sentMessageID(res), nil
}

// SendMedia uploads and sends a sticker, voice note, audio, image, video or document to an allowlisted Telegram chat.
func (m *Manager) SendMedia(ctx context.Context, sourceID int64, chatRef string, u MediaUpload) (string, error) {
	if len(u.Data) == 0 || len(u.Data) > MaxMCPMediaBytes {
		return "", ErrInvalidMedia
	}
	switch u.Kind {
	case "sticker", "voice", "audio", "image", "video", "document":
	default:
		return "", ErrInvalidMedia
	}
	var replyID int
	if strings.TrimSpace(u.ReplyToID) != "" {
		var err error
		if replyID, err = parseMsgID(u.ReplyToID); err != nil {
			return "", err
		}
	}
	m.mu.Lock()
	sendFn := m.sendMedia
	m.mu.Unlock()
	api, peer, err := m.resolvePeer(ctx, sourceID, chatRef, sendFn != nil)
	if err != nil {
		return "", err
	}
	rid, err := randomMessageID()
	if err != nil {
		return "", err
	}
	if sendFn != nil {
		return sendFn(ctx, api, peer, u, replyID, rid)
	}
	fileName := defaultFilename(u)
	uploaded, err := uploader.NewUploader(api).FromBytes(ctx, fileName, u.Data)
	if err != nil {
		return "", err
	}
	media := buildInputMedia(uploaded, fileName, u)
	req := &tg.MessagesSendMediaRequest{
		Peer:     peer,
		Media:    media,
		Message:  u.Caption,
		RandomID: rid,
	}
	if replyID > 0 {
		req.ReplyTo = &tg.InputReplyToMessage{ReplyToMsgID: replyID}
	}
	res, err := api.MessagesSendMedia(ctx, req)
	if err != nil {
		return "", err
	}
	return sentMessageID(res), nil
}

func defaultFilename(u MediaUpload) string {
	if strings.TrimSpace(u.Filename) != "" {
		return u.Filename
	}
	switch u.Kind {
	case "sticker":
		return "sticker.webp"
	case "voice":
		return "voice.ogg"
	case "audio":
		return "audio.ogg"
	case "image":
		return "photo.jpg"
	case "video":
		return "video.mp4"
	default:
		return "file"
	}
}

func defaultMime(u MediaUpload) string {
	if strings.TrimSpace(u.MimeType) != "" {
		return u.MimeType
	}
	switch u.Kind {
	case "sticker":
		return "image/webp"
	case "voice", "audio":
		return "audio/ogg"
	case "image":
		return "image/jpeg"
	case "video":
		return "video/mp4"
	default:
		return "application/octet-stream"
	}
}

func buildInputMedia(file tg.InputFileClass, name string, u MediaUpload) tg.InputMediaClass {
	if u.Kind == "image" {
		return &tg.InputMediaUploadedPhoto{File: file}
	}
	attrs := []tg.DocumentAttributeClass{&tg.DocumentAttributeFilename{FileName: name}}
	switch u.Kind {
	case "sticker":
		attrs = append(attrs, &tg.DocumentAttributeSticker{Alt: "🙂", Stickerset: &tg.InputStickerSetEmpty{}})
	case "voice":
		attrs = append(attrs, &tg.DocumentAttributeAudio{Voice: true, Duration: int(max(1, math.Round(u.Seconds)))})
	case "audio":
		attrs = append(attrs, &tg.DocumentAttributeAudio{Voice: false, Duration: int(max(1, math.Round(u.Seconds)))})
	case "video":
		attrs = append(attrs, &tg.DocumentAttributeVideo{
			Duration: max(1, math.Round(u.Seconds)), W: int(u.Width), H: int(u.Height), SupportsStreaming: true,
		})
	}
	return &tg.InputMediaUploadedDocument{File: file, MimeType: defaultMime(u), Attributes: attrs}
}

// React sets (or clears when emoji == "") a reaction on a message in an allowlisted Telegram chat.
func (m *Manager) React(ctx context.Context, sourceID int64, chatRef, messageID, emoji string) error {
	id, err := parseMsgID(messageID)
	if err != nil {
		return err
	}
	m.mu.Lock()
	reactFn := m.react
	m.mu.Unlock()
	api, peer, err := m.resolvePeer(ctx, sourceID, chatRef, reactFn != nil)
	if err != nil {
		return err
	}
	if reactFn != nil {
		return reactFn(ctx, api, peer, id, emoji)
	}
	var reactions []tg.ReactionClass
	if strings.TrimSpace(emoji) != "" {
		reactions = []tg.ReactionClass{&tg.ReactionEmoji{Emoticon: emoji}}
	}
	_, err = api.MessagesSendReaction(ctx, &tg.MessagesSendReactionRequest{
		Peer:     peer,
		MsgID:    id,
		Reaction: reactions,
	})
	return err
}

func inspectTGMedia(class tg.MessageMediaClass) (loc tg.InputFileLocationClass, kind, mime, filename string, size int64) {
	switch m := class.(type) {
	case *tg.MessageMediaPhoto:
		photo, ok := m.Photo.(*tg.Photo)
		if !ok {
			return nil, "", "", "", 0
		}
		best, bestSize := "", 0
		for _, s := range photo.Sizes {
			if ps, ok := s.(*tg.PhotoSize); ok && ps.Size <= MaxMCPMediaBytes && ps.Size > bestSize {
				best, bestSize = ps.Type, ps.Size
			}
		}
		if best == "" {
			return nil, "image", "image/jpeg", "", 0
		}
		return photo.AsInputPhotoFileLocation(best), "image", "image/jpeg", "", int64(bestSize)
	case *tg.MessageMediaDocument:
		doc, ok := m.Document.(*tg.Document)
		if !ok {
			return nil, "", "", "", 0
		}
		kind = "document"
		for _, a := range doc.Attributes {
			switch a := a.(type) {
			case *tg.DocumentAttributeFilename:
				filename = a.FileName
			case *tg.DocumentAttributeSticker:
				kind = "sticker"
			case *tg.DocumentAttributeAnimated:
				kind = "gif"
			case *tg.DocumentAttributeVideo:
				if kind != "gif" {
					kind = "video"
				}
			case *tg.DocumentAttributeAudio:
				if a.Voice {
					kind = "voice"
				} else {
					kind = "audio"
				}
			}
		}
		return doc.AsInputDocumentFileLocation(""), kind, doc.MimeType, filename, doc.Size
	}
	return nil, "", "", "", 0
}

// RecentMessages reads the newest messages from an allowlisted Telegram chat.
func (m *Manager) RecentMessages(ctx context.Context, sourceID int64, chatRef string, limit int) ([]ChatMessage, error) {
	if limit <= 0 {
		limit = defaultRecentLimit
	}
	limit = min(limit, maxRecentLimit)
	m.mu.Lock()
	histFn := m.history
	m.mu.Unlock()
	api, peer, err := m.resolvePeer(ctx, sourceID, chatRef, histFn != nil)
	if err != nil {
		return nil, err
	}
	if histFn != nil {
		return histFn(ctx, api, peer, limit)
	}
	res, err := api.MessagesGetHistory(ctx, &tg.MessagesGetHistoryRequest{Peer: peer, Limit: limit})
	if err != nil {
		return nil, err
	}
	mod, ok := res.AsModified()
	if !ok {
		return []ChatMessage{}, nil
	}
	ent := tg.Entities{Users: map[int64]*tg.User{}, Chats: map[int64]*tg.Chat{}, Channels: map[int64]*tg.Channel{}}
	for _, u := range mod.GetUsers() {
		if user, ok := u.(*tg.User); ok {
			ent.Users[user.ID] = user
		}
	}
	for _, c := range mod.GetChats() {
		switch c := c.(type) {
		case *tg.Chat:
			ent.Chats[c.ID] = c
		case *tg.Channel:
			ent.Channels[c.ID] = c
		}
	}
	byID := map[int]*tg.Message{}
	var ordered []*tg.Message
	for _, raw := range mod.GetMessages() {
		if msg, ok := raw.(*tg.Message); ok {
			byID[msg.ID] = msg
			ordered = append(ordered, msg)
		}
	}
	out := make([]ChatMessage, 0, len(ordered))
	for _, msg := range ordered {
		_, kind, mime, fname, size := inspectTGMedia(msg.Media)
		var replyID, qKind, qMime string
		var qSize int64
		if rid, ok := repliesTo(msg); ok {
			replyID = strconv.Itoa(rid)
			if old, ok := byID[rid]; ok {
				_, qKind, qMime, _, qSize = inspectTGMedia(old.Media)
			}
		}
		author := "Me"
		if !msg.Out {
			if from, ok := msg.FromID.(*tg.PeerUser); ok {
				author = chatTitle(ent, from.UserID)
			} else if p, ok := msg.PeerID.(*tg.PeerUser); ok {
				author = chatTitle(ent, p.UserID)
			} else {
				author = "Channel"
			}
		}
		out = append(out, ChatMessage{
			ID: strconv.Itoa(msg.ID), Author: author, FromMe: msg.Out, SentAt: time.Unix(int64(msg.Date), 0).UTC(),
			Text: strings.TrimSpace(msg.Message), ReplyToID: replyID,
			MediaKind: kind, MediaMime: mime, MediaSize: size, MediaFilename: fname,
			QuotedMediaKind: qKind, QuotedMediaMime: qMime, QuotedMediaSize: qSize,
		})
	}
	return out, nil
}

func fetchSingleMessage(ctx context.Context, api *tg.Client, peer tg.InputPeerClass, msgID int) (*tg.Message, error) {
	res, err := api.MessagesGetHistory(ctx, &tg.MessagesGetHistoryRequest{Peer: peer, OffsetID: msgID + 1, Limit: 1})
	if err != nil {
		return nil, err
	}
	mod, ok := res.AsModified()
	if !ok {
		return nil, ErrUnknownMessage
	}
	for _, raw := range mod.GetMessages() {
		if msg, ok := raw.(*tg.Message); ok && msg.ID == msgID {
			return msg, nil
		}
	}
	return nil, ErrUnknownMessage
}

// DownloadMedia downloads the media of messageID (or its replied-to message when quoted is true) from an allowlisted chat.
func (m *Manager) DownloadMedia(ctx context.Context, sourceID int64, chatRef, messageID string, quoted bool) (MediaDownload, error) {
	id, err := parseMsgID(messageID)
	if err != nil {
		return MediaDownload{}, err
	}
	m.mu.Lock()
	dlFn := m.download
	m.mu.Unlock()
	api, peer, err := m.resolvePeer(ctx, sourceID, chatRef, dlFn != nil)
	if err != nil {
		return MediaDownload{}, err
	}
	if dlFn != nil {
		return dlFn(ctx, api, peer, id, quoted)
	}
	msg, err := fetchSingleMessage(ctx, api, peer, id)
	if err != nil {
		return MediaDownload{}, err
	}
	if quoted {
		rid, ok := repliesTo(msg)
		if !ok {
			return MediaDownload{}, ErrNoMedia
		}
		msg, err = fetchSingleMessage(ctx, api, peer, rid)
		if err != nil {
			return MediaDownload{}, err
		}
	}
	loc, kind, mime, fname, size := inspectTGMedia(msg.Media)
	if loc == nil {
		return MediaDownload{}, ErrNoMedia
	}
	if size > MaxMCPMediaBytes {
		return MediaDownload{}, ErrMediaTooLarge
	}
	var buf bytes.Buffer
	if _, err := downloader.NewDownloader().Download(api, loc).Stream(ctx, &limited{w: &buf, left: MaxMCPMediaBytes}); err != nil {
		return MediaDownload{}, err
	}
	return MediaDownload{Kind: kind, MimeType: mime, Filename: fname, Data: buf.Bytes()}, nil
}
