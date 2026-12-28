package integrations

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
	"github.com/Gabo-div/n8n-assistant/server/internal/testutil"
)

// bench is inbox with its clock in hand.
type bench struct {
	s      *Store
	gate   *Gate
	db     *sql.DB
	clock  *testutil.Clock
	source int64
}

func newBench(t *testing.T) bench {
	t.Helper()
	_, _, db, in := inbox(t)
	clock := testutil.NewClock()
	s := NewStore(db, clock.Now)
	return bench{s: s, gate: NewGate(s, clock.Now), db: db, clock: clock, source: in.SourceID}
}

// every asks for all there is, so that each grant chooses.
func every() Manifest {
	return Manifest{Commands: []Command{{Name: "!report"}}, Capabilities: slices.Clone(capabilities)}
}

// integration declares one and grants it caps on the bench's source, in every chat unless chats are named.
// It can receive messages too, which some capabilities need and Authorize never asks about.
func (b bench) integration(t *testing.T, name string, askFirst bool, chats []string, caps ...Capability) int64 {
	t.Helper()
	// Without commands, so that several can share the source.
	id := declaring(t, b.s, name, Manifest{Capabilities: slices.DeleteFunc(slices.Clone(capabilities),
		func(c Capability) bool { return c == EventsCommands })})
	b.grantOn(t, id, b.source, askFirst, chats, caps...)
	return id
}

func (b bench) grantOn(t *testing.T, id, source int64, askFirst bool, chats []string, caps ...Capability) {
	t.Helper()
	grant(t, b.s, id, GrantInput{SourceID: source, AllChats: chats == nil, Chats: chats,
		Capabilities: append(slices.Clone(caps), EventsMessages), AskFirst: &askFirst})
}

// another is a second account, connected like the first.
func (b bench) another(t *testing.T) int64 {
	t.Helper()
	id := account(t, b.db, b.clock, sources.KindTelegram, group("1"))
	b.exec(t, `UPDATE sources SET provider_id = 1, enabled = 1, status = 'connected'`)
	return id
}

func (b bench) send(id int64, chat string) Call {
	return Call{IntegrationID: id, SourceID: b.source, ChatRef: chat, Op: OpSend}
}

// received is an event that reached the call's integration age ago, in its chat of its source.
func (b bench) received(c Call, age time.Duration) *Received {
	return &Received{IntegrationID: c.IntegrationID, SourceID: c.SourceID, ChatRef: c.ChatRef, At: b.clock.Now().Add(-age)}
}

func (b bench) authorize(t *testing.T, c Call) Verdict {
	t.Helper()
	v, err := b.gate.Authorize(context.Background(), c)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func (b bench) allow(t *testing.T, c Call) Verdict {
	t.Helper()
	v := b.authorize(t, c)
	if !v.Allowed() || v.EntryID == 0 {
		t.Fatalf("%+v: verdict = %+v, want it allowed", c, v)
	}
	return v
}

func (b bench) deny(t *testing.T, c Call, want Reason) {
	t.Helper()
	if v := b.authorize(t, c); v != (Verdict{Reason: want}) {
		t.Fatalf("%+v: verdict = %+v, want %q", c, v, want)
	}
}

func (b bench) exec(t *testing.T, query string, args ...any) {
	t.Helper()
	if _, err := b.db.Exec(query, args...); err != nil {
		t.Fatal(err)
	}
}

func TestAuthorize(t *testing.T) {
	t.Parallel()
	// Nobody decided it, so it permits nothing.
	if (Verdict{}).Allowed() {
		t.Error("an unset verdict is allowed")
	}
	without := func(drop ...Capability) []Capability {
		return slices.DeleteFunc(slices.Clone(capabilities), func(c Capability) bool { return slices.Contains(drop, c) })
	}
	type scene struct {
		b    bench
		id   int64
		call Call
	}
	const minute = time.Minute
	event := func(age time.Duration) func(*testing.T, *scene) {
		return func(_ *testing.T, c *scene) { c.call.Event = c.b.received(c.call, age) }
	}
	// foreign is a fresh event that is not quite the call's.
	foreign := func(differ func(*Received)) func(*testing.T, *scene) {
		return func(_ *testing.T, c *scene) {
			c.call.Event = c.b.received(c.call, minute)
			differ(c.call.Event)
		}
	}
	elsewhere := foreign(func(e *Received) { e.ChatRef = "2" })
	media := func(_ *testing.T, c *scene) { c.call.Media = true }
	chat := func(ref string) func(*testing.T, *scene) {
		return func(_ *testing.T, c *scene) { c.call.ChatRef = ref }
	}
	stored := func(query string) func(*testing.T, *scene) {
		return func(t *testing.T, c *scene) { c.b.exec(t, query) }
	}
	paused := func(t *testing.T, c *scene) {
		if err := c.b.s.Pause(context.Background(), c.id, ""); err != nil {
			t.Fatal(err)
		}
	}
	allPaused := func(t *testing.T, c *scene) {
		if err := c.b.s.PauseAll(context.Background(), true); err != nil {
			t.Fatal(err)
		}
	}
	// The same account again, connected, with no grant on it.
	ungranted := func(t *testing.T, c *scene) { c.call.SourceID = c.b.another(t) }
	noSource := func(_ *testing.T, c *scene) { c.call.SourceID = 999 }
	noLongerAsked := func(t *testing.T, c *scene) {
		ctx := context.Background()
		if err := c.b.s.Declare(ctx, c.id, report()); err != nil {
			t.Fatal(err)
		}
		if err := c.b.s.ApprovePending(ctx, c.id, report(), WithCode); err != nil {
			t.Fatal(err)
		}
	}

	type row struct {
		name   string
		caps   []Capability
		op     Op
		askOff bool
		change []func(*testing.T, *scene)
		want   Reason
		hold   bool
	}
	reply, start, both := []Capability{SendReply}, []Capability{SendStart}, []Capability{SendReply, SendStart}
	rows := []row{
		{name: "reply to a fresh event", caps: reply, op: OpSend, change: []func(*testing.T, *scene){event(9 * minute)}},
		{name: "reply exactly 10 minutes later", caps: reply, op: OpSend, change: []func(*testing.T, *scene){event(10 * minute)}},
		{name: "reply too late", caps: reply, op: OpSend, change: []func(*testing.T, *scene){event(11 * minute)}, want: "expired"},
		{name: "reply to an event from the future", caps: reply, op: OpSend, change: []func(*testing.T, *scene){event(-time.Second)}, want: "expired"},
		{name: "reply to another chat's event", caps: reply, op: OpSend, change: []func(*testing.T, *scene){elsewhere}, want: "capability"},
		{name: "reply to nothing", caps: reply, op: OpSend, want: "capability"},
		{name: "start, ask first", caps: start, op: OpSend, hold: true},
		{name: "start", caps: start, op: OpSend, askOff: true},
		{name: "a fresh reply does not wait", caps: both, op: OpSend, change: []func(*testing.T, *scene){event(minute)}},
		{name: "a late reply waits", caps: both, op: OpSend, change: []func(*testing.T, *scene){event(11 * minute)}, hold: true},
		{name: "a reply from the future waits", caps: both, op: OpSend, change: []func(*testing.T, *scene){event(-time.Second)}, hold: true},
		{name: "start answering another chat's event waits", caps: both, op: OpSend, change: []func(*testing.T, *scene){elsewhere}, hold: true},
		{name: "a file without send.media", caps: reply, op: OpSend, change: []func(*testing.T, *scene){event(minute), media}, want: "capability"},
		{name: "a file", caps: []Capability{SendReply, SendMedia}, op: OpSend, change: []func(*testing.T, *scene){event(minute), media}},
		{name: "react", caps: []Capability{React}, op: OpReact, change: []func(*testing.T, *scene){event(minute)}},
		{name: "react to an old event", caps: []Capability{React}, op: OpReact, change: []func(*testing.T, *scene){event(48 * time.Hour)}},
		{name: "react to nothing", caps: []Capability{React}, op: OpReact, want: "capability"},
		{name: "react to another chat's event", caps: []Capability{React}, op: OpReact, change: []func(*testing.T, *scene){elsewhere}, want: "capability"},
		{name: "download", caps: []Capability{MediaRead}, op: OpDownload, change: []func(*testing.T, *scene){event(48 * time.Hour)}},
		{name: "download of nothing", caps: []Capability{MediaRead}, op: OpDownload, want: "capability"},
		{name: "download from another chat's event", caps: []Capability{MediaRead}, op: OpDownload, change: []func(*testing.T, *scene){elsewhere}, want: "capability"},
		{name: "edit", caps: []Capability{OwnEdit}, op: OpEditOwn},
		{name: "history", caps: []Capability{HistoryRead}, op: OpHistory},

		{name: "send not granted", caps: without(SendReply, SendStart, SendMedia), op: OpSend, change: []func(*testing.T, *scene){event(minute)}, want: "capability"},
		{name: "react not granted", caps: without(React), op: OpReact, change: []func(*testing.T, *scene){event(minute)}, want: "capability"},
		{name: "download not granted", caps: without(MediaRead), op: OpDownload, change: []func(*testing.T, *scene){event(minute)}, want: "capability"},
		{name: "edit not granted", caps: without(OwnEdit), op: OpEditOwn, want: "capability"},
		{name: "history not granted", caps: without(HistoryRead), op: OpHistory, want: "capability"},
		{name: "granted but no longer asked for", caps: capabilities, op: OpHistory, change: []func(*testing.T, *scene){noLongerAsked}, want: "capability"},
		{name: "an unknown operation", caps: capabilities, op: "delete", change: []func(*testing.T, *scene){event(minute)}, want: "capability"},

		{name: "a chat outside the grant", caps: capabilities, op: OpHistory, change: []func(*testing.T, *scene){chat("2")}, want: "chat_not_granted"},
		{name: "a source without a grant", caps: capabilities, op: OpHistory, change: []func(*testing.T, *scene){ungranted}, want: "chat_not_granted"},
		{name: "a source that does not exist", caps: capabilities, op: OpHistory, change: []func(*testing.T, *scene){noSource}, want: "chat_not_granted"},
		{name: "integration paused", caps: capabilities, op: OpHistory, change: []func(*testing.T, *scene){paused}, want: "paused"},
		{name: "all paused", caps: capabilities, op: OpHistory, change: []func(*testing.T, *scene){allPaused}, want: "paused"},
		{name: "source off", caps: capabilities, op: OpHistory, change: []func(*testing.T, *scene){stored(`UPDATE sources SET enabled = 0`)}, want: "source_off"},
		{name: "source not connected", caps: capabilities, op: OpHistory, change: []func(*testing.T, *scene){stored(`UPDATE sources SET status = 'error'`)}, want: "source_off"},
		{name: "paused comes before source off", caps: capabilities, op: OpHistory, change: []func(*testing.T, *scene){paused, stored(`UPDATE sources SET enabled = 0`)}, want: "paused"},
		{name: "source off comes before the chat", caps: capabilities, op: OpHistory, change: []func(*testing.T, *scene){chat("2"), stored(`UPDATE sources SET enabled = 0`)}, want: "source_off"},
		{name: "the chat comes before the capability", caps: without(HistoryRead), op: OpHistory, change: []func(*testing.T, *scene){chat("2")}, want: "chat_not_granted"},
	}
	// The same chat ref can exist on several accounts, and another integration's events are not this one's.
	for _, from := range []struct {
		name  string
		event func(*testing.T, *scene)
	}{
		{"another source", foreign(func(e *Received) { e.SourceID++ })},
		{"another integration", foreign(func(e *Received) { e.IntegrationID++ })},
	} {
		change := []func(*testing.T, *scene){from.event}
		rows = append(rows,
			row{name: "reply to an event of " + from.name, caps: reply, op: OpSend, change: change, want: "capability"},
			row{name: "start with an event of " + from.name + " waits", caps: both, op: OpSend, change: change, hold: true},
			row{name: "react to an event of " + from.name, caps: []Capability{React}, op: OpReact, change: change, want: "capability"},
			row{name: "download from an event of " + from.name, caps: []Capability{MediaRead}, op: OpDownload, change: change, want: "capability"},
		)
	}
	for _, c := range rows {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			b := newBench(t)
			// The grant is set while the integration asks for everything, commands included.
			id := declaring(t, b.s, "Helper", every())
			askFirst := !c.askOff
			caps := slices.Clone(c.caps)
			if !slices.Contains(caps, EventsMessages) {
				caps = append(caps, EventsMessages)
			}
			grant(t, b.s, id, GrantInput{SourceID: b.source, Chats: []string{"1"}, Capabilities: caps, AskFirst: &askFirst})
			sc := scene{b: b, id: id, call: Call{IntegrationID: id, SourceID: b.source, ChatRef: "1", Op: c.op}}
			for _, change := range c.change {
				change(t, &sc)
			}
			if c.want != "" {
				b.deny(t, sc.call, c.want)
				return
			}
			if v := b.allow(t, sc.call); v.Hold != c.hold {
				t.Fatalf("hold = %v, want %v", v.Hold, c.hold)
			}
		})
	}

	t.Run("an unknown integration", func(t *testing.T) {
		t.Parallel()
		b := newBench(t)
		v, err := b.gate.Authorize(context.Background(), b.send(999, "1"))
		if !errors.Is(err, ErrNotFound) || v.Allowed() || v.Reason == "" {
			t.Fatalf("verdict = %+v, err = %v", v, err)
		}
	})
	t.Run("a database that fails", func(t *testing.T) {
		t.Parallel()
		b := newBench(t)
		id := b.integration(t, "Helper", false, nil, SendStart)
		b.exec(t, `DROP TABLE integration_log`)
		v, err := b.gate.Authorize(context.Background(), b.send(id, "1"))
		if err == nil || v.Allowed() || v.Reason == "" {
			t.Fatalf("verdict = %+v, err = %v", v, err)
		}
	})
}

func TestSendLimits(t *testing.T) {
	t.Parallel()
	t.Run("a minute", func(t *testing.T) {
		t.Parallel()
		b := newBench(t)
		id := b.integration(t, "A", false, nil, SendStart)
		for n := range 20 {
			b.allow(t, b.send(id, strconv.Itoa(n%2)))
		}
		// Another chat, so that only the integration's own limit can answer.
		b.clock.Advance(30 * time.Second)
		b.deny(t, b.send(id, "0"), "rate")
		b.clock.Advance(29 * time.Second)
		b.deny(t, b.send(id, "1"), "rate")
		b.clock.Advance(2 * time.Second)
		// The refusals above were logged, and take no room.
		for n := range 20 {
			b.allow(t, b.send(id, strconv.Itoa(n%2)))
		}
		b.deny(t, b.send(id, "0"), "rate")
		b.clock.Advance(time.Minute)
		b.allow(t, b.send(id, "0"))
	})

	t.Run("a minute in one chat", func(t *testing.T) {
		t.Parallel()
		b := newBench(t)
		id := b.integration(t, "A", false, nil, SendStart)
		for range 10 {
			b.allow(t, b.send(id, "1"))
		}
		b.deny(t, b.send(id, "1"), "rate")
		b.allow(t, b.send(id, "2"))
	})

	t.Run("a day", func(t *testing.T) {
		t.Parallel()
		b := newBench(t)
		id := b.integration(t, "A", false, nil, SendStart)
		for n := range 500 {
			if n > 0 && n%20 == 0 {
				b.clock.Advance(time.Minute)
			}
			b.allow(t, b.send(id, strconv.Itoa(n%2)))
		}
		b.clock.Advance(time.Minute)
		b.deny(t, b.send(id, "0"), "daily")
		// 25 minutes have passed since the first 20.
		b.clock.Advance(24*time.Hour - 25*time.Minute - time.Second)
		b.deny(t, b.send(id, "0"), "daily")
		b.clock.Advance(time.Second)
		b.allow(t, b.send(id, "0"))
	})

	t.Run("a source", func(t *testing.T) {
		t.Parallel()
		b := newBench(t)
		first := b.integration(t, "A", false, nil, SendStart)
		second := b.integration(t, "B", false, nil, SendStart)
		for n := range 20 {
			b.allow(t, b.send(first, strconv.Itoa(n%2)))
		}
		for range 10 {
			b.allow(t, b.send(second, "0"))
		}
		b.deny(t, b.send(second, "1"), "source_rate")
		// Another account has its own count.
		there := b.send(second, "1")
		there.SourceID = b.another(t)
		b.grantOn(t, second, there.SourceID, false, nil, SendStart)
		b.allow(t, there)
		b.clock.Advance(time.Minute)
		b.allow(t, b.send(second, "1"))
	})

	t.Run("new chats", func(t *testing.T) {
		t.Parallel()
		b := newBench(t)
		// Ask first is on: a send that waits for the owner counts like any other.
		id := b.integration(t, "A", true, nil, SendStart, SendReply)
		b.allow(t, b.send(id, "old"))
		b.clock.Advance(48 * time.Hour)
		// Written to days ago, so it does not take one of the five.
		b.allow(t, b.send(id, "old"))
		for n := range 5 {
			b.allow(t, b.send(id, strconv.Itoa(n)))
		}
		b.deny(t, b.send(id, "5"), "new_chats")
		b.allow(t, b.send(id, "0"))
		b.allow(t, b.send(id, "old"))
		answer := b.send(id, "answered")
		answer.Event = b.received(answer, 0)
		b.allow(t, answer)
		b.clock.Advance(time.Hour - time.Second)
		b.deny(t, b.send(id, "5"), "new_chats")
		b.clock.Advance(time.Second)
		// Being refused did not make chat 5 an old one, so it takes one of the five.
		for n := 5; n < 10; n++ {
			b.allow(t, b.send(id, strconv.Itoa(n)))
		}
		b.deny(t, b.send(id, "10"), "new_chats")
		b.allow(t, b.send(id, "answered"))
	})

	t.Run("the owner's own limits", func(t *testing.T) {
		t.Parallel()
		b := newBench(t)
		id := b.integration(t, "A", false, nil, SendStart)
		if err := b.s.SetLimits(context.Background(), id, Limits{PerMinute: 2, PerDay: 9, PerChatMinute: 1, NewChatsPerHour: 0}, WithCode); err != nil {
			t.Fatal(err)
		}
		b.deny(t, b.send(id, "1"), "new_chats")
	})

	t.Run("whose sends count", func(t *testing.T) {
		t.Parallel()
		const A, B = 0, 1
		type send struct {
			who, on int
			chat    string
			want    Reason
		}
		for _, c := range []struct {
			name  string
			limit func(*Limits)
			sends []send
		}{
			{"a minute is the integration's, on every source", func(l *Limits) { l.PerMinute = 1 },
				[]send{{A, 0, "1", ""}, {A, 1, "2", "rate"}, {B, 0, "1", ""}}},
			{"a chat is one source's, for one integration", func(l *Limits) { l.PerChatMinute = 1 },
				[]send{{A, 0, "1", ""}, {A, 0, "1", "rate"}, {A, 1, "1", ""}, {B, 0, "1", ""}}},
			{"a day is the integration's, on every source", func(l *Limits) { l.PerDay = 1 },
				[]send{{A, 0, "1", ""}, {A, 1, "2", "daily"}, {B, 0, "1", ""}}},
			{"new chats", func(l *Limits) { l.NewChatsPerHour = 1 }, []send{
				{B, 0, "known to B", ""},
				// B's new chat takes nothing from A's.
				{A, 0, "known to A", ""},
				// What B wrote to, or A on another source, is still new here.
				{A, 0, "known to B", "new_chats"},
				{A, 1, "known to A", "new_chats"},
			}},
		} {
			t.Run(c.name, func(t *testing.T) {
				t.Parallel()
				b := newBench(t)
				on := []int64{b.source, b.another(t)}
				limits := Limits{PerMinute: 60, PerDay: 5000, PerChatMinute: 30, NewChatsPerHour: 20}
				c.limit(&limits)
				var ids [2]int64
				for n, name := range []string{"A", "B"} {
					ids[n] = b.integration(t, name, false, nil, SendStart)
					b.grantOn(t, ids[n], on[1], false, nil, SendStart)
					if err := b.s.SetLimits(context.Background(), ids[n], limits, WithCode); err != nil {
						t.Fatal(err)
					}
				}
				for _, s := range c.sends {
					call := Call{IntegrationID: ids[s.who], SourceID: on[s.on], ChatRef: s.chat, Op: OpSend}
					if s.want == "" {
						b.allow(t, call)
					} else {
						b.deny(t, call, s.want)
					}
				}
			})
		}
	})

	t.Run("part of a second", func(t *testing.T) {
		t.Parallel()
		b := newBench(t)
		id := b.integration(t, "A", false, nil, SendStart)
		if err := b.s.SetLimits(context.Background(), id, Limits{PerMinute: 1, PerDay: 9, PerChatMinute: 1, NewChatsPerHour: 9}, WithCode); err != nil {
			t.Fatal(err)
		}
		b.clock.Advance(900 * time.Millisecond)
		b.allow(t, b.send(id, "1"))
		// 59.6 seconds later, though 60 by the whole seconds of the clock.
		b.clock.Advance(59600 * time.Millisecond)
		b.deny(t, b.send(id, "1"), "rate")
		b.clock.Advance(500 * time.Millisecond)
		b.allow(t, b.send(id, "1"))
	})
}

func TestLimitsSurviveARestart(t *testing.T) {
	t.Parallel()
	b := newBench(t)
	id := b.integration(t, "A", false, nil, SendStart)
	for n := range 20 {
		b.allow(t, b.send(id, strconv.Itoa(n%2)))
	}
	b.s = NewStore(b.db, b.clock.Now)
	b.gate = NewGate(b.s, b.clock.Now)
	b.deny(t, b.send(id, "2"), "rate")
}

func TestFailedSendsStillCount(t *testing.T) {
	t.Parallel()
	b := newBench(t)
	id := b.integration(t, "A", false, nil, SendStart)
	for n := range 20 {
		v := b.allow(t, b.send(id, strconv.Itoa(n%2)))
		if err := b.s.Finish(context.Background(), v.EntryID, "failed"); err != nil {
			t.Fatal(err)
		}
	}
	b.deny(t, b.send(id, "2"), "rate")
}

func TestLimitsHoldUnderConcurrency(t *testing.T) {
	t.Parallel()
	b := newBench(t)
	id := b.integration(t, "A", false, nil, SendStart)
	var wg sync.WaitGroup
	verdicts := make([]Verdict, 40)
	errs := make([]error, 40)
	for n := range 40 {
		wg.Go(func() {
			verdicts[n], errs[n] = b.gate.Authorize(context.Background(), b.send(id, strconv.Itoa(n%4)))
		})
	}
	wg.Wait()
	allowed := 0
	for n, v := range verdicts {
		if errs[n] != nil {
			t.Fatal(errs[n])
		}
		if v.Allowed() {
			allowed++
		}
	}
	if allowed != 20 {
		t.Fatalf("allowed = %d, want 20", allowed)
	}
}

func TestRefusalsAreLoggedOncePerMinute(t *testing.T) {
	t.Parallel()
	b := newBench(t)
	id := b.integration(t, "A", false, []string{"1"}, SendStart)
	refused := func() (n int) {
		t.Helper()
		entries, err := b.s.Log(context.Background(), &id, 200)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			if e.Result != "refused" {
				continue
			}
			if e.Action != "send" || e.Reason != "chat_not_granted" || e.ChatRef != "2" || e.IntegrationName != "A" {
				t.Fatalf("entry = %+v", e)
			}
			n++
		}
		return n
	}
	// Few enough that the circuit breaker, which pauses at 20, stays out of the way.
	for range 10 {
		b.deny(t, b.send(id, "2"), "chat_not_granted")
		b.clock.Advance(5 * time.Second)
	}
	if n := refused(); n != 1 {
		t.Fatalf("entries = %d, want 1", n)
	}
	b.clock.Advance(10 * time.Second)
	b.deny(t, b.send(id, "2"), "chat_not_granted")
	if n := refused(); n != 2 {
		t.Fatalf("entries = %d, want 2", n)
	}

	// A different integration, source, chat, operation or reason is news.
	other := b.integration(t, "B", false, []string{"1"}, SendStart)
	second := b.another(t)
	all := func() (n int) {
		t.Helper()
		entries, err := b.s.Log(context.Background(), nil, 200)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			if e.Result == "refused" {
				n++
			}
		}
		return n
	}
	for _, v := range []struct {
		field  string
		change func(*Call)
		want   Reason
	}{
		{"integration", func(c *Call) { c.IntegrationID = other }, "chat_not_granted"},
		{"source", func(c *Call) { c.SourceID = second }, "chat_not_granted"},
		{"chat", func(c *Call) { c.ChatRef = "3" }, "chat_not_granted"},
		{"op", func(c *Call) { c.Op = OpReact }, "chat_not_granted"},
		{"reason", func(*Call) {
			if err := b.s.Pause(context.Background(), id, ""); err != nil {
				t.Fatal(err)
			}
		}, "paused"},
	} {
		call := b.send(id, "2")
		v.change(&call)
		before := all()
		b.deny(t, call, v.want)
		b.deny(t, call, v.want)
		if n := all() - before; n != 1 {
			t.Errorf("another %s: %d new entries, want 1", v.field, n)
		}
	}
}

func TestFinish(t *testing.T) {
	t.Parallel()
	b := newBench(t)
	ctx := context.Background()
	id := b.integration(t, "A", false, nil, SendStart, HistoryRead)
	entry := func(entryID int64) Entry {
		t.Helper()
		entries, err := b.s.Log(ctx, &id, 50)
		if err != nil {
			t.Fatal(err)
		}
		i := slices.IndexFunc(entries, func(e Entry) bool { return e.ID == entryID })
		if i < 0 {
			t.Fatalf("no entry %d", entryID)
		}
		return entries[i]
	}
	for n, result := range []string{"ok", "failed", "unknown"} {
		v := b.allow(t, b.send(id, strconv.Itoa(n)))
		before := entry(v.EntryID)
		if before.Result != "reserved" || before.Action != "send" {
			t.Fatalf("entry = %+v", before)
		}
		for _, bad := range []string{"", "reserved", "refused", "sent"} {
			if err := b.s.Finish(ctx, v.EntryID, bad); !errors.Is(err, ErrResult) {
				t.Fatalf("%q: err = %v", bad, err)
			}
		}
		if err := b.s.Finish(ctx, v.EntryID, result); err != nil {
			t.Fatal(err)
		}
		// Only the result changes: what marked the send as a chat's first one stays.
		want := before
		want.Result = result
		if got := entry(v.EntryID); got.Result != result || got.Reason != want.Reason || got.Reason != "first" {
			t.Fatalf("entry = %+v, want %+v", got, want)
		}
		if err := b.s.Finish(ctx, v.EntryID, "ok"); !errors.Is(err, ErrNotReserved) {
			t.Fatalf("finished twice: err = %v", err)
		}
	}
	read := b.send(id, "0")
	read.Op = OpHistory
	v := b.allow(t, read)
	if got := entry(v.EntryID); got.Result != "ok" || got.Action != "read_history" {
		t.Fatalf("entry = %+v", got)
	}
	for _, entryID := range []int64{v.EntryID, 999} {
		if err := b.s.Finish(ctx, entryID, "failed"); !errors.Is(err, ErrNotReserved) {
			t.Fatalf("entry %d: err = %v", entryID, err)
		}
	}
}

func TestAuthorizeNamesTheChat(t *testing.T) {
	t.Parallel()
	b := newBench(t)
	b.exec(t, `UPDATE source_chats SET name = 'Team' WHERE ref = '1'`)
	id := b.integration(t, "Helper", false, nil, SendStart)
	b.allow(t, b.send(id, "1"))
	entries, err := b.s.Log(context.Background(), &id, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Action != string(OpSend) || entries[0].ChatName != "Team" {
		t.Fatalf("entry = %+v", entries)
	}
}
