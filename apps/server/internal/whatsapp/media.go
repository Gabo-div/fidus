package whatsapp

import (
	"strings"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"

	"github.com/Gabo-div/n8n-assistant/server/internal/ingest"
	"github.com/Gabo-div/n8n-assistant/server/internal/media"
)

// wanted returns the attachment worth downloading: a picture, a voice note or a PDF within the size limits.
func wanted(m *waE2E.Message) (whatsmeow.DownloadableMessage, media.File, bool) {
	if m == nil {
		return nil, media.File{}, false
	}
	if img := m.GetImageMessage(); img != nil && img.GetFileLength() <= media.MaxImageBytes {
		return img, media.File{Kind: media.Image, MIME: img.GetMimetype()}, true
	}
	if a := m.GetAudioMessage(); a != nil && a.GetSeconds() <= media.MaxVoiceSeconds && a.GetFileLength() <= media.MaxVoiceBytes {
		return a, media.File{Kind: media.Voice, MIME: a.GetMimetype()}, true
	}
	if d := m.GetDocumentMessage(); d != nil && d.GetMimetype() == "application/pdf" && d.GetFileLength() <= media.MaxDocumentBytes {
		return d, media.File{Kind: media.Document, MIME: d.GetMimetype(), Name: d.GetFileName()}, true
	}
	return nil, media.File{}, false
}

// fits checks the downloaded bytes, since the size wanted relies on is only what the sender declared.
func fits(kind media.Kind, data []byte) bool {
	switch kind {
	case media.Image:
		return len(data) <= media.MaxImageBytes
	case media.Voice:
		return len(data) <= media.MaxVoiceBytes
	case media.Document:
		return len(data) <= media.MaxDocumentBytes
	}
	return false
}

func contextInfo(m *waE2E.Message) *waE2E.ContextInfo {
	for _, ci := range []*waE2E.ContextInfo{
		m.GetExtendedTextMessage().GetContextInfo(),
		m.GetImageMessage().GetContextInfo(),
		m.GetVideoMessage().GetContextInfo(),
		m.GetDocumentMessage().GetContextInfo(),
		m.GetAudioMessage().GetContextInfo(),
	} {
		if ci.GetQuotedMessage() != nil {
			return ci
		}
	}
	return nil
}

func placeholder(m *waE2E.Message) string {
	switch {
	case m.GetImageMessage() != nil:
		return "[picture]"
	case m.GetAudioMessage() != nil:
		return "[voice note]"
	case m.GetVideoMessage() != nil:
		return "[video]"
	case m.GetDocumentMessage() != nil:
		return "[document]"
	}
	return ""
}

// quote is the message m replies to, which WhatsApp sends along with the reply.
// own tells whether a sender is the linked account itself. The author of a quote is whatever the sender put in it,
// so a quote is never taken as the owner's own words.
func quote(m *waE2E.Message, own func(types.JID) bool, name func(types.JID) string) *ingest.Reply {
	ci := contextInfo(m)
	if ci == nil {
		return nil
	}
	quoted := ci.GetQuotedMessage()
	text := body(quoted)
	if p := placeholder(quoted); p != "" {
		text = strings.TrimSpace(p + " " + text)
	}
	if text == "" {
		return nil
	}
	r := &ingest.Reply{Body: text}
	sender, err := types.ParseJID(ci.GetParticipant())
	switch {
	case err == nil && own(sender):
		r.Author = "Me (as quoted by the sender)"
	case err == nil && !sender.IsEmpty():
		r.Author = name(sender.ToNonAD())
	}
	return r
}
