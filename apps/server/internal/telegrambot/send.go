package telegrambot

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/Gabo-div/n8n-assistant/server/internal/transport"
)

var (
	_ transport.Sender     = (*Manager)(nil)
	_ transport.Downloader = (*Manager)(nil)

	// errUnsure stands for every failure after which the message may have been sent.
	errUnsure = errors.New("telegrambot: it may not have been sent")
)

// NewSendID chooses what the outbox knows a send by; the message gets its id from Telegram.
func (m *Manager) NewSendID(int64) (string, bool, error) { return rand.Text(), false, nil }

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
	var quoted int64
	if o.Quote != nil {
		var err error
		if quoted, err = msgID(o.Quote.MessageID); err != nil {
			return "", err
		}
	}
	token, chat, err := m.to(ctx, sourceID, o.ChatRef)
	if err != nil {
		return "", err
	}
	if o.File != nil {
		return m.sendFile(ctx, token, chat, quoted, o.Text, *o.File)
	}
	in := map[string]any{"chat_id": chat, "text": o.Text, "link_preview_options": noPreview}
	if quoted != 0 {
		in["reply_parameters"] = map[string]any{"message_id": quoted}
	}
	return m.send(ctx, token, "sendMessage", in)
}

var noPreview = map[string]bool{"is_disabled": true}

// to is what a request about a chat of a bot needs. A failure here sent nothing.
func (m *Manager) to(ctx context.Context, sourceID int64, chatRef string) (token string, chat int64, err error) {
	if chat, err = chatID(chatRef); err != nil {
		return "", 0, err
	}
	token, _, err = m.token(ctx, sourceID)
	switch {
	case errors.Is(err, errNoToken):
		return "", 0, transport.ErrNotConnected
	case err != nil:
		return "", 0, transport.ErrNotSent
	}
	return token, chat, nil
}

func (m *Manager) send(ctx context.Context, token, method string, in map[string]any) (string, error) {
	var sent struct {
		ID int64 `json:"message_id"`
	}
	return sentID(&sent.ID, m.api.call(ctx, token, method, in, &sent, apiTimeout))
}

// sentID is the answer to a send. A message without an id is one Telegram will send later.
func sentID(id *int64, err error) (string, error) {
	if err != nil {
		return "", sendError(err)
	}
	if *id <= 0 {
		return "", errUnsure
	}
	return strconv.FormatInt(*id, 10), nil
}

// sendError says nothing was sent only when Telegram refused the request or it never left.
func sendError(err error) error {
	switch codeOf(err) {
	case http.StatusBadRequest, http.StatusForbidden, http.StatusNotFound, http.StatusRequestEntityTooLarge,
		http.StatusTooManyRequests:
		return transport.ErrRefused
	case http.StatusUnauthorized:
		return transport.ErrNotConnected
	}
	switch {
	case errors.Is(err, ErrBadToken):
		return transport.ErrNotConnected
	case errors.Is(err, errNotSent):
		return transport.ErrNotSent
	}
	return errUnsure
}

func (m *Manager) sendFile(ctx context.Context, token string, chat, quoted int64, text string, f transport.OutFile) (string, error) {
	fields := map[string]string{"chat_id": strconv.FormatInt(chat, 10)}
	if text != "" {
		fields["caption"] = text
	}
	if quoted != 0 {
		fields["reply_parameters"] = `{"message_id":` + strconv.FormatInt(quoted, 10) + `}`
	}
	number := func(name string, n float64) {
		if n > 0 {
			fields[name] = strconv.FormatInt(int64(min(n, math.MaxInt32)), 10)
		}
	}
	seconds := math.Round(f.Seconds)
	var method, field, name string
	switch f.Kind {
	case transport.KindImage:
		method, field, name = "sendPhoto", "photo", "photo.jpg"
	case transport.KindVideo:
		method, field, name = "sendVideo", "video", "video.mp4"
		number("duration", seconds)
		number("width", float64(f.Width))
		number("height", float64(f.Height))
		fields["supports_streaming"] = "true"
	case transport.KindGIF:
		method, field, name = "sendAnimation", "animation", "animation.mp4"
		number("duration", seconds)
		number("width", float64(f.Width))
		number("height", float64(f.Height))
	case transport.KindAudio:
		method, field, name = "sendAudio", "audio", "audio.mp3"
		number("duration", seconds)
	case transport.KindVoice:
		method, field, name = "sendVoice", "voice", "voice.ogg"
		number("duration", seconds)
	case transport.KindSticker:
		method, field, name = "sendSticker", "sticker", "sticker.webp"
		// Telegram tells the three formats apart by the name.
		switch f.MIME {
		case "video/webm":
			name = "sticker.webm"
		case "application/x-tgsticker":
			name = "sticker.tgs"
		}
		f.Name = ""
	default:
		method, field, name = "sendDocument", "document", "file"
		// Otherwise Telegram may show a picture or a video as such.
		fields["disable_content_type_detection"] = "true"
	}
	if f.Name != "" {
		name = f.Name
	}
	var sent struct {
		ID int64 `json:"message_id"`
	}
	return sentID(&sent.ID, m.api.upload(ctx, token, method, fields, field, name, f.Data, &sent))
}

func msgID(s string) (int64, error) {
	id, err := strconv.ParseInt(s, 10, 64)
	if err != nil || id <= 0 {
		return 0, transport.ErrRefused
	}
	return id, nil
}

// change asks for something about a sent or received message.
func (m *Manager) change(ctx context.Context, sourceID int64, chatRef, messageID, method string, in map[string]any) error {
	id, err := msgID(messageID)
	if err != nil {
		return err
	}
	token, chat, err := m.to(ctx, sourceID, chatRef)
	if err != nil {
		return err
	}
	in["chat_id"], in["message_id"] = chat, id
	err = m.api.call(ctx, token, method, in, nil, apiTimeout)
	var refused *apiError
	switch {
	// Finding the change already made is success.
	case err == nil || errors.As(err, &refused) && strings.Contains(refused.description, "message is not modified"):
		return nil
	}
	return sendError(err)
}

func (m *Manager) React(ctx context.Context, sourceID int64, chatRef string, t transport.Target, emoji string) error {
	reaction := []map[string]string{}
	if emoji != "" {
		reaction = append(reaction, map[string]string{"type": "emoji", "emoji": emoji})
	}
	return m.change(ctx, sourceID, chatRef, t.MessageID, "setMessageReaction", map[string]any{"reaction": reaction})
}

// Edit changes the text of a sent message, or the caption when it has a file.
func (m *Manager) Edit(ctx context.Context, sourceID int64, chatRef string, own transport.Own, text string) error {
	if own.HasFile {
		return m.change(ctx, sourceID, chatRef, own.MessageID, "editMessageCaption", map[string]any{"caption": text})
	}
	return m.change(ctx, sourceID, chatRef, own.MessageID, "editMessageText",
		map[string]any{"text": text, "link_preview_options": noPreview})
}

// Delete removes a sent message for everyone. Telegram refuses one that is two days old.
func (m *Manager) Delete(ctx context.Context, sourceID int64, chatRef string, own transport.Own) error {
	return m.change(ctx, sourceID, chatRef, own.MessageID, "deleteMessage", map[string]any{})
}

// Download fetches a file this transport described.
func (m *Manager) Download(ctx context.Context, sourceID int64, f transport.File, max int64) ([]byte, error) {
	var ref fileRef
	if json.Unmarshal(f.Ref, &ref) != nil || ref.ID == "" {
		return nil, transport.ErrGone
	}
	max = min(max, maxDownload)
	if f.Size > max {
		return nil, transport.ErrTooLarge
	}
	token, _, err := m.token(ctx, sourceID)
	if errors.Is(err, errNoToken) {
		return nil, transport.ErrNotConnected
	}
	if err != nil {
		return nil, err
	}
	var found attachment
	if err := m.api.call(ctx, token, "getFile", map[string]any{"file_id": ref.ID}, &found, apiTimeout); err != nil {
		return nil, downloadError(err)
	}
	if found.FileSize > max {
		return nil, transport.ErrTooLarge
	}
	data, err := m.api.fetch(ctx, token, found.FilePath, max)
	if err != nil {
		return nil, downloadError(err)
	}
	return data, nil
}

func downloadError(err error) error {
	var refused *apiError
	errors.As(err, &refused)
	switch {
	case errors.Is(err, ErrBadToken):
		return transport.ErrNotConnected
	case refused == nil:
		return err
	case refused.code == http.StatusUnauthorized || refused.code == http.StatusNotFound:
		return transport.ErrNotConnected
	case refused.code == http.StatusBadRequest && strings.Contains(refused.description, "too big"):
		return transport.ErrTooLarge
	case refused.code == http.StatusBadRequest:
		return transport.ErrGone
	}
	return err
}
