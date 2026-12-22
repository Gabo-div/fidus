package whatsapp

import (
	"context"
	"encoding/binary"
	"errors"
	"math"
	"strings"
	"time"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"
)

const (
	// MaxMCPMediaBytes caps raw bytes uploaded or downloaded through MCP media tools.
	MaxMCPMediaBytes = 8 << 20

	maxRecentPerSource = 200
	defaultRecentLimit = 20
	maxRecentLimit     = 50
)

var (
	ErrNotConnected   = errors.New("whatsapp: the source is not connected")
	ErrInvalidChat    = errors.New("whatsapp: chat is not a sendable direct chat or group")
	ErrInvalidMedia   = errors.New("whatsapp: unsupported media kind or payload")
	ErrUnknownMessage = errors.New("whatsapp: message not found in recent chat history")
	ErrNoMedia        = errors.New("whatsapp: message has no downloadable media")
	ErrMediaTooLarge  = errors.New("whatsapp: media exceeds size limit")
)

type recentMsg struct {
	id        string
	chatRef   string
	senderJID types.JID
	author    string
	fromMe    bool
	sentAt    time.Time
	text      string
	replyToID string
	proto     *waE2E.Message
}

// ChatMessage is one recent WhatsApp message returned to allowlisted MCP tokens.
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

// MediaDownload holds raw bytes downloaded on demand from a recent WhatsApp message.
type MediaDownload struct {
	Kind     string
	MimeType string
	Filename string
	Data     []byte
}

// MediaUpload describes media to send to an allowlisted WhatsApp chat.
type MediaUpload struct {
	Kind      string // sticker, sound_sticker, voice, audio, image, video, document
	Data      []byte
	MimeType  string
	Filename  string
	Caption   string
	AudioData []byte // required for sound_sticker (ogg/opus)
	Seconds   float64
	Animated  *bool
	Width     uint32
	Height    uint32
	ReplyToID string
}

// parseSendJID accepts only direct chats, groups and LIDs — never newsletters or broadcast lists.
func parseSendJID(ref string) (types.JID, error) {
	jid, err := types.ParseJID(ref)
	if err != nil || jid.User == "" {
		return types.JID{}, ErrInvalidChat
	}
	switch jid.Server {
	case types.DefaultUserServer, types.GroupServer, types.HiddenUserServer:
		return jid.ToNonAD(), nil
	default:
		return types.JID{}, ErrInvalidChat
	}
}

func (m *Manager) remember(ctx context.Context, sourceID int64, cli *whatsmeow.Client, evt *events.Message) {
	if evt == nil || evt.Message == nil {
		return
	}
	chat := evt.Info.Chat.ToNonAD()
	if chat.Server != types.DefaultUserServer && chat.Server != types.GroupServer && chat.Server != types.HiddenUserServer {
		return
	}
	chatRef := chat.String()
	if chat.Server == types.HiddenUserServer && cli != nil && cli.Store != nil && cli.Store.LIDs != nil {
		if pn, err := cli.Store.LIDs.GetPNForLID(ctx, chat); err == nil && !pn.IsEmpty() && pn.Server == types.DefaultUserServer {
			chatRef = pn.ToNonAD().String()
		}
	}
	author := "Me"
	if !evt.Info.IsFromMe {
		if cli != nil {
			author = personName(ctx, cli, evt.Info.Sender.ToNonAD(), evt.Info.PushName)
		} else {
			author = fallbackName(evt.Info.Sender.ToNonAD(), evt.Info.PushName)
		}
	}
	var replyID string
	if ci := mediaContextInfo(evt.Message); ci != nil {
		replyID = ci.GetStanzaID()
	}
	rec := recentMsg{
		id:        evt.Info.ID,
		chatRef:   chatRef,
		senderJID: evt.Info.Sender.ToNonAD(),
		author:    author,
		fromMe:    evt.Info.IsFromMe,
		sentAt:    evt.Info.Timestamp.UTC(),
		text:      body(evt.Message),
		replyToID: replyID,
		proto:     evt.Message,
	}
	m.recentMu.Lock()
	defer m.recentMu.Unlock()
	if m.recent == nil {
		m.recent = map[int64][]recentMsg{}
	}
	list := m.recent[sourceID]
	list = append(list, rec)
	if len(list) > maxRecentPerSource {
		list = list[len(list)-maxRecentPerSource:]
	}
	m.recent[sourceID] = list
}

func (m *Manager) findRecent(sourceID int64, chatRef, messageID string) (*recentMsg, bool) {
	if messageID == "" {
		return nil, false
	}
	m.recentMu.Lock()
	defer m.recentMu.Unlock()
	list := m.recent[sourceID]
	for i := len(list) - 1; i >= 0; i-- {
		if list[i].chatRef == chatRef && list[i].id == messageID {
			cp := list[i]
			return &cp, true
		}
	}
	return nil, false
}

func mediaContextInfo(m *waE2E.Message) *waE2E.ContextInfo {
	if m == nil {
		return nil
	}
	for _, ci := range []*waE2E.ContextInfo{
		m.GetExtendedTextMessage().GetContextInfo(),
		m.GetImageMessage().GetContextInfo(),
		m.GetVideoMessage().GetContextInfo(),
		m.GetDocumentMessage().GetContextInfo(),
		m.GetAudioMessage().GetContextInfo(),
		m.GetStickerMessage().GetContextInfo(),
	} {
		if ci != nil && (ci.GetStanzaID() != "" || ci.GetQuotedMessage() != nil) {
			return ci
		}
	}
	return nil
}

func inspectProtoMedia(m *waE2E.Message) (file whatsmeow.DownloadableMessage, kind, mime, filename string, size int64) {
	if m == nil {
		return nil, "", "", "", 0
	}
	switch {
	case m.GetImageMessage() != nil:
		i := m.GetImageMessage()
		return i, "image", i.GetMimetype(), "", int64(i.GetFileLength()) //nolint:gosec // file length fits int64
	case m.GetVideoMessage() != nil:
		v := m.GetVideoMessage()
		k := "video"
		if v.GetGifPlayback() {
			k = "gif"
		}
		return v, k, v.GetMimetype(), "", int64(v.GetFileLength()) //nolint:gosec // file length fits int64
	case m.GetAudioMessage() != nil:
		a := m.GetAudioMessage()
		k := "audio"
		if a.GetPTT() {
			k = "voice"
		}
		return a, k, a.GetMimetype(), "", int64(a.GetFileLength()) //nolint:gosec // file length fits int64
	case m.GetStickerMessage() != nil:
		s := m.GetStickerMessage()
		return s, "sticker", cmpOr(s.GetMimetype(), "image/webp"), "", int64(s.GetFileLength()) //nolint:gosec // file length fits int64
	case m.GetDocumentMessage() != nil:
		d := m.GetDocumentMessage()
		return d, "document", d.GetMimetype(), d.GetFileName(), int64(d.GetFileLength()) //nolint:gosec // file length fits int64
	}
	return nil, "", "", "", 0
}

func cmpOr(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return a
	}
	return b
}

func replyContextInfo(chat types.JID, target *recentMsg) *waE2E.ContextInfo {
	if target == nil {
		return nil
	}
	ci := &waE2E.ContextInfo{StanzaID: proto.String(target.id), QuotedMessage: target.proto}
	if chat.Server == types.GroupServer && !target.senderJID.IsEmpty() {
		ci.Participant = proto.String(target.senderJID.String())
	}
	return ci
}

// SendText delivers a plain-text message (with optional reply) to an allowlisted WhatsApp chat.
// It never marks messages as read, sets presence, or deletes/edits anything.
func (m *Manager) SendText(ctx context.Context, sourceID int64, chatRef, text, replyToID string) (string, error) {
	jid, err := parseSendJID(chatRef)
	if err != nil {
		return "", err
	}
	var target *recentMsg
	if replyToID != "" {
		target, _ = m.findRecent(sourceID, chatRef, replyToID)
	}
	m.mu.Lock()
	cli := m.clients[sourceID]
	sendFn := m.send
	m.mu.Unlock()
	if sendFn != nil {
		return sendFn(ctx, cli, jid, text, target)
	}
	if cli == nil || !cli.IsConnected() || !cli.IsLoggedIn() {
		return "", ErrNotConnected
	}
	var msg *waE2E.Message
	if ci := replyContextInfo(jid, target); ci != nil {
		msg = &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: proto.String(text), ContextInfo: ci}}
	} else {
		msg = &waE2E.Message{Conversation: proto.String(text)}
	}
	resp, err := cli.SendMessage(ctx, jid, msg)
	if err != nil {
		return "", err
	}
	return resp.ID, nil
}

// SendMedia uploads and sends a sticker, sound_sticker, voice note, audio, image, video or document to an allowlisted chat.
func (m *Manager) SendMedia(ctx context.Context, sourceID int64, chatRef string, u MediaUpload) (string, error) {
	jid, err := parseSendJID(chatRef)
	if err != nil {
		return "", err
	}
	if err := validateMediaUpload(u); err != nil {
		return "", err
	}
	var target *recentMsg
	if u.ReplyToID != "" {
		target, _ = m.findRecent(sourceID, chatRef, u.ReplyToID)
	}
	m.mu.Lock()
	cli := m.clients[sourceID]
	sendFn := m.sendMedia
	m.mu.Unlock()
	if sendFn != nil {
		return sendFn(ctx, cli, jid, u, target)
	}
	if cli == nil || !cli.IsConnected() || !cli.IsLoggedIn() {
		return "", ErrNotConnected
	}
	msg, err := buildMediaMessage(ctx, cli, jid, u, target)
	if err != nil {
		return "", err
	}
	resp, err := cli.SendMessage(ctx, jid, msg)
	if err != nil {
		return "", err
	}
	return resp.ID, nil
}

func validateMediaUpload(u MediaUpload) error {
	if len(u.Data) == 0 || len(u.Data) > MaxMCPMediaBytes {
		return ErrInvalidMedia
	}
	switch u.Kind {
	case "sticker":
		return nil
	case "sound_sticker":
		if len(u.AudioData) == 0 || len(u.AudioData) > MaxMCPMediaBytes {
			return ErrInvalidMedia
		}
		return nil
	case "voice", "audio", "image", "video", "document":
		return nil
	default:
		return ErrInvalidMedia
	}
}

func buildMediaMessage(ctx context.Context, cli *whatsmeow.Client, jid types.JID, u MediaUpload, target *recentMsg) (*waE2E.Message, error) {
	ci := replyContextInfo(jid, target)
	switch u.Kind {
	case "sticker":
		up, err := cli.Upload(ctx, u.Data, whatsmeow.MediaImage)
		if err != nil {
			return nil, err
		}
		st := buildStickerProto(up, u)
		st.ContextInfo = ci
		return &waE2E.Message{StickerMessage: st}, nil
	case "sound_sticker":
		stUp, err := cli.Upload(ctx, u.Data, whatsmeow.MediaImage)
		if err != nil {
			return nil, err
		}
		audUp, err := cli.Upload(ctx, u.AudioData, whatsmeow.MediaAudio)
		if err != nil {
			return nil, err
		}
		secs := u.Seconds
		if secs <= 0 {
			secs = oggSeconds(u.AudioData)
		}
		st := buildStickerProto(stUp, u)
		st.IsAnimated = proto.Bool(true)
		st.StickerSentTS = proto.Int64(time.Now().UnixMilli())
		st.Premium = proto.Int32(0)
		st.Emojis = proto.String("🔊")
		st.Audio = &waE2E.StickerMessage_AudioMessage{AudioMessage: buildAudioProto(audUp, cmpOr(u.MimeType, "audio/ogg; codecs=opus"), secs, false)}
		st.ContextInfo = ci
		return &waE2E.Message{AudioStickerMessage: &waE2E.FutureProofMessage{Message: &waE2E.Message{StickerMessage: st}}}, nil
	case "voice", "audio":
		up, err := cli.Upload(ctx, u.Data, whatsmeow.MediaAudio)
		if err != nil {
			return nil, err
		}
		secs := u.Seconds
		if secs <= 0 {
			secs = oggSeconds(u.Data)
		}
		mime := cmpOr(u.MimeType, "audio/ogg; codecs=opus")
		a := buildAudioProto(up, mime, secs, u.Kind == "voice")
		a.ContextInfo = ci
		return &waE2E.Message{AudioMessage: a}, nil
	case "image":
		up, err := cli.Upload(ctx, u.Data, whatsmeow.MediaImage)
		if err != nil {
			return nil, err
		}
		img := &waE2E.ImageMessage{
			URL: proto.String(up.URL), DirectPath: proto.String(up.DirectPath), MediaKey: up.MediaKey,
			FileEncSHA256: up.FileEncSHA256, FileSHA256: up.FileSHA256, FileLength: proto.Uint64(up.FileLength),
			Mimetype: proto.String(cmpOr(u.MimeType, "image/jpeg")), MediaKeyTimestamp: proto.Int64(time.Now().Unix()),
			ContextInfo: ci,
		}
		if u.Caption != "" {
			img.Caption = proto.String(u.Caption)
		}
		return &waE2E.Message{ImageMessage: img}, nil
	case "video":
		up, err := cli.Upload(ctx, u.Data, whatsmeow.MediaVideo)
		if err != nil {
			return nil, err
		}
		v := &waE2E.VideoMessage{
			URL: proto.String(up.URL), DirectPath: proto.String(up.DirectPath), MediaKey: up.MediaKey,
			FileEncSHA256: up.FileEncSHA256, FileSHA256: up.FileSHA256, FileLength: proto.Uint64(up.FileLength),
			Mimetype: proto.String(cmpOr(u.MimeType, "video/mp4")), MediaKeyTimestamp: proto.Int64(time.Now().Unix()),
			ContextInfo: ci,
		}
		if u.Caption != "" {
			v.Caption = proto.String(u.Caption)
		}
		if u.Seconds > 0 {
			v.Seconds = proto.Uint32(uint32(max(1, math.Round(u.Seconds))))
		}
		return &waE2E.Message{VideoMessage: v}, nil
	case "document":
		up, err := cli.Upload(ctx, u.Data, whatsmeow.MediaDocument)
		if err != nil {
			return nil, err
		}
		doc := &waE2E.DocumentMessage{
			URL: proto.String(up.URL), DirectPath: proto.String(up.DirectPath), MediaKey: up.MediaKey,
			FileEncSHA256: up.FileEncSHA256, FileSHA256: up.FileSHA256, FileLength: proto.Uint64(up.FileLength),
			Mimetype: proto.String(cmpOr(u.MimeType, "application/octet-stream")),
			FileName: proto.String(cmpOr(u.Filename, "file")), MediaKeyTimestamp: proto.Int64(time.Now().Unix()),
			ContextInfo: ci,
		}
		if u.Caption != "" {
			doc.Caption = proto.String(u.Caption)
		}
		return &waE2E.Message{DocumentMessage: doc}, nil
	default:
		return nil, ErrInvalidMedia
	}
}

func buildStickerProto(up whatsmeow.UploadResponse, u MediaUpload) *waE2E.StickerMessage {
	animated, w, h := webpInfo(u.Data)
	if u.Animated != nil {
		animated = *u.Animated
	}
	if u.Width > 0 && u.Height > 0 {
		w, h = u.Width, u.Height
	}
	s := &waE2E.StickerMessage{
		Mimetype: proto.String("image/webp"), URL: proto.String(up.URL), DirectPath: proto.String(up.DirectPath),
		MediaKey: up.MediaKey, FileEncSHA256: up.FileEncSHA256, FileSHA256: up.FileSHA256,
		FileLength: proto.Uint64(up.FileLength), IsAnimated: proto.Bool(animated),
		MediaKeyTimestamp: proto.Int64(time.Now().Unix()),
	}
	if w > 0 && h > 0 {
		s.Width, s.Height = proto.Uint32(w), proto.Uint32(h)
	}
	return s
}

func buildAudioProto(up whatsmeow.UploadResponse, mime string, seconds float64, ptt bool) *waE2E.AudioMessage {
	return &waE2E.AudioMessage{
		URL: proto.String(up.URL), DirectPath: proto.String(up.DirectPath), MediaKey: up.MediaKey,
		FileEncSHA256: up.FileEncSHA256, FileSHA256: up.FileSHA256, FileLength: proto.Uint64(up.FileLength),
		Mimetype: proto.String(mime), Seconds: proto.Uint32(uint32(max(1, math.Round(seconds)))),
		PTT: proto.Bool(ptt), MediaKeyTimestamp: proto.Int64(time.Now().Unix()),
	}
}

// React sends (or clears when emoji == "") a reaction on a message in an allowlisted chat.
func (m *Manager) React(ctx context.Context, sourceID int64, chatRef, messageID, emoji string) error {
	jid, err := parseSendJID(chatRef)
	if err != nil {
		return err
	}
	if strings.TrimSpace(messageID) == "" {
		return ErrUnknownMessage
	}
	var sender types.JID
	if rec, ok := m.findRecent(sourceID, chatRef, messageID); ok {
		sender = rec.senderJID
	}
	m.mu.Lock()
	cli := m.clients[sourceID]
	reactFn := m.react
	m.mu.Unlock()
	if reactFn != nil {
		return reactFn(ctx, cli, jid, sender, messageID, emoji)
	}
	if cli == nil || !cli.IsConnected() || !cli.IsLoggedIn() {
		return ErrNotConnected
	}
	_, err = cli.SendMessage(ctx, jid, cli.BuildReaction(jid, sender, messageID, emoji))
	return err
}

// RecentMessages returns the newest messages seen in memory for chatRef on sourceID.
func (m *Manager) RecentMessages(_ context.Context, sourceID int64, chatRef string, limit int) ([]ChatMessage, error) {
	if _, err := parseSendJID(chatRef); err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = defaultRecentLimit
	}
	limit = min(limit, maxRecentLimit)
	m.recentMu.Lock()
	list := m.recent[sourceID]
	out := make([]ChatMessage, 0, min(limit, len(list)))
	for i := len(list) - 1; i >= 0 && len(out) < limit; i-- {
		r := list[i]
		if r.chatRef != chatRef {
			continue
		}
		_, kind, mime, fname, size := inspectProtoMedia(r.proto)
		var qKind, qMime string
		var qSize int64
		if ci := mediaContextInfo(r.proto); ci != nil && ci.GetQuotedMessage() != nil {
			_, qKind, qMime, _, qSize = inspectProtoMedia(ci.GetQuotedMessage())
		}
		out = append(out, ChatMessage{
			ID: r.id, Author: r.author, FromMe: r.fromMe, SentAt: r.sentAt, Text: r.text, ReplyToID: r.replyToID,
			MediaKind: kind, MediaMime: mime, MediaSize: size, MediaFilename: fname,
			QuotedMediaKind: qKind, QuotedMediaMime: qMime, QuotedMediaSize: qSize,
		})
	}
	m.recentMu.Unlock()
	return out, nil
}

// DownloadMedia downloads the raw bytes of a recent message's media (or its quoted message's media when quoted is true).
func (m *Manager) DownloadMedia(ctx context.Context, sourceID int64, chatRef, messageID string, quoted bool) (MediaDownload, error) {
	if _, err := parseSendJID(chatRef); err != nil {
		return MediaDownload{}, err
	}
	rec, ok := m.findRecent(sourceID, chatRef, messageID)
	if !ok {
		return MediaDownload{}, ErrUnknownMessage
	}
	msg := rec.proto
	if quoted {
		ci := mediaContextInfo(msg)
		if ci == nil || ci.GetQuotedMessage() == nil {
			return MediaDownload{}, ErrNoMedia
		}
		msg = ci.GetQuotedMessage()
	}
	file, kind, mime, fname, size := inspectProtoMedia(msg)
	if file == nil {
		return MediaDownload{}, ErrNoMedia
	}
	if size > MaxMCPMediaBytes {
		return MediaDownload{}, ErrMediaTooLarge
	}
	m.mu.Lock()
	cli := m.clients[sourceID]
	dl := m.download
	m.mu.Unlock()
	if dl == nil {
		if cli == nil || !cli.IsConnected() || !cli.IsLoggedIn() {
			return MediaDownload{}, ErrNotConnected
		}
		dl = func(ctx context.Context, c *whatsmeow.Client, f whatsmeow.DownloadableMessage) ([]byte, error) {
			return c.Download(ctx, f)
		}
	}
	data, err := dl(ctx, cli, file)
	if err != nil {
		return MediaDownload{}, err
	}
	if len(data) > MaxMCPMediaBytes {
		return MediaDownload{}, ErrMediaTooLarge
	}
	return MediaDownload{Kind: kind, MimeType: mime, Filename: fname, Data: data}, nil
}

// webpInfo inspects a RIFF/WEBP header for animation flag and dimensions without external tools.
func webpInfo(data []byte) (animated bool, width, height uint32) {
	if len(data) < 20 || string(data[:4]) != "RIFF" || string(data[8:12]) != "WEBP" {
		return false, 0, 0
	}
	tag := string(data[12:16])
	switch tag {
	case "VP8X":
		if len(data) < 30 {
			return false, 0, 0
		}
		animated = data[20]&0x02 != 0
		width = 1 + (uint32(data[24]) | uint32(data[25])<<8 | uint32(data[26])<<16)
		height = 1 + (uint32(data[27]) | uint32(data[28])<<8 | uint32(data[29])<<16)
	case "VP8 ":
		if len(data) >= 30 && data[23] == 0x9d && data[24] == 0x01 && data[25] == 0x2a {
			width = uint32(binary.LittleEndian.Uint16(data[26:28]) & 0x3fff)
			height = uint32(binary.LittleEndian.Uint16(data[28:30]) & 0x3fff)
		}
	case "VP8L":
		if len(data) >= 25 && data[20] == 0x2f {
			bits := binary.LittleEndian.Uint32(data[21:25])
			width = 1 + (bits & 0x3fff)
			height = 1 + ((bits >> 14) & 0x3fff)
		}
	}
	return animated, width, height
}

// oggSeconds estimates duration from the last OggS page's 48 kHz Opus granule position.
func oggSeconds(data []byte) float64 {
	var best uint64
	for i := 0; i+14 <= len(data); i++ {
		if data[i] == 'O' && data[i+1] == 'g' && data[i+2] == 'g' && data[i+3] == 'S' && data[i+4] == 0 {
			g := binary.LittleEndian.Uint64(data[i+6 : i+14])
			if g != ^uint64(0) && g > best {
				best = g
			}
		}
	}
	if best == 0 {
		return 1
	}
	return float64(best) / 48000.0
}
