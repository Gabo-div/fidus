package whatsapp

import (
	"bytes"
	"cmp"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"google.golang.org/protobuf/proto"

	"github.com/Gabo-div/n8n-assistant/server/internal/transport"
)

const (
	sendTimeout = 60 * time.Second
	opusMIME    = "audio/ogg; codecs=opus"
	// WhatsApp's apps ignore a change to an older message, though the server accepts it.
	editAge   = 15 * time.Minute
	revokeAge = 59 * time.Hour
)

var (
	_ transport.Sender = (*Manager)(nil)

	// errUnsure stands for every error after which the message may have been sent. The library's own text is
	// dropped, since it can hold numbers and the addresses of files.
	errUnsure = errors.New("whatsapp: it may not have been sent")
)

// wire is what sending takes from the library; tests swap it so nothing reaches WhatsApp.
type wire interface {
	Upload(context.Context, []byte, whatsmeow.MediaType) (whatsmeow.UploadResponse, error)
	SendMessage(context.Context, types.JID, *waE2E.Message, ...whatsmeow.SendRequestExtra) (whatsmeow.SendResponse, error)
}

func online(cli *whatsmeow.Client) (wire, bool) { return cli, cli.IsConnected() && cli.IsLoggedIn() }

// sendable is the chat of a person or a group; channels and broadcast lists are never written to.
func sendable(ref string) (types.JID, error) {
	jid, err := types.ParseJID(ref)
	if err != nil || jid.User == "" {
		return types.JID{}, transport.ErrUnknownChat
	}
	switch jid.Server {
	case types.DefaultUserServer, types.GroupServer, types.HiddenUserServer:
		return jid.ToNonAD(), nil
	}
	return types.JID{}, transport.ErrUnknownChat
}

func (m *Manager) account(sourceID int64) (*whatsmeow.Client, wire, error) {
	m.mu.Lock()
	cli := m.clients[sourceID]
	m.mu.Unlock()
	if cli == nil {
		return nil, nil, transport.ErrNotConnected
	}
	w, ok := m.online(cli)
	if !ok {
		return nil, nil, transport.ErrNotConnected
	}
	return cli, w, nil
}

// NewSendID chooses the message id, which WhatsApp keeps.
func (m *Manager) NewSendID(sourceID int64) (string, bool, error) {
	m.mu.Lock()
	cli := m.clients[sourceID]
	m.mu.Unlock()
	if cli == nil {
		return "", false, transport.ErrNotConnected
	}
	return cli.GenerateMessageID(), true, nil
}

func (m *Manager) Kinds() []transport.Kind {
	return []transport.Kind{transport.KindImage, transport.KindVideo, transport.KindGIF, transport.KindAudio, transport.KindVoice,
		transport.KindSticker, transport.KindDocument, transport.KindSoundSticker}
}

// Takes says whether a file of this kind can be sent: text goes only with a picture, a video, a GIF or a document,
// and with another kind it would be lost without anyone knowing.
func (m *Manager) Takes(k transport.Kind, text bool) bool {
	switch k {
	case transport.KindImage, transport.KindVideo, transport.KindGIF, transport.KindDocument:
		return true
	}
	return !text && slices.Contains(m.Kinds(), k)
}

func (m *Manager) Send(ctx context.Context, sourceID int64, o transport.Outgoing) (string, error) {
	chat, err := sendable(o.ChatRef)
	if err != nil {
		return "", err
	}
	if f := o.File; f != nil && !m.Takes(f.Kind, o.Text != "") {
		return "", transport.ErrUnsupported
	}
	cli, w, err := m.account(sourceID)
	if err != nil {
		return "", err
	}
	var ci *waE2E.ContextInfo
	var quoted []byte
	if o.Quote != nil {
		ci, quoted = quoting(cli, chat, *o.Quote), o.Quote.Raw
	}
	// A message without the timer of a chat whose messages disappear would stay there.
	if timer := cmp.Or(expiration(quoted), expiration(o.Peer)); timer > 0 {
		if ci == nil {
			ci = &waE2E.ContextInfo{}
		}
		ci.Expiration = proto.Uint32(timer)
	}
	var msg *waE2E.Message
	switch {
	case o.File != nil:
		if msg, err = fileMessage(ctx, w, *o.File, o.Text, ci); err != nil {
			return "", err
		}
	case ci != nil:
		msg = &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: proto.String(o.Text), ContextInfo: ci}}
	default:
		msg = &waE2E.Message{Conversation: proto.String(o.Text)}
	}
	// Fidus is stopping, and nothing of the message has been written.
	if ctx.Err() != nil {
		return "", transport.ErrNotSent
	}
	if _, err := w.SendMessage(ctx, chat, msg, whatsmeow.SendRequestExtra{ID: o.SendID, Timeout: sendTimeout}); err != nil {
		return "", sendError(err)
	}
	m.rememberSent(ctx, sourceID, cli, chat, o.SendID, msg)
	return o.SendID, nil
}

// sendError says nothing was sent only when the library cannot have written the message. ErrNotConnected is not
// such a case: it is also the answer when a message already written cannot be written again after a reconnection.
func sendError(err error) error {
	switch {
	case errors.Is(err, whatsmeow.ErrNotLoggedIn):
		return transport.ErrNotConnected
	case errors.Is(err, whatsmeow.ErrServerReturnedError), errors.Is(err, whatsmeow.ErrRecipientNotOnWhatsApp),
		errors.Is(err, whatsmeow.ErrNoPermissionInGroup), errors.Is(err, whatsmeow.ErrNotInGroup),
		errors.Is(err, whatsmeow.ErrGroupNotFound):
		return transport.ErrRefused
	}
	return errUnsure
}

func decodeRaw(raw []byte) rawMessage {
	var r rawMessage
	_ = json.Unmarshal(raw, &r) // an unreadable reference is one that says nothing
	return r
}

func quoting(cli *whatsmeow.Client, chat types.JID, t transport.Target) *waE2E.ContextInfo {
	raw := decodeRaw(t.Raw)
	quoted := &waE2E.Message{}
	if len(raw.Message) == 0 || proto.Unmarshal(raw.Message, quoted) != nil {
		// Without a quoted message WhatsApp shows no quote at all.
		quoted = &waE2E.Message{Conversation: proto.String("")}
	}
	quoted = trimmed(quoted, true)
	quoted.MessageContextInfo = nil // holds the secrets of the message, not its content
	ci := &waE2E.ContextInfo{StanzaID: proto.String(t.MessageID), QuotedMessage: quoted}
	// Without its author the quoted words can be shown as someone else's.
	author := raw.Sender
	switch {
	case author != "":
	case t.FromOwner && cli.Store.ID != nil:
		author = cli.Store.ID.ToNonAD().String()
	case !t.FromOwner && chat.Server != types.GroupServer:
		author = chat.String()
	}
	if author != "" {
		ci.Participant = proto.String(author)
	}
	return ci
}

// expiration is the disappearing time of the message a reference holds, in seconds, or 0.
func expiration(raw []byte) uint32 {
	var msg waE2E.Message
	if proto.Unmarshal(decodeRaw(raw).Message, &msg) != nil {
		return 0
	}
	for _, ci := range contextInfos(&msg) {
		if timer := ci.GetExpiration(); timer > 0 {
			return timer
		}
	}
	return 0
}

// uploaded sends the file's bytes ahead of its message, so a failure here means nothing was sent.
func uploaded(ctx context.Context, w wire, data []byte, kind whatsmeow.MediaType) (whatsmeow.UploadResponse, error) {
	up, err := w.Upload(ctx, data, kind)
	if err != nil {
		return up, uploadError(err)
	}
	return up, nil
}

// uploadError says the platform refused the file only when it answered so: asking where to put it, or on taking
// it, for which the library has only its text.
func uploadError(err error) error {
	var iq *whatsmeow.IQError
	var status int
	if _, after, found := strings.Cut(err.Error(), "upload failed with status code "); found {
		status, _ = strconv.Atoi(after)
	} else if errors.As(err, &iq) {
		status = iq.Code
	}
	switch {
	case errors.Is(err, whatsmeow.ErrNotLoggedIn):
		return transport.ErrNotConnected
	case status >= 400 && status < 500:
		return transport.ErrRefused
	}
	return transport.ErrNotSent
}

func fileMessage(ctx context.Context, w wire, f transport.OutFile, text string, quote *waE2E.ContextInfo) (*waE2E.Message, error) {
	media := whatsmeow.MediaImage
	switch f.Kind {
	case transport.KindVideo, transport.KindGIF:
		media = whatsmeow.MediaVideo
	case transport.KindAudio, transport.KindVoice:
		media = whatsmeow.MediaAudio
	case transport.KindDocument:
		media = whatsmeow.MediaDocument
	}
	up, err := uploaded(ctx, w, f.Data, media)
	if err != nil {
		return nil, err
	}
	var caption *string
	if text != "" {
		caption = proto.String(text)
	}
	now := proto.Int64(time.Now().Unix())
	switch f.Kind {
	case transport.KindImage:
		return &waE2E.Message{ImageMessage: &waE2E.ImageMessage{
			URL: proto.String(up.URL), DirectPath: proto.String(up.DirectPath), MediaKey: up.MediaKey,
			FileEncSHA256: up.FileEncSHA256, FileSHA256: up.FileSHA256, FileLength: proto.Uint64(up.FileLength),
			MediaKeyTimestamp: now, Mimetype: proto.String(cmp.Or(f.MIME, "image/jpeg")),
			Width: positive(f.Width), Height: positive(f.Height), Caption: caption, ContextInfo: quote,
		}}, nil
	case transport.KindVideo, transport.KindGIF:
		v := &waE2E.VideoMessage{
			URL: proto.String(up.URL), DirectPath: proto.String(up.DirectPath), MediaKey: up.MediaKey,
			FileEncSHA256: up.FileEncSHA256, FileSHA256: up.FileSHA256, FileLength: proto.Uint64(up.FileLength),
			MediaKeyTimestamp: now, Mimetype: proto.String(cmp.Or(f.MIME, "video/mp4")),
			Width: positive(f.Width), Height: positive(f.Height), Caption: caption, ContextInfo: quote,
		}
		if f.Seconds > 0 {
			v.Seconds = proto.Uint32(whole(f.Seconds))
		}
		if f.Kind == transport.KindGIF {
			v.GifPlayback = proto.Bool(true)
		}
		return &waE2E.Message{VideoMessage: v}, nil
	case transport.KindAudio, transport.KindVoice:
		mime := cmp.Or(f.MIME, opusMIME)
		// Some of WhatsApp's apps do not play an Ogg file that does not say it is Opus.
		if bytes.HasPrefix(f.Data, []byte("OggS")) {
			mime = opusMIME
		}
		a := audioMessage(up, mime, f.Seconds, f.Data)
		a.PTT, a.ContextInfo = proto.Bool(f.Kind == transport.KindVoice), quote
		return &waE2E.Message{AudioMessage: a}, nil
	case transport.KindSticker:
		s := stickerMessage(up, f)
		s.ContextInfo = quote
		return &waE2E.Message{StickerMessage: s}, nil
	case transport.KindSoundSticker:
		sound, err := uploaded(ctx, w, f.Audio, whatsmeow.MediaAudio)
		if err != nil {
			return nil, err
		}
		s := stickerMessage(up, f)
		s.IsAnimated, s.Premium, s.Emojis = proto.Bool(true), proto.Int32(0), proto.String("🔊")
		s.StickerSentTS, s.ContextInfo = proto.Int64(time.Now().UnixMilli()), quote
		a := audioMessage(sound, opusMIME, f.Seconds, f.Audio)
		a.PTT = proto.Bool(false)
		s.Audio = &waE2E.StickerMessage_AudioMessage{AudioMessage: a}
		return &waE2E.Message{AudioStickerMessage: &waE2E.FutureProofMessage{Message: &waE2E.Message{StickerMessage: s}}}, nil
	case transport.KindDocument:
		return &waE2E.Message{DocumentMessage: &waE2E.DocumentMessage{
			URL: proto.String(up.URL), DirectPath: proto.String(up.DirectPath), MediaKey: up.MediaKey,
			FileEncSHA256: up.FileEncSHA256, FileSHA256: up.FileSHA256, FileLength: proto.Uint64(up.FileLength),
			MediaKeyTimestamp: now, Mimetype: proto.String(cmp.Or(f.MIME, "application/octet-stream")),
			FileName: proto.String(cmp.Or(f.Name, "file")), Caption: caption, ContextInfo: quote,
		}}, nil
	}
	return nil, transport.ErrUnsupported
}

func positive(n uint32) *uint32 {
	if n == 0 {
		return nil
	}
	return proto.Uint32(n)
}

// whole is a length in the whole seconds WhatsApp shows, never none.
func whole(seconds float64) uint32 {
	return uint32(min(max(1, math.Round(seconds)), math.MaxUint32))
}

func audioMessage(up whatsmeow.UploadResponse, mime string, seconds float64, data []byte) *waE2E.AudioMessage {
	if !(seconds > 0) { // also when it is not a number
		seconds = oggSeconds(data)
	}
	return &waE2E.AudioMessage{
		URL: proto.String(up.URL), DirectPath: proto.String(up.DirectPath), MediaKey: up.MediaKey,
		FileEncSHA256: up.FileEncSHA256, FileSHA256: up.FileSHA256, FileLength: proto.Uint64(up.FileLength),
		Mimetype: proto.String(mime), Seconds: proto.Uint32(whole(seconds)), MediaKeyTimestamp: proto.Int64(time.Now().Unix()),
	}
}

func stickerMessage(up whatsmeow.UploadResponse, f transport.OutFile) *waE2E.StickerMessage {
	animated, width, height := webpInfo(f.Data)
	if f.Width > 0 && f.Height > 0 {
		width, height = f.Width, f.Height
	}
	return &waE2E.StickerMessage{
		URL: proto.String(up.URL), DirectPath: proto.String(up.DirectPath), MediaKey: up.MediaKey,
		FileEncSHA256: up.FileEncSHA256, FileSHA256: up.FileSHA256, FileLength: proto.Uint64(up.FileLength),
		Mimetype: proto.String(cmp.Or(f.MIME, "image/webp")), IsAnimated: proto.Bool(animated),
		Width: positive(width), Height: positive(height), MediaKeyTimestamp: proto.Int64(time.Now().Unix()),
	}
}

// webpInfo reads a WebP header for its animation flag and size.
func webpInfo(data []byte) (animated bool, width, height uint32) {
	if len(data) < 20 || string(data[:4]) != "RIFF" || string(data[8:12]) != "WEBP" {
		return false, 0, 0
	}
	switch string(data[12:16]) {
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

// oggSeconds estimates the length of an Opus file from the position of its last page, counted at 48 kHz.
func oggSeconds(data []byte) float64 {
	var last uint64
	for i := 0; i+14 <= len(data); i++ {
		if string(data[i:i+4]) == "OggS" && data[i+4] == 0 {
			if g := binary.LittleEndian.Uint64(data[i+6 : i+14]); g != math.MaxUint64 {
				last = max(last, g)
			}
		}
	}
	return float64(last) / 48000
}

func (m *Manager) React(ctx context.Context, sourceID int64, chatRef string, t transport.Target, emoji string) error {
	chat, err := sendable(chatRef)
	if err != nil {
		return err
	}
	cli, w, err := m.account(sourceID)
	if err != nil {
		return err
	}
	var author types.JID // none stands for the account itself
	if !t.FromOwner {
		if s := decodeRaw(t.Raw).Sender; s != "" {
			if author, err = types.ParseJID(s); err != nil {
				return transport.ErrRefused
			}
		} else if chat.Server == types.GroupServer {
			return transport.ErrRefused
		} else {
			author = chat
		}
	}
	return change(ctx, w, chat, cli.BuildReaction(chat, author, t.MessageID, emoji))
}

// Edit changes a text this account sent. Changing the caption of a file takes the whole file's message again,
// which is not kept.
func (m *Manager) Edit(ctx context.Context, sourceID int64, chatRef string, own transport.Own, text string) error {
	chat, err := sendable(chatRef)
	if err != nil {
		return err
	}
	if own.HasFile || time.Since(own.SentAt) > editAge {
		return transport.ErrUnsupported
	}
	cli, w, err := m.account(sourceID)
	if err != nil {
		return err
	}
	if err := change(ctx, w, chat, cli.BuildEdit(chat, own.MessageID, &waE2E.Message{Conversation: proto.String(text)})); err != nil {
		return err
	}
	m.reword(ctx, sourceID, cli, chat, own.MessageID, text)
	return nil
}

func (m *Manager) Delete(ctx context.Context, sourceID int64, chatRef string, own transport.Own) error {
	chat, err := sendable(chatRef)
	if err != nil {
		return err
	}
	if time.Since(own.SentAt) > revokeAge {
		return transport.ErrUnsupported
	}
	cli, w, err := m.account(sourceID)
	if err != nil {
		return err
	}
	if err := change(ctx, w, chat, cli.BuildRevoke(chat, types.EmptyJID, own.MessageID)); err != nil {
		return err
	}
	m.unhear(ctx, sourceID, cli, chat, func(old transport.Message) bool { return old.FromOwner && old.ID == own.MessageID })
	return nil
}

// change sends a message that acts on an earlier one.
func change(ctx context.Context, w wire, chat types.JID, msg *waE2E.Message) error {
	if _, err := w.SendMessage(ctx, chat, msg, whatsmeow.SendRequestExtra{Timeout: sendTimeout}); err != nil {
		return sendError(err)
	}
	return nil
}
