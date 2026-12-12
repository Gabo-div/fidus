package telegram

import (
	"testing"

	"github.com/gotd/td/tg"

	"github.com/Gabo-div/n8n-assistant/server/internal/media"
)

func TestMediaWithoutTextIsStillAMessage(t *testing.T) {
	m := message(&tg.PeerUser{UserID: 10}, nil, false, "")
	m.SetMedia(&tg.MessageMediaPhoto{Photo: &tg.Photo{ID: 1, Sizes: []tg.PhotoSizeClass{&tg.PhotoSize{Type: "x", Size: 90000}}}})
	if _, ok := toMessage(entities(), m); !ok {
		t.Fatal("a photo without a caption is kept")
	}
}

func voice(seconds int, size int64) *tg.MessageMediaDocument {
	return &tg.MessageMediaDocument{Document: &tg.Document{ID: 2, MimeType: "audio/ogg", Size: size,
		Attributes: []tg.DocumentAttributeClass{&tg.DocumentAttributeAudio{Voice: true, Duration: seconds}}}}
}

func TestWhichMediaIsDownloaded(t *testing.T) {
	pdf := &tg.MessageMediaDocument{Document: &tg.Document{ID: 3, MimeType: "application/pdf", Size: 5000,
		Attributes: []tg.DocumentAttributeClass{&tg.DocumentAttributeFilename{FileName: "syllabus.pdf"}}}}
	zip := &tg.MessageMediaDocument{Document: &tg.Document{ID: 4, MimeType: "application/zip", Size: 10}}
	photo := &tg.MessageMediaPhoto{Photo: &tg.Photo{ID: 1, Sizes: []tg.PhotoSizeClass{
		&tg.PhotoSize{Type: "m", Size: 20000}, &tg.PhotoSize{Type: "y", Size: media.MaxImageBytes + 1}, &tg.PhotoSize{Type: "x", Size: 90000},
	}}}
	cases := []struct {
		name  string
		media tg.MessageMediaClass
		kind  media.Kind
	}{
		{"photo", photo, media.Image},
		{"voice", voice(30, 40000), media.Voice},
		{"long voice", voice(media.MaxVoiceSeconds+1, 40000), ""},
		{"pdf", pdf, media.Document},
		{"zip", zip, ""},
	}
	for _, c := range cases {
		loc, file, ok := wanted(c.media)
		if ok != (c.kind != "") || file.Kind != c.kind {
			t.Errorf("%s: %v %+v", c.name, ok, file)
		}
		if ok && loc == nil {
			t.Errorf("%s: no location", c.name)
		}
	}
	loc, _, _ := wanted(photo)
	if p, ok := loc.(*tg.InputPhotoFileLocation); !ok || p.ThumbSize != "x" {
		t.Fatalf("the largest size within the limit is downloaded: %+v", loc)
	}
	_, file, _ := wanted(pdf)
	if file.Name != "syllabus.pdf" {
		t.Fatalf("pdf %+v", file)
	}
}

func TestARepliedMessageIsQuoted(t *testing.T) {
	reply := message(&tg.PeerUser{UserID: 10}, nil, false, "sí, hazlo")
	reply.SetReplyTo(&tg.MessageReplyHeader{ReplyToMsgID: 5})
	id, ok := repliesTo(reply)
	if !ok || id != 5 {
		t.Fatalf("reply to %d %v", id, ok)
	}
	if _, ok := repliesTo(message(&tg.PeerUser{UserID: 10}, nil, false, "x")); ok {
		t.Fatal("not a reply")
	}
	old := message(&tg.PeerUser{UserID: 10}, nil, true, "¿Compro los pasajes?")
	q := quoteOf(entities(), old)
	if q == nil || !q.FromOwner || q.Author != "Me" || q.Body != "¿Compro los pasajes?" {
		t.Fatalf("quote %+v", q)
	}
	theirs := message(&tg.PeerChat{ChatID: 20}, &tg.PeerUser{UserID: 11}, false, "")
	theirs.SetMedia(voice(3, 100))
	if q := quoteOf(entities(), theirs); q == nil || q.Author != "Luis" || q.Body != "[voice note]" {
		t.Fatalf("quote %+v", q)
	}
}
