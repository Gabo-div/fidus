package whatsapp

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"go.mau.fi/whatsmeow"
	waBinary "go.mau.fi/whatsmeow/binary"
	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"google.golang.org/protobuf/proto"

	"github.com/Gabo-div/n8n-assistant/server/internal/transport"
)

type fakeWire struct {
	uploads            []whatsmeow.MediaType
	sent               int
	to                 types.JID
	msg                *waE2E.Message
	extra              whatsmeow.SendRequestExtra
	sendErr, uploadErr error
}

func (f *fakeWire) Upload(_ context.Context, data []byte, kind whatsmeow.MediaType) (whatsmeow.UploadResponse, error) {
	if f.uploadErr != nil {
		return whatsmeow.UploadResponse{}, f.uploadErr
	}
	f.uploads = append(f.uploads, kind)
	n := fmt.Sprint(len(f.uploads))
	return whatsmeow.UploadResponse{
		URL: "url" + n, DirectPath: "/path" + n, MediaKey: []byte("key"), FileSHA256: []byte("sha"),
		FileEncSHA256: []byte("enc"), FileLength: uint64(len(data)),
	}, nil
}

func (f *fakeWire) SendMessage(_ context.Context, to types.JID, msg *waE2E.Message, extra ...whatsmeow.SendRequestExtra) (whatsmeow.SendResponse, error) {
	f.sent++
	f.to, f.msg = to, msg
	if len(extra) == 1 {
		f.extra = extra[0]
	}
	return whatsmeow.SendResponse{ID: f.extra.ID}, f.sendErr
}

// sending is a manager whose linked account hands what it would send to a fake.
func sending(t *testing.T) (*Manager, *fakeWire, int64) {
	t.Helper()
	m, _, _, src := managerFor(t)
	m.clients[src.ID] = linked(m)
	f := &fakeWire{}
	m.online = func(*whatsmeow.Client) (wire, bool) { return f, true }
	return m, f, src.ID
}

func rawFrom(t *testing.T, sender types.JID, msg *waE2E.Message) []byte {
	t.Helper()
	r := rawMessage{Sender: sender.String()}
	if msg != nil {
		var err error
		if r.Message, err = proto.Marshal(msg); err != nil {
			t.Fatal(err)
		}
	}
	b, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// animatedWebP is the header of an animated 512x256 sticker.
func animatedWebP() []byte {
	b := make([]byte, 30)
	copy(b, "RIFF")
	copy(b[8:], "WEBPVP8X")
	b[20] = 0x02
	b[24], b[25] = 0xff, 0x01
	b[27] = 0xff
	return b
}

// ogg is the last page of an Opus stream that lasts that many seconds.
func ogg(seconds int) []byte {
	b := make([]byte, 16)
	copy(b, "OggS")
	binary.LittleEndian.PutUint64(b[6:], uint64(seconds)*48000) //nolint:gosec // a test value
	return b
}

func TestSendBuildsTheMessage(t *testing.T) {
	person := personJID.String()
	file := func(f transport.OutFile) transport.Outgoing { return transport.Outgoing{ChatRef: person, File: &f} }
	captioned := func(f transport.OutFile) transport.Outgoing {
		o := file(f)
		o.Text = "look"
		return o
	}
	quoting := func(chat types.JID, q transport.Target) transport.Outgoing {
		return transport.Outgoing{ChatRef: chat.String(), Text: "yes", Quote: &q}
	}
	theirs := &waE2E.Message{
		ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: proto.String("the bill?"), ContextInfo: &waE2E.ContextInfo{StanzaID: proto.String("OLDER")}},
		MessageContextInfo:  &waE2E.MessageContextInfo{MessageSecret: []byte("secret")},
	}
	disappearing := &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: proto.String("the bill?"),
		ContextInfo: &waE2E.ContextInfo{Expiration: proto.Uint32(86400)}}}
	expiring := func(o transport.Outgoing) transport.Outgoing {
		o.Peer = rawFrom(t, personJID, disappearing)
		return o
	}
	expires := func(t *testing.T, ci *waE2E.ContextInfo) {
		t.Helper()
		if ci.GetExpiration() != 86400 {
			t.Fatalf("expiration %v", ci)
		}
	}
	mimeAndSeconds := func(mime string, seconds uint32) func(*testing.T, *waE2E.Message) {
		return func(t *testing.T, m *waE2E.Message) {
			t.Helper()
			if a := m.GetAudioMessage(); a.GetMimetype() != mime || a.GetSeconds() != seconds {
				t.Fatalf("got %v", m)
			}
		}
	}
	quote := func(t *testing.T, m *waE2E.Message, participant, quoted string) {
		t.Helper()
		e := m.GetExtendedTextMessage()
		ci := e.GetContextInfo()
		if e.GetText() != "yes" || ci.GetStanzaID() != "OLD1" || ci.GetParticipant() != participant || ci.QuotedMessage == nil {
			t.Fatalf("got %v", m)
		}
		q := ci.GetQuotedMessage()
		if q.GetExtendedTextMessage().GetText() != quoted || q.GetExtendedTextMessage().GetContextInfo() != nil || q.MessageContextInfo != nil {
			t.Fatalf("quoted %v", q)
		}
	}

	cases := []struct {
		name    string
		out     transport.Outgoing
		uploads []whatsmeow.MediaType
		want    func(*testing.T, *waE2E.Message)
	}{
		{"text", transport.Outgoing{ChatRef: person, Text: "hello"}, nil, func(t *testing.T, m *waE2E.Message) {
			if !proto.Equal(m, &waE2E.Message{Conversation: proto.String("hello")}) {
				t.Fatalf("got %v", m)
			}
		}},
		{"quote in a group", quoting(groupJID, transport.Target{MessageID: "OLD1", Raw: rawFrom(t, lauraJID, theirs)}), nil,
			func(t *testing.T, m *waE2E.Message) { quote(t, m, lauraJID.String(), "the bill?") }},
		{"quote of an own message in a group without its raw", quoting(groupJID, transport.Target{MessageID: "OLD1", FromOwner: true}), nil,
			func(t *testing.T, m *waE2E.Message) { quote(t, m, ownJID.String(), "") }},
		{"quote of their message with a person", quoting(personJID, transport.Target{MessageID: "OLD1", Raw: rawFrom(t, personJID, theirs)}), nil,
			func(t *testing.T, m *waE2E.Message) { quote(t, m, personJID.String(), "the bill?") }},
		{"quote of their message with a person without its raw", quoting(personJID, transport.Target{MessageID: "OLD1"}), nil,
			func(t *testing.T, m *waE2E.Message) { quote(t, m, personJID.String(), "") }},
		{"quote of an own message with a person", quoting(personJID, transport.Target{MessageID: "OLD1", FromOwner: true}), nil,
			func(t *testing.T, m *waE2E.Message) { quote(t, m, ownJID.String(), "") }},
		{"quote in a chat whose messages disappear", quoting(personJID, transport.Target{MessageID: "OLD1", Raw: rawFrom(t, personJID, disappearing)}), nil,
			func(t *testing.T, m *waE2E.Message) { expires(t, m.GetExtendedTextMessage().GetContextInfo()) }},
		{"text where messages disappear", expiring(transport.Outgoing{ChatRef: person, Text: "hello"}), nil,
			func(t *testing.T, m *waE2E.Message) {
				expires(t, m.GetExtendedTextMessage().GetContextInfo())
				if m.GetExtendedTextMessage().GetText() != "hello" || m.GetExtendedTextMessage().GetContextInfo().QuotedMessage != nil {
					t.Fatalf("got %v", m)
				}
			}},
		{"file where messages disappear", expiring(file(transport.OutFile{Kind: transport.KindImage, Data: []byte("d")})),
			[]whatsmeow.MediaType{whatsmeow.MediaImage}, func(t *testing.T, m *waE2E.Message) { expires(t, m.GetImageMessage().GetContextInfo()) }},
		{"Ogg voice sent with a bare MIME", file(transport.OutFile{Kind: transport.KindVoice, MIME: "audio/ogg", Data: ogg(3), Seconds: math.NaN()}),
			[]whatsmeow.MediaType{whatsmeow.MediaAudio}, mimeAndSeconds("audio/ogg; codecs=opus", 3)},
		{"Ogg audio", file(transport.OutFile{Kind: transport.KindAudio, MIME: "application/ogg", Data: ogg(2), Seconds: -1}),
			[]whatsmeow.MediaType{whatsmeow.MediaAudio}, mimeAndSeconds("audio/ogg; codecs=opus", 2)},
		{"image", captioned(transport.OutFile{Kind: transport.KindImage, MIME: "image/png", Data: []byte("png"), Width: 3, Height: 4}),
			[]whatsmeow.MediaType{whatsmeow.MediaImage}, func(t *testing.T, m *waE2E.Message) {
				i := m.GetImageMessage()
				if i.GetMimetype() != "image/png" || i.GetCaption() != "look" || i.GetWidth() != 3 || i.GetHeight() != 4 ||
					i.GetURL() != "url1" || i.GetDirectPath() != "/path1" || i.GetFileLength() != 3 || len(i.GetMediaKey()) == 0 {
					t.Fatalf("got %v", m)
				}
			}},
		{"video", captioned(transport.OutFile{Kind: transport.KindVideo, MIME: "video/webm", Data: []byte("v"), Seconds: 12.4}),
			[]whatsmeow.MediaType{whatsmeow.MediaVideo}, func(t *testing.T, m *waE2E.Message) {
				v := m.GetVideoMessage()
				if v.GetMimetype() != "video/webm" || v.GetCaption() != "look" || v.GetSeconds() != 12 || v.GetGifPlayback() {
					t.Fatalf("got %v", m)
				}
			}},
		{"gif", captioned(transport.OutFile{Kind: transport.KindGIF, MIME: "video/mp4", Data: []byte("g")}),
			[]whatsmeow.MediaType{whatsmeow.MediaVideo}, func(t *testing.T, m *waE2E.Message) {
				v := m.GetVideoMessage()
				if v.GetMimetype() != "video/mp4" || v.GetCaption() != "look" || !v.GetGifPlayback() {
					t.Fatalf("got %v", m)
				}
			}},
		{"audio", file(transport.OutFile{Kind: transport.KindAudio, MIME: "audio/mpeg", Data: []byte("mp3"), Seconds: 61}),
			[]whatsmeow.MediaType{whatsmeow.MediaAudio}, func(t *testing.T, m *waE2E.Message) {
				a := m.GetAudioMessage()
				if a.GetMimetype() != "audio/mpeg" || a.GetSeconds() != 61 || a.GetPTT() {
					t.Fatalf("got %v", m)
				}
			}},
		{"voice, its length read from the file", file(transport.OutFile{Kind: transport.KindVoice, Data: ogg(3)}),
			[]whatsmeow.MediaType{whatsmeow.MediaAudio}, func(t *testing.T, m *waE2E.Message) {
				a := m.GetAudioMessage()
				if a.GetMimetype() != "audio/ogg; codecs=opus" || a.GetSeconds() != 3 || !a.GetPTT() {
					t.Fatalf("got %v", m)
				}
			}},
		{"sticker, its size and animation read from the file", file(transport.OutFile{Kind: transport.KindSticker, Data: animatedWebP()}),
			[]whatsmeow.MediaType{whatsmeow.MediaImage}, func(t *testing.T, m *waE2E.Message) {
				s := m.GetStickerMessage()
				if s.GetMimetype() != "image/webp" || !s.GetIsAnimated() || s.GetWidth() != 512 || s.GetHeight() != 256 {
					t.Fatalf("got %v", m)
				}
			}},
		{"document", captioned(transport.OutFile{Kind: transport.KindDocument, MIME: "application/zip", Name: "bill.zip", Data: []byte("zip")}),
			[]whatsmeow.MediaType{whatsmeow.MediaDocument}, func(t *testing.T, m *waE2E.Message) {
				d := m.GetDocumentMessage()
				if d.GetMimetype() != "application/zip" || d.GetFileName() != "bill.zip" || d.GetCaption() != "look" {
					t.Fatalf("got %v", m)
				}
			}},
		{"sticker with sound", file(transport.OutFile{Kind: transport.KindSoundSticker, MIME: "image/webp", Data: animatedWebP(), Audio: ogg(2)}),
			[]whatsmeow.MediaType{whatsmeow.MediaImage, whatsmeow.MediaAudio}, func(t *testing.T, m *waE2E.Message) {
				s := m.GetAudioStickerMessage().GetMessage().GetStickerMessage()
				a := s.GetAudioMessage()
				if s.GetURL() != "url1" || a.GetURL() != "url2" || a.GetMimetype() != "audio/ogg; codecs=opus" || a.GetSeconds() != 2 || a.GetPTT() {
					t.Fatalf("got %v", m)
				}
			}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m, f, src := sending(t)
			id, fixed, err := m.NewSendID(src)
			if err != nil || !fixed || !strings.HasPrefix(id, whatsmeow.WebMessageIDPrefix) {
				t.Fatalf("send id %q %v %v", id, fixed, err)
			}
			c.out.SendID = id
			got, err := m.Send(context.Background(), src, c.out)
			if err != nil || got != id {
				t.Fatalf("Send = %q, %v", got, err)
			}
			if f.sent != 1 || f.to.String() != c.out.ChatRef || f.extra.ID != id || f.extra.Timeout != time.Minute {
				t.Fatalf("sent %d to %v with %+v", f.sent, f.to, f.extra)
			}
			if !slices.Equal(f.uploads, c.uploads) {
				t.Fatalf("uploads %v", f.uploads)
			}
			c.want(t, f.msg)
		})
	}

	t.Run("Kinds is what Send accepts", func(t *testing.T) {
		all := []transport.Kind{transport.KindImage, transport.KindVideo, transport.KindGIF, transport.KindAudio, transport.KindVoice,
			transport.KindSticker, transport.KindDocument, transport.KindSoundSticker, "poll"}
		m, f, src := sending(t)
		for _, kind := range all {
			before := f.sent
			_, err := m.Send(context.Background(), src, transport.Outgoing{ChatRef: person, SendID: "ID",
				File: &transport.OutFile{Kind: kind, Data: []byte("d"), Audio: []byte("a")}})
			if slices.Contains(m.Kinds(), kind) {
				if err != nil || f.sent != before+1 {
					t.Errorf("%s is listed and was not sent: %v", kind, err)
				}
			} else if !errors.Is(err, transport.ErrUnsupported) || f.sent != before {
				t.Errorf("%s is not listed and gave %v", kind, err)
			}
		}
	})

	t.Run("text that cannot go with the file is not dropped", func(t *testing.T) {
		m, f, src := sending(t)
		for _, kind := range []transport.Kind{transport.KindAudio, transport.KindVoice, transport.KindSticker, transport.KindSoundSticker} {
			_, err := m.Send(context.Background(), src, captioned(transport.OutFile{Kind: kind, Data: []byte("d"), Audio: []byte("a")}))
			if !errors.Is(err, transport.ErrUnsupported) || f.sent != 0 || len(f.uploads) != 0 {
				t.Errorf("%s: %v", kind, err)
			}
		}
	})

	t.Run("only people and groups", func(t *testing.T) {
		m, f, src := sending(t)
		for _, ref := range []string{"", "nobody", "123@newsletter", "status@broadcast", "123@broadcast", "@s.whatsapp.net"} {
			_, err := m.Send(context.Background(), src, transport.Outgoing{ChatRef: ref, SendID: "ID", Text: "hi"})
			if !errors.Is(err, transport.ErrUnknownChat) || f.sent != 0 {
				t.Errorf("%q: %v", ref, err)
			}
		}
	})
}

// noneOfOurs tells that err does not claim that nothing was sent.
func noneOfOurs(err error) bool {
	for _, ours := range []error{transport.ErrRefused, transport.ErrUnsupported, transport.ErrNotConnected, transport.ErrUnknownChat,
		transport.ErrNotSent} {
		if errors.Is(err, ours) {
			return false
		}
	}
	return err != nil
}

func TestSendErrors(t *testing.T) {
	leak := errors.New("Post https://media.example/?auth=SECRET: reset")
	cases := []struct {
		name            string
		send, uploadErr error
		want            error // nil: it may have been sent
	}{
		{"the server refuses", fmt.Errorf("%w %d", whatsmeow.ErrServerReturnedError, 479), nil, transport.ErrRefused},
		{"not on WhatsApp", fmt.Errorf("%w: no LID found", whatsmeow.ErrRecipientNotOnWhatsApp), nil, transport.ErrRefused},
		{"not in the group", fmt.Errorf("failed to get group members: %w", whatsmeow.ErrNotInGroup), nil, transport.ErrRefused},
		{"not logged in", whatsmeow.ErrNotLoggedIn, nil, transport.ErrNotConnected},
		{"no answer in time", whatsmeow.ErrMessageTimedOut, nil, nil},
		{"the deadline passes", context.DeadlineExceeded, nil, nil},
		{"the connection drops", &whatsmeow.DisconnectedError{Action: "message send"}, nil, nil},
		// The library answers this also when it could not send again what it had already sent.
		{"the connection is gone", whatsmeow.ErrNotConnected, nil, nil},
		{"anything else", leak, nil, nil},
		{"the upload fails", nil, leak, transport.ErrNotSent},
		{"the connection drops during the upload", nil, fmt.Errorf("failed to refresh media connections: %w", whatsmeow.ErrIQDisconnected), transport.ErrNotSent},
		{"Fidus stops during the upload", nil, fmt.Errorf("failed to execute request: %w", context.Canceled), transport.ErrNotSent},
		{"the media server fails", nil, errors.New("upload failed with status code 503"), transport.ErrNotSent},
		{"the media server refuses the file", nil, errors.New("upload failed with status code 413"), transport.ErrRefused},
		{"the server refuses the upload", nil, fmt.Errorf("failed to refresh media connections: %w", whatsmeow.ErrIQRateOverLimit), transport.ErrRefused},
		{"not logged in to upload", nil, whatsmeow.ErrNotLoggedIn, transport.ErrNotConnected},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m, f, src := sending(t)
			f.sendErr, f.uploadErr = c.send, c.uploadErr
			_, err := m.Send(context.Background(), src, transport.Outgoing{ChatRef: personJID.String(), SendID: "ID",
				File: &transport.OutFile{Kind: transport.KindImage, Data: []byte("d")}})
			switch {
			case c.want == nil && !noneOfOurs(err):
				t.Fatalf("got %v", err)
			case c.want != nil && !errors.Is(err, c.want):
				t.Fatalf("got %v, want %v", err, c.want)
			case strings.Contains(err.Error(), "SECRET"):
				t.Fatalf("the library's text leaks: %v", err)
			case c.uploadErr != nil && f.sent != 0:
				t.Fatal("sent without its file")
			}
		})
	}

	t.Run("stopped before sending", func(t *testing.T) {
		m, f, src := sending(t)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		_, err := m.Send(ctx, src, transport.Outgoing{ChatRef: personJID.String(), SendID: "ID", Text: "hi"})
		if !errors.Is(err, transport.ErrNotSent) || f.sent != 0 {
			t.Fatalf("got %v", err)
		}
	})

	t.Run("no connection", func(t *testing.T) {
		m, f, src := sending(t)
		m.online = func(*whatsmeow.Client) (wire, bool) { return f, false }
		for _, id := range []int64{src, src + 1} {
			if _, err := m.Send(context.Background(), id, transport.Outgoing{ChatRef: personJID.String(), SendID: "ID", Text: "hi"}); !errors.Is(err, transport.ErrNotConnected) || f.sent != 0 {
				t.Fatalf("got %v", err)
			}
		}
		if _, _, err := m.NewSendID(src + 1); !errors.Is(err, transport.ErrNotConnected) {
			t.Fatalf("got %v", err)
		}
	})
}

func TestReactEditDelete(t *testing.T) {
	ctx := context.Background()
	group := groupJID.String()
	key := func(t *testing.T, got *waCommon.MessageKey, id string, fromMe bool, participant string) {
		t.Helper()
		if got.GetRemoteJID() != group || got.GetID() != id || got.GetFromMe() != fromMe || got.GetParticipant() != participant {
			t.Fatalf("key %v", got)
		}
	}
	m, f, src := sending(t)
	theirs := transport.Target{MessageID: "OLD1", Raw: rawFrom(t, lauraJID, nil)}

	if err := m.React(ctx, src, group, theirs, "👍"); err != nil {
		t.Fatal(err)
	}
	key(t, f.msg.GetReactionMessage().GetKey(), "OLD1", false, lauraJID.String())
	if f.msg.GetReactionMessage().GetText() != "👍" || f.extra.Timeout != time.Minute {
		t.Fatalf("reaction %v %+v", f.msg, f.extra)
	}
	if err := m.React(ctx, src, group, transport.Target{MessageID: "MINE", FromOwner: true}, ""); err != nil {
		t.Fatal(err)
	}
	key(t, f.msg.GetReactionMessage().GetKey(), "MINE", true, "")
	if r := f.msg.GetReactionMessage(); r.Text == nil || r.GetText() != "" {
		t.Fatalf("clearing %v", r)
	}
	// Without its author the reaction would point at a message of the owner's.
	before := f.sent
	if err := m.React(ctx, src, group, transport.Target{MessageID: "OLD1"}, "👍"); !errors.Is(err, transport.ErrRefused) || f.sent != before {
		t.Fatalf("got %v", err)
	}

	sentAgo := func(age time.Duration, file bool) transport.Own {
		return transport.Own{MessageID: "TEXT", HasFile: file, SentAt: time.Now().Add(-age)}
	}
	// Nothing is remembered between runs: what the caller says about the message is enough.
	if err := m.Edit(ctx, src, group, sentAgo(14*time.Minute, false), "hello"); err != nil {
		t.Fatal(err)
	}
	edit := f.msg.GetEditedMessage().GetMessage().GetProtocolMessage()
	key(t, edit.GetKey(), "TEXT", true, "")
	if edit.GetType() != waE2E.ProtocolMessage_MESSAGE_EDIT || edit.GetEditedMessage().GetConversation() != "hello" {
		t.Fatalf("edit %v", edit)
	}

	// WhatsApp ignores late changes, and changing a caption takes the whole file again.
	before = f.sent
	for name, own := range map[string]transport.Own{
		"a file": sentAgo(time.Minute, true), "old": sentAgo(16*time.Minute, false), "of unknown age": {MessageID: "TEXT"},
	} {
		if err := m.Edit(ctx, src, group, own, "new"); !errors.Is(err, transport.ErrUnsupported) || f.sent != before {
			t.Fatalf("edit of %s: %v", name, err)
		}
	}
	for name, own := range map[string]transport.Own{"old": sentAgo(60*time.Hour, false), "of unknown age": {MessageID: "TEXT"}} {
		if err := m.Delete(ctx, src, group, own); !errors.Is(err, transport.ErrUnsupported) || f.sent != before {
			t.Fatalf("delete of %s: %v", name, err)
		}
	}

	if err := m.Delete(ctx, src, group, sentAgo(58*time.Hour, true)); err != nil {
		t.Fatal(err)
	}
	revoke := f.msg.GetProtocolMessage()
	key(t, revoke.GetKey(), "TEXT", true, "")
	if revoke.GetType() != waE2E.ProtocolMessage_REVOKE {
		t.Fatalf("delete %v", revoke)
	}

	direct := func(t *testing.T, target transport.Target, fromMe bool) {
		t.Helper()
		if err := m.React(ctx, src, personJID.String(), target, "👍"); err != nil {
			t.Fatal(err)
		}
		k := f.msg.GetReactionMessage().GetKey()
		if k.GetRemoteJID() != personJID.String() || k.GetID() != target.MessageID || k.GetFromMe() != fromMe || k.Participant != nil {
			t.Fatalf("key %v", k)
		}
	}
	direct(t, transport.Target{MessageID: "THEIRS", Raw: rawFrom(t, personJID, nil)}, false)
	direct(t, transport.Target{MessageID: "THEIRS"}, false)
	direct(t, transport.Target{MessageID: "MINE", FromOwner: true}, true)

	f.sendErr = fmt.Errorf("%w %d", whatsmeow.ErrServerReturnedError, 403)
	if err := m.Delete(ctx, src, group, sentAgo(0, false)); !errors.Is(err, transport.ErrRefused) {
		t.Fatalf("got %v", err)
	}
	channel := "123@newsletter"
	own := sentAgo(0, false)
	for _, err := range []error{m.React(ctx, src, channel, theirs, "👍"), m.Edit(ctx, src, channel, own, "x"), m.Delete(ctx, src, channel, own)} {
		if !errors.Is(err, transport.ErrUnknownChat) {
			t.Fatalf("got %v", err)
		}
	}
}

func TestLogsHoldNoNumbersOrAddresses(t *testing.T) {
	var out strings.Builder
	log := slogLogger{slog.New(slog.NewTextHandler(&out, nil))}
	log.Warnf("Failed to get %s: %v", "5491100000000@s.whatsapp.net",
		errors.New(`Get "https://mmg.whatsapp.net/v/t62.enc?auth=SECRET": timeout 408`))
	log.Sub("Send").Errorf("group %s of 1203630000 LID %d", "5491100000000-1600000000@g.us", int64(123456789012345))
	got := out.String()
	for _, gone := range []string{"5491100000000", "1600000000", "1203630000", "123456789012345", "mmg.whatsapp.net", "SECRET"} {
		if strings.Contains(got, gone) {
			t.Errorf("%q is logged: %s", gone, got)
		}
	}
	for _, kept := range []string{"Failed to get", "timeout 408", "@s.whatsapp.net", "module=Send"} {
		if !strings.Contains(got, kept) {
			t.Errorf("%q is lost: %s", kept, got)
		}
	}
}

func TestLogsHoldNoNodes(t *testing.T) {
	var out strings.Builder
	log := slogLogger{slog.New(slog.NewTextHandler(&out, nil))}
	node := &waBinary.Node{Tag: "message", Attrs: waBinary.Attrs{"notify": "Someone", "from": types.NewJID("team", types.GroupServer)},
		Content: []waBinary.Node{
			{Tag: "participant", Attrs: waBinary.Attrs{"name": `O"Brien <of accounts>`}},
			{Tag: "body", Content: []byte("see you at Ana's")},
			{Tag: "enc", Attrs: waBinary.Attrs{"type": "msg"}},
		}}
	log.Warnf("Node handling took %s for %s", time.Second, node)
	log.Warnf("Unexpected child in %s (try %d)", &waBinary.Node{Tag: "host", Attrs: waBinary.Attrs{"hostname": "Someone"}}, 2)
	got := out.String()
	for _, gone := range []string{"Someone", "notify", "team", "Brien", "accounts", "Ana", "hostname"} {
		if strings.Contains(got, gone) {
			t.Errorf("%q is logged: %s", gone, got)
		}
	}
	for _, kept := range []string{"Node handling took 1s for <message>", "<body></body><enc/></message>",
		"Unexpected child in <host/> (try 2)"} {
		if !strings.Contains(got, kept) {
			t.Errorf("%q is lost: %s", kept, got)
		}
	}
}

func TestPublishNamesTheOwnersOtherAccount(t *testing.T) {
	m, _, conn, src := managerFor(t)
	pub := &fakePublisher{}
	m.PublishTo(pub)
	cli := linked(m)
	other := whatsmeow.NewClient(m.container.NewDevice(), m.log)
	number := types.NewJID("5491133333333", types.DefaultUserServer)
	other.Store.ID, other.Store.LID = &number, types.NewJID("555555555555555", types.HiddenUserServer)
	m.clients[src.ID], m.clients[src.ID+1] = cli, other
	enableSource(t, conn, src.ID)

	for _, from := range []types.JID{other.Store.LID, anaLID} {
		evt := event(groupJID, false, text("!report"))
		evt.Info.Sender = from
		m.handler(src.ID, cli)(evt)
	}
	if len(pub.got) != 2 || pub.got[0].SenderPhone != "+5491133333333" || pub.got[1].SenderPhone != "" {
		t.Fatalf("published %+v", pub.got)
	}
}
