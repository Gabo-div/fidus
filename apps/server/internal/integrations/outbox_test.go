package integrations

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
	"github.com/Gabo-div/n8n-assistant/server/internal/transport"
)

// settles is how long a test waits for what is sure to happen, on a slow machine too.
const settles = 30 * time.Second

// fake is a platform that records what it is told to do and answers what the test says.
type fake struct {
	mu    sync.Mutex
	fixed bool // the send id is also the message's id
	n     int
	sent  []transport.Outgoing
	did   []string
	err   error
	block chan struct{} // Send waits for it
	// entered gets every message as Send receives it.
	entered chan transport.Outgoing
	panics  bool          // Send, React, Edit and Delete panic
	during  func()        // runs inside React, Edit and Delete
	owned   transport.Own // what the last Edit or Delete was about
	given   time.Duration // how long the last React, Edit or Delete was given
}

func newFake() *fake { return &fake{fixed: true, entered: make(chan transport.Outgoing, 100)} }

func (f *fake) NewSendID(int64) (string, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.n++
	return fmt.Sprintf("s%d", f.n), f.fixed, nil
}

// arrives is the id the platform gives the message sent as sendID.
func (f *fake) arrives(sendID string) string {
	if f.fixed {
		return sendID
	}
	return "real-" + sendID
}

func (f *fake) Send(ctx context.Context, _ int64, m transport.Outgoing) (string, error) {
	f.mu.Lock()
	f.sent = append(f.sent, m)
	block, panics := f.block, f.panics
	f.mu.Unlock()
	f.entered <- m
	if panics {
		panic("hello " + m.Text)
	}
	if block != nil {
		select {
		case <-block:
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return "", f.err
	}
	return f.arrives(m.SendID), nil
}

func (f *fake) act(format string, args ...any) error {
	f.mu.Lock()
	f.did = append(f.did, fmt.Sprintf(format, args...))
	during, panics := f.during, f.panics
	f.mu.Unlock()
	if panics {
		panic("secret")
	}
	if during != nil {
		during()
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.err
}

func (f *fake) about(m transport.Own) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.owned = m
}

func (f *fake) limit(ctx context.Context) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.given = 0
	if until, ok := ctx.Deadline(); ok {
		f.given = time.Until(until)
	}
}

func (f *fake) React(ctx context.Context, _ int64, chat string, to transport.Target, emoji string) error {
	f.limit(ctx)
	return f.act("react %s %s %q %s", chat, to.MessageID, emoji, to.Raw)
}

func (f *fake) Edit(ctx context.Context, _ int64, chat string, m transport.Own, text string) error {
	f.limit(ctx)
	f.about(m)
	return f.act("edit %s %s %s", chat, m.MessageID, text)
}

func (f *fake) Delete(ctx context.Context, _ int64, chat string, m transport.Own) error {
	f.limit(ctx)
	f.about(m)
	return f.act("delete %s %s", chat, m.MessageID)
}

func (f *fake) Kinds() []transport.Kind {
	return []transport.Kind{transport.KindImage, transport.KindDocument, transport.KindVoice, transport.KindSoundSticker}
}

// Takes is a platform on which a voice note carries no text.
func (f *fake) Takes(kind transport.Kind, text bool) bool {
	return !text || kind != transport.KindVoice
}

// hold makes every Send from now wait until what it returns is called.
func (f *fake) hold() (release func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	block := make(chan struct{})
	f.block = block
	return sync.OnceFunc(func() {
		f.mu.Lock()
		f.block = nil
		f.mu.Unlock()
		close(block)
	})
}

func (f *fake) fail(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.err = err
}

func (f *fake) calls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.sent)
}

func (f *fake) done() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.did)
}

// desk is a queue with an outbox over a fake platform.
type desk struct {
	queue
	out      *Outbox
	platform *fake
	// accounts is the store the outbox listens to.
	accounts *sources.Store
}

func unstarted(t *testing.T) desk {
	t.Helper()
	d := desk{queue: newQueue(t), platform: newFake()}
	d.accounts = sources.NewStore(d.db, d.clock.Now)
	d.exec(t, `UPDATE source_chats SET name = 'Team' WHERE ref = '1'`)
	d.out = d.outbox()
	return d
}

func (d desk) outbox() *Outbox {
	return NewOutbox(d.s, d.gate, d.hub, d.hub.box,
		map[sources.Kind]transport.Sender{sources.KindWhatsApp: d.platform, sources.KindTelegram: d.platform,
			sources.KindTelegramBot: d.platform}, d.accounts, d.clock.Now)
}

// start runs an outbox until the test ends.
func start(t *testing.T, o *Outbox) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	ended := make(chan error, 1)
	go func() { ended <- o.Start(ctx) }()
	select {
	case <-o.Ready():
	case <-time.After(settles):
		t.Fatal("never ready")
	}
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-ended:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(5 * time.Second):
			t.Error("the outbox did not stop")
		}
	})
}

func newDesk(t *testing.T) desk {
	t.Helper()
	d := unstarted(t)
	start(t, d.out)
	return d
}

// program is an integration with a key that may do caps in these chats of the bench's source, without asking first.
func (d desk) program(t *testing.T, name string, chats []string, caps ...Capability) int64 {
	t.Helper()
	id := d.integration(t, name, false, chats, caps...)
	if _, _, err := d.s.IssueKey(context.Background(), id, 0, WithCode); err != nil {
		t.Fatal(err)
	}
	return id
}

// heard publishes a message of someone else in chat "1" and hands it to the integration.
func (d desk) heard(t *testing.T, id int64, message string) Event {
	t.Helper()
	m := d.theirs(message, "hi")
	m.Raw = []byte("raw-" + message)
	d.publish(t, m, false)
	page := d.take(t, id, "")
	i := slices.IndexFunc(page.Events, func(e Event) bool { return e.Message.ID == message })
	if i < 0 {
		t.Fatalf("no event for %s", message)
	}
	return page.Events[i]
}

// chat is what the integration calls the chat.
func (d desk) chat(t *testing.T, id int64, ref string) string {
	t.Helper()
	public, err := d.hub.PublicID(context.Background(), id, RefChat, d.source, ref)
	if err != nil {
		t.Fatal(err)
	}
	return public
}

func (d desk) post(t *testing.T, id int64, in SendInput, wait time.Duration) Sent {
	t.Helper()
	got, err := d.out.Send(context.Background(), id, in, wait)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// sends is the log of what the integrations tried to send, oldest first.
func (d desk) sends(t *testing.T) []Entry {
	t.Helper()
	entries, err := d.s.Log(context.Background(), nil, 200)
	if err != nil {
		t.Fatal(err)
	}
	entries = slices.DeleteFunc(entries, func(e Entry) bool { return e.Action != string(OpSend) })
	slices.SortFunc(entries, func(a, b Entry) int { return int(a.ID - b.ID) })
	return entries
}

func (d desk) results(t *testing.T) []string {
	t.Helper()
	out := []string{}
	for _, e := range d.sends(t) {
		out = append(out, e.Result)
	}
	return out
}

func eventually(t *testing.T, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !ok(); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("it never happened")
		}
	}
}

func refusedFor(err error, want Reason) bool {
	var r RefusedError
	return errors.As(err, &r) && r.Reason == want
}

func TestSend(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	t.Run("a reply", func(t *testing.T) {
		t.Parallel()
		d := newDesk(t)
		id := d.program(t, "Helper", nil, SendReply)
		e := d.heard(t, id, "m1")
		got := d.post(t, id, SendInput{Key: "k1", ReplyTo: e.ID, Quote: true, Text: "on it"}, settles)
		if got.State != StateSent || !strings.HasPrefix(got.ID, "msg_") || got.Reason != "" || !got.At.Equal(d.clock.Now()) {
			t.Fatalf("sent = %+v", got)
		}
		if d.platform.calls() != 1 {
			t.Fatalf("calls = %d", d.platform.calls())
		}
		m := d.platform.sent[0]
		if m.ChatRef != "1" || m.Text != "on it" || m.SendID != "s1" || m.File != nil || string(m.Peer) != "raw-m1" ||
			m.Quote == nil || m.Quote.MessageID != "m1" || m.Quote.FromOwner || string(m.Quote.Raw) != "raw-m1" {
			t.Fatalf("outgoing = %+v", m)
		}
		if log := d.sends(t); len(log) != 1 || log[0].Result != "ok" || log[0].ChatName != "Team" {
			t.Fatalf("log = %+v", log)
		}
		// By the message's id too, without quoting it.
		got = d.post(t, id, SendInput{Key: "k2", ReplyTo: e.MessageID, Chat: d.chat(t, id, "1"), Text: "done"}, settles)
		if got.State != StateSent || d.platform.sent[1].Quote != nil {
			t.Fatalf("sent = %+v, outgoing = %+v", got, d.platform.sent[1])
		}
		var stored int
		if err := d.db.QueryRow(`SELECT COUNT(*) FROM integration_messages WHERE instr(content, 'done') OR instr(fingerprint, 'done')`).
			Scan(&stored); err != nil || stored != 0 {
			t.Fatalf("text stored unsealed: %d, %v", stored, err)
		}
	})

	t.Run("refused", func(t *testing.T) {
		t.Parallel()
		d := newDesk(t)
		id := d.program(t, "Helper", []string{"1"}, SendReply)
		in := SendInput{Key: "k1", Chat: d.chat(t, id, "1"), Text: "hello"}
		if _, err := d.out.Send(ctx, id, in, time.Second); !refusedFor(err, "capability") {
			t.Fatalf("err = %v", err)
		}
		// What would start a conversation waits for the owner.
		d.grantOn(t, id, d.source, true, []string{"1"}, SendStart)
		if got := d.post(t, id, in, time.Second); got.State != StateWaiting {
			t.Fatalf("sent = %+v", got)
		}
		if d.platform.calls() != 0 || !slices.Equal(d.results(t), []string{"refused", "reserved", "asked"}) {
			t.Fatalf("calls = %d, log = %v", d.platform.calls(), d.results(t))
		}
		// A reservation that cannot be withdrawn still ends. A sticker with sound that would wait is withdrawn.
		d.grantOn(t, id, d.source, true, []string{"1"}, SendStart, SendMedia)
		d.clock.Advance(time.Minute)
		picture, err := d.out.Upload(id, "image/webp", "a.webp", []byte("picture"))
		if err != nil {
			t.Fatal(err)
		}
		sound, err := d.out.Upload(id, "audio/ogg", "a.ogg", []byte("sound"))
		if err != nil {
			t.Fatal(err)
		}
		in = SendInput{Key: "k2", Chat: in.Chat, File: picture.ID, Audio: sound.ID, Kind: transport.KindSoundSticker}
		d.exec(t, `CREATE TRIGGER stuck BEFORE UPDATE ON integration_log WHEN NEW.result = 'refused' BEGIN SELECT RAISE(ABORT, 'no'); END`)
		if _, err := d.out.Send(ctx, id, in, time.Second); err == nil {
			t.Fatal("no error")
		}
		d.exec(t, `DROP TRIGGER stuck`)
		if got := d.results(t); got[len(got)-1] != "failed" {
			t.Fatalf("log = %v", got)
		}
		d.grantOn(t, id, d.source, false, []string{"1"}, SendStart, SendMedia)
		// The key was left free.
		if got := d.post(t, id, in, settles); got.State != StateSent || d.platform.calls() != 1 {
			t.Fatalf("sent = %+v", got)
		}
	})

	t.Run("asking first, again and again", func(t *testing.T) {
		t.Parallel()
		d := newDesk(t)
		id := d.program(t, "Helper", nil)
		d.grantOn(t, id, d.source, true, []string{"1"}, SendStart)
		chat := d.chat(t, id, "1")
		ask := func(key string) (Sent, error) {
			return d.out.Send(ctx, id, SendInput{Key: key, Chat: chat, Text: "hello"}, time.Second)
		}
		for n := range 5 {
			if got, err := ask(strconv.Itoa(n)); err != nil || got.State != StateWaiting {
				t.Fatalf("sent = %+v, %v", got, err)
			}
		}
		for n := 5; n < 100; n++ {
			if _, err := ask(strconv.Itoa(n)); !refusedFor(err, "approvals") {
				t.Fatalf("err = %v", err)
			}
		}
		refused := func() (n int) {
			for _, result := range d.results(t) {
				if result == "refused" {
					n++
				}
			}
			return n
		}
		if got := refused(); got != 1 {
			t.Fatalf("log = %v", d.results(t))
		}
		d.clock.Advance(time.Minute)
		if _, err := ask("later"); !refusedFor(err, "approvals") {
			t.Fatalf("err = %v", err)
		}
		if refused() != 2 || d.platform.calls() != 0 {
			t.Fatalf("log = %v", d.results(t))
		}
	})

	t.Run("a chat whose messages were received", func(t *testing.T) {
		t.Parallel()
		d := newDesk(t)
		id := d.program(t, "Helper", nil, SendReply, SendStart)
		d.heard(t, id, "m1")
		d.heard(t, id, "m2")
		// The newest tells the platform how the chat is, such as that its messages disappear.
		d.post(t, id, SendInput{Key: "k1", Chat: d.chat(t, id, "1"), Text: "hello"}, settles)
		d.post(t, id, SendInput{Key: "k2", Chat: d.chat(t, id, "2"), Text: "hello"}, settles)
		if sent := d.platform.sent; string(sent[0].Peer) != "raw-m2" || sent[0].Quote != nil || sent[1].Peer != nil {
			t.Fatalf("outgoing = %+v", sent)
		}
	})

	t.Run("one key", func(t *testing.T) {
		t.Parallel()
		d := newDesk(t)
		id := d.program(t, "Helper", nil, SendStart)
		release := d.platform.hold()
		in := SendInput{Key: "k1", Chat: d.chat(t, id, "1"), Text: "hello"}
		var wg sync.WaitGroup
		got := make([]Sent, 2)
		errs := make([]error, 2)
		for n := range 2 {
			wg.Go(func() { got[n], errs[n] = d.out.Send(ctx, id, in, settles) })
		}
		<-d.platform.entered
		release()
		wg.Wait()
		if errs[0] != nil || errs[1] != nil || got[0] != got[1] || got[0].State != StateSent || d.platform.calls() != 1 {
			t.Fatalf("sent = %+v, errs = %v, calls = %d", got, errs, d.platform.calls())
		}
		in.Text = "other"
		if _, err := d.out.Send(ctx, id, in, time.Second); !errors.Is(err, ErrKeyReused) {
			t.Fatalf("err = %v", err)
		}
		// Another integration's keys are its own.
		other := d.program(t, "Other", nil, SendStart)
		if second := d.post(t, other, SendInput{Key: "k1", Chat: d.chat(t, other, "1"), Text: "hello"}, settles); second.ID == got[0].ID {
			t.Fatal("shared a key")
		}
		if _, err := d.out.Get(ctx, other, got[0].ID); !errors.Is(err, ErrNotFound) {
			t.Fatalf("another's message: %v", err)
		}
	})

	t.Run("bad input", func(t *testing.T) {
		t.Parallel()
		d := newDesk(t)
		id := d.program(t, "Helper", nil, SendReply, SendStart, SendMedia)
		e := d.heard(t, id, "m1")
		chat := d.chat(t, id, "1")
		file, err := d.out.Upload(id, "image/png", "a.png", []byte("png"))
		if err != nil {
			t.Fatal(err)
		}
		for name, in := range map[string]SendInput{
			"no text and no file":    {Key: "k", Chat: chat, Text: "  "},
			"text too long":          {Key: "k", Chat: chat, Text: strings.Repeat("á", 4097)},
			"no key":                 {Chat: chat, Text: "hi"},
			"a key with a space":     {Key: "a b", Chat: chat, Text: "hi"},
			"a key too long":         {Key: strings.Repeat("k", 101), Chat: chat, Text: "hi"},
			"a kind of no platform":  {Key: "k", Chat: chat, File: file.ID, Kind: transport.KindGIF},
			"a file without a kind":  {Key: "k", Chat: chat, File: file.ID},
			"a kind without a file":  {Key: "k", Chat: chat, Text: "hi", Kind: transport.KindImage},
			"a sound without a file": {Key: "k", Chat: chat, Text: "hi", Audio: file.ID},
			"a second file too many": {Key: "k", Chat: chat, File: file.ID, Audio: file.ID, Kind: transport.KindImage},
			"a second file missing":  {Key: "k", Chat: chat, File: file.ID, Kind: transport.KindSoundSticker},
			"nowhere to send":        {Key: "k", Text: "hi"},
			"a quote of nothing":     {Key: "k", Chat: chat, Quote: true, Text: "hi"},
			"not the event's chat":   {Key: "k", Chat: d.chat(t, id, "2"), ReplyTo: e.ID, Text: "hi"},
		} {
			var bad InputError
			if _, err := d.out.Send(ctx, id, in, time.Second); !errors.As(err, &bad) || bad.Msg == "" {
				t.Errorf("%s: err = %v", name, err)
			}
		}
		for name, in := range map[string]SendInput{
			"an unknown chat":  {Key: "k", Chat: "chat_nope", Text: "hi"},
			"an unknown event": {Key: "k", ReplyTo: "evt_nope", Text: "hi"},
			"an unknown file":  {Key: "k", Chat: chat, File: "file_nope", Kind: transport.KindImage},
		} {
			if _, err := d.out.Send(ctx, id, in, time.Second); !errors.Is(err, ErrNotFound) {
				t.Errorf("%s: err = %v", name, err)
			}
		}
		if d.platform.calls() != 0 || len(d.sends(t)) != 0 {
			t.Fatalf("calls = %d, log = %+v", d.platform.calls(), d.sends(t))
		}
		// The longest text there may be, and the file that none of the refused used up.
		got := d.post(t, id, SendInput{Key: "k", Chat: chat, Text: strings.Repeat("á", 4096), File: file.ID,
			Kind: transport.KindImage, Seconds: 2, Width: 3, Height: 4}, settles)
		f := d.platform.sent[0].File
		if got.State != StateSent || f == nil || f.Kind != transport.KindImage || f.MIME != "image/png" || f.Name != "a.png" ||
			string(f.Data) != "png" || f.Seconds != 2 || f.Width != 3 || f.Height != 4 {
			t.Fatalf("sent = %+v, file = %+v", got, f)
		}
	})
}

func TestSendResults(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for _, c := range []struct {
		name   string
		err    error
		state  SendState
		result string
	}{
		{"refused by the platform", transport.ErrRefused, StateFailed, "failed"},
		{"not connected", transport.ErrNotConnected, StateFailed, "failed"},
		{"unknown chat", transport.ErrUnknownChat, StateFailed, "failed"},
		{"unsupported", transport.ErrUnsupported, StateFailed, "failed"},
		{"could not be sent", transport.ErrNotSent, StateFailed, "failed"},
		{"any other error", errors.New("secret of +5491100000000"), StateUnknown, "unknown"},
		{"a timeout", context.DeadlineExceeded, StateUnknown, "unknown"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			d := newDesk(t)
			id := d.program(t, "Helper", nil, SendStart)
			d.platform.fail(c.err)
			in := SendInput{Key: "k1", Chat: d.chat(t, id, "1"), Text: "hello"}
			got := d.post(t, id, in, settles)
			if got.State != c.state || got.Reason == "" || strings.Contains(got.Reason, "secret") {
				t.Fatalf("sent = %+v", got)
			}
			if !slices.Equal(d.results(t), []string{c.result}) {
				t.Fatalf("log = %v", d.results(t))
			}
			if errors.Is(c.err, transport.ErrNotSent) && got.Reason != "it could not be sent" {
				t.Fatalf("reason = %q", got.Reason)
			}
			d.platform.fail(nil)
			if again := d.post(t, id, in, settles); again != got || d.platform.calls() != 1 {
				t.Fatalf("again = %+v, calls = %d", again, d.platform.calls())
			}
		})
	}

	t.Run("a panic", func(t *testing.T) {
		t.Parallel()
		d := newDesk(t)
		id := d.program(t, "Helper", nil, SendStart)
		d.platform.panics = true
		got := d.post(t, id, SendInput{Key: "k1", Chat: d.chat(t, id, "1"), Text: "secret"}, settles)
		if got.State != StateUnknown || strings.Contains(got.Reason, "secret") || !slices.Equal(d.results(t), []string{"unknown"}) {
			t.Fatalf("sent = %+v, log = %v", got, d.results(t))
		}
		// The worker lives on.
		d.platform.panics = false
		if next := d.post(t, id, SendInput{Key: "k2", Chat: d.chat(t, id, "1"), Text: "hello"}, settles); next.State != StateSent {
			t.Fatalf("sent = %+v", next)
		}
	})

	t.Run("a result that cannot be stored at once", func(t *testing.T) {
		t.Parallel()
		d := unstarted(t)
		id := d.program(t, "Helper", nil, SendStart)
		d.exec(t, `CREATE TRIGGER full BEFORE UPDATE ON integration_messages WHEN NEW.state = 'sent' BEGIN SELECT RAISE(ABORT, 'no'); END`)
		// The disk has room again by the second try.
		d.out.retryWait = func() {
			if _, err := d.db.Exec(`DROP TRIGGER IF EXISTS full`); err != nil {
				t.Error(err)
			}
		}
		start(t, d.out)
		got := d.post(t, id, SendInput{Key: "k1", Chat: d.chat(t, id, "1"), Text: "hello"}, settles)
		if got.State != StateSent || !slices.Equal(d.results(t), []string{"ok"}) {
			t.Fatalf("sent = %+v, log = %v", got, d.results(t))
		}
	})

	t.Run("slower than the wait", func(t *testing.T) {
		t.Parallel()
		d := newDesk(t)
		id := d.program(t, "Helper", nil, SendStart)
		release := d.platform.hold()
		got := d.post(t, id, SendInput{Key: "k1", Chat: d.chat(t, id, "1"), Text: "hello"}, 20*time.Millisecond)
		if got.State != StateSending {
			t.Fatalf("sent = %+v", got)
		}
		release()
		eventually(t, func() bool {
			now, err := d.out.Get(ctx, id, got.ID)
			if err != nil {
				t.Fatal(err)
			}
			return now.State == StateSent
		})
	})
}

func TestSendChecksAgain(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	must := func(t *testing.T, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	regrant := func(chat string, caps ...Capability) func(*testing.T, desk, int64) {
		return func(t *testing.T, d desk, id int64) { d.grantOn(t, id, d.source, false, []string{chat}, caps...) }
	}
	for _, c := range []struct {
		name   string
		change func(*testing.T, desk, int64)
	}{
		{"paused", func(t *testing.T, d desk, id int64) { must(t, d.s.Pause(ctx, id, "")) }},
		// What was waiting when it was paused stays dropped.
		{"paused and resumed", func(t *testing.T, d desk, id int64) {
			must(t, d.s.Pause(ctx, id, ""))
			must(t, d.s.Resume(ctx, id))
		}},
		{"all paused", func(t *testing.T, d desk, _ int64) { must(t, d.s.PauseAll(ctx, true)) }},
		{"source off", func(t *testing.T, d desk, _ int64) {
			off := false
			_, err := d.accounts.Update(ctx, d.source, sources.Patch{Enabled: &off})
			must(t, err)
		}},
		{"grant removed", func(t *testing.T, d desk, id int64) { must(t, d.s.RemoveGrant(ctx, id, d.source)) }},
		{"narrowed to another chat", regrant("2", SendStart)},
		{"capability removed", regrant("1")},
		{"asks first since", func(t *testing.T, d desk, id int64) { d.grantOn(t, id, d.source, true, []string{"1"}, SendStart) }},
		{"account switched", func(t *testing.T, d desk, id int64) {
			d.exec(t, `UPDATE sources SET account = '+1000'`)
			_, err := d.accounts.Connect(ctx, d.source, "+2000", nil)
			must(t, err)
			// Granted again on the new account before the message goes out.
			d.exec(t, `INSERT INTO source_chats (source_id, ref, name, kind) VALUES (?, '1', 'Team', 'group')`, d.source)
			d.grantOn(t, id, d.source, false, []string{"1"}, SendStart)
		}},
		{"integration deleted", func(t *testing.T, d desk, id int64) { must(t, errOf(d.s.Delete(ctx, id))) }},
		{"key revoked", func(t *testing.T, d desk, id int64) { must(t, d.s.RevokeKeys(ctx, id)) }},
		// The next one made gets the id of the one deleted, and may send there itself.
		{"another integration under its id", func(t *testing.T, d desk, id int64) {
			must(t, errOf(d.s.Delete(ctx, id)))
			if next := d.program(t, "Next", []string{"1"}, SendStart); next != id {
				t.Fatalf("id = %d, want %d again", next, id)
			}
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			d := newDesk(t)
			id := d.program(t, "Helper", []string{"1"}, SendStart)
			release := d.platform.hold()
			defer release()
			chat := d.chat(t, id, "1")
			d.post(t, id, SendInput{Key: "first", Chat: chat, Text: "one"}, 0)
			<-d.platform.entered
			second := d.post(t, id, SendInput{Key: "second", Chat: chat, Text: "two"}, 0)
			if second.State != StateQueued {
				t.Fatalf("second = %+v", second)
			}
			c.change(t, d, id)
			release()
			eventually(t, func() bool {
				log := d.results(t)
				return len(log) == 2 && !slices.Contains(log, "reserved")
			})
			if got := d.results(t); got[1] != "failed" || d.platform.calls() != 1 {
				t.Fatalf("log = %v, calls = %d", got, d.platform.calls())
			}
			got, err := d.out.Get(ctx, id, second.ID)
			if errors.Is(err, ErrNotFound) {
				return // gone with its integration or with the account
			}
			if err != nil || got.State != StateFailed || got.Reason == "" {
				t.Fatalf("second = %+v, %v", got, err)
			}
		})
	}
}

func TestRestart(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	d := unstarted(t)
	id := d.program(t, "Helper", nil, SendStart)
	chat := d.chat(t, id, "1")
	queued := d.post(t, id, SendInput{Key: "k1", Chat: chat, Text: "one"}, 0)
	sending := d.post(t, id, SendInput{Key: "k2", Chat: chat, Text: "two"}, 0)
	d.exec(t, `UPDATE integration_messages SET state = 'sending', send_id = 's9' WHERE public_id = ?`, sending.ID)
	// Its message was already back when Fidus stopped.
	arrived := d.post(t, id, SendInput{Key: "k3", Chat: chat, Text: "three"}, 0)
	d.exec(t, `UPDATE integration_messages SET state = 'sending', send_id = 's10', message_id = 'real-s10' WHERE public_id = ?`, arrived.ID)
	// Allowed, and the process ended before there was anything to send.
	d.allow(t, d.send(id, "1"))

	// Nothing is ready while what was left cannot be settled.
	d.exec(t, `CREATE TRIGGER stuck BEFORE UPDATE ON integration_log BEGIN SELECT RAISE(ABORT, 'no'); END`)
	broken := d.outbox()
	if err := broken.Start(ctx); err == nil {
		t.Fatal("no error")
	}
	d.exec(t, `DROP TRIGGER stuck`)
	next := d.outbox()
	for _, o := range []*Outbox{broken, next} {
		select {
		case <-o.Ready():
			t.Fatal("ready too soon")
		default:
		}
	}
	start(t, next)
	// Settled by the time it says it is ready, which start waits for.
	if got := d.results(t); !slices.Equal(got, []string{"failed", "unknown", "ok", "unknown"}) {
		t.Fatalf("log = %v", got)
	}
	for public, want := range map[string]SendState{queued.ID: StateFailed, sending.ID: StateUnknown, arrived.ID: StateSent} {
		if got, err := next.Get(ctx, id, public); err != nil || got.State != want || (got.Reason == "") != (want == StateSent) {
			t.Fatalf("%s: %+v, %v", want, got, err)
		}
	}
	got, err := next.Send(ctx, id, SendInput{Key: "k2", Chat: chat, Text: "two"}, time.Second)
	if err != nil || got.State != StateUnknown || d.platform.calls() != 0 {
		t.Fatalf("again = %+v, %v, calls = %d", got, err, d.platform.calls())
	}
}

func TestSettling(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	state := func(t *testing.T, d desk, id int64, sent Sent, want SendState) {
		t.Helper()
		if now, err := d.out.Get(ctx, id, sent.ID); err != nil || now.State != want {
			t.Fatalf("sent = %+v, %v, want %s", now, err, want)
		}
	}
	tidy := func(t *testing.T, d desk) {
		t.Helper()
		if err := d.s.Tidy(ctx); err != nil {
			t.Fatal(err)
		}
	}

	t.Run("a send still running is left alone", func(t *testing.T) {
		t.Parallel()
		d := newDesk(t)
		id := d.program(t, "Helper", nil, SendStart)
		chat := d.chat(t, id, "1")
		release := d.platform.hold()
		defer release()
		first := d.post(t, id, SendInput{Key: "k1", Chat: chat, Text: "one"}, 0)
		<-d.platform.entered
		second := d.post(t, id, SendInput{Key: "k2", Chat: chat, Text: "two"}, 0)
		d.clock.Advance(time.Hour)
		tidy(t, d)
		state(t, d, id, first, StateSending)
		state(t, d, id, second, StateQueued)
		if got := d.results(t); !slices.Equal(got, []string{"reserved", "reserved"}) {
			t.Fatalf("log = %v", got)
		}
	})

	t.Run("settled while its call ran", func(t *testing.T) {
		t.Parallel()
		for _, answer := range []error{nil, transport.ErrRefused} {
			d := newDesk(t)
			id := d.program(t, "Helper", nil, SendStart)
			d.platform.fail(answer)
			release := d.platform.hold()
			got := d.post(t, id, SendInput{Key: "k1", Chat: d.chat(t, id, "1"), Text: "one"}, 0)
			<-d.platform.entered
			d.exec(t, `UPDATE integration_messages SET state = 'unknown'`)
			release()
			eventually(t, func() bool { return d.results(t)[0] != "reserved" })
			state(t, d, id, got, StateUnknown)
			var counted int
			if err := d.db.QueryRow(`SELECT (SELECT COUNT(*) FROM integration_streaks) + (SELECT SUM(failures) FROM integrations)`).
				Scan(&counted); err != nil || counted != 0 || d.results(t)[0] != "unknown" {
				t.Fatalf("%v: counted = %d, log = %v, %v", answer, counted, d.results(t), err)
			}
		}
	})

	t.Run("queued with nothing to send it", func(t *testing.T) {
		t.Parallel()
		d := unstarted(t)
		id := d.program(t, "Helper", nil, SendStart)
		got := d.post(t, id, SendInput{Key: "k1", Chat: d.chat(t, id, "1"), Text: "one"}, 0)
		// As when its result could not be stored: the row is queued and nobody holds its job.
		d.out = d.outbox()
		d.clock.Advance(time.Minute)
		tidy(t, d)
		state(t, d, id, got, StateQueued)
		d.clock.Advance(time.Hour)
		tidy(t, d)
		state(t, d, id, got, StateFailed)
		if log := d.results(t); !slices.Equal(log, []string{"failed"}) {
			t.Fatalf("log = %v", log)
		}
	})
}

func TestReactEditDelete(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	const thumb = "👍"
	d := newDesk(t)
	id := d.program(t, "Helper", nil, SendStart, React, OwnEdit)
	other := d.program(t, "Other", nil, SendStart, OwnEdit)
	e := d.heard(t, id, "m1")
	chat := d.chat(t, id, "1")
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	notFound := func(name string, err error) {
		t.Helper()
		if !errors.Is(err, ErrNotFound) {
			t.Fatalf("%s: err = %v", name, err)
		}
	}
	// ended is the result of the newest entry of the log with that action.
	ended := func(action, result string) {
		t.Helper()
		var got string
		if err := d.db.QueryRow(`SELECT result FROM integration_log WHERE action = ? ORDER BY id DESC LIMIT 1`, action).
			Scan(&got); err != nil || got != result {
			t.Fatalf("%s ended %q, want %q (%v)", action, got, result, err)
		}
	}

	// While the platform is asked, the log does not say yet how it went.
	d.platform.during = func() { ended("react", "reserved") }
	must(d.out.React(ctx, id, e.ID, thumb))
	d.platform.during = nil
	// Less than the server gives an answer, so that the program is told.
	inTime := func(what string) {
		t.Helper()
		if given := d.platform.given; given <= 40*time.Second || given > 45*time.Second {
			t.Fatalf("%s was given %v", what, given)
		}
	}
	inTime("a reaction")
	must(d.out.React(ctx, id, e.MessageID, ""))
	ended("react", "ok")
	began := d.clock.Now()
	sent := d.post(t, id, SendInput{Key: "k1", Chat: chat, Text: "helo"}, settles)
	d.clock.Advance(time.Second)
	d.platform.during = func() { ended("edit_own", "reserved") }
	must(d.out.Edit(ctx, id, sent.ID, "hello"))
	d.platform.during = nil
	if m := d.platform.owned; m.MessageID != "s1" || m.HasFile || !m.SentAt.Equal(began) {
		t.Fatalf("own = %+v, began %v", m, began)
	}
	ended("edit_own", "ok")
	inTime("an edit")
	must(d.out.Delete(ctx, id, sent.ID))
	ended("edit_own", "ok")
	inTime("a deletion")
	want := []string{`react 1 m1 "👍" raw-m1`, `react 1 m1 "" raw-m1`, "edit 1 s1 hello", "delete 1 s1"}
	if got := d.platform.done(); !slices.Equal(got, want) {
		t.Fatalf("did %v", got)
	}

	notFound("react to nothing", d.out.React(ctx, id, "evt_nope", thumb))
	notFound("react to what it sent", d.out.React(ctx, id, sent.ID, thumb))
	notFound("edit another's", d.out.Edit(ctx, other, sent.ID, "x"))
	notFound("delete another's", d.out.Delete(ctx, other, sent.ID))
	notFound("edit an event", d.out.Edit(ctx, id, e.MessageID, "x"))
	d.platform.fail(transport.ErrRefused)
	unsent := d.post(t, id, SendInput{Key: "k2", Chat: chat, Text: "no"}, settles)
	notFound("edit an unsent one", d.out.Edit(ctx, id, unsent.ID, "x"))
	notFound("delete an unsent one", d.out.Delete(ctx, id, unsent.ID))
	var bad InputError
	if err := d.out.Edit(ctx, id, sent.ID, " "); !errors.As(err, &bad) {
		t.Fatalf("edit to nothing: %v", err)
	}
	if err := d.out.Edit(ctx, id, sent.ID, strings.Repeat("a", 4097)); !errors.As(err, &bad) {
		t.Fatalf("edit too long: %v", err)
	}

	// What the platform answers, told apart from what may have happened.
	d.clock.Advance(time.Minute)
	for _, c := range []struct {
		err, want error
		result    string
	}{
		{transport.ErrUnsupported, transport.ErrUnsupported, "failed"},
		{transport.ErrNotConnected, transport.ErrNotConnected, "failed"},
		{transport.ErrUnknownChat, ErrNotFound, "failed"},
		{transport.ErrNotSent, transport.ErrNotSent, "failed"},
		{errors.New("secret"), ErrNoAnswer, "unknown"},
	} {
		d.platform.fail(c.err)
		//nolint:errorlint // exactly this, with nothing of the platform's around it
		if err := d.out.React(ctx, id, e.ID, thumb); err != c.want {
			t.Fatalf("%v: err = %v", c.err, err)
		}
		ended("react", c.result)
	}
	d.platform.fail(nil)
	d.platform.panics = true
	if err := d.out.React(ctx, id, e.ID, thumb); !errors.Is(err, ErrNoAnswer) {
		t.Fatalf("panic: err = %v", err)
	}
	ended("react", "unknown")
	d.platform.panics = false

	// One emoji or none: nothing that is words.
	d.clock.Advance(time.Minute)
	for _, emoji := range []string{"👍🏽", "❤️", "1️⃣", "#️⃣", "👨‍👩‍👧‍👦", "🇻🇪", "🏴\U000E0067\U000E0062\U000E0073\U000E0063\U000E0074\U000E007F", "⚡",
		"👩🏽\u200d❤️\u200d💋\u200d👨🏿", "Ⓜ️", "🅰️", "🅱", "🅾️", "🅿️", "🆎", "🆑", "🆚", "🈚"} {
		if err := d.out.React(ctx, id, e.ID, emoji); err != nil {
			t.Fatalf("%q: %v", emoji, err)
		}
	}
	calls := len(d.platform.done())
	for _, emoji := range []string{"ok", "a", " ", "👍 ", "\n", "1", "#", "*", "12️⃣", "+", "!", "👍👍", "🇻🇪🇻🇪", "👍a", "\u200d", "👍\u200d",
		"\ufe0f", "\xff", strings.Repeat("👨‍", 4) + "👨👨",
		// Letters, alone or joined, and tags that name no flag.
		"Ⓗ", "ⓘ", "⒜", "⠓\u200d⠊", "🈐", "🄰", "🅷", "🆏", "Ⓗ\u200dⒾ", "🇦", "🇦\u200d🇧", "👍\u200d🅷", "👍\U000E0068\U000E0069\U000E007F",
		"🏴\U000E0068\U000E0069", "🏴\U000E007F", "🏴\ufe0f\U000E0068\U000E007F", "🏴\U000E0068\U000E007F\U000E0069\U000E007F",
		strings.Repeat("👩\u200d", 9) + "👩"} {
		var bad InputError
		if err := d.out.React(ctx, id, e.ID, emoji); !errors.As(err, &bad) {
			t.Errorf("%q: err = %v", emoji, err)
		}
	}
	if len(d.platform.done()) != calls {
		t.Fatal("a bad emoji reached the platform")
	}

	// Refused for what it was not granted, and logged.
	if err := d.out.React(ctx, other, d.heard(t, other, "m2").ID, thumb); !refusedFor(err, "capability") {
		t.Fatalf("err = %v", err)
	}
	ended("react", "refused")

	d.clock.Advance(time.Minute)
	must(d.s.SetLimits(ctx, id, Limits{PerMinute: 2, PerDay: 500, PerChatMinute: 10, NewChatsPerHour: 5}, WithCode))
	must(d.out.React(ctx, id, e.ID, thumb))
	must(d.out.Edit(ctx, id, sent.ID, "hey"))
	before := len(d.platform.done())
	for name, err := range map[string]error{
		"react": d.out.React(ctx, id, e.ID, thumb), "edit": d.out.Edit(ctx, id, sent.ID, "hi"), "delete": d.out.Delete(ctx, id, sent.ID),
	} {
		if !refusedFor(err, "rate") {
			t.Fatalf("%s: err = %v", name, err)
		}
	}
	if len(d.platform.done()) != before {
		t.Fatal("a refused one reached the platform")
	}
	d.clock.Advance(time.Minute)
	must(d.out.React(ctx, id, e.ID, thumb))

	// The second look fails: what was allowed still ends.
	d.clock.Advance(time.Minute)
	var manifest string
	if err := d.db.QueryRow(`SELECT manifest FROM integrations WHERE id = ?`, id).Scan(&manifest); err != nil {
		t.Fatal(err)
	}
	d.exec(t, `CREATE TRIGGER broken AFTER INSERT ON integration_log WHEN NEW.action = 'react'
		BEGIN UPDATE integrations SET manifest = 'nonsense' WHERE id = NEW.integration_id; END`)
	if err := d.out.React(ctx, id, e.ID, thumb); err == nil {
		t.Fatal("no error")
	}
	ended("react", "failed")
	d.exec(t, `DROP TRIGGER broken`)
	d.exec(t, `UPDATE integrations SET manifest = ? WHERE id = ?`, manifest, id)

	// Another account on the source: its message of that id may be the owner's own.
	d.exec(t, `UPDATE sources SET account = '+1000'`)
	if _, err := d.accounts.Connect(ctx, d.source, "+2000", nil); err != nil {
		t.Fatal(err)
	}
	notFound("edit after the account switched", d.out.Edit(ctx, id, sent.ID, "x"))
}
