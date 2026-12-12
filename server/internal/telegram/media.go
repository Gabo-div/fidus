package telegram

import (
	"strings"

	"github.com/gotd/td/tg"

	"github.com/Gabo-div/n8n-assistant/server/internal/ingest"
	"github.com/Gabo-div/n8n-assistant/server/internal/media"
)

// wanted returns where to download a photo, a voice note or a PDF within the size limits.
func wanted(class tg.MessageMediaClass) (tg.InputFileLocationClass, media.File, bool) {
	switch m := class.(type) {
	case *tg.MessageMediaPhoto:
		photo, ok := m.Photo.(*tg.Photo)
		if !ok {
			return nil, media.File{}, false
		}
		best, size := "", 0
		for _, s := range photo.Sizes {
			if ps, ok := s.(*tg.PhotoSize); ok && ps.Size <= media.MaxImageBytes && ps.Size > size {
				best, size = ps.Type, ps.Size
			}
		}
		if best == "" {
			return nil, media.File{}, false
		}
		return photo.AsInputPhotoFileLocation(best), media.File{Kind: media.Image, MIME: "image/jpeg"}, true
	case *tg.MessageMediaDocument:
		doc, ok := m.Document.(*tg.Document)
		if !ok {
			return nil, media.File{}, false
		}
		name := ""
		for _, a := range doc.Attributes {
			switch a := a.(type) {
			case *tg.DocumentAttributeAudio:
				if a.Voice && a.Duration <= media.MaxVoiceSeconds && doc.Size <= media.MaxVoiceBytes {
					return doc.AsInputDocumentFileLocation(""), media.File{Kind: media.Voice, MIME: doc.MimeType}, true
				}
			case *tg.DocumentAttributeFilename:
				name = a.FileName
			}
		}
		if doc.MimeType == "application/pdf" && doc.Size <= media.MaxDocumentBytes {
			return doc.AsInputDocumentFileLocation(""), media.File{Kind: media.Document, MIME: doc.MimeType, Name: name}, true
		}
	}
	return nil, media.File{}, false
}

func repliesTo(msg *tg.Message) (int, bool) {
	h, ok := msg.GetReplyTo()
	if !ok {
		return 0, false
	}
	r, ok := h.(*tg.MessageReplyHeader)
	if !ok || r.ReplyToMsgID == 0 {
		return 0, false
	}
	return r.ReplyToMsgID, true
}

func placeholder(class tg.MessageMediaClass) string {
	switch m := class.(type) {
	case *tg.MessageMediaPhoto:
		return "[picture]"
	case *tg.MessageMediaDocument:
		if doc, ok := m.Document.(*tg.Document); ok {
			for _, a := range doc.Attributes {
				if audio, ok := a.(*tg.DocumentAttributeAudio); ok && audio.Voice {
					return "[voice note]"
				}
			}
		}
		return "[document]"
	}
	return ""
}

// quoteOf turns the message a reply answers into a quote, labelled like any other message.
func quoteOf(e tg.Entities, old *tg.Message) *ingest.Reply {
	text := strings.TrimSpace(strings.TrimSpace(placeholder(old.Media)) + " " + strings.TrimSpace(old.Message))
	if text == "" {
		return nil
	}
	r := &ingest.Reply{Body: text}
	if m, ok := toMessage(e, old); ok {
		r.Author, r.FromOwner = m.Author, m.FromOwner
	} else if old.Out {
		r.Author, r.FromOwner = "Me", true
	}
	return r
}
