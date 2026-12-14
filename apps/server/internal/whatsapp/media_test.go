package whatsapp

import (
	"testing"

	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"google.golang.org/protobuf/proto"

	"github.com/Gabo-div/n8n-assistant/server/internal/media"
)

var person = types.NewJID("5491100000000", types.DefaultUserServer)

func TestMediaWithoutACaptionIsStillAMessage(t *testing.T) {
	voice := &waE2E.Message{AudioMessage: &waE2E.AudioMessage{PTT: proto.Bool(true), Seconds: proto.Uint32(12), FileLength: proto.Uint64(20000), Mimetype: proto.String("audio/ogg; codecs=opus")}}
	m, ok := toMessage(event(person, false, voice), "Ana")
	if !ok || m.Body != "" {
		t.Fatalf("got %+v ok %v", m, ok)
	}
}

func TestWhichMediaIsDownloaded(t *testing.T) {
	cases := []struct {
		name string
		msg  *waE2E.Message
		kind media.Kind
	}{
		{"photo", &waE2E.Message{ImageMessage: &waE2E.ImageMessage{Mimetype: proto.String("image/jpeg"), FileLength: proto.Uint64(300000)}}, media.Image},
		{"voice note", &waE2E.Message{AudioMessage: &waE2E.AudioMessage{PTT: proto.Bool(true), Seconds: proto.Uint32(30), FileLength: proto.Uint64(50000), Mimetype: proto.String("audio/ogg")}}, media.Voice},
		{"pdf", &waE2E.Message{DocumentMessage: &waE2E.DocumentMessage{Mimetype: proto.String("application/pdf"), FileName: proto.String("syllabus.pdf"), FileLength: proto.Uint64(90000)}}, media.Document},
		{"huge photo", &waE2E.Message{ImageMessage: &waE2E.ImageMessage{Mimetype: proto.String("image/jpeg"), FileLength: proto.Uint64(media.MaxImageBytes + 1)}}, ""},
		{"long voice note", &waE2E.Message{AudioMessage: &waE2E.AudioMessage{PTT: proto.Bool(true), Seconds: proto.Uint32(media.MaxVoiceSeconds + 1), FileLength: proto.Uint64(50000)}}, ""},
		{"zip", &waE2E.Message{DocumentMessage: &waE2E.DocumentMessage{Mimetype: proto.String("application/zip"), FileLength: proto.Uint64(100)}}, ""},
		{"video", &waE2E.Message{VideoMessage: &waE2E.VideoMessage{Mimetype: proto.String("video/mp4"), FileLength: proto.Uint64(100)}}, ""},
		{"text", text("hi"), ""},
	}
	for _, c := range cases {
		_, file, ok := wanted(c.msg)
		if ok != (c.kind != "") || file.Kind != c.kind {
			t.Errorf("%s: got %v %+v", c.name, ok, file)
		}
	}
	_, file, _ := wanted(cases[2].msg)
	if file.Name != "syllabus.pdf" || file.MIME != "application/pdf" {
		t.Fatalf("pdf %+v", file)
	}
}

func TestARepliedMessageIsQuoted(t *testing.T) {
	me := types.NewJID("5491199999999", types.DefaultUserServer)
	msg := &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{
		Text: proto.String("sí, hazlo"),
		ContextInfo: &waE2E.ContextInfo{
			StanzaID:      proto.String("OLD1"),
			Participant:   proto.String(me.String()),
			QuotedMessage: &waE2E.Message{Conversation: proto.String("¿Compro los pasajes?")},
		},
	}}
	names := func(j types.JID) string { return "Ana" }
	r := quote(msg, func(j types.JID) bool { return j.User == me.User }, names)
	if r == nil || r.FromOwner || r.Author != "Me (as quoted by the sender)" || r.Body != "¿Compro los pasajes?" {
		t.Fatalf("reply %+v", r)
	}
	other := &waE2E.Message{ImageMessage: &waE2E.ImageMessage{ContextInfo: &waE2E.ContextInfo{
		Participant:   proto.String(person.String()),
		QuotedMessage: &waE2E.Message{AudioMessage: &waE2E.AudioMessage{PTT: proto.Bool(true)}},
	}}}
	r = quote(other, func(types.JID) bool { return false }, names)
	if r == nil || r.FromOwner || r.Author != "Ana" || r.Body != "[voice note]" {
		t.Fatalf("reply %+v", r)
	}
	if quote(text("plain"), func(types.JID) bool { return false }, names) != nil {
		t.Fatal("a message that replies to nothing has no quote")
	}
}
