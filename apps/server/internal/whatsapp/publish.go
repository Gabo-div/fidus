package whatsapp

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
	"github.com/Gabo-div/n8n-assistant/server/internal/transport"
)

const (
	maxMediaBody = 32 << 20
	maxRaw       = 64 << 10

	publishTimeout = 5 * time.Second
)

var errNotFile = errors.New("whatsapp: not a reference to a file")

// mediaClient stops every download at maxMediaBody: the size a sender declares cannot keep it out of memory.
var mediaClient = &http.Client{Transport: capped{http.DefaultTransport, maxMediaBody}}

type capped struct {
	base  http.RoundTripper
	limit int64
}

func (c capped) RoundTrip(r *http.Request) (*http.Response, error) {
	res, err := c.base.RoundTrip(r)
	if err == nil && !isSync(r.URL) {
		res.Body = http.MaxBytesReader(nil, res.Body, c.limit)
	}
	return res, err
}

// isSync tells the history and app state blobs, which the chat list is built from, apart from files. The library
// writes the type last, after anything a sender could have put into the path.
func isSync(u *url.URL) bool {
	full := u.String()
	return strings.HasSuffix(full, "&mms-type=md-msg-hist&__wa-mms=") || strings.HasSuffix(full, "&mms-type=md-app-state&__wa-mms=")
}

// PublishTo sets who is told about each message; call it before Start.
func (m *Manager) PublishTo(p transport.Publisher) { m.publisher = p }

// publish reports whether the owner's command was taken. A failure never takes it from ingest. It has its own
// deadline, so that a slow publisher cannot use up the time left to buffer the message.
func (m *Manager) publish(msg transport.Message) bool {
	ctx, cancel := context.WithTimeout(m.base, publishTimeout)
	defer cancel()
	claimed, err := m.publisher.Publish(ctx, msg)
	if err != nil {
		slog.Warn("whatsapp: publish message", "source", msg.SourceID, "err", err)
		return false
	}
	return claimed
}

// describe puts in neutral terms what the event alone tells; false when there is nothing to hand out.
// own tells whether a sender is the linked account itself.
func describe(evt *events.Message, own func(types.JID) bool) (transport.Message, bool) {
	chat := evt.Info.Chat.ToNonAD()
	text, attached := body(evt.Message), files(evt.Message)
	if chat.Server == types.BroadcastServer || (text == "" && len(attached) == 0) {
		return transport.Message{}, false
	}
	m := transport.Message{
		ChatKind: sources.ChatPerson, ID: evt.Info.ID, FromOwner: evt.Info.IsFromMe, SentAt: evt.Info.Timestamp,
		Edited: evt.IsEdit || evt.Info.Edit != types.EditAttributeEmpty ||
			(evt.NewsletterMeta != nil && !evt.NewsletterMeta.EditTS.IsZero()),
		Forwarded: evt.IsBotForwarded, Text: text, Files: attached, Raw: rawOf(evt),
	}
	switch chat.Server {
	case types.GroupServer:
		m.ChatKind = sources.ChatGroup
	case types.NewsletterServer:
		m.ChatKind = sources.ChatChannel
	}
	for _, ci := range contextInfos(evt.Message) {
		m.Forwarded = m.Forwarded || ci.GetIsForwarded()
		for _, s := range ci.GetMentionedJID() {
			jid, err := types.ParseJID(s)
			if mention := "@" + jid.User; err == nil && jid.User != "" && strings.Contains(text, mention) && !slices.Contains(m.Mentions, mention) {
				m.Mentions = append(m.Mentions, mention)
			}
		}
		if q := quotedOf(ci, chat, own); q != nil {
			m.Quoted = q
		}
	}
	return m, true
}

// contextInfos gathers what any kind of message says about forwarding, mentions and replies.
func contextInfos(m *waE2E.Message) []*waE2E.ContextInfo {
	var out []*waE2E.ContextInfo
	m.ProtoReflect().Range(func(f protoreflect.FieldDescriptor, v protoreflect.Value) bool {
		if f.Kind() != protoreflect.MessageKind || f.IsList() || f.IsMap() {
			return true
		}
		if part, ok := v.Message().Interface().(interface{ GetContextInfo() *waE2E.ContextInfo }); ok && part.GetContextInfo() != nil {
			out = append(out, part.GetContextInfo())
		}
		return true
	})
	return out
}

// quotedOf is the replied message as the sender's app copied it, so it never counts as the owner's words.
// A reply to a message of another chat is left out, since that chat may not be one an integration was granted.
func quotedOf(ci *waE2E.ContextInfo, chat types.JID, own func(types.JID) bool) *transport.Quoted {
	if ci.GetQuotedMessage() == nil {
		return nil
	}
	if remote := ci.GetRemoteJID(); remote != "" {
		if from, err := types.ParseJID(remote); err != nil || from.ToNonAD() != chat {
			return nil
		}
	}
	inner := (&events.Message{RawMessage: ci.GetQuotedMessage()}).UnwrapRaw().Message
	q := &transport.Quoted{MessageID: ci.GetStanzaID(), By: transport.ByOther, Text: body(inner), Files: files(inner)}
	if q.Text == "" && len(q.Files) == 0 {
		return nil
	}
	if by, err := types.ParseJID(ci.GetParticipant()); err != nil || by.User == "" || own(by.ToNonAD()) {
		q.By = transport.ByUnknown
	}
	return q
}

// attachment is the file a message carries, of any type and size, and a message holding only that file.
func attachment(m *waE2E.Message) (whatsmeow.DownloadableMessage, transport.File, *waE2E.Message) {
	size := func(n uint64) int64 { return int64(min(n, math.MaxInt64)) } //nolint:gosec // capped
	if i := m.GetImageMessage(); i != nil {
		return i, transport.File{Kind: transport.KindImage, MIME: i.GetMimetype(), Size: size(i.GetFileLength())},
			&waE2E.Message{ImageMessage: i}
	}
	if v := cmp.Or(m.GetVideoMessage(), m.GetPtvMessage()); v != nil {
		kind := transport.KindVideo
		if v.GetGifPlayback() {
			kind = transport.KindGIF
		}
		return v, transport.File{Kind: kind, MIME: v.GetMimetype(), Size: size(v.GetFileLength())}, &waE2E.Message{VideoMessage: v}
	}
	if a := m.GetAudioMessage(); a != nil {
		kind := transport.KindAudio
		if a.GetPTT() {
			kind = transport.KindVoice
		}
		return a, transport.File{Kind: kind, MIME: a.GetMimetype(), Size: size(a.GetFileLength())}, &waE2E.Message{AudioMessage: a}
	}
	if s := m.GetStickerMessage(); s != nil {
		return s, transport.File{Kind: transport.KindSticker, MIME: cmp.Or(s.GetMimetype(), "image/webp"), Size: size(s.GetFileLength())},
			&waE2E.Message{StickerMessage: s}
	}
	if d := m.GetDocumentMessage(); d != nil {
		return d, transport.File{Kind: transport.KindDocument, MIME: d.GetMimetype(), Name: d.GetFileName(), Size: size(d.GetFileLength())},
			&waE2E.Message{DocumentMessage: d}
	}
	return nil, transport.File{}, nil
}

func files(m *waE2E.Message) []transport.File {
	_, f, only := attachment(m)
	if only == nil {
		return nil
	}
	ref, err := proto.Marshal(trimmed(only, true))
	if err != nil {
		return nil
	}
	f.Ref = ref
	return []transport.File{f}
}

// trimmed is a copy of m without thumbnails, which are large and never needed again, and on request without what
// it says about other messages.
func trimmed(m *waE2E.Message, noContext bool) *waE2E.Message {
	c := proto.Clone(m).(*waE2E.Message)
	var trim func(protoreflect.Message)
	trim = func(msg protoreflect.Message) {
		msg.Range(func(f protoreflect.FieldDescriptor, v protoreflect.Value) bool {
			switch {
			case f.Kind() == protoreflect.BytesKind && strings.Contains(strings.ToLower(string(f.Name())), "thumbnail"),
				noContext && f.Kind() == protoreflect.MessageKind && f.Message().Name() == "ContextInfo":
				msg.Clear(f)
			case f.Kind() != protoreflect.MessageKind || f.IsMap():
			case f.IsList():
				for i := range v.List().Len() {
					trim(v.List().Get(i).Message())
				}
			default:
				trim(v.Message())
			}
			return true
		})
	}
	trim(c.ProtoReflect())
	return c
}

// rawMessage is what answering or reacting to a message takes.
type rawMessage struct {
	Sender  string `json:"sender"`
	Message []byte `json:"message,omitempty"`
}

func rawOf(evt *events.Message) []byte {
	r := rawMessage{Sender: evt.Info.Sender.ToNonAD().String()}
	full := r
	full.Message, _ = proto.Marshal(trimmed(evt.Message, false))
	if b, err := json.Marshal(full); err == nil && len(b) <= maxRaw {
		return b
	}
	b, _ := json.Marshal(r)
	return b
}

// phoneOf is the phone number behind a LID when the linked account knows it, otherwise jid as it is.
func phoneOf(ctx context.Context, cli *whatsmeow.Client, jid types.JID) types.JID {
	if jid.Server == types.HiddenUserServer && cli.Store.LIDs != nil {
		if pn, err := cli.Store.LIDs.GetPNForLID(ctx, jid); err == nil && pn.Server == types.DefaultUserServer {
			return pn.ToNonAD()
		}
	}
	return jid
}

// sender is who wrote the message, under their phone number when WhatsApp shows it. A channel post has nobody.
func sender(ctx context.Context, cli *whatsmeow.Client, evt *events.Message) (ref, name, phone string) {
	if evt.Info.Chat.Server == types.NewsletterServer {
		return "", "", ""
	}
	jid := evt.Info.Sender.ToNonAD()
	if alt := evt.Info.SenderAlt.ToNonAD(); jid.Server == types.HiddenUserServer && alt.Server == types.DefaultUserServer {
		jid = alt
	}
	if jid = phoneOf(ctx, cli, jid); jid.Server == types.DefaultUserServer {
		phone = "+" + jid.User
	}
	return jid.String(), personName(ctx, cli, evt.Info.Sender.ToNonAD(), evt.Info.PushName), phone
}

// Download fetches a file this transport described.
func (m *Manager) Download(ctx context.Context, sourceID int64, f transport.File, max int64) ([]byte, error) {
	m.mu.Lock()
	cli := m.clients[sourceID]
	m.mu.Unlock()
	if cli == nil {
		return nil, transport.ErrNotConnected
	}
	var ref waE2E.Message
	if err := proto.Unmarshal(f.Ref, &ref); err != nil {
		return nil, errNotFile
	}
	file, declared, only := attachment(&ref)
	if only == nil {
		return nil, errNotFile
	}
	if declared.Size > max {
		return nil, transport.ErrTooLarge
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	data, err := m.download(ctx, cli, file)
	var tooBig *http.MaxBytesError
	switch {
	case errors.As(err, &tooBig):
		return nil, transport.ErrTooLarge
	case errors.Is(err, whatsmeow.ErrMediaDownloadFailedWith403), errors.Is(err, whatsmeow.ErrMediaDownloadFailedWith404),
		errors.Is(err, whatsmeow.ErrMediaDownloadFailedWith410), errors.Is(err, whatsmeow.ErrNoURLPresent):
		return nil, transport.ErrGone
	case errors.Is(err, whatsmeow.ErrNotConnected), errors.Is(err, whatsmeow.ErrNotLoggedIn):
		return nil, transport.ErrNotConnected
	case err != nil && ctx.Err() != nil:
		return nil, ctx.Err()
	case err != nil:
		// The library's errors hold the file's address, which must not reach a log.
		return nil, errors.New("whatsapp: the download failed")
	case int64(len(data)) > max:
		return nil, transport.ErrTooLarge
	}
	return data, nil
}
