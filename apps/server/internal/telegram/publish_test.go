package telegram

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/tg"

	"github.com/Gabo-div/n8n-assistant/server/internal/transport"
)

const ownID = 99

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

// fakeTelegram answers a message fetched by id and serves a file's parts.
type fakeTelegram struct {
	message tg.MessageClass
	data    []byte
	endless bool
	parts   int
}

func (f *fakeTelegram) Invoke(_ context.Context, in bin.Encoder, out bin.Decoder) error {
	switch out := out.(type) {
	case *tg.MessagesMessagesBox:
		out.Messages = &tg.MessagesMessages{}
		if f.message != nil {
			out.Messages = &tg.MessagesMessages{Messages: []tg.MessageClass{f.message}}
		}
	case *tg.UploadFileBox:
		f.parts++
		req := in.(*tg.UploadGetFileRequest)
		var part []byte
		if f.endless {
			part = make([]byte, req.Limit)
		} else if req.Offset < int64(len(f.data)) {
			part = f.data[req.Offset:min(req.Offset+int64(req.Limit), int64(len(f.data)))]
		}
		out.File = &tg.UploadFile{Type: &tg.StorageFilePdf{}, Bytes: part}
	default:
		return errors.New("offline")
	}
	return nil
}

func people() tg.Entities {
	e := entities()
	e.Users[10].Phone = "5491100000000"
	e.Users[ownID] = &tg.User{ID: ownID, Self: true, FirstName: "Rita", Phone: "5491199999999"}
	e.Users[12] = &tg.User{ID: 12, Bot: true, FirstName: "Fidus"}
	return e
}

func document(size int64, attrs ...tg.DocumentAttributeClass) *tg.MessageMediaDocument {
	return &tg.MessageMediaDocument{Document: &tg.Document{ID: 2, MimeType: "x/y", Size: size, Attributes: attrs}}
}

func withMedia(m tg.MessageMediaClass) *tg.Message {
	msg := message(&tg.PeerUser{UserID: 10}, nil, false, "")
	msg.SetMedia(m)
	return msg
}

func oneFile(kind transport.Kind, mime, name string, size, id int64) func(*testing.T, transport.Message) {
	return func(t *testing.T, m transport.Message) {
		t.Helper()
		if len(m.Files) != 1 || m.Text != "" {
			t.Fatalf("got %+v", m)
		}
		f := m.Files[0]
		var ref msgRef
		if err := json.Unmarshal(f.Ref, &ref); err != nil || ref != (msgRef{Peer: "user", ID: 10, Msg: 7, File: id}) {
			t.Fatalf("ref %s %v", f.Ref, err)
		}
		if f.Kind != kind || f.MIME != mime || f.Name != name || f.Size != size {
			t.Fatalf("file %+v", f)
		}
	}
}

func forwardedFlag(t *testing.T, m transport.Message) {
	t.Helper()
	if !m.Forwarded {
		t.Fatalf("got %+v", m)
	}
}

func TestPublishDescribesTheMessage(t *testing.T) {
	saved := func() *tg.Message { return message(&tg.PeerUser{UserID: ownID}, nil, false, "!report") }
	forwardedToSelf := saved()
	forwardedToSelf.SetFwdFrom(tg.MessageFwdHeader{})
	forwarded := message(&tg.PeerUser{UserID: 10}, nil, true, "!report")
	forwarded.SetFwdFrom(tg.MessageFwdHeader{})
	viaBot := message(&tg.PeerUser{UserID: 10}, nil, true, "!report")
	viaBot.SetViaBotID(12)
	viaBusiness := message(&tg.PeerUser{UserID: 10}, nil, true, "!report")
	viaBusiness.SetViaBusinessBotID(12)
	edited := message(&tg.PeerUser{UserID: 10}, nil, true, "!report")
	edited.SetEditDate(int(sent.Unix()) + 5)

	fromSelfChat := func(from int64) *tg.Message {
		m := saved()
		m.SetFromID(&tg.PeerUser{UserID: from})
		return m
	}
	guest := func(out bool, peer int64) *tg.Message {
		m := message(&tg.PeerUser{UserID: peer}, nil, out, "!report")
		m.SetGuestchatViaFrom(&tg.PeerUser{UserID: ownID})
		return m
	}
	notTheOwner := func(forwarded bool) func(*testing.T, transport.Message) {
		return func(t *testing.T, m transport.Message) {
			if m.FromOwner || m.Forwarded != forwarded {
				t.Fatalf("got %+v", m)
			}
		}
	}
	replying := func(elsewhere tg.PeerClass) *tg.Message {
		m := message(&tg.PeerUser{UserID: 10}, nil, true, "!save")
		h := &tg.MessageReplyHeader{}
		h.SetReplyToMsgID(5)
		if elsewhere != nil {
			h.SetReplyToPeerID(elsewhere)
		}
		m.SetReplyTo(h)
		return m
	}
	old := func(out bool) *tg.Message {
		m := message(&tg.PeerUser{UserID: 10}, nil, out, "the bill")
		m.ID = 5
		m.SetMedia(document(48210, &tg.DocumentAttributeFilename{FileName: "bill.zip"}))
		return m
	}
	marked := func(mark func(*tg.Message)) *tg.Message {
		m := old(true)
		mark(m)
		return m
	}
	quoted := func(by transport.By) func(*testing.T, transport.Message) {
		return func(t *testing.T, m transport.Message) {
			q := m.Quoted
			if q == nil || q.MessageID != "5" || q.By != by || q.Text != "the bill" || len(q.Files) != 1 {
				t.Fatalf("quoted %+v", q)
			}
			var ref msgRef
			if err := json.Unmarshal(q.Files[0].Ref, &ref); err != nil || ref.Msg != 5 || q.Files[0].Name != "bill.zip" {
				t.Fatalf("quoted file %+v %s", q.Files[0], q.Files[0].Ref)
			}
		}
	}

	cases := []struct {
		name  string
		msg   *tg.Message
		reply tg.MessageClass                     // what a fetch by id answers
		want  func(*testing.T, transport.Message) // nil: not published
	}{
		{"out is the owner", message(&tg.PeerUser{UserID: 10}, nil, true, "!report"), nil, func(t *testing.T, m transport.Message) {
			if !m.FromOwner || m.ChatRef != "user:10" || m.SenderRef != "user:99" || m.ID != "7" || m.Text != "!report" ||
				!m.SentAt.Equal(sent) || m.Forwarded || m.Edited || m.Quoted != nil || len(m.Files) != 0 {
				t.Fatalf("got %+v", m)
			}
		}},
		{"the chat with oneself", saved(), nil, func(t *testing.T, m transport.Message) {
			if !m.FromOwner || m.ChatName != "Saved messages" || m.ChatRef != "user:99" || m.SenderRef != "user:99" || m.Forwarded {
				t.Fatalf("got %+v", m)
			}
		}},
		{"forwarded to oneself", forwardedToSelf, nil, func(t *testing.T, m transport.Message) {
			if m.FromOwner || !m.Forwarded {
				t.Fatalf("got %+v", m)
			}
		}},
		{"a bot in the chat with oneself", fromSelfChat(12), nil, notTheOwner(false)},
		{"oneself named as the sender there", fromSelfChat(ownID), nil, func(t *testing.T, m transport.Message) {
			if !m.FromOwner {
				t.Fatalf("got %+v", m)
			}
		}},
		{"a guest bot in the chat with oneself", guest(false, ownID), nil, notTheOwner(true)},
		{"a guest bot, though out", guest(true, 10), nil, notTheOwner(true)},
		{"forwarded", forwarded, nil, forwardedFlag},
		{"through an inline bot", viaBot, nil, forwardedFlag},
		{"through a business bot", viaBusiness, nil, forwardedFlag},
		{"edited", edited, nil, func(t *testing.T, m transport.Message) {
			if !m.Edited {
				t.Fatalf("got %+v", m)
			}
		}},
		{"someone in a private chat", message(&tg.PeerUser{UserID: 10}, nil, false, "!report"), nil, func(t *testing.T, m transport.Message) {
			if m.FromOwner || m.SenderRef != "user:10" || m.SenderName != "Ana Pérez" || m.SenderPhone != "+5491100000000" || m.SenderUsername != "anap" {
				t.Fatalf("got %+v", m)
			}
		}},
		{"someone in a group", message(&tg.PeerChat{ChatID: 20}, &tg.PeerUser{UserID: 11}, false, "!report"), nil, func(t *testing.T, m transport.Message) {
			if m.FromOwner || m.ChatRef != "chat:20" || m.ChatName != "Family" || m.SenderRef != "user:11" || m.SenderName != "Luis" || m.SenderPhone != "" {
				t.Fatalf("got %+v", m)
			}
		}},
		{"the chat of a bot", message(&tg.PeerUser{UserID: 12}, nil, true, "!report"), nil, nil},
		{"photo", withMedia(&tg.MessageMediaPhoto{Photo: &tg.Photo{ID: 1, Sizes: []tg.PhotoSizeClass{
			&tg.PhotoSize{Type: "x", Size: 90}, &tg.PhotoSizeProgressive{Type: "y", Sizes: []int{10, 200}},
		}}}), nil, oneFile(transport.KindImage, "image/jpeg", "", 200, 1)},
		{"video", withMedia(document(1, &tg.DocumentAttributeVideo{})), nil, oneFile(transport.KindVideo, "x/y", "", 1, 2)},
		{"gif", withMedia(document(2, &tg.DocumentAttributeVideo{}, &tg.DocumentAttributeAnimated{})), nil, oneFile(transport.KindGIF, "x/y", "", 2, 2)},
		{"audio", withMedia(document(3, &tg.DocumentAttributeAudio{})), nil, oneFile(transport.KindAudio, "x/y", "", 3, 2)},
		{"voice", withMedia(document(4, &tg.DocumentAttributeAudio{Voice: true})), nil, oneFile(transport.KindVoice, "x/y", "", 4, 2)},
		{"video sticker", withMedia(document(5, &tg.DocumentAttributeSticker{}, &tg.DocumentAttributeVideo{})), nil, oneFile(transport.KindSticker, "x/y", "", 5, 2)},
		{"document", withMedia(document(6, &tg.DocumentAttributeFilename{FileName: "a.zip"})), nil, oneFile(transport.KindDocument, "x/y", "a.zip", 6, 2)},
		{"quotes the owner", replying(nil), old(true), quoted(transport.ByOwner)},
		{"quotes someone", replying(nil), old(false), quoted(transport.ByOther)},
		{"quotes what the owner forwarded", replying(nil), marked(func(m *tg.Message) { m.SetFwdFrom(tg.MessageFwdHeader{}) }), quoted(transport.ByUnknown)},
		{"quotes what the owner sent through an inline bot", replying(nil), marked(func(m *tg.Message) { m.SetViaBotID(12) }), quoted(transport.ByUnknown)},
		{"quotes what a business bot sent", replying(nil), marked(func(m *tg.Message) { m.SetViaBusinessBotID(12) }), quoted(transport.ByUnknown)},
		{"quotes what a guest bot sent", replying(nil), marked(func(m *tg.Message) { m.SetGuestchatViaFrom(&tg.PeerUser{UserID: ownID}) }), quoted(transport.ByUnknown)},
		{"replies to another chat", replying(&tg.PeerUser{UserID: 11}), old(false), func(t *testing.T, m transport.Message) {
			if m.Quoted != nil {
				t.Fatalf("quoted %+v", m.Quoted)
			}
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m, conn, src := managerFor(t)
			enableSource(t, conn, src.ID)
			pub := &fakePublisher{}
			m.PublishTo(pub)
			var api *tg.Client
			if c.reply != nil {
				api = tg.NewClient(&fakeTelegram{message: c.reply})
			}
			if err := m.receive(context.Background(), src.ID, ownID, api, people(), c.msg); err != nil {
				t.Fatal(err)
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

// Updates can arrive before Telegram has said who the account is. A stored session is the linked account's; a
// sign-in may be for another one.
func TestTheChatWithOneselfBeforeTelegramSaysWhoItIs(t *testing.T) {
	ctx := context.Background()
	m, conn, src := managerFor(t)
	if _, err := m.sources.ConnectIdentity(ctx, src.ID, "99", "@rita", []byte("sealed")); err != nil {
		t.Fatal(err)
	}
	enableSource(t, conn, src.ID)
	pub := &fakePublisher{}
	m.PublishTo(pub)
	saved := &tg.Updates{
		Updates: []tg.UpdateClass{&tg.UpdateNewMessage{Message: message(&tg.PeerUser{UserID: ownID}, nil, false, "!report")}},
		Users:   []tg.UserClass{people().Users[ownID]},
	}
	for _, c := range []struct {
		signIn, owner bool
	}{{false, true}, {true, false}} {
		var api *tg.Client
		d, _ := m.dispatcher(ctx, src.ID, c.signIn, &api)
		pub.got = nil
		if err := d.Handle(ctx, saved); err != nil {
			t.Fatal(err)
		}
		if len(pub.got) != 1 || pub.got[0].FromOwner != c.owner {
			t.Errorf("signing in %v: %+v", c.signIn, pub.got)
		}
	}
}

func TestClaimedCommandsSkipTheInbox(t *testing.T) {
	cases := []struct {
		name            string
		pub             *fakePublisher
		disabled        bool
		buffered, asked int
		downloads       int // parts of the picture
	}{
		{"claimed", &fakePublisher{claim: true}, false, 0, 1, 0},
		{"not claimed", &fakePublisher{}, false, 1, 1, 1},
		{"the publisher fails", &fakePublisher{claim: true, err: errors.New("locked")}, false, 1, 1, 1},
		{"no publisher", nil, false, 1, 0, 1},
		{"disabled source", &fakePublisher{claim: true}, true, 0, 0, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m, conn, src := managerFor(t)
			ctx := context.Background()
			if !c.disabled {
				enableSource(t, conn, src.ID)
			}
			old := message(&tg.PeerUser{UserID: ownID}, nil, false, "the bill")
			old.ID = 5
			remote := &fakeTelegram{message: old, data: []byte("x")}
			if c.pub != nil {
				c.pub.during = func(ctx context.Context) {
					if by, ok := ctx.Deadline(); !ok || time.Until(by) > 5*time.Second {
						t.Errorf("publishing has its own short deadline, got %v", time.Until(by))
					}
					if remote.parts != 0 {
						t.Error("published after the download")
					}
				}
				m.PublishTo(c.pub)
			}
			msg := photoReply()
			msg.PeerID, msg.Message = &tg.PeerUser{UserID: ownID}, "!report"
			if err := m.receive(ctx, src.ID, ownID, tg.NewClient(remote), people(), msg); err != nil {
				t.Fatal(err)
			}
			if remote.parts != c.downloads {
				t.Fatalf("downloaded %d parts", remote.parts)
			}
			var buffered, whole int
			conn.QueryRow(`SELECT COUNT(*), COALESCE(SUM(payload LIKE '%"Saved messages"%' AND payload LIKE '%the bill%'), 0)
				FROM inbox WHERE source_id = ?`, src.ID).Scan(&buffered, &whole)
			if buffered != c.buffered || whole != c.buffered {
				t.Fatalf("buffered %d, with title and quote %d", buffered, whole)
			}
			if c.pub != nil && len(c.pub.got) != c.asked {
				t.Fatalf("published %d times", len(c.pub.got))
			}
			if chats, _ := m.sources.Chats(ctx, src.ID); len(chats) != 1 || chats[0].Name != "Saved messages" || chats[0].LastMessageAt == nil {
				t.Fatalf("chat activity %+v", chats)
			}
		})
	}
}

func TestDownload(t *testing.T) {
	m, _, src := managerFor(t)
	ctx := context.Background()
	ref, _ := json.Marshal(msgRef{Peer: "user", ID: 10, Msg: 7, File: 2})
	file := transport.File{Ref: ref}
	if _, err := m.Download(ctx, src.ID, file, 10); !errors.Is(err, transport.ErrNotConnected) {
		t.Fatalf("unlinked: %v", err)
	}
	remote := &fakeTelegram{}
	c := m.newConn(false)
	c.files = tg.NewClient(remote)
	close(c.done)
	m.conns[src.ID] = c

	cases := []struct {
		name    string
		message tg.MessageClass
		data    []byte
		endless bool
		max     int64
		want    error
		parts   int // at most
	}{
		{"bytes", withMedia(document(5)), []byte("hello"), false, 10, nil, 1},
		{"declared above max", withMedia(document(5)), []byte("hello"), false, 4, transport.ErrTooLarge, 0},
		{"the declared size lied", withMedia(document(1)), nil, true, 1 << 20, transport.ErrTooLarge, 6},
		{"deleted", nil, nil, false, 10, transport.ErrGone, 0},
		{"another file now", withMedia(&tg.MessageMediaDocument{Document: &tg.Document{ID: 3, Size: 5}}), []byte("other"), false, 10, transport.ErrGone, 0},
		{"no file any more", message(&tg.PeerUser{UserID: 10}, nil, false, "x"), nil, false, 10, transport.ErrGone, 0},
		{"another chat's message", func() tg.MessageClass { m := withMedia(document(5)); m.PeerID = &tg.PeerUser{UserID: 11}; return m }(), nil, false, 10, transport.ErrGone, 0},
	}
	for _, c := range cases {
		remote.message, remote.data, remote.endless, remote.parts = c.message, c.data, c.endless, 0
		data, err := m.Download(ctx, src.ID, file, c.max)
		if !errors.Is(err, c.want) || remote.parts > c.parts || (c.want == nil && string(data) != "hello") {
			t.Errorf("%s: %q %v after %d parts", c.name, data, err, remote.parts)
		}
	}
	remote.message, remote.parts = withMedia(document(5)), 0
	for _, bad := range [][]byte{nil, []byte("garbage"), []byte(`{"peer":"nobody","id":10,"msg":7}`)} {
		if _, err := m.Download(ctx, src.ID, transport.File{Ref: bad}, 10); err == nil || remote.parts != 0 {
			t.Errorf("ref %q: %v", bad, err)
		}
	}
}
