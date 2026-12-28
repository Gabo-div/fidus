package telegram

import (
	"context"
	"errors"
	"fmt"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/pool"
	"github.com/gotd/td/rpc"
	"github.com/gotd/td/telegram"
	"github.com/gotd/td/telegram/updates"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"

	"github.com/Gabo-div/n8n-assistant/server/internal/transport"
)

// fakeSend stands for Telegram behind the API: it records what is asked and answers it.
type fakeSend struct {
	asked     []bin.Encoder
	dialogs   int
	parts     int
	err       error // of any request that writes to a chat
	uploadErr error
	listErr   error
	answer    func(randomID int64) tg.UpdatesClass
	lost      bool   // the connection drops while the request is out
	drop      func() // reports it as the client does
}

func (f *fakeSend) Invoke(_ context.Context, in bin.Encoder, out bin.Decoder) error {
	switch req := in.(type) {
	case *tg.MessagesGetDialogsRequest:
		f.dialogs++
		if f.listErr != nil {
			return f.listErr
		}
		out.(*tg.MessagesDialogsBox).Dialogs = &tg.MessagesDialogs{
			Users: []tg.UserClass{
				&tg.User{ID: 10, AccessHash: 100, FirstName: "Ana"},
				&tg.User{ID: ownID, AccessHash: 990, Self: true},
				&tg.User{ID: 13, AccessHash: 130, Min: true},
			},
			Chats: []tg.ChatClass{&tg.Chat{ID: 20, Title: "Team"}, &tg.Channel{ID: 30, AccessHash: 300, Title: "Super"}},
		}
		return nil
	case *tg.UploadSaveFilePartRequest:
		if f.uploadErr != nil {
			return f.uploadErr
		}
		f.parts++
		out.(*tg.BoolBox).Bool = &tg.BoolTrue{}
		return nil
	case *tg.MessagesSendMessageRequest:
		return f.write(in, out, req.RandomID)
	case *tg.MessagesSendMediaRequest:
		return f.write(in, out, req.RandomID)
	default:
		return f.write(in, out, 0)
	}
}

func (f *fakeSend) write(in bin.Encoder, out bin.Decoder, randomID int64) error {
	f.asked = append(f.asked, in)
	if f.lost {
		f.drop()
	}
	if f.err != nil {
		return f.err
	}
	if box, ok := out.(*tg.UpdatesBox); ok {
		box.Updates = &tg.Updates{Updates: []tg.UpdateClass{&tg.UpdateMessageID{ID: 501, RandomID: randomID}}}
		if f.answer != nil {
			box.Updates = f.answer(randomID)
		}
	}
	return nil
}

// sending is a signed-in source whose API goes to a fake through the options of a real run.
func sending(t *testing.T, updates func(context.Context, tg.UpdatesClass) error) (*Manager, *fakeSend, int64) {
	t.Helper()
	m, _, src := managerFor(t)
	if updates == nil {
		updates = func(context.Context, tg.UpdatesClass) error { return nil }
	}
	f := &fakeSend{}
	var api tg.Invoker = f
	c := m.newConn(false)
	opts := m.clientOptions(src.ID, c, nil, nil, updates)
	for i := len(opts.Middlewares) - 1; i >= 0; i-- {
		api = opts.Middlewares[i].Handle(api)
	}
	f.drop = func() { opts.OnConnectionState(telegram.ConnectionStateDisconnected) }
	close(c.done)
	c.files = tg.NewClient(api)
	m.conns[src.ID] = c
	return m, f, src.ID
}

var ana = &tg.InputPeerUser{UserID: 10, AccessHash: 100}

func TestSendBuildsTheRequest(t *testing.T) {
	text := func(chat string) transport.Outgoing {
		return transport.Outgoing{ChatRef: chat, SendID: "42", Text: "hello"}
	}
	plain := func(peer tg.InputPeerClass) *tg.MessagesSendMessageRequest {
		return &tg.MessagesSendMessageRequest{Peer: peer, Message: "hello", RandomID: 42, NoWebpage: true}
	}
	quoted := text("user:10")
	quoted.Quote = &transport.Target{MessageID: "7"}
	reply := plain(ana)
	reply.ReplyTo = &tg.InputReplyToMessage{ReplyToMsgID: 7}
	unlisted := text("channel:31")
	unlisted.Peer = []byte(`{"peer":"channel","id":31,"hash":310,"msg":1}`)
	// A peer of another chat must not redirect the message.
	other := text("user:10")
	other.Peer = []byte(`{"peer":"user","id":11,"hash":110,"msg":1}`)

	cases := []struct {
		name    string
		out     transport.Outgoing
		want    *tg.MessagesSendMessageRequest
		dialogs int
	}{
		{"text to a person", text("user:10"), plain(ana), 1},
		{"a basic group", text("chat:20"), plain(&tg.InputPeerChat{ChatID: 20}), 1},
		{"a supergroup", text("channel:30"), plain(&tg.InputPeerChannel{ChannelID: 30, AccessHash: 300}), 1},
		{"the chat with oneself", text("user:99"), plain(&tg.InputPeerSelf{}), 1},
		{"a quote", quoted, reply, 1},
		{"a chat known only from a message", unlisted, plain(&tg.InputPeerChannel{ChannelID: 31, AccessHash: 310}), 0},
		{"another chat's peer", other, plain(ana), 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m, f, src := sending(t, nil)
			id, err := m.Send(context.Background(), src, c.out)
			if err != nil || id != "501" {
				t.Fatalf("Send = %q, %v", id, err)
			}
			if len(f.asked) != 1 || !reflect.DeepEqual(f.asked[0], c.want) || f.dialogs != c.dialogs {
				t.Fatalf("asked %v after %d lists", f.asked, f.dialogs)
			}
		})
	}

	t.Run("a chat from a received message is not looked up", func(t *testing.T) {
		m, f, src := sending(t, nil)
		e := entities()
		e.Users[10].AccessHash = 100
		if err := m.receive(context.Background(), src, ownID, nil, e, message(&tg.PeerUser{UserID: 10}, nil, false, "hi")); err != nil {
			t.Fatal(err)
		}
		f.answer = func(int64) tg.UpdatesClass { return &tg.UpdateShortSentMessage{ID: 502} }
		id, err := m.Send(context.Background(), src, text("user:10"))
		if err != nil || id != "502" || f.dialogs != 0 || !reflect.DeepEqual(f.asked[0], plain(ana)) {
			t.Fatalf("Send = %q, %v, %v after %d lists", id, err, f.asked, f.dialogs)
		}
	})

	t.Run("the chat with oneself is known once signed in", func(t *testing.T) {
		m, f, src := sending(t, nil)
		c := m.conns[src]
		m.signedIn(c, ownID, c.files)
		id, err := m.Send(context.Background(), src, text("user:99"))
		if err != nil || id != "501" || f.dialogs != 0 || !reflect.DeepEqual(f.asked[0], plain(&tg.InputPeerSelf{})) {
			t.Fatalf("Send = %q, %v, %v after %d lists", id, err, f.asked, f.dialogs)
		}
	})

	t.Run("an unknown chat", func(t *testing.T) {
		m, f, src := sending(t, nil)
		// The list names user 13 only in short form, which cannot be written to.
		for _, ref := range []string{"user:777", "user:13", "channel:31"} {
			before := f.dialogs
			if _, err := m.Send(context.Background(), src, text(ref)); !errors.Is(err, transport.ErrUnknownChat) || len(f.asked) != 0 || f.dialogs != before+1 {
				t.Fatalf("%s: %v after %d lists", ref, err, f.dialogs-before)
			}
		}
	})

	file := func(f transport.OutFile) transport.Outgoing {
		return transport.Outgoing{ChatRef: "user:10", SendID: "42", File: &f}
	}
	name := func(s string) tg.DocumentAttributeClass { return &tg.DocumentAttributeFilename{FileName: s} }
	doc := func(mime string, attrs ...tg.DocumentAttributeClass) *tg.InputMediaUploadedDocument {
		return &tg.InputMediaUploadedDocument{MimeType: mime, Attributes: attrs}
	}
	pdf := doc("application/pdf", name("bill.pdf"))
	pdf.ForceFile = true
	media := []struct {
		name     string
		file     transport.OutFile
		caption  string
		wantName string
		want     tg.InputMediaClass
	}{
		{"image", transport.OutFile{Kind: transport.KindImage, MIME: "image/png"}, "look", "photo.jpg", &tg.InputMediaUploadedPhoto{}},
		{"video", transport.OutFile{Kind: transport.KindVideo, MIME: "video/webm", Name: "a.webm", Seconds: 12, Width: 3, Height: 4}, "look", "a.webm",
			doc("video/webm", name("a.webm"), &tg.DocumentAttributeVideo{Duration: 12, W: 3, H: 4, SupportsStreaming: true})},
		{"gif", transport.OutFile{Kind: transport.KindGIF}, "look", "animation.mp4",
			doc("video/mp4", name("animation.mp4"), &tg.DocumentAttributeAnimated{}, &tg.DocumentAttributeVideo{Duration: 1})},
		{"audio", transport.OutFile{Kind: transport.KindAudio, MIME: "audio/mpeg", Name: "a.mp3", Seconds: 61}, "look", "a.mp3",
			doc("audio/mpeg", name("a.mp3"), &tg.DocumentAttributeAudio{Duration: 61})},
		{"voice", transport.OutFile{Kind: transport.KindVoice, Seconds: 3}, "", "voice.ogg",
			doc("audio/ogg", name("voice.ogg"), &tg.DocumentAttributeAudio{Voice: true, Duration: 3})},
		{"sticker", transport.OutFile{Kind: transport.KindSticker}, "", "sticker.webp",
			doc("image/webp", name("sticker.webp"), &tg.DocumentAttributeSticker{Alt: "🙂", Stickerset: &tg.InputStickerSetEmpty{}})},
		{"document", transport.OutFile{Kind: transport.KindDocument, MIME: "application/pdf", Name: "bill.pdf"}, "look", "bill.pdf", pdf},
		{"a size the wire cannot take", transport.OutFile{Kind: transport.KindVideo, Seconds: math.NaN(), Width: math.MaxUint32, Height: 1 << 31}, "",
			"video.mp4", doc("video/mp4", name("video.mp4"),
				&tg.DocumentAttributeVideo{Duration: 1, W: math.MaxInt32, H: math.MaxInt32, SupportsStreaming: true})},
		{"a length the wire cannot take", transport.OutFile{Kind: transport.KindAudio, Seconds: math.Inf(1)}, "", "audio.ogg",
			doc("audio/ogg", name("audio.ogg"), &tg.DocumentAttributeAudio{Duration: math.MaxInt32})},
		{"a negative length", transport.OutFile{Kind: transport.KindVoice, Seconds: -5}, "", "voice.ogg",
			doc("audio/ogg", name("voice.ogg"), &tg.DocumentAttributeAudio{Voice: true, Duration: 1})},
	}
	for _, c := range media {
		t.Run(c.name, func(t *testing.T) {
			m, f, src := sending(t, nil)
			c.file.Data = []byte("data")
			out := file(c.file)
			out.Text, out.Quote = c.caption, &transport.Target{MessageID: "7"}
			id, err := m.Send(context.Background(), src, out)
			if err != nil || id != "501" || f.parts != 1 || len(f.asked) != 1 {
				t.Fatalf("Send = %q, %v, %d parts", id, err, f.parts)
			}
			req := f.asked[0].(*tg.MessagesSendMediaRequest)
			if req.Message != c.caption || req.RandomID != 42 || !reflect.DeepEqual(req.Peer, ana) ||
				!reflect.DeepEqual(req.ReplyTo, &tg.InputReplyToMessage{ReplyToMsgID: 7}) {
				t.Fatalf("request %v", req)
			}
			var uploaded tg.InputFileClass
			switch got := req.Media.(type) {
			case *tg.InputMediaUploadedPhoto:
				uploaded, got.File = got.File, nil
			case *tg.InputMediaUploadedDocument:
				uploaded, got.File = got.File, nil
			}
			if f, ok := uploaded.(*tg.InputFile); !ok || f.Name != c.wantName || !reflect.DeepEqual(req.Media, c.want) {
				t.Fatalf("media %v %v", uploaded, req.Media)
			}
		})
	}

	t.Run("the send id", func(t *testing.T) {
		m, _, src := sending(t, nil)
		a, fixed, err := m.NewSendID(src)
		b, _, _ := m.NewSendID(src)
		if n, perr := strconv.ParseInt(a, 10, 64); err != nil || fixed || perr != nil || n <= 0 || a == b {
			t.Fatalf("send ids %q %q %v %v", a, b, fixed, err)
		}
	})

	t.Run("Kinds is what Send accepts", func(t *testing.T) {
		all := []transport.Kind{transport.KindImage, transport.KindVideo, transport.KindGIF, transport.KindAudio, transport.KindVoice,
			transport.KindSticker, transport.KindDocument, transport.KindSoundSticker, "poll"}
		m, f, src := sending(t, nil)
		for _, kind := range all {
			before := len(f.asked)
			_, err := m.Send(context.Background(), src, file(transport.OutFile{Kind: kind, Data: []byte("d"), Audio: []byte("a")}))
			if slices.Contains(m.Kinds(), kind) {
				if err != nil || len(f.asked) != before+1 {
					t.Errorf("%s is listed and was not sent: %v", kind, err)
				}
			} else if !errors.Is(err, transport.ErrUnsupported) || len(f.asked) != before {
				t.Errorf("%s is not listed and gave %v", kind, err)
			}
		}
		captioned := file(transport.OutFile{Kind: transport.KindSticker, Data: []byte("d")})
		captioned.Text = "look"
		before := len(f.asked)
		if _, err := m.Send(context.Background(), src, captioned); !errors.Is(err, transport.ErrUnsupported) || len(f.asked) != before {
			t.Errorf("a sticker with text gave %v", err)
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
	leak := errors.New("dial SECRET: reset")
	cases := []struct {
		name            string
		send, uploadErr error
		want            error // nil: it may have been sent
	}{
		{"the server refuses", tgerr.New(400, "CHAT_WRITE_FORBIDDEN"), nil, transport.ErrRefused},
		{"not allowed", tgerr.New(403, "CHAT_SEND_PLAIN_FORBIDDEN"), nil, transport.ErrRefused},
		{"told to wait", tgerr.New(420, "FLOOD_WAIT_30"), nil, transport.ErrRefused},
		{"not logged in", tgerr.New(401, "SESSION_REVOKED"), nil, transport.ErrNotConnected},
		// The library asks again with the same id, so this answers a message that arrived the first time.
		{"sent the first time", tgerr.New(400, "RANDOM_ID_DUPLICATE"), nil, nil},
		{"the server fails", tgerr.New(500, "INTERNAL"), nil, nil},
		{"the server times out", tgerr.New(-503, "Timeout"), nil, nil},
		{"the deadline passes", fmt.Errorf("invoke: %w", context.DeadlineExceeded), nil, nil},
		{"the connection closes", rpc.ErrEngineClosed, nil, nil},
		{"the connection dies", pool.ErrConnDead, nil, nil},
		{"anything else", leak, nil, nil},
		{"the upload fails", nil, leak, transport.ErrNotSent},
		{"the connection closes during the upload", nil, rpc.ErrEngineClosed, transport.ErrNotSent},
		{"Fidus stops during the upload", nil, context.Canceled, transport.ErrNotSent},
		{"the server fails during the upload", nil, tgerr.New(500, "INTERNAL"), transport.ErrNotSent},
		{"not logged in to upload", nil, tgerr.New(401, "SESSION_REVOKED"), transport.ErrNotConnected},
		{"the upload is refused", nil, tgerr.New(400, "FILE_PARTS_INVALID"), transport.ErrRefused},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m, f, src := sending(t, nil)
			f.err, f.uploadErr = c.send, c.uploadErr
			_, err := m.Send(context.Background(), src, transport.Outgoing{ChatRef: "user:10", SendID: "42",
				File: &transport.OutFile{Kind: transport.KindImage, Data: []byte("d")}})
			switch {
			case c.want == nil && !noneOfOurs(err):
				t.Fatalf("got %v", err)
			case c.want != nil && !errors.Is(err, c.want):
				t.Fatalf("got %v, want %v", err, c.want)
			case strings.Contains(err.Error(), "SECRET") || tgerr.Is(err, "CHAT_WRITE_FORBIDDEN"):
				t.Fatalf("the platform's text leaks: %v", err)
			case c.uploadErr != nil && len(f.asked) != 0:
				t.Fatal("sent without its file")
			}
		})
	}

	out := transport.Outgoing{ChatRef: "user:10", SendID: "42", Text: "hi"}
	// The library asks again on the new connection, and the answer may be to that second copy.
	t.Run("refused after a lost connection", func(t *testing.T) {
		m, f, src := sending(t, nil)
		ctx := context.Background()
		for _, refusal := range []error{tgerr.New(420, "FLOOD_WAIT_30"), tgerr.New(403, "CHAT_WRITE_FORBIDDEN"), tgerr.New(401, "SESSION_REVOKED")} {
			f.err, f.lost = refusal, true
			own := transport.Own{MessageID: "7"}
			_, sent := m.Send(ctx, src, out)
			for name, err := range map[string]error{
				"send": sent, "react": m.React(ctx, src, "user:10", transport.Target{MessageID: "7"}, "👍"),
				"edit": m.Edit(ctx, src, "user:10", own, "x"), "delete": m.Delete(ctx, src, "user:10", own),
			} {
				if !noneOfOurs(err) {
					t.Fatalf("%s after %v: %v", name, refusal, err)
				}
			}
		}
		// A drop before the call says nothing about it.
		f.err, f.lost = tgerr.New(420, "FLOOD_WAIT_30"), false
		if _, err := m.Send(ctx, src, out); !errors.Is(err, transport.ErrRefused) {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("accepted, then the updates fail", func(t *testing.T) {
		m, _, src := sending(t, func(context.Context, tg.UpdatesClass) error { return tgerr.New(400, "SOMETHING") })
		if _, err := m.Send(context.Background(), src, out); !noneOfOurs(err) {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("accepted without an id", func(t *testing.T) {
		m, f, src := sending(t, nil)
		f.answer = func(int64) tg.UpdatesClass { return &tg.Updates{} }
		if id, err := m.Send(context.Background(), src, out); id != "" || !noneOfOurs(err) {
			t.Fatalf("got %q %v", id, err)
		}
	})
	t.Run("stopped before sending", func(t *testing.T) {
		m, f, src := sending(t, nil)
		m.conns[src].learn(map[string]tg.InputPeerClass{"user:10": ana})
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := m.Send(ctx, src, out); !errors.Is(err, transport.ErrNotSent) || len(f.asked) != 0 {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("the chats cannot be listed", func(t *testing.T) {
		m, f, src := sending(t, nil)
		f.listErr = rpc.ErrEngineClosed
		if _, err := m.Send(context.Background(), src, out); !errors.Is(err, transport.ErrNotSent) || len(f.asked) != 0 {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("no connection", func(t *testing.T) {
		m, f, src := sending(t, nil)
		m.conns[src].login = Login{Step: StepCode}
		for _, id := range []int64{src, src + 1} {
			if _, err := m.Send(context.Background(), id, out); !errors.Is(err, transport.ErrNotConnected) || len(f.asked) != 0 {
				t.Fatalf("got %v", err)
			}
		}
	})
}

type resolved struct{ log *[]string }

func (r resolved) Resolve(_ context.Context, _ int64, sendID, messageID string) error {
	*r.log = append(*r.log, "resolve "+sendID+" "+messageID)
	return nil
}

func TestResolveComesFirst(t *testing.T) {
	cases := []struct {
		name   string
		answer func(int64) tg.UpdatesClass
	}{
		{"with a message id", nil},
		{"with the short answer", func(int64) tg.UpdatesClass { return &tg.UpdateShortSentMessage{ID: 501} }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var log []string
			m, f, src := sending(t, func(context.Context, tg.UpdatesClass) error {
				log = append(log, "updates")
				return nil
			})
			m.ResolveTo(resolved{&log})
			f.answer = c.answer
			if _, err := m.Send(context.Background(), src, transport.Outgoing{ChatRef: "user:10", SendID: "42", Text: "hi"}); err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(log, []string{"resolve 42 501", "updates"}) {
				t.Fatalf("order %q", log)
			}
		})
	}

	// A send whose answer was lost is named again by the difference fetched afterwards, which gotd's own updates
	// manager applies here.
	t.Run("in the difference gotd fetches", func(t *testing.T) {
		var log []string
		m, conn, src := managerFor(t)
		enableSource(t, conn, src.ID)
		m.ResolveTo(resolved{&log})
		published := make(chan struct{})
		m.PublishTo(&fakePublisher{during: func(context.Context) {
			log = append(log, "publish")
			close(published)
		}})
		var api *tg.Client
		d, self := m.dispatcher(context.Background(), src.ID, false, &api)
		self.Store(ownID)
		gaps := updates.New(updates.Config{Handler: d})
		ctx, cancel := context.WithCancel(context.Background())
		stopped := make(chan error)
		go func() { stopped <- gaps.Run(ctx, &missed{}, ownID, updates.AuthOptions{}) }()
		select {
		case <-published:
		case err := <-stopped:
			t.Fatalf("updates stopped: %v", err)
		case <-time.After(10 * time.Second):
			t.Fatal("nothing was published")
		}
		cancel()
		<-stopped
		if !slices.Equal(log, []string{"resolve 43 502", "publish"}) {
			t.Fatalf("order %q", log)
		}
	})
}

// missed is Telegram holding one sent message that the answer to its send never told about.
type missed struct{ told bool }

func (*missed) UpdatesGetState(context.Context) (*tg.UpdatesState, error) {
	return &tg.UpdatesState{Pts: 1, Qts: 1, Date: 1, Seq: 1}, nil
}

func (a *missed) UpdatesGetDifference(context.Context, *tg.UpdatesGetDifferenceRequest) (tg.UpdatesDifferenceClass, error) {
	if a.told {
		return &tg.UpdatesDifferenceEmpty{Date: 2, Seq: 2}, nil
	}
	a.told = true
	return &tg.UpdatesDifference{
		NewMessages:  []tg.MessageClass{message(&tg.PeerUser{UserID: 10}, nil, true, "hi")},
		OtherUpdates: []tg.UpdateClass{&tg.UpdateMessageID{ID: 502, RandomID: 43}},
		Users:        []tg.UserClass{entities().Users[10]},
		State:        tg.UpdatesState{Pts: 2, Qts: 1, Date: 2, Seq: 2},
	}, nil
}

func (*missed) UpdatesGetChannelDifference(context.Context, *tg.UpdatesGetChannelDifferenceRequest) (tg.UpdatesChannelDifferenceClass, error) {
	return &tg.UpdatesChannelDifferenceEmpty{Final: true}, nil
}

func TestReactEditDelete(t *testing.T) {
	ctx := context.Background()
	m, f, src := sending(t, nil)
	last := func() bin.Encoder { return f.asked[len(f.asked)-1] }
	target := transport.Target{MessageID: "7", Raw: []byte(`{"peer":"channel","id":31,"hash":310,"msg":7}`)}
	in31 := &tg.InputPeerChannel{ChannelID: 31, AccessHash: 310}
	// Telegram's server decides what is too old, so a file of unknown age is asked for too.
	own := transport.Own{MessageID: "7", HasFile: true}

	if err := m.React(ctx, src, "channel:31", target, "👍"); err != nil {
		t.Fatal(err)
	}
	if want := (&tg.MessagesSendReactionRequest{Peer: in31, MsgID: 7, Reaction: []tg.ReactionClass{&tg.ReactionEmoji{Emoticon: "👍"}}}); !reflect.DeepEqual(last(), want) || f.dialogs != 0 {
		t.Fatalf("react %v", last())
	}
	if err := m.React(ctx, src, "channel:31", target, ""); err != nil {
		t.Fatal(err)
	}
	if want := (&tg.MessagesSendReactionRequest{Peer: in31, MsgID: 7}); !reflect.DeepEqual(last(), want) {
		t.Fatalf("clear %v", last())
	}

	// Telegram changes the caption of a message with a file the same way.
	if err := m.Edit(ctx, src, "user:10", own, "new"); err != nil {
		t.Fatal(err)
	}
	edit := &tg.MessagesEditMessageRequest{Peer: ana, ID: 7, NoWebpage: true}
	edit.SetMessage("new")
	if !reflect.DeepEqual(last(), edit) {
		t.Fatalf("edit %v", last())
	}

	if err := m.Delete(ctx, src, "user:10", own); err != nil {
		t.Fatal(err)
	}
	if want := (&tg.MessagesDeleteMessagesRequest{Revoke: true, ID: []int{7}}); !reflect.DeepEqual(last(), want) {
		t.Fatalf("delete %v", last())
	}
	if err := m.Delete(ctx, src, "channel:30", own); err != nil {
		t.Fatal(err)
	}
	if want := (&tg.ChannelsDeleteMessagesRequest{Channel: &tg.InputChannel{ChannelID: 30, AccessHash: 300}, ID: []int{7}}); !reflect.DeepEqual(last(), want) {
		t.Fatalf("delete in a channel %v", last())
	}

	// The same change asked again, as the library does after losing a connection, is done already.
	f.err = tgerr.New(400, "MESSAGE_NOT_MODIFIED")
	if err := errors.Join(m.Edit(ctx, src, "user:10", own, "new"), m.React(ctx, src, "channel:31", target, "👍")); err != nil {
		t.Fatal(err)
	}
	f.err = tgerr.New(403, "MESSAGE_AUTHOR_REQUIRED")
	for _, err := range []error{m.React(ctx, src, "channel:31", target, "👍"), m.Edit(ctx, src, "user:10", own, "x"), m.Delete(ctx, src, "user:10", own)} {
		if !errors.Is(err, transport.ErrRefused) {
			t.Fatalf("got %v", err)
		}
	}
	before := len(f.asked)
	for _, err := range []error{m.React(ctx, src, "user:10", transport.Target{MessageID: "x"}, "👍"), m.Edit(ctx, src, "user:10", transport.Own{MessageID: "0"}, "x"), m.Delete(ctx, src, "user:10", transport.Own{})} {
		if !errors.Is(err, transport.ErrRefused) || len(f.asked) != before {
			t.Fatalf("a bad id gave %v", err)
		}
	}
	if err := m.Edit(ctx, src, "user:777", own, "x"); !errors.Is(err, transport.ErrUnknownChat) || len(f.asked) != before {
		t.Fatalf("got %v", err)
	}
}
