package whatsapp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"

	"github.com/Gabo-div/n8n-assistant/server/internal/media"
	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
	"github.com/Gabo-div/n8n-assistant/server/internal/transport"
)

type fakePublisher struct {
	got    []transport.Message
	claim  bool
	err    error
	during func(context.Context)
}

func (f *fakePublisher) Publish(ctx context.Context, m transport.Message) (bool, error) {
	if f.during != nil {
		f.during(ctx)
	}
	f.got = append(f.got, m)
	return f.claim, f.err
}

var (
	ownJID   = types.NewJID("5491199999999", types.DefaultUserServer)
	anaLID   = types.NewJID("123456789012345", types.HiddenUserServer)
	groupJID = types.NewJID("1203630000", types.GroupServer)
	lauraLID = types.NewJID("999999999999999", types.HiddenUserServer)
	lauraJID = types.NewJID("5491122222222", types.DefaultUserServer)
)

// linked is a client that knows who it is and never connects.
func linked(m *Manager) *whatsmeow.Client {
	cli := whatsmeow.NewClient(m.container.NewDevice(), m.log)
	own := ownJID
	cli.Store.ID = &own
	cli.Store.LIDs = m.container.LIDMap
	m.container.LIDMap.PutLIDMapping(context.Background(), lauraLID, lauraJID)
	m.groups[groupJID] = "Team"
	m.download = func(context.Context, *whatsmeow.Client, whatsmeow.DownloadableMessage) ([]byte, error) {
		return nil, errors.New("offline")
	}
	return cli
}

// onlyAttachment decodes a file's ref, which must hold that attachment and nothing that is not needed to fetch it.
func onlyAttachment(t *testing.T, ref []byte) *waE2E.Message {
	t.Helper()
	var m waE2E.Message
	if err := proto.Unmarshal(ref, &m); err != nil {
		t.Fatalf("ref: %v", err)
	}
	fields := 0
	for _, set := range []bool{m.ImageMessage != nil, m.VideoMessage != nil, m.AudioMessage != nil, m.DocumentMessage != nil, m.StickerMessage != nil} {
		if set {
			fields++
		}
	}
	if fields != 1 || bytes.Contains(ref, []byte("THUMB")) || m.GetConversation() != "" {
		t.Fatalf("ref holds %v", &m)
	}
	return &m
}

func oneFile(kind transport.Kind, mime, name string, size int64) func(*testing.T, transport.Message) {
	return func(t *testing.T, m transport.Message) {
		t.Helper()
		if len(m.Files) != 1 {
			t.Fatalf("files %+v", m.Files)
		}
		f := m.Files[0]
		if f.Kind != kind || f.MIME != mime || f.Name != name || f.Size != size {
			t.Fatalf("file %+v", f)
		}
		onlyAttachment(t, f.Ref)
	}
}

func TestPublishDescribesTheMessage(t *testing.T) {
	thumb := []byte("THUMB")
	inGroup := func(msg *waE2E.Message) *events.Message { return event(groupJID, false, msg) }
	fromLID := func(alt types.JID) *events.Message {
		e := inGroup(text("hi"))
		e.Info.Sender, e.Info.SenderAlt, e.Info.PushName = anaLID, alt, "Ana"
		return e
	}
	quoting := func(by string, from ...types.JID) *events.Message {
		var remote *string
		if len(from) > 0 {
			remote = proto.String(from[0].String())
		}
		return inGroup(&waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: proto.String("!save"), ContextInfo: &waE2E.ContextInfo{
			StanzaID: proto.String("OLD1"), Participant: proto.String(by), RemoteJID: remote,
			QuotedMessage: &waE2E.Message{DocumentWithCaptionMessage: &waE2E.FutureProofMessage{Message: &waE2E.Message{DocumentMessage: &waE2E.DocumentMessage{
				Caption: proto.String("the bill"), FileName: proto.String("bill.zip"), Mimetype: proto.String("application/zip"),
				FileLength: proto.Uint64(48210), DirectPath: proto.String("/d"), JPEGThumbnail: thumb,
			}}}},
		}}})
	}
	quoted := func(by transport.By) func(*testing.T, transport.Message) {
		return func(t *testing.T, m transport.Message) {
			q := m.Quoted
			if q == nil || q.MessageID != "OLD1" || q.By != by || q.Text != "the bill" || len(q.Files) != 1 || len(m.Files) != 0 {
				t.Fatalf("quoted %+v", q)
			}
			if f := q.Files[0]; f.Kind != transport.KindDocument || f.Name != "bill.zip" || f.Size != 48210 {
				t.Fatalf("quoted file %+v", f)
			}
			onlyAttachment(t, q.Files[0].Ref)
		}
	}
	edited := inGroup(text("!report"))
	edited.IsEdit = true
	forwardedPhoto := inGroup(&waE2E.Message{ImageMessage: &waE2E.ImageMessage{Caption: proto.String("!report"), Mimetype: proto.String("image/jpeg"),
		FileLength: proto.Uint64(10), JPEGThumbnail: thumb, ContextInfo: &waE2E.ContextInfo{IsForwarded: proto.Bool(true)}}})
	botForwarded := inGroup(text("!report"))
	botForwarded.IsBotForwarded = true

	cases := []struct {
		name string
		evt  *events.Message
		want func(*testing.T, transport.Message) // nil: not published
	}{
		{"owner's text in a group", event(groupJID, true, text("!report weekly")), func(t *testing.T, m transport.Message) {
			if !m.FromOwner || m.ChatRef != groupJID.String() || m.ChatName != "Team" || m.ChatKind != sources.ChatGroup || m.ID != "ABC123" ||
				m.Text != "!report weekly" || !m.SentAt.Equal(sent) || m.Forwarded || m.Edited || m.Quoted != nil || len(m.Files) != 0 {
				t.Fatalf("got %+v", m)
			}
		}},
		{"LID sender with a phone alternative", fromLID(personJID), func(t *testing.T, m transport.Message) {
			if m.FromOwner || m.SenderRef != personJID.String() || m.SenderPhone != "+5491100000000" || m.SenderName != "Ana" || m.SenderUsername != "" {
				t.Fatalf("got %+v", m)
			}
		}},
		{"LID sender without a known number", fromLID(types.EmptyJID), func(t *testing.T, m transport.Message) {
			if m.SenderRef != anaLID.String() || m.SenderPhone != "" {
				t.Fatalf("got %+v", m)
			}
		}},
		{"a name alone never makes the owner", func() *events.Message { e := inGroup(text("!report")); e.Info.PushName = "Me"; return e }(), func(t *testing.T, m transport.Message) {
			if m.FromOwner {
				t.Fatalf("got %+v", m)
			}
		}},
		{"forwarded picture with a caption", forwardedPhoto, func(t *testing.T, m transport.Message) {
			if !m.Forwarded || m.Text != "!report" {
				t.Fatalf("got %+v", m)
			}
			oneFile(transport.KindImage, "image/jpeg", "", 10)(t, m)
			var raw rawMessage
			if err := json.Unmarshal(m.Raw, &raw); err != nil || raw.Sender != personJID.String() || len(raw.Message) == 0 || bytes.Contains(raw.Message, thumb) {
				t.Fatalf("raw %s %v", m.Raw, err)
			}
		}},
		{"forwarded by a bot", botForwarded, func(t *testing.T, m transport.Message) {
			if !m.Forwarded {
				t.Fatalf("got %+v", m)
			}
		}},
		{"a huge message keeps only its sender", inGroup(text(strings.Repeat("a", 70_000))), func(t *testing.T, m transport.Message) {
			var raw rawMessage
			if err := json.Unmarshal(m.Raw, &raw); err != nil || raw.Sender != personJID.String() || raw.Message != nil {
				t.Fatalf("raw of %d bytes %v", len(m.Raw), err)
			}
		}},
		{"edit", edited, func(t *testing.T, m transport.Message) {
			if !m.Edited {
				t.Fatalf("got %+v", m)
			}
		}},
		{"video", inGroup(&waE2E.Message{VideoMessage: &waE2E.VideoMessage{Mimetype: proto.String("video/mp4"), FileLength: proto.Uint64(5), JPEGThumbnail: thumb}}),
			oneFile(transport.KindVideo, "video/mp4", "", 5)},
		{"gif", inGroup(&waE2E.Message{VideoMessage: &waE2E.VideoMessage{GifPlayback: proto.Bool(true), Mimetype: proto.String("video/mp4"), FileLength: proto.Uint64(6)}}),
			oneFile(transport.KindGIF, "video/mp4", "", 6)},
		{"audio", inGroup(&waE2E.Message{AudioMessage: &waE2E.AudioMessage{Mimetype: proto.String("audio/mpeg"), FileLength: proto.Uint64(7)}}),
			oneFile(transport.KindAudio, "audio/mpeg", "", 7)},
		{"voice", inGroup(&waE2E.Message{AudioMessage: &waE2E.AudioMessage{PTT: proto.Bool(true), Mimetype: proto.String("audio/ogg"), FileLength: proto.Uint64(8)}}),
			oneFile(transport.KindVoice, "audio/ogg", "", 8)},
		{"document of any type", inGroup(&waE2E.Message{DocumentMessage: &waE2E.DocumentMessage{FileName: proto.String("a.zip"), Mimetype: proto.String("application/zip"), FileLength: proto.Uint64(9)}}),
			oneFile(transport.KindDocument, "application/zip", "a.zip", 9)},
		{"sticker", inGroup(&waE2E.Message{StickerMessage: &waE2E.StickerMessage{FileLength: proto.Uint64(11), PngThumbnail: thumb}}),
			oneFile(transport.KindSticker, "image/webp", "", 11)},
		{"quoted document", quoting(personJID.String()), quoted(transport.ByOther)},
		{"quote that claims to be the owner's", quoting(ownJID.String()), quoted(transport.ByUnknown)},
		{"quote by nobody readable", quoting("garbage"), quoted(transport.ByUnknown)},
		{"quote that names this chat", quoting(personJID.String(), groupJID), quoted(transport.ByOther)},
		{"quote from another chat", quoting(personJID.String(), types.NewJID("1203639999", types.GroupServer)), func(t *testing.T, m transport.Message) {
			if m.Quoted != nil {
				t.Fatalf("quoted %+v", m.Quoted)
			}
		}},
		{"forwarded text", inGroup(&waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: proto.String("!report"),
			ContextInfo: &waE2E.ContextInfo{IsForwarded: proto.Bool(true)}}}), func(t *testing.T, m transport.Message) {
			if !m.Forwarded || m.Text != "!report" {
				t.Fatalf("got %+v", m)
			}
		}},
		{"direct chat by LID", func() *events.Message {
			e := event(lauraLID, false, text("hi"))
			e.Info.Sender = lauraLID
			return e
		}(), func(t *testing.T, m transport.Message) {
			if m.ChatRef != lauraJID.String() || m.SenderRef != lauraJID.String() || m.SenderPhone != "+5491122222222" || m.ChatKind != sources.ChatPerson {
				t.Fatalf("got %+v", m)
			}
		}},
		{"mention", inGroup(&waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: proto.String("ask @5491100000000 today"),
			ContextInfo: &waE2E.ContextInfo{MentionedJID: []string{personJID.String(), ownJID.String()}}}}), func(t *testing.T, m transport.Message) {
			if !slices.Equal(m.Mentions, []string{"@5491100000000"}) {
				t.Fatalf("mentions %q", m.Mentions)
			}
		}},
		{"status broadcast", event(types.StatusBroadcastJID, false, text("!report")), nil},
		{"reaction", inGroup(&waE2E.Message{ReactionMessage: &waE2E.ReactionMessage{Text: proto.String("👍")}}), nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m, _, conn, src := managerFor(t)
			enableSource(t, conn, src.ID)
			pub := &fakePublisher{}
			m.PublishTo(pub)
			if !m.handler(src.ID, linked(m))(c.evt) {
				t.Fatal("handled")
			}
			if c.want == nil {
				if len(pub.got) != 0 {
					t.Fatalf("published %+v", pub.got)
				}
				return
			}
			if len(pub.got) != 1 || pub.got[0].SourceID != src.ID {
				t.Fatalf("published %+v", pub.got)
			}
			c.want(t, pub.got[0])
		})
	}
}

func TestClaimedCommandsSkipTheInbox(t *testing.T) {
	cases := []struct {
		name            string
		pub             *fakePublisher
		disabled        bool
		buffered, asked int
		downloads       int
	}{
		{"claimed", &fakePublisher{claim: true}, false, 0, 1, 0},
		{"not claimed", &fakePublisher{}, false, 1, 1, 1},
		{"the publisher fails", &fakePublisher{claim: true, err: errors.New("locked")}, false, 1, 1, 1},
		{"no publisher", nil, false, 1, 0, 1},
		{"disabled source", &fakePublisher{claim: true}, true, 0, 0, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m, srcs, conn, src := managerFor(t)
			if !c.disabled {
				enableSource(t, conn, src.ID)
			}
			cli := linked(m)
			downloads := 0
			m.download = func(context.Context, *whatsmeow.Client, whatsmeow.DownloadableMessage) ([]byte, error) {
				downloads++
				return []byte("x"), nil
			}
			if c.pub != nil {
				c.pub.during = func(ctx context.Context) {
					if by, ok := ctx.Deadline(); !ok || time.Until(by) > 5*time.Second {
						t.Errorf("publishing has its own short deadline, got %v", time.Until(by))
					}
					if downloads != 0 {
						t.Error("published after the download")
					}
				}
				m.PublishTo(c.pub)
			}
			picture := &waE2E.Message{ImageMessage: &waE2E.ImageMessage{Caption: proto.String("!report"), Mimetype: proto.String("image/jpeg"), FileLength: proto.Uint64(1)}}
			if !m.handler(src.ID, cli)(event(personJID, true, picture)) {
				t.Fatal("handled")
			}
			if downloads != c.downloads {
				t.Fatalf("downloads %d", downloads)
			}
			var buffered int
			conn.QueryRow(`SELECT COUNT(*) FROM inbox WHERE source_id = ?`, src.ID).Scan(&buffered)
			if buffered != c.buffered {
				t.Fatalf("buffered %d", buffered)
			}
			if c.pub != nil && len(c.pub.got) != c.asked {
				t.Fatalf("published %d times", len(c.pub.got))
			}
			if chats, _ := srcs.Chats(context.Background(), src.ID); len(chats) != 1 || chats[0].LastMessageAt == nil {
				t.Fatalf("chat activity %+v", chats)
			}
		})
	}
}

// Publishing and downloading must not use up the time there is to write the message down.
func TestASlowStartDoesNotCostTheMessage(t *testing.T) {
	slow := 600 * time.Millisecond
	for name, tc := range map[string]struct {
		publish, download time.Duration
	}{"publisher": {publish: slow}, "download": {download: slow}} {
		t.Run(name, func(t *testing.T) {
			m, _, conn, src := managerFor(t)
			enableSource(t, conn, src.ID)
			cli := linked(m)
			m.patience = 500 * time.Millisecond
			m.PublishTo(&fakePublisher{during: func(context.Context) { time.Sleep(tc.publish) }})
			m.download = func(context.Context, *whatsmeow.Client, whatsmeow.DownloadableMessage) ([]byte, error) {
				time.Sleep(tc.download)
				return []byte("picture"), nil
			}
			picture := &waE2E.Message{ImageMessage: &waE2E.ImageMessage{DirectPath: proto.String("/p"), Mimetype: proto.String("image/jpeg"), FileLength: proto.Uint64(7)}}
			if !m.handler(src.ID, cli)(event(personJID, false, picture)) {
				t.Fatal("not acknowledged")
			}
			if b, err := m.inbox.Poll(context.Background(), src, nil, ""); err != nil || len(b.Messages) != 1 {
				t.Fatalf("inbox %+v %v", b.Messages, err)
			}
		})
	}
}

type endless struct{ read *int }

func (e endless) RoundTrip(*http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(e)}, nil
}

// Read gives blanks, which a JSON decoder keeps reading.
func (e endless) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = ' '
	}
	*e.read += len(p)
	return len(p), nil
}

func TestDownload(t *testing.T) {
	m, _, conn, src := managerFor(t)
	ctx := context.Background()
	enableSource(t, conn, src.ID)
	pub := &fakePublisher{}
	m.PublishTo(pub)
	cli := linked(m)
	m.handler(src.ID, cli)(event(personJID, false, &waE2E.Message{DocumentMessage: &waE2E.DocumentMessage{DirectPath: proto.String("/d"), FileLength: proto.Uint64(5)}}))
	if len(pub.got) != 1 || len(pub.got[0].Files) != 1 {
		t.Fatalf("published %+v", pub.got)
	}
	file := pub.got[0].Files[0]

	var answer []byte
	var fails error
	calls := 0
	m.download = func(_ context.Context, _ *whatsmeow.Client, f whatsmeow.DownloadableMessage) ([]byte, error) {
		calls++
		if f.GetDirectPath() != "/d" {
			t.Fatalf("asked for %v", f)
		}
		return answer, fails
	}
	if _, err := m.Download(ctx, src.ID, file, 10); !errors.Is(err, transport.ErrNotConnected) {
		t.Fatalf("unlinked: %v", err)
	}
	m.clients[src.ID] = cli

	cases := []struct {
		name   string
		answer []byte
		fails  error
		max    int64
		want   error
		calls  int
	}{
		{"bytes", []byte("hello"), nil, 10, nil, 1},
		{"declared above max", []byte("hello"), nil, 4, transport.ErrTooLarge, 0},
		{"the declared size lied", []byte("hello world"), nil, 5, transport.ErrTooLarge, 1},
		{"body over the cap", nil, &http.MaxBytesError{}, 10, transport.ErrTooLarge, 1},
		{"expired", nil, whatsmeow.ErrMediaDownloadFailedWith410, 10, transport.ErrGone, 1},
		{"offline", nil, whatsmeow.ErrNotConnected, 10, transport.ErrNotConnected, 1},
	}
	for _, c := range cases {
		answer, fails, calls = c.answer, c.fails, 0
		data, err := m.Download(ctx, src.ID, file, c.max)
		if !errors.Is(err, c.want) || calls != c.calls || (c.want == nil && string(data) != "hello") {
			t.Errorf("%s: %q %v after %d calls", c.name, data, err, calls)
		}
	}
	for _, ref := range [][]byte{nil, []byte(`{"peer":"user","id":1,"msg":2}`), []byte("garbage")} {
		calls = 0
		if _, err := m.Download(ctx, src.ID, transport.File{Ref: ref}, 10); err == nil || calls != 0 {
			t.Errorf("ref %q: %v", ref, err)
		}
	}

	// What is too large for the cap is still announced to ingest, as before.
	m.download = func(context.Context, *whatsmeow.Client, whatsmeow.DownloadableMessage) ([]byte, error) {
		return nil, fmt.Errorf("failed to download: %w", &http.MaxBytesError{})
	}
	m.handler(src.ID, cli)(event(personJID, false, &waE2E.Message{ImageMessage: &waE2E.ImageMessage{Mimetype: proto.String("image/jpeg"), FileLength: proto.Uint64(1)}}))
	if b, err := m.inbox.Poll(ctx, src, nil, ""); err != nil || len(b.Messages) != 1 || b.Messages[0].Body != media.NotRead(1) {
		t.Fatalf("inbox %+v %v", b.Messages, err)
	}

	// The library asks for a blob with its type last; a sender controls what comes before it.
	urls := []struct {
		name, query string
		capped      bool
	}{
		{"a picture", "?hash=h&mms-type=image&__wa-mms=", true},
		{"history", "?hash=h&mms-type=md-msg-hist&__wa-mms=", false},
		{"app state", "?hash=h&mms-type=md-app-state&__wa-mms=", false},
		{"history named by the sender", "?mms-type=md-msg-hist&__wa-mms=&hash=h&mms-type=image&__wa-mms=", true},
		{"history named before a fragment", "?mms-type=md-msg-hist&__wa-mms=#&hash=h&mms-type=image&__wa-mms=", true},
	}
	for _, c := range urls {
		read := 0
		res, err := (&http.Client{Transport: capped{endless{&read}, 1 << 10}}).Get("https://media.invalid/x" + c.query)
		if err != nil {
			t.Fatal(err)
		}
		_, err = io.CopyN(io.Discard, res.Body, 4<<10)
		res.Body.Close()
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) != c.capped || (!c.capped && err != nil) || read > 8<<10 {
			t.Errorf("%s: read %d bytes: %v", c.name, read, err)
		}
	}
}

// With integrations on, the library's media downloads go through the cap; without, its own client is left alone.
func TestTheMediaClientIsCapped(t *testing.T) {
	// Whatever does not go through the swapped client fails to dial: nothing reaches the network.
	defaults, base := http.DefaultTransport, mediaClient.Transport
	if c, ok := base.(capped); !ok || c.limit != maxMediaBody {
		t.Fatalf("the media client is not capped: %+v", base)
	}
	t.Cleanup(func() { http.DefaultTransport, mediaClient.Transport = defaults, base })
	http.DefaultTransport = &http.Transport{DialContext: func(context.Context, string, string) (net.Conn, error) {
		return nil, errors.New("offline")
	}}
	for _, on := range []bool{true, false} {
		m, _, _, src := managerFor(t)
		if on {
			m.PublishTo(&fakePublisher{})
		}
		read := 0
		mediaClient.Transport = capped{endless{&read}, 16}
		_, err := m.client(src.ID, m.container.NewDevice()).FetchStickerPack(context.Background(), "x")
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) != on || (read > 0) != on {
			t.Errorf("publisher %v: read %d bytes: %v", on, read, err)
		}
	}
}
