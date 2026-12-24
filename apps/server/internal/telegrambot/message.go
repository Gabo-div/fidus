package telegrambot

import (
	"cmp"
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
	"github.com/Gabo-div/n8n-assistant/server/internal/transport"
)

// Chats and people carry the refs the linked Telegram account gives them, so that one group or person is the same
// thing on both. The Bot API writes them as one number: a user's id as it is, a basic group's negated, and a
// supergroup's or channel's negated after adding channelBase.
const channelBase = 1_000_000_000_000

func chatOf(c chat) (sources.Chat, bool) {
	switch {
	case c.Type == "private" && c.ID > 0:
		return sources.Chat{Ref: "user:" + strconv.FormatInt(c.ID, 10), Kind: sources.ChatPerson,
			Name: nameOf(c.ID, c.FirstName, c.LastName, c.Username)}, true
	case c.Type == "group" && c.ID < 0:
		return sources.Chat{Ref: "chat:" + strconv.FormatInt(-c.ID, 10), Kind: sources.ChatGroup, Name: c.Title}, true
	case (c.Type == "supergroup" || c.Type == "channel") && c.ID < -channelBase:
		kind := sources.ChatGroup
		if c.Type == "channel" {
			kind = sources.ChatChannel
		}
		return sources.Chat{Ref: "channel:" + strconv.FormatInt(-c.ID-channelBase, 10), Kind: kind, Name: c.Title}, true
	}
	return sources.Chat{}, false
}

// chatID is the Bot API's number of a chat ref.
func chatID(ref string) (int64, error) {
	kind, number, _ := strings.Cut(ref, ":")
	id, err := strconv.ParseInt(number, 10, 64)
	if err != nil || id <= 0 || id > channelBase*4 {
		return 0, transport.ErrUnknownChat
	}
	switch kind {
	case "user":
		return id, nil
	case "chat":
		return -id, nil
	case "channel":
		return -id - channelBase, nil
	}
	return 0, transport.ErrUnknownChat
}

func nameOf(id int64, first, last, username string) string {
	if name := strings.TrimSpace(first + " " + last); name != "" {
		return name
	}
	if username != "" {
		return "@" + username
	}
	return strconv.FormatInt(id, 10)
}

// identity is the bot itself.
type identity struct {
	id       int64
	username string // without "@"
}

// relayed tells whether msg was forwarded or sent by a bot for someone, so nobody typed it there.
func relayed(msg *message) bool {
	return msg.ForwardOrigin != nil || msg.IsAutomaticForward || msg.ViaBot != nil || msg.SenderBusinessBot != nil ||
		msg.GuestCallerUser != nil || msg.GuestCallerChat != nil
}

// person is the user who wrote msg, or nil when a chat or a channel did: From is then a stand-in.
func person(msg *message) *user {
	if msg.SenderChat != nil {
		return nil
	}
	return msg.From
}

// ownerWrote compares the id of the user who pressed Start, and nothing a person can choose.
func ownerWrote(msg *message, owner int64) bool {
	from := person(msg)
	return owner != 0 && from != nil && from.ID == owner && !relayed(msg)
}

func textOf(msg *message) string { return strings.TrimSpace(cmp.Or(msg.Text, msg.Caption)) }

// describe puts a message in neutral terms; false when there is nothing to hand out, as with service messages.
func describe(msg *message, edited bool, owner int64, me identity) (transport.Message, bool) {
	chat, ok := chatOf(msg.Chat)
	text, attached := textOf(msg), files(msg)
	// A message without an id is not sent yet, and nothing can be done with it.
	if !ok || msg.MessageID <= 0 || (text == "" && len(attached) == 0) {
		return transport.Message{}, false
	}
	m := transport.Message{
		ChatRef: chat.Ref, ChatName: chat.Name, ChatKind: chat.Kind, ID: strconv.FormatInt(msg.MessageID, 10),
		FromOwner: ownerWrote(msg, owner), Edited: edited, Forwarded: relayed(msg),
		SentAt: time.Unix(msg.Date, 0).UTC(), Text: transport.OwnCommand(text, me.username), Files: attached,
		Quoted: quotedFrom(msg, owner, me),
	}
	// What was sent is compared with what was written, or a send of Fidus would pass for the owner's command.
	if m.Text != text {
		m.Written = text
	}
	if from := person(msg); from != nil {
		m.SenderRef = "user:" + strconv.FormatInt(from.ID, 10)
		m.SenderName, m.SenderUsername = nameOf(from.ID, from.FirstName, from.LastName, from.Username), from.Username
	}
	return m, true
}

// quotedFrom describes the message msg answers in its own chat. What the bot wrote is the integration's words,
// not the owner's and not another person's.
func quotedFrom(msg *message, owner int64, me identity) *transport.Quoted {
	old := msg.ReplyTo
	if old == nil || old.Chat.ID != msg.Chat.ID || old.MessageID <= 0 {
		return nil
	}
	q := &transport.Quoted{MessageID: strconv.FormatInt(old.MessageID, 10), By: transport.ByOther, Text: textOf(old), Files: files(old)}
	if q.Text == "" && len(q.Files) == 0 {
		return nil
	}
	from := person(old)
	switch {
	case from != nil && from.ID == me.id:
		q.By = transport.ByUnknown
	case ownerWrote(old, owner):
		q.By = transport.ByOwner
	}
	return q
}

// startCode is the code of a "/start <code>", which a link to the bot makes Telegram's apps send; "" when text is
// not one.
func startCode(text, username string) string {
	words := strings.Fields(text)
	if len(words) != 2 || (words[0] != "/start" && !strings.EqualFold(words[0], "/start@"+username)) {
		return ""
	}
	return words[1]
}

// fileRef finds a file again. Its id only works for this bot.
type fileRef struct {
	ID string `json:"id"`
}

// files is the file a message carries, of any size.
func files(msg *message) []transport.File {
	var a *attachment
	var kind transport.Kind
	var mime string
	switch {
	// An animation comes as a document too, so the narrower kind is asked first.
	case msg.Animation != nil:
		a, kind, mime = msg.Animation, transport.KindGIF, msg.Animation.MIMEType
	case msg.Sticker != nil:
		a, kind, mime = msg.Sticker, transport.KindSticker, "image/webp"
		if a.IsVideo {
			mime = "video/webm"
		} else if a.IsAnimated {
			mime = "application/x-tgsticker"
		}
	case msg.Voice != nil:
		a, kind, mime = msg.Voice, transport.KindVoice, cmp.Or(msg.Voice.MIMEType, "audio/ogg")
	case msg.Audio != nil:
		a, kind, mime = msg.Audio, transport.KindAudio, msg.Audio.MIMEType
	case msg.Video != nil:
		a, kind, mime = msg.Video, transport.KindVideo, msg.Video.MIMEType
	case msg.VideoNote != nil:
		a, kind, mime = msg.VideoNote, transport.KindVideo, "video/mp4"
	case len(msg.Photo) > 0:
		a, kind, mime = &msg.Photo[0], transport.KindImage, "image/jpeg"
		for i := range msg.Photo {
			if s := &msg.Photo[i]; s.Width*s.Height > a.Width*a.Height {
				a = s
			}
		}
	case msg.Document != nil:
		a, kind, mime = msg.Document, transport.KindDocument, msg.Document.MIMEType
	default:
		return nil
	}
	ref, _ := json.Marshal(fileRef{ID: a.FileID}) // a string always encodes
	return []transport.File{{Kind: kind, MIME: mime, Name: a.FileName, Size: a.FileSize, Ref: ref}}
}
