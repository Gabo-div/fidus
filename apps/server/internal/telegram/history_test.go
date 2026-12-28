package telegram

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"

	"github.com/Gabo-div/n8n-assistant/server/internal/transport"
)

// fakeHistory is a fakeSend that also holds a page of a chat.
type fakeHistory struct {
	fakeSend
	page tg.MessagesMessagesClass
	err  error
}

func (f *fakeHistory) Invoke(ctx context.Context, in bin.Encoder, out bin.Decoder) error {
	req, ok := in.(*tg.MessagesGetHistoryRequest)
	if !ok {
		return f.fakeSend.Invoke(ctx, in, out)
	}
	f.asked = append(f.asked, req)
	if f.err != nil {
		return f.err
	}
	out.(*tg.MessagesMessagesBox).Messages = f.page
	return nil
}

func TestHistory(t *testing.T) {
	ctx := context.Background()
	m, _, src := managerFor(t)
	if _, err := m.History(ctx, src.ID, "user:10", 30); !errors.Is(err, transport.ErrNotConnected) {
		t.Fatalf("not signed in: %v", err)
	}
	f := &fakeHistory{}
	c := m.newConn(false)
	close(c.done)
	c.files = tg.NewClient(f)
	m.conns[src.ID] = c

	ana10 := &tg.PeerUser{UserID: 10}
	fromAna := message(ana10, nil, false, "the bill")
	fromAna.SetFwdFrom(tg.MessageFwdHeader{})
	fromAna.SetMedia(document(48210, &tg.DocumentAttributeFilename{FileName: "bill.zip"}))
	reply := message(ana10, nil, true, "!save")
	reply.ID = 9
	header := &tg.MessageReplyHeader{}
	header.SetReplyToMsgID(7)
	reply.SetReplyTo(header)
	// Another chat's message must not come with this one's, whatever Telegram answers.
	stray := message(&tg.PeerUser{UserID: 11}, nil, false, "not yours")
	stray.ID = 10
	f.page = &tg.MessagesMessagesSlice{
		Messages: []tg.MessageClass{stray, reply, &tg.MessageService{ID: 8, PeerID: ana10, Action: &tg.MessageActionPinMessage{}}, fromAna},
		Users:    []tg.UserClass{&tg.User{ID: 10, AccessHash: 100, FirstName: "Ana", Username: "anap", Phone: "5491100000000"}},
	}

	got, err := m.History(ctx, src.ID, "user:10", 25)
	if err != nil {
		t.Fatal(err)
	}
	if want := []bin.Encoder{&tg.MessagesGetHistoryRequest{Peer: ana, Limit: 25}}; !reflect.DeepEqual(f.asked, want) {
		t.Fatalf("asked %#v", f.asked)
	}
	if len(got) != 2 || got[0].ID != "7" || got[1].ID != "9" {
		t.Fatalf("got %+v", got)
	}
	old := got[0]
	if old.SourceID != src.ID || old.ChatRef != "user:10" || old.ChatName != "+5491100000000 (Ana)" || old.FromOwner || !old.Forwarded ||
		old.SenderRef != "user:10" || old.SenderName != "Ana" || old.SenderPhone != "+5491100000000" || old.SenderUsername != "anap" ||
		old.Text != "the bill" || !old.SentAt.Equal(sent) || len(old.Files) != 1 || old.Files[0].Name != "bill.zip" || old.Quoted != nil {
		t.Fatalf("from Ana: %+v", old)
	}
	if q := got[1].Quoted; !got[1].FromOwner || got[1].Text != "!save" || q == nil || q.MessageID != "7" || q.By != transport.ByOther ||
		q.Text != "the bill" || len(q.Files) != 1 {
		t.Fatalf("the reply: %+v %+v", got[1], got[1].Quoted)
	}

	if _, err := m.History(ctx, src.ID, "user:77", 30); !errors.Is(err, transport.ErrUnknownChat) {
		t.Errorf("unknown chat: %v", err)
	}
	for _, c := range []struct{ fails, want error }{
		{tgerr.New(401, "AUTH_KEY_UNREGISTERED"), transport.ErrNotConnected},
		{tgerr.New(400, "CHANNEL_PRIVATE"), transport.ErrUnknownChat},
	} {
		f.err = c.fails
		if _, err := m.History(ctx, src.ID, "user:10", 30); !errors.Is(err, c.want) {
			t.Errorf("%v: %v", c.fails, err)
		}
	}
}

// Telegram's own account writes the login codes, so no integration may reach its chat or what comes from it.
func TestServiceChatIsClosed(t *testing.T) {
	const service = 777000
	ctx := context.Background()
	entities := people()
	entities.Users[service] = &tg.User{ID: service, AccessHash: 7, FirstName: "Telegram"}
	from := &tg.PeerUser{UserID: service}
	forwarded := func(header func(*tg.MessageFwdHeader)) *tg.Message {
		m := message(&tg.PeerUser{UserID: 10}, nil, true, "Login code: 12345")
		h := tg.MessageFwdHeader{}
		header(&h)
		m.SetFwdFrom(h)
		return m
	}
	code := forwarded(func(h *tg.MessageFwdHeader) { h.SetFromID(from) })
	reply := message(&tg.PeerUser{UserID: 10}, nil, true, "!save")
	reply.ID = 9
	header := &tg.MessageReplyHeader{}
	header.SetReplyToMsgID(7)
	reply.SetReplyTo(header)

	for name, c := range map[string]struct {
		msg       *tg.Message
		published bool
	}{
		"in its chat":            {message(from, nil, false, "Login code: 12345"), false},
		"written by it":          {message(&tg.PeerChat{ChatID: 20}, from, false, "Login code: 12345"), false},
		"forwarded from it":      {code, false},
		"saved from its chat":    {forwarded(func(h *tg.MessageFwdHeader) { h.SetSavedFromPeer(from) }), false},
		"saved from it":          {forwarded(func(h *tg.MessageFwdHeader) { h.SetSavedFromID(from) }), false},
		"a reply that quotes it": {reply, true},
	} {
		t.Run(name, func(t *testing.T) {
			m, conn, src := managerFor(t)
			enableSource(t, conn, src.ID)
			pub := &fakePublisher{}
			m.PublishTo(pub)
			if err := m.receive(ctx, src.ID, ownID, tg.NewClient(&fakeTelegram{message: code}), entities, c.msg); err != nil {
				t.Fatal(err)
			}
			if c.published != (len(pub.got) == 1) || (c.published && pub.got[0].Quoted != nil) {
				t.Fatalf("published %+v", pub.got)
			}
			// What Fidus itself reads does not change.
			var buffered int
			if err := conn.QueryRow(`SELECT COUNT(*) FROM inbox WHERE source_id = ?`, src.ID).Scan(&buffered); err != nil || buffered != 1 {
				t.Fatalf("buffered %d, %v", buffered, err)
			}
		})
	}

	m, _, src := managerFor(t)
	f := &fakeHistory{page: &tg.MessagesMessages{
		Messages: []tg.MessageClass{reply, code},
		Users:    []tg.UserClass{entities.Users[10], entities.Users[service]},
	}}
	c := m.newConn(false)
	close(c.done)
	c.files = tg.NewClient(f)
	m.conns[src.ID] = c

	// Even with its address at hand, nothing is asked of Telegram about it.
	const chat = "user:777000"
	raw := []byte(`{"peer":"user","id":777000,"hash":7,"msg":1}`)
	own := transport.Own{MessageID: "7"}
	_, historyErr := m.History(ctx, src.ID, chat, 30)
	_, sendErr := m.Send(ctx, src.ID, transport.Outgoing{ChatRef: chat, SendID: "42", Text: "hi", Peer: raw})
	for name, err := range map[string]error{
		"history": historyErr, "send": sendErr,
		"react":  m.React(ctx, src.ID, chat, transport.Target{MessageID: "7", Raw: raw}, "👍"),
		"edit":   m.Edit(ctx, src.ID, chat, own, "x"),
		"delete": m.Delete(ctx, src.ID, chat, own),
	} {
		if !errors.Is(err, transport.ErrUnknownChat) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if len(f.asked) != 0 || f.dialogs != 0 {
		t.Fatalf("asked %#v, listed %d times", f.asked, f.dialogs)
	}

	got, err := m.History(ctx, src.ID, "user:10", 30)
	if err != nil || len(got) != 1 || got[0].ID != "9" || got[0].Quoted != nil {
		t.Fatalf("another chat: %+v, %v", got, err)
	}
}
