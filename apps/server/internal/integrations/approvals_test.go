package integrations

import (
	"bytes"
	"context"
	"errors"
	"log"
	"log/slog"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
	"github.com/Gabo-div/n8n-assistant/server/internal/transport"
)

// asker is an integration that has to ask before it starts a conversation in these chats.
func (d desk) asker(t *testing.T, name string, chats []string) int64 {
	t.Helper()
	id := d.program(t, name, chats, SendReply)
	d.grantOn(t, id, d.source, true, chats, SendReply, SendStart, SendMedia)
	return id
}

func (d desk) approvals(t *testing.T) []Approval {
	t.Helper()
	list, err := d.out.Approvals(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return list
}

// held asks to start a conversation in chat "1" and returns the message with its request.
func (d desk) held(t *testing.T, id int64, key string) (Sent, int64) {
	t.Helper()
	sent := d.post(t, id, SendInput{Key: key, Chat: d.chat(t, id, "1"), Text: "hello " + key}, settles)
	if sent.State != StateWaiting {
		t.Fatalf("%s = %+v, want it waiting", key, sent)
	}
	list := d.approvals(t)
	return sent, list[len(list)-1].ID
}

func (d desk) state(t *testing.T, id int64, public string) Sent {
	t.Helper()
	got, err := d.out.Get(context.Background(), id, public)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// approve sends a held message and waits until it is done with.
func (d desk) approve(t *testing.T, request int64) {
	t.Helper()
	ok := func() (n int) {
		for _, result := range d.results(t) {
			if result == "ok" {
				n++
			}
		}
		return n
	}
	before := ok()
	if err := d.out.Approve(context.Background(), request); err != nil {
		t.Fatal(err)
	}
	eventually(t, func() bool { return ok() > before })
}

// memory is what the outbox holds of files.
func (d desk) memory() int64 {
	d.out.mu.Lock()
	defer d.out.mu.Unlock()
	return d.out.held
}

func TestHeldSend(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	d := newDesk(t)
	id := d.asker(t, "Helper", nil)
	e := d.heard(t, id, "m1")
	// Too late to be a reply, so answering it starts a conversation.
	d.clock.Advance(11 * time.Minute)
	data := []byte("the report")
	file, err := d.out.Upload(id, "application/pdf", "q3.pdf", data)
	if err != nil {
		t.Fatal(err)
	}
	text := strings.Repeat("á", 4096)
	in := SendInput{Key: "k1", ReplyTo: e.ID, Quote: true, Text: text, File: file.ID, Kind: "document"}
	asked := d.clock.Now()
	got := d.post(t, id, in, time.Hour)
	if got.State != StateWaiting || got.Reason != "" || d.platform.calls() != 0 {
		t.Fatalf("sent = %+v, calls = %d", got, d.platform.calls())
	}
	list := d.approvals(t)
	if len(list) != 1 {
		t.Fatalf("approvals = %+v", list)
	}
	a := list[0]
	if a.Kind != ApprovalSend || a.IntegrationID != id || a.IntegrationName != "Helper" || a.SourceID == nil || *a.SourceID != d.source ||
		a.SourceName != string(sources.KindWhatsApp) || a.ChatName != "Team" || a.Text != text || !reflect.DeepEqual(a.Quoted, &QuotedMessage{By: "other", Text: "hi", Files: []transport.Kind{}}) ||
		!a.AskedAt.Equal(asked) || !a.ExpiresAt.Equal(asked.Add(10*time.Minute)) {
		t.Fatalf("approval = %+v", a)
	}
	want := ApprovalFile{Kind: "document", MIME: "application/pdf", Name: "q3.pdf", Size: int64(len(data))}
	if a.File == nil || *a.File != want {
		t.Fatalf("file = %+v", a.File)
	}
	meta, shown, err := d.out.ApprovalFile(ctx, a.ID)
	if err != nil || meta != want || !bytes.Equal(shown, data) {
		t.Fatalf("file = %+v %q, %v", meta, shown, err)
	}
	// What is handed out cannot change what goes out.
	shown[0] = 'X'
	if again := d.post(t, id, in, settles); again != got {
		t.Fatalf("again = %+v", again)
	}

	if err := d.out.Approve(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	eventually(t, func() bool { return d.state(t, id, got.ID).State == StateSent })
	if after := d.post(t, id, in, settles); after.ID != got.ID || after.State != StateSent || d.platform.calls() != 1 {
		t.Fatalf("after = %+v, calls = %d", after, d.platform.calls())
	}
	m := d.platform.sent[0]
	if m.ChatRef != "1" || m.Text != text || m.Quote == nil || m.Quote.MessageID != "m1" || m.File == nil ||
		m.File.Kind != "document" || m.File.MIME != "application/pdf" || m.File.Name != "q3.pdf" || string(m.File.Data) != "the report" {
		t.Fatalf("outgoing = %+v", m)
	}
	eventually(t, func() bool { return !slices.Contains(d.results(t), "reserved") })
	if got := d.results(t); !slices.Equal(got, []string{"ok", "asked", "approved"}) {
		t.Fatalf("log = %v", got)
	}
	if _, _, err := d.out.ApprovalFile(ctx, a.ID); !errors.Is(err, ErrNotFound) || len(d.approvals(t)) != 0 || d.memory() != 0 {
		t.Fatalf("file = %v, memory = %d", err, d.memory())
	}

	// A reply to a fresh event does not wait.
	fresh := d.heard(t, id, "m2")
	if got := d.post(t, id, SendInput{Key: "k2", ReplyTo: fresh.ID, Text: "on it"}, settles); got.State != StateSent {
		t.Fatalf("reply = %+v", got)
	}
	// A chat Fidus knows no name of is shown by its ref.
	d.post(t, id, SendInput{Key: "k3", Chat: d.chat(t, id, "2"), Text: "hello"}, settles)
	if list := d.approvals(t); len(list) != 1 || list[0].ChatName != "2" || list[0].Quoted != nil || list[0].File != nil {
		t.Fatalf("approvals = %+v", list)
	}
	// A quote of a photo without a caption says nothing and is still a quote.
	photo := d.said("m3", "")
	photo.Files, photo.Raw = []transport.File{{Kind: transport.KindImage}}, []byte("raw-m3")
	d.publish(t, photo, false)
	page := d.take(t, id, "")
	mine := page.Events[slices.IndexFunc(page.Events, func(e Event) bool { return e.Message.ID == "m3" })]
	d.clock.Advance(11 * time.Minute)
	d.post(t, id, SendInput{Key: "k3b", ReplyTo: mine.ID, Quote: true, Text: "this one"}, settles)
	quoted := &QuotedMessage{By: "owner", Files: []transport.Kind{transport.KindImage}}
	if list := d.approvals(t); len(list) != 1 || !reflect.DeepEqual(list[0].Quoted, quoted) {
		t.Fatalf("approvals = %+v", list)
	}
	if _, _, err := d.out.ApprovalFile(ctx, d.approvals(t)[0].ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("no file: %v", err)
	}
	// Without Ask me first nothing waits.
	d.grantOn(t, id, d.source, false, nil, SendReply, SendStart, SendMedia)
	if got := d.post(t, id, SendInput{Key: "k4", Chat: d.chat(t, id, "1"), Text: "hello"}, settles); got.State != StateSent {
		t.Fatalf("without asking = %+v", got)
	}

	// The audio of a sticker with sound cannot be shown to the owner, so one that would wait is refused.
	d.grantOn(t, id, d.source, true, nil, SendReply, SendStart, SendMedia)
	picture, err := d.out.Upload(id, "image/webp", "a.webp", []byte("picture"))
	if err != nil {
		t.Fatal(err)
	}
	sound, err := d.out.Upload(id, "audio/ogg", "a.ogg", []byte("sound"))
	if err != nil {
		t.Fatal(err)
	}
	with := SendInput{Key: "k5", Chat: d.chat(t, id, "1"), File: picture.ID, Audio: sound.ID, Kind: "sound_sticker"}
	if _, err := d.out.Send(ctx, id, with, time.Second); !refusedFor(err, "approval") {
		t.Fatalf("sound sticker: %v", err)
	}
}

func TestHeldSendIsDropped(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	must := func(t *testing.T, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	regrant := func(t *testing.T, d desk, id int64, chat string, caps ...Capability) {
		t.Helper()
		d.grantOn(t, id, d.source, true, []string{chat}, caps...)
	}
	all := []Capability{SendReply, SendStart, SendMedia}
	off := func(t *testing.T, d desk, on bool) {
		t.Helper()
		_, err := d.accounts.Update(ctx, d.source, sources.Patch{Enabled: &on})
		must(t, err)
	}
	refused := func(reason Reason) func(error) bool {
		return func(err error) bool { return refusedFor(err, reason) }
	}
	is := func(want error) func(error) bool { return func(err error) bool { return errors.Is(err, want) } }
	expired := is(ErrExpired)

	for _, c := range []struct {
		name   string
		change func(*testing.T, *desk, int64, int64) // the integration and the request
		answer func(error) bool
		reason string // "" when the message is gone with it
	}{
		{"rejected", func(t *testing.T, d *desk, _, request int64) { must(t, d.out.Reject(ctx, request)) },
			is(ErrDecided), "the owner said no"},
		{"10 minutes pass", func(_ *testing.T, d *desk, _, _ int64) { d.clock.Advance(10 * time.Minute) },
			expired, "the owner did not answer in time"},
		{"tidied after 10 minutes", func(t *testing.T, d *desk, _, _ int64) {
			d.clock.Advance(10 * time.Minute)
			must(t, d.s.Tidy(ctx))
		}, expired, "the owner did not answer in time"},
		{"paused", func(t *testing.T, d *desk, id, _ int64) { must(t, d.s.Pause(ctx, id, "")) }, expired, "it was paused"},
		{"paused and resumed", func(t *testing.T, d *desk, id, _ int64) {
			must(t, d.s.Pause(ctx, id, ""))
			must(t, d.s.Resume(ctx, id))
		}, expired, "it was paused"},
		{"all paused and resumed", func(t *testing.T, d *desk, _, _ int64) {
			must(t, d.s.PauseAll(ctx, true))
			must(t, d.s.PauseAll(ctx, false))
		}, expired, "it was paused"},
		{"narrowed to another chat and back", func(t *testing.T, d *desk, id, _ int64) {
			regrant(t, *d, id, "2", all...)
			regrant(t, *d, id, "1", all...)
		}, expired, "this is no longer allowed"},
		{"a capability taken and given back", func(t *testing.T, d *desk, id, _ int64) {
			regrant(t, *d, id, "1", SendReply, SendStart)
			regrant(t, *d, id, "1", all...)
		}, expired, "this is no longer allowed"},
		{"grant removed", func(t *testing.T, d *desk, id, _ int64) { must(t, d.s.RemoveGrant(ctx, id, d.source)) },
			expired, "this is no longer allowed"},
		{"the manifest stops asking", func(t *testing.T, d *desk, id, _ int64) {
			less := Manifest{Capabilities: []Capability{EventsMessages, SendReply}}
			must(t, d.s.Declare(ctx, id, less))
			must(t, d.s.ApprovePending(ctx, id, less, WithCode))
		}, expired, "this is no longer allowed"},
		{"key revoked and another issued", func(t *testing.T, d *desk, id, _ int64) {
			must(t, d.s.RevokeKeys(ctx, id))
			_, _, err := d.s.IssueKey(ctx, id, 0, WithCode)
			must(t, err)
		}, expired, "this is no longer allowed"},
		{"key replaced at once", func(t *testing.T, d *desk, id, _ int64) {
			_, _, err := d.s.IssueKey(ctx, id, 0, WithCode)
			must(t, err)
		}, expired, "this is no longer allowed"},
		// Changed behind the store, as a new owner account does: what Approve itself looks at.
		{"no key left", func(_ *testing.T, d *desk, _, _ int64) { d.exec(t, `DELETE FROM integration_keys`) },
			refused("capability"), "this is no longer allowed"},
		{"source off and on again", func(t *testing.T, d *desk, _, _ int64) {
			off(t, *d, false)
			off(t, *d, true)
			d.exec(t, `UPDATE sources SET status = 'connected'`)
		}, expired, "the account is off or not connected"},
		{"source disconnected", func(t *testing.T, d *desk, _, _ int64) {
			_, err := d.accounts.Disconnect(ctx, d.source)
			must(t, err)
		}, expired, "the account is off or not connected"},
		{"source in error", func(_ *testing.T, d *desk, _, _ int64) { d.exec(t, `UPDATE sources SET status = 'error'`) },
			refused("source_off"), "the account is off or not connected"},
		{"account switched", func(t *testing.T, d *desk, _, _ int64) {
			d.exec(t, `UPDATE sources SET account = '+1000'`)
			_, err := d.accounts.Connect(ctx, d.source, "+2000", nil)
			must(t, err)
		}, is(ErrNotFound), ""},
		{"integration deleted", func(t *testing.T, d *desk, id, _ int64) { must(t, errOf(d.s.Delete(ctx, id))) }, is(ErrNotFound), ""},
		{"restart", func(t *testing.T, d *desk, _, _ int64) {
			d.out = d.outbox()
			start(t, d.out)
		}, expired, "Fidus stopped before sending it"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			desk := newDesk(t)
			d := &desk
			id := d.asker(t, "Helper", []string{"1"})
			file, err := d.out.Upload(id, "application/pdf", "q3.pdf", []byte("pdf"))
			must(t, err)
			sent := d.post(t, id, SendInput{Key: "k1", Chat: d.chat(t, id, "1"), File: file.ID, Kind: "document"}, settles)
			list := d.approvals(t)
			if sent.State != StateWaiting || len(list) != 1 || d.memory() != 3 {
				t.Fatalf("sent = %+v, approvals = %+v, memory = %d", sent, list, d.memory())
			}
			c.change(t, d, id, list[0].ID)
			if err := d.out.Approve(ctx, list[0].ID); !c.answer(err) {
				t.Fatalf("approve = %v", err)
			}
			if list := d.approvals(t); len(list) != 0 {
				t.Fatalf("still listed: %+v", list)
			}
			if _, _, err := d.out.ApprovalFile(ctx, list[0].ID); !errors.Is(err, ErrNotFound) {
				t.Fatalf("file: %v", err)
			}
			got, err := d.out.Get(ctx, id, sent.ID)
			switch {
			case c.reason == "" && errors.Is(err, ErrNotFound):
			case c.reason == "" && err == nil && got.State == StateFailed:
			case err != nil || got.State != StateFailed || got.Reason != c.reason:
				t.Fatalf("sent = %+v, %v", got, err)
			}
			if log := d.results(t); d.platform.calls() != 0 || slices.Contains(log, "reserved") || slices.Contains(log, "ok") {
				t.Fatalf("calls = %d, log = %v", d.platform.calls(), log)
			}
			if d.memory() != 0 {
				t.Fatalf("memory = %d", d.memory())
			}
		})
	}
}

func TestApproveOnce(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	d := newDesk(t)
	id := d.asker(t, "Helper", nil)

	sent, request := d.held(t, id, "twice")
	errs := make([]error, 2)
	var wg sync.WaitGroup
	for n := range errs {
		wg.Go(func() { errs[n] = d.out.Approve(ctx, request) })
	}
	wg.Wait()
	won, lost := errs[0], errs[1]
	if won != nil {
		won, lost = lost, won
	}
	if won != nil || !errors.Is(lost, ErrDecided) {
		t.Fatalf("errs = %v", errs)
	}
	eventually(t, func() bool { return d.state(t, id, sent.ID).State == StateSent })
	if err := d.out.Reject(ctx, request); !errors.Is(err, ErrDecided) {
		t.Fatalf("reject after approve: %v", err)
	}
	if got := d.state(t, id, sent.ID); got.State != StateSent {
		t.Fatalf("sent = %+v", got)
	}

	sent, request = d.held(t, id, "no")
	if err := d.out.Reject(ctx, request); err != nil {
		t.Fatal(err)
	}
	for name, err := range map[string]error{"approve": d.out.Approve(ctx, request), "reject": d.out.Reject(ctx, request)} {
		if !errors.Is(err, ErrDecided) {
			t.Fatalf("%s after reject: %v", name, err)
		}
	}
	if got := d.state(t, id, sent.ID); got.State != StateFailed || d.platform.calls() != 1 {
		t.Fatalf("sent = %+v, calls = %d", got, d.platform.calls())
	}
	for name, err := range map[string]error{"approve": d.out.Approve(ctx, 999), "reject": d.out.Reject(ctx, 999)} {
		if !errors.Is(err, ErrNotFound) {
			t.Fatalf("%s an unknown one: %v", name, err)
		}
	}
	// A request that is gone never gives its number to the next one.
	d.exec(t, `DELETE FROM integration_approvals`)
	if _, next := d.held(t, id, "next"); next <= request {
		t.Fatalf("id %d given again after %d", next, request)
	}
}

func TestHeldSendsAreLimited(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	perMinute := func(t *testing.T, d desk, id int64, n int) {
		t.Helper()
		if err := d.s.SetLimits(ctx, id, Limits{PerMinute: n, PerDay: 500, PerChatMinute: 30, NewChatsPerHour: 5}, WithCode); err != nil {
			t.Fatal(err)
		}
	}
	try := func(t *testing.T, d desk, id int64, key string) error {
		t.Helper()
		_, err := d.out.Send(ctx, id, SendInput{Key: key, Chat: d.chat(t, id, "1"), Text: "hello"}, time.Second)
		return err
	}

	t.Run("room is taken when asked", func(t *testing.T) {
		t.Parallel()
		d := newDesk(t)
		id := d.asker(t, "Helper", nil)
		perMinute(t, d, id, 3)
		_, one := d.held(t, id, "one")
		_, two := d.held(t, id, "two")
		d.approve(t, one)
		d.approve(t, two)
		if err := try(t, d, id, "three"); err != nil {
			t.Fatalf("third: %v", err)
		}
		if err := try(t, d, id, "four"); !refusedFor(err, "rate") {
			t.Fatalf("fourth: %v", err)
		}
	})

	t.Run("five waiting", func(t *testing.T) {
		t.Parallel()
		d := newDesk(t)
		id := d.asker(t, "Helper", nil)
		perMinute(t, d, id, 6)
		for n := range 4 {
			d.held(t, id, strconv.Itoa(n))
		}
		if _, err := d.out.Confirm(ctx, id, "restart the server"); err != nil {
			t.Fatal(err)
		}
		if err := try(t, d, id, "six"); !refusedFor(err, "approvals") {
			t.Fatalf("sixth: %v", err)
		}
		if _, err := d.out.Confirm(ctx, id, "and again"); !refusedFor(err, "approvals") {
			t.Fatalf("sixth confirmation: %v", err)
		}
		if got := len(d.approvals(t)); got != 5 {
			t.Fatalf("waiting = %d", got)
		}
		// The refused ones took no room, and another integration has its own.
		other := d.asker(t, "Other", nil)
		d.held(t, other, "mine")
		d.approve(t, d.approvals(t)[0].ID)
		if err := try(t, d, id, "six"); err != nil {
			t.Fatalf("after one was decided: %v", err)
		}
		// What expired no longer counts.
		d.clock.Advance(10 * time.Minute)
		d.held(t, id, "later")
	})

	t.Run("three refusals in a row", func(t *testing.T) {
		t.Parallel()
		d := newDesk(t)
		id := d.asker(t, "Helper", nil)
		n := 0
		ask := func() int64 {
			t.Helper()
			n++
			d.clock.Advance(time.Minute + time.Second)
			_, request := d.held(t, id, strconv.Itoa(n))
			return request
		}
		reject := func(request int64) {
			t.Helper()
			if err := d.out.Reject(ctx, request); err != nil {
				t.Fatal(err)
			}
		}
		running := func(when string) {
			t.Helper()
			if i := get(t, d.s, id); i.Paused {
				t.Fatalf("%s: paused, %s", when, i.PauseReason)
			}
		}
		reject(ask())
		reject(ask())
		d.approve(t, ask())
		reject(ask())
		reject(ask())
		running("after an approval")
		ask()
		d.clock.Advance(10 * time.Minute)
		if err := d.s.Tidy(ctx); err != nil {
			t.Fatal(err)
		}
		running("after an expiry")
		last, waiting := ask(), ask()
		reject(last)
		if i := get(t, d.s, id); !i.Paused || i.PauseReason != "you refused three requests in a row" {
			t.Fatalf("integration = %+v", i)
		}
		if err := d.out.Approve(ctx, waiting); !errors.Is(err, ErrExpired) {
			t.Fatalf("what else waited: %v", err)
		}
		if err := d.s.Resume(ctx, id); err != nil {
			t.Fatal(err)
		}
		reject(ask())
		reject(ask())
		running("after resuming")
	})
}

func TestDecisionsAreLogged(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	d := newDesk(t)
	id := d.asker(t, "Helper", nil)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	confirm := func() int64 {
		t.Helper()
		_, err := d.out.Confirm(ctx, id, "secret plan")
		must(err)
		list := d.approvals(t)
		return list[len(list)-1].ID
	}
	send := func(key string) int64 {
		t.Helper()
		_, request := d.held(t, id, key)
		return request
	}
	yes, no := send("secret-yes"), send("secret-no")
	send("secret-late")
	d.approve(t, yes)
	must(d.out.Reject(ctx, no))
	yes, no = confirm(), confirm()
	confirm()
	must(d.out.Approve(ctx, yes))
	must(d.out.Reject(ctx, no))
	d.clock.Advance(10 * time.Minute)
	must(d.s.Tidy(ctx))

	eventually(t, func() bool { return !slices.Contains(d.results(t), "reserved") })
	entries, err := d.s.Log(ctx, &id, 200)
	must(err)
	got := map[string]int{}
	for _, e := range entries {
		if e.Action != "send" && e.Action != "confirmation" {
			continue
		}
		got[e.Action+" "+e.Result]++
		if e.IntegrationName != "Helper" || (e.Action == "send" && (e.ChatRef != "1" || e.ChatName != "Team")) {
			t.Errorf("entry = %+v", e)
		}
	}
	want := map[string]int{
		"send asked": 3, "send approved": 1, "send ok": 1, "send rejected": 1, "send expired": 1,
		// The one approved and never collected expires with the one never decided.
		"confirmation asked": 3, "confirmation approved": 1, "confirmation rejected": 1, "confirmation expired": 2,
	}
	for key, n := range want {
		if got[key] != n {
			t.Errorf("%s = %d, want %d (log %v)", key, got[key], n, got)
		}
	}
	if len(got) != len(want) {
		t.Errorf("log = %v", got)
	}
	// Neither the log nor what waits keeps the words in the clear.
	for _, value := range everything(t, d.db) {
		if strings.Contains(value, "hello secret") || strings.Contains(value, "secret plan") {
			t.Errorf("stored in the clear: %q", value)
		}
	}
}

// Nobody reads words the owner never saw: with Ask me first on, what was approved cannot be changed, and what was
// not can only for a while.
func TestApprovedWordsStay(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	d := newDesk(t)
	id := d.program(t, "Helper", nil)
	caps := []Capability{SendReply, SendStart, OwnEdit}
	d.grantOn(t, id, d.source, true, nil, caps...)

	sent, request := d.held(t, id, "asked")
	d.approve(t, request)
	e := d.heard(t, id, "m1")
	reply := d.post(t, id, SendInput{Key: "reply", ReplyTo: e.ID, Text: "on it"}, settles)
	if reply.State != StateSent {
		t.Fatalf("reply = %+v", reply)
	}
	edit := func(m Sent) error {
		return d.out.Edit(ctx, id, m.ID, "other words")
	}
	refused := func(when string, m Sent) {
		t.Helper()
		if err := edit(m); !refusedFor(err, "approval") {
			t.Fatalf("%s: %v", when, err)
		}
	}
	allowed := func(when string, m Sent) {
		t.Helper()
		if err := edit(m); err != nil {
			t.Fatalf("%s: %v", when, err)
		}
	}
	refused("an approved message", sent)
	d.clock.Advance(10 * time.Minute)
	allowed("a reply just sent", reply)
	d.clock.Advance(time.Second)
	refused("a reply sent a while ago", reply)
	if got := d.platform.done(); len(got) != 1 {
		t.Fatalf("the platform was told %v", got)
	}

	// The requests are forgotten after a day, and the message stays the owner's approved one.
	d.clock.Advance(25 * time.Hour)
	if err := d.s.Tidy(ctx); err != nil {
		t.Fatal(err)
	}
	refused("a day later", sent)

	// Only the owner lifts it, by no longer asking to be asked.
	d.grantOn(t, id, d.source, false, nil, caps...)
	allowed("not asking, the approved one", sent)
	allowed("not asking, the reply", reply)
	d.grantOn(t, id, d.source, true, nil, caps...)
	for _, m := range []Sent{sent, reply} {
		if err := d.out.Delete(ctx, id, m.ID); err != nil {
			t.Fatalf("deleting stays: %v", err)
		}
	}
}

// What the owner approved and has not left yet goes with the permission, and everything goes in the transaction
// that takes it away: the outbox is not told.
func TestTheChangeItselfVoidsWhatWaits(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	must := func(t *testing.T, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	all := []Capability{SendReply, SendStart, SendMedia}
	// The messages are one at the platform, one approved and queued behind it and one waiting; the confirmations
	// are one waiting and one approved and not collected.
	gone := []string{"sending", "failed", "failed"}
	dropped := func(why string) []string {
		return []string{"confirmation " + why, "confirmation " + why, "send " + why}
	}
	for _, c := range []struct {
		name     string
		change   func(*testing.T, desk, int64)
		messages []string
		open     int // confirmations
		ends     []string
	}{
		{"paused", func(t *testing.T, d desk, id int64) { must(t, d.s.Pause(ctx, id, "")) }, gone, 0, dropped("paused")},
		{"all paused", func(t *testing.T, d desk, _ int64) { must(t, d.s.PauseAll(ctx, true)) }, gone, 0, dropped("paused")},
		{"narrowed", func(t *testing.T, d desk, id int64) {
			d.grantOn(t, id, d.source, true, []string{"2"}, all...)
		}, gone, 0, dropped("capability")},
		{"grant removed", func(t *testing.T, d desk, id int64) { must(t, d.s.RemoveGrant(ctx, id, d.source)) },
			gone, 0, dropped("capability")},
		{"keys revoked", func(t *testing.T, d desk, id int64) { must(t, d.s.RevokeKeys(ctx, id)) }, gone, 0, dropped("capability")},
		{"key replaced at once", func(t *testing.T, d desk, id int64) {
			_, _, err := d.s.IssueKey(ctx, id, 0, WithCode)
			must(t, err)
		}, gone, 0, dropped("capability")},
		{"the manifest stops asking", func(t *testing.T, d desk, id int64) {
			less := Manifest{Capabilities: []Capability{EventsMessages, SendReply}}
			must(t, d.s.Declare(ctx, id, less))
			must(t, d.s.ApprovePending(ctx, id, less, WithCode))
		}, gone, 0, dropped("capability")},
		{"deleted", func(t *testing.T, d desk, id int64) { must(t, errOf(d.s.Delete(ctx, id))) }, gone, 0, dropped("capability")},
		// A source that stops is no change of what the integration may do, so what was approved keeps its turn.
		{"source off", func(t *testing.T, d desk, _ int64) {
			off := false
			_, err := d.accounts.Update(ctx, d.source, sources.Patch{Enabled: &off})
			must(t, err)
		}, []string{"sending", "queued", "failed"}, 2, []string{"send source_off"}},
		{"source disconnected", func(t *testing.T, d desk, _ int64) {
			_, err := d.accounts.Disconnect(ctx, d.source)
			must(t, err)
		}, []string{"sending", "queued", "failed"}, 2, []string{"send source_off"}},
		// What was sent from the old account is gone with it.
		{"account switched", func(t *testing.T, d desk, _ int64) {
			d.exec(t, `UPDATE sources SET account = '+1000'`)
			_, err := d.accounts.Connect(ctx, d.source, "+2000", nil)
			must(t, err)
		}, nil, 0, dropped("capability")},
		{"source deleted", func(t *testing.T, d desk, _ int64) {
			must(t, d.accounts.Delete(ctx, d.source))
		}, nil, 0, dropped("capability")},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			d := newDesk(t)
			d.s.onStop, d.s.onNarrow = nil, nil
			// The change goes through a store the outbox does not listen to.
			d.accounts = sources.NewStore(d.db, d.clock.Now)
			id := d.asker(t, "Helper", []string{"1"})
			release := d.platform.hold()
			defer release()
			_, first := d.held(t, id, "going")
			must(t, d.out.Approve(ctx, first))
			<-d.platform.entered
			_, second := d.held(t, id, "queued")
			must(t, d.out.Approve(ctx, second))
			d.held(t, id, "waiting")
			d.confirm(t, id, "one thing")
			_, other := d.confirm(t, id, "another")
			must(t, d.out.Approve(ctx, other))

			c.change(t, d, id)

			// Read behind the outbox, which looks again and settles things whenever it is asked.
			read := func(query string) (out []string) {
				t.Helper()
				rows, err := d.db.Query(query)
				must(t, err)
				defer rows.Close()
				for rows.Next() {
					var v string
					must(t, rows.Scan(&v))
					out = append(out, v)
				}
				must(t, rows.Err())
				return out
			}
			if got := read(`SELECT state FROM integration_messages ORDER BY id`); !slices.Equal(got, c.messages) {
				t.Errorf("messages = %v", got)
			}
			open := read(`SELECT kind FROM integration_approvals
				WHERE state = 'waiting' OR (state = 'approved' AND kind = 'confirmation')`)
			if len(open) != c.open {
				t.Errorf("open = %v", open)
			}
			// The mark of a send that started a chat stays beside why it ended.
			ends := read(`SELECT action || ' ' || replace(reason, 'first ', '') FROM integration_log
				WHERE result = 'expired' ORDER BY 1`)
			if !slices.Equal(ends, c.ends) {
				t.Errorf("ends = %v", ends)
			}
		})
	}
}

func TestADroppedSendStillStartedItsChat(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	d := newDesk(t)
	id := d.asker(t, "Helper", nil)
	if err := d.s.SetLimits(ctx, id, Limits{PerMinute: 10, PerDay: 500, PerChatMinute: 10, NewChatsPerHour: 1}, WithCode); err != nil {
		t.Fatal(err)
	}
	d.held(t, id, "one")
	if err := d.s.Pause(ctx, id, ""); err != nil {
		t.Fatal(err)
	}
	if err := d.s.Resume(ctx, id); err != nil {
		t.Fatal(err)
	}
	in := SendInput{Key: "two", Chat: d.chat(t, id, "2"), Text: "hello"}
	if _, err := d.out.Send(ctx, id, in, time.Second); !refusedFor(err, "new_chats") {
		t.Fatalf("another new chat: %v", err)
	}
}

func TestRefusalsPauseWithTheThird(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	d := newDesk(t)
	id := d.asker(t, "Helper", nil)
	for _, key := range []string{"one", "two"} {
		_, request := d.held(t, id, key)
		if err := d.out.Reject(ctx, request); err != nil {
			t.Fatal(err)
		}
	}
	sent, request := d.held(t, id, "three")
	// A pause that cannot be stored takes the refusal with it: there is no state with three and no pause.
	d.exec(t, `CREATE TRIGGER stuck BEFORE UPDATE OF paused ON integrations BEGIN SELECT RAISE(ABORT, 'no'); END`)
	if err := d.out.Reject(ctx, request); err == nil {
		t.Fatal("no error")
	}
	if got, waiting := d.state(t, id, sent.ID), d.approvals(t); got.State != StateWaiting || len(waiting) != 1 {
		t.Fatalf("sent = %+v, waiting = %+v", got, waiting)
	}
	d.exec(t, `DROP TRIGGER stuck`)
	if err := d.out.Reject(ctx, request); err != nil {
		t.Fatal(err)
	}
	if i := get(t, d.s, id); !i.Paused || i.PauseReason != "you refused three requests in a row" {
		t.Fatalf("integration = %+v", i)
	}
}

// A source that stops is not a change of the integration's, and what waits on it goes at once all the same.
func TestSourceChangesEmptyWhatWaits(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for _, c := range []struct {
		name      string
		change    func(desk, *sources.Store) error
		confirmed bool // the confirmations end too
	}{
		{"off", func(d desk, s *sources.Store) error {
			off := false
			_, err := s.Update(ctx, d.source, sources.Patch{Enabled: &off})
			return err
		}, false},
		{"disconnected", func(d desk, s *sources.Store) error {
			_, err := s.Disconnect(ctx, d.source)
			return err
		}, false},
		{"switched", func(d desk, s *sources.Store) error {
			_, err := s.Connect(ctx, d.source, "+2000", nil)
			return err
		}, true},
		{"deleted", func(d desk, s *sources.Store) error { return s.Delete(ctx, d.source) }, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			d := newDesk(t)
			d.exec(t, `UPDATE sources SET account = '+1000'`)
			id := d.asker(t, "Helper", nil)
			file, err := d.out.Upload(id, "application/pdf", "q3.pdf", []byte("pdf"))
			if err != nil {
				t.Fatal(err)
			}
			d.post(t, id, SendInput{Key: "k1", Chat: d.chat(t, id, "1"), File: file.ID, Kind: "document"}, settles)
			asked, _ := d.confirm(t, id, "restart the server")
			answers := make(chan Confirmation, 1)
			// Only where the change ends it: elsewhere the wait would outlive the test.
			if c.confirmed {
				go func() {
					got, err := d.out.Confirmation(ctx, id, asked.ID, settles, nil)
					if err != nil {
						t.Error(err)
					}
					answers <- got
				}()
			}
			time.Sleep(20 * time.Millisecond)
			if err := c.change(d, d.accounts); err != nil {
				t.Fatal(err)
			}
			if d.memory() != 0 {
				t.Fatalf("memory = %d", d.memory())
			}
			if c.confirmed {
				select {
				case got := <-answers:
					if got.State != ConfirmationExpired {
						t.Fatalf("got = %+v", got)
					}
				case <-time.After(5 * time.Second):
					t.Fatal("still waiting")
				}
			}
		})
	}
}

func TestExpiryWakesWhoWaits(t *testing.T) {
	t.Parallel()
	d := unstarted(t)
	d.out.tick = 10 * time.Millisecond
	// The desk's clock cannot be moved while the outbox reads it.
	var later atomic.Int64
	d.out.now = func() time.Time { return d.clock.Now().Add(time.Duration(later.Load())) }
	start(t, d.out)
	id := d.asker(t, "Helper", nil)
	asked, _ := d.confirm(t, id, "restart the server")
	answers := make(chan Confirmation, 1)
	go func() {
		got, err := d.out.Confirmation(context.Background(), id, asked.ID, settles, nil)
		if err != nil {
			t.Error(err)
		}
		answers <- got
	}()
	time.Sleep(20 * time.Millisecond)
	later.Store(int64(10 * time.Minute))
	select {
	case got := <-answers:
		if got.State != ConfirmationExpired {
			t.Fatalf("got = %+v", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("still waiting")
	}
}

// An outbox that stops takes only its own hook with it.
func TestAStoppedOutboxLeavesTheNewerOnesHook(t *testing.T) {
	t.Parallel()
	d := unstarted(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	first := d.out
	ctx, cancel := context.WithCancel(context.Background())
	ended := make(chan error, 1)
	go func() { ended <- first.Start(ctx) }()
	<-first.Ready()
	d.out = d.outbox()
	start(t, d.out)
	cancel()
	must(<-ended)

	id := d.asker(t, "Helper", nil)
	file, err := d.out.Upload(id, "application/pdf", "q3.pdf", []byte("pdf"))
	must(err)
	d.post(t, id, SendInput{Key: "k", Chat: d.chat(t, id, "1"), File: file.ID, Kind: "document"}, settles)
	off := false
	_, err = d.accounts.Update(context.Background(), d.source, sources.Patch{Enabled: &off})
	must(err)
	if d.memory() != 0 {
		t.Fatalf("the newer outbox was not told: %d bytes held", d.memory())
	}
}

func TestWhatTheOwnerCannotSee(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	d := newDesk(t)
	id := d.asker(t, "Helper", nil)
	d.grantOn(t, id, d.source, true, nil, SendReply, SendStart, SendMedia, OwnEdit)
	chat := d.chat(t, id, "1")
	e := d.heard(t, id, "m1")
	refused := func(what string, err error, bad string) {
		t.Helper()
		var in InputError
		if !errors.As(err, &in) || !strings.Contains(in.Msg, bad) {
			t.Errorf("%s: %v, want it to name %s", what, err, bad)
		}
	}
	_, err := d.out.Send(ctx, id, SendInput{Key: "k", Chat: chat, Text: "pay \u202eeno"}, 0)
	refused("a text", err, "U+202E")
	file, err := d.out.Upload(id, "application/pdf", "q3.pdf", []byte("pdf"))
	if err != nil {
		t.Fatal(err)
	}
	_, err = d.out.Send(ctx, id, SendInput{Key: "c", Chat: chat, File: file.ID, Kind: "document", Text: "see \u3164"}, 0)
	refused("a caption", err, "U+3164")
	// Nothing was taken: the key and the room are still there.
	if list := d.approvals(t); len(list) != 0 {
		t.Fatalf("waiting: %+v", list)
	}
	d.held(t, id, "k")

	// A reply does not wait, so it goes as written. Changing it while Ask me first is on is another matter.
	reply := d.post(t, id, SendInput{Key: "r", ReplyTo: e.ID, Text: "as \u202ewritten"}, settles)
	if reply.State != StateSent {
		t.Fatalf("reply = %+v", reply)
	}
	refused("an edit", d.out.Edit(ctx, id, reply.ID, "hidden \U000E0041"), "U+E0041")
	_, err = d.out.Confirm(ctx, id, "delete \ufe0f\ufe0f\ufe0f")
	if err == nil {
		t.Error("a description with a run of selectors was taken")
	}
}

// What the platform could never deliver is refused when it is asked, not after the owner said yes.
func TestHeldSendThatCouldNeverGo(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	d := newDesk(t)
	id := d.asker(t, "Helper", nil)
	chat := d.chat(t, id, "1")
	file, err := d.out.Upload(id, "audio/ogg", "a.ogg", []byte("sound"))
	if err != nil {
		t.Fatal(err)
	}
	in := SendInput{Key: "k", Chat: chat, File: file.ID, Kind: "voice", Text: "listen"}
	if _, err := d.out.Send(ctx, id, in, 0); !errors.Is(err, transport.ErrUnsupported) {
		t.Fatalf("a voice note with text: %v", err)
	}
	if list := d.approvals(t); len(list) != 0 {
		t.Fatalf("waiting: %+v", list)
	}
	// Nothing was taken: the same key and file go without the text.
	in.Text = ""
	if got, err := d.out.Send(ctx, id, in, 0); err != nil || got.State != StateWaiting {
		t.Fatalf("without text: %+v, %v", got, err)
	}
}

// Whatever drops what waits says so in the log, and what it was.
func TestWhatWaitsIsLoggedAsDropped(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for name, c := range map[string]struct {
		drop func(t *testing.T, d *desk, id int64, stop func())
		ends []string
	}{
		"a pause": {func(t *testing.T, d *desk, id int64, _ func()) {
			if err := d.s.Pause(ctx, id, ""); err != nil {
				t.Fatal(err)
			}
		}, []string{"confirmation expired paused", "send expired paused"}},
		"Fidus stopping": {func(_ *testing.T, _ *desk, _ int64, stop func()) { stop() },
			[]string{"confirmation expired shutdown", "send failed shutdown"}},
		// The first one never stopped, as one that was killed.
		"a restart": {func(t *testing.T, d *desk, _ int64, _ func()) {
			d.out = d.outbox()
			start(t, d.out)
		}, []string{"confirmation expired restart", "send failed restart"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			desk := unstarted(t)
			d := &desk
			first := d.out
			running, cancel := context.WithCancel(ctx)
			ended := make(chan error, 1)
			go func() { ended <- first.Start(running) }()
			<-first.Ready()
			stop := sync.OnceFunc(func() {
				cancel()
				if err := <-ended; err != nil {
					t.Error(err)
				}
			})
			defer stop()
			id := d.asker(t, "Helper", nil)
			d.held(t, id, "k")
			d.confirm(t, id, "one thing")
			c.drop(t, d, id, stop)
			var ends string
			if err := d.db.QueryRow(`SELECT group_concat(line, ', ') FROM (
				SELECT action || ' ' || result || ' ' || replace(reason, 'first ', '') AS line FROM integration_log
				WHERE result IN ('expired', 'failed') ORDER BY 1)`).Scan(&ends); err != nil {
				t.Fatal(err)
			}
			if want := strings.Join(c.ends, ", "); ends != want {
				t.Errorf("ends = %q, want %q", ends, want)
			}
		})
	}
}

// Not parallel: it listens to the whole process's log.
func TestTheProcessLogHoldsNoWords(t *testing.T) {
	old, writer, flags := slog.Default(), log.Writer(), log.Flags()
	var out bytes.Buffer
	// Both handlers and the log package write through one lock.
	slog.SetDefault(slog.New(slog.NewTextHandler(&out, &slog.HandlerOptions{Level: slog.LevelDebug})))
	defer func() {
		slog.SetDefault(old)
		log.SetOutput(writer)
		log.SetFlags(flags)
	}()

	ctx := context.Background()
	d := newDesk(t)
	id := d.asker(t, "Helper", nil)
	d.grantOn(t, id, d.source, true, nil, SendReply, SendStart, SendMedia, HistoryRead)
	file, err := d.out.Upload(id, "application/pdf", "zebra-name.pdf", []byte("zebra-content"))
	if err != nil {
		t.Fatal(err)
	}
	sent := d.post(t, id, SendInput{Key: "a", Chat: d.chat(t, id, "1"), File: file.ID, Kind: "document", Text: "zebra words"}, settles)
	d.approve(t, d.approvals(t)[0].ID)
	// A platform whose error repeats what it was given.
	d.platform.fail(errors.New("rejected: zebra words in zebra-name.pdf"))
	_, request := d.held(t, id, "zebra-two")
	if err := d.out.Approve(ctx, request); err != nil {
		t.Fatal(err)
	}
	_, request = d.held(t, id, "zebra-three")
	if err := d.out.Reject(ctx, request); err != nil {
		t.Fatal(err)
	}
	_, request = d.confirm(t, id, "zebra plan")
	if err := d.out.Approve(ctx, request); err != nil {
		t.Fatal(err)
	}
	h, p := reader(d)
	p.err = errors.New("rpc error about zebra words")
	if _, err := h.Read(ctx, id, d.chat(t, id, "1"), 10); err == nil {
		t.Fatal("read")
	}
	eventually(t, func() bool { return !slices.Contains(d.results(t), "reserved") })
	if got := d.state(t, id, sent.ID); got.State != StateSent {
		t.Fatalf("sent = %+v", got)
	}
	said := out.String()
	if !strings.Contains(said, "history not read") {
		t.Fatalf("nothing was heard: %q", said)
	}
	if strings.Contains(said, "zebra") {
		t.Errorf("the log has the words: %s", said)
	}
}
