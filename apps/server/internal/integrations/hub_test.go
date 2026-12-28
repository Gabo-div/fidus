package integrations

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/secretbox"
	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
	"github.com/Gabo-div/n8n-assistant/server/internal/transport"
)

// queue is bench with a hub over it.
type queue struct {
	bench
	hub *Hub
}

func newQueue(t *testing.T) queue {
	t.Helper()
	b := newBench(t)
	box, err := secretbox.New(make([]byte, secretbox.KeySize))
	if err != nil {
		t.Fatal(err)
	}
	return queue{bench: b, hub: NewHub(b.s, b.gate, box, b.clock.Now)}
}

// listener is an integration with a key, granted caps in one chat of the source.
func (q queue) listener(t *testing.T, name, chat string, caps ...Capability) int64 {
	t.Helper()
	id := declaring(t, q.s, name, listening())
	grant(t, q.s, id, GrantInput{SourceID: q.source, Chats: []string{chat}, Capabilities: caps})
	if _, _, err := q.s.IssueKey(context.Background(), id, 0, WithCode); err != nil {
		t.Fatal(err)
	}
	return id
}

// said is what the owner writes in the group "1" now.
func (q queue) said(id, text string) transport.Message {
	return transport.Message{SourceID: q.source, ChatRef: "1", ChatName: "Team", ChatKind: sources.ChatGroup,
		ID: id, SenderRef: "me", FromOwner: true, SentAt: q.clock.Now(), Text: text}
}

func (q queue) theirs(id, text string) transport.Message {
	m := q.said(id, text)
	m.SenderRef, m.FromOwner = "ana", false
	return m
}

func (q queue) publish(t *testing.T, m transport.Message, claimed bool) {
	t.Helper()
	got, err := q.hub.Publish(context.Background(), m)
	if err != nil {
		t.Fatal(err)
	}
	if got != claimed {
		t.Fatalf("%s %q: claimed = %v", m.ID, m.Text, got)
	}
}

func (q queue) take(t *testing.T, id int64, cursor string) Page {
	t.Helper()
	page, err := q.hub.Take(context.Background(), id, cursor, 2*MaxQueued)
	if err != nil {
		t.Fatal(err)
	}
	return page
}

// holds checks which messages a page has, a gap being "gap".
func holds(t *testing.T, page Page, want ...string) {
	t.Helper()
	got := []string{}
	for _, e := range page.Events {
		if e.Type == "gap" {
			got = append(got, "gap")
		} else {
			got = append(got, e.Message.ID)
		}
	}
	if !slices.Equal(got, want) {
		t.Fatalf("page holds %v, want %v", got, want)
	}
}

func (q queue) count(t *testing.T, where string) int {
	t.Helper()
	var n int
	if err := q.db.QueryRow(`SELECT COUNT(*) FROM integration_events WHERE ` + where).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestPublish(t *testing.T) {
	t.Parallel()
	q := newQueue(t)
	id := q.listener(t, "Helper", "1", EventsCommands, EventsMessages)
	q.publish(t, q.said("m1", "!report weekly"), true)
	q.publish(t, q.theirs("m2", "!report weekly"), false)
	elsewhere := q.said("m3", "!report weekly")
	elsewhere.ChatRef = "2"
	q.publish(t, elsewhere, false)

	page := q.take(t, id, "")
	holds(t, page, "m1", "m2")
	command, message := page.Events[0], page.Events[1]
	if command.Type != "command" || command.Command != "!report" || command.Args != "weekly" || command.By != "owner" ||
		command.IntegrationID != id || command.Message.Text != "!report weekly" || command.Grant.IntegrationID != id ||
		!slices.Contains(command.Manifest.Capabilities, EventsCommands) {
		t.Fatalf("command = %+v", command)
	}
	if suffix, ok := strings.CutPrefix(command.ID, "evt_"); !ok || len(suffix) != 26 || command.MessageID != "msg_"+suffix {
		t.Fatalf("ids = %q, %q", command.ID, command.MessageID)
	}
	if message.Type != "message" || message.Command != "" || message.By != "other" {
		t.Fatalf("message = %+v", message)
	}
	var stored []byte
	if err := q.db.QueryRow(`SELECT payload FROM integration_events WHERE message_id = 'm1'`).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if len(stored) == 0 || bytes.Contains(stored, []byte("weekly")) {
		t.Fatalf("payload is not sealed: %q", stored)
	}

	// The platform delivers it again: one event, and still kept from ingest when it is too old to run.
	q.publish(t, q.said("m1", "!report weekly"), true)
	first := q.said("m1", "!report weekly")
	q.clock.Advance(11 * time.Minute)
	q.publish(t, first, true)
	if n := q.count(t, "TRUE"); n != 2 {
		t.Fatalf("events = %d", n)
	}
	// Also when there is nothing to deliver any more.
	grant(t, q.s, id, GrantInput{SourceID: q.source, Chats: []string{"1"}, Capabilities: []Capability{EventsCommands}})
	q.publish(t, first, true)
	// Whoever reuses the id of the owner's command is not kept from ingest.
	q.publish(t, q.theirs("m1", "lunch?"), false)
}

func TestPublishNeedsALiveKey(t *testing.T) {
	t.Parallel()
	q := newQueue(t)
	ctx := context.Background()
	commands := q.listener(t, "A", "1", EventsCommands)
	hears := q.listener(t, "B", "1", EventsMessages)
	q.publish(t, q.said("m1", "!report"), true)
	holds(t, q.take(t, commands, ""), "m1")

	if err := q.s.RevokeKeys(ctx, commands); err != nil {
		t.Fatal(err)
	}
	// Not even what it was already given keeps the command from ingest.
	q.publish(t, q.said("m1", "!report"), false)
	q.publish(t, q.said("m2", "!report"), false)
	if n := q.count(t, "message_id = 'm2' AND integration_id = "+strconv.FormatInt(commands, 10)); n != 0 {
		t.Fatal("stored for an integration with no key")
	}
	holds(t, q.take(t, hears, ""), "m1", "m2")

	if err := q.s.RevokeKeys(ctx, hears); err != nil {
		t.Fatal(err)
	}
	q.publish(t, q.said("m3", "!report"), false)
	if n := q.count(t, "message_id = 'm3'"); n != 0 {
		t.Fatalf("stored with every key revoked: %d", n)
	}
}

func TestTake(t *testing.T) {
	t.Parallel()
	q := newQueue(t)
	a := q.listener(t, "A", "1", EventsMessages)
	b := q.listener(t, "B", "2", EventsMessages)
	q.publish(t, q.said("m1", "one"), false)
	q.publish(t, q.said("m2", "two"), false)
	other := q.said("n1", "not A's")
	other.ChatRef = "2"
	q.publish(t, other, false)

	if page, err := q.hub.Take(context.Background(), a, "", 1); err != nil || len(page.Events) != 1 {
		t.Fatalf("limit 1: %+v, %v", page, err)
	}
	first := q.take(t, a, "")
	holds(t, first, "m1", "m2")
	bs := q.take(t, b, "")
	holds(t, bs, "n1")
	// A cursor names the last event sent and its number, which counts only this integration's.
	if first.Cursor != first.Events[1].ID+".2" || bs.Cursor != bs.Events[0].ID+".1" {
		t.Fatalf("cursors = %q, %q", first.Cursor, bs.Cursor)
	}
	after := q.take(t, a, first.Cursor)
	holds(t, after)
	if after.Cursor != first.Cursor {
		t.Fatalf("cursor = %q, want %q", after.Cursor, first.Cursor)
	}

	q.publish(t, q.said("m3", "three"), false)
	second := q.take(t, a, first.Cursor)
	holds(t, second, "m3")
	holds(t, q.take(t, a, first.Cursor), "m3")
	holds(t, q.take(t, a, ""), "m3")

	// A cursor from nowhere takes nothing that was not handed out.
	q.publish(t, q.said("m4", "four"), false)
	holds(t, q.take(t, a, "999999"), "m3", "m4")
	holds(t, q.take(t, a, "nonsense"), "m3", "m4")
	// Nor does it ever touch what is another integration's.
	holds(t, q.take(t, b, ""), "n1")
}

func TestTakeChecksAgain(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	type step func(t *testing.T, q queue, id int64)
	regrant := func(chat string, caps ...Capability) step {
		return func(t *testing.T, q queue, id int64) {
			grant(t, q.s, id, GrantInput{SourceID: q.source, Chats: []string{chat}, Capabilities: caps})
		}
	}
	enable := func(on bool) step {
		return func(t *testing.T, q queue, _ int64) {
			if _, err := sources.NewStore(q.db, q.clock.Now).Update(ctx, q.source, sources.Patch{Enabled: &on}); err != nil {
				t.Fatal(err)
			}
		}
	}
	must := func(t *testing.T, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	original := regrant("1", EventsCommands, EventsMessages)
	for _, c := range []struct {
		name         string
		change, undo step
		// atOnce drops them as it happens, so undoing it before any poll brings nothing back.
		atOnce bool
		// kept waits until the change is undone.
		kept bool
	}{
		{name: "paused", atOnce: true,
			change: func(t *testing.T, q queue, id int64) { must(t, q.s.Pause(ctx, id, "")) },
			undo:   func(t *testing.T, q queue, id int64) { must(t, q.s.Resume(ctx, id)) }},
		{name: "all paused", atOnce: true,
			change: func(t *testing.T, q queue, _ int64) { must(t, q.s.PauseAll(ctx, true)) },
			undo:   func(t *testing.T, q queue, _ int64) { must(t, q.s.PauseAll(ctx, false)) }},
		{name: "source off", atOnce: true, change: enable(false), undo: enable(true)},
		{name: "source disconnected", atOnce: true,
			change: func(t *testing.T, q queue, _ int64) {
				_, err := sources.NewStore(q.db, q.clock.Now).Disconnect(ctx, q.source)
				must(t, err)
			},
			undo: func(t *testing.T, q queue, _ int64) { q.exec(t, `UPDATE sources SET status = 'connected'`) }},
		{name: "source in error", kept: true,
			change: func(t *testing.T, q queue, _ int64) { q.exec(t, `UPDATE sources SET status = 'error'`) },
			undo:   func(t *testing.T, q queue, _ int64) { q.exec(t, `UPDATE sources SET status = 'connected'`) }},
		{name: "grant removed",
			change: func(t *testing.T, q queue, id int64) { must(t, q.s.RemoveGrant(ctx, id, q.source)) },
			undo:   original},
		{name: "grant narrowed to another chat", change: regrant("2", EventsCommands, EventsMessages), undo: original},
		{name: "capability removed from the grant", change: regrant("1", EventsMine), undo: original},
		{name: "manifest without it", change: func(t *testing.T, q queue, id int64) {
			m := Manifest{Capabilities: []Capability{EventsMine}}
			must(t, q.s.Declare(ctx, id, m))
			must(t, q.s.ApprovePending(ctx, id, m, WithCode))
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			q := newQueue(t)
			id := q.listener(t, "Helper", "1", EventsCommands, EventsMessages)
			// One already handed out and one still waiting.
			q.publish(t, q.said("m1", "!report"), true)
			holds(t, q.take(t, id, ""), "m1")
			q.publish(t, q.theirs("m2", "lunch?"), false)

			c.change(t, q, id)
			if c.atOnce {
				if n := q.count(t, "payload IS NOT NULL"); n != 0 {
					t.Fatalf("%d events still hold their text", n)
				}
				c.undo(t, q, id)
			}
			page := q.take(t, id, "")
			holds(t, page)
			if c.undo != nil && !c.atOnce {
				c.undo(t, q, id)
				if c.kept {
					holds(t, q.take(t, id, ""), "m1", "m2")
				} else {
					holds(t, q.take(t, id, ""))
				}
			}
		})
	}
}

// second is another account whose messages the integration also receives.
func (q queue) second(t *testing.T, id int64) int64 {
	t.Helper()
	source := q.another(t)
	grant(t, q.s, id, GrantInput{SourceID: source, Chats: []string{"1"}, Capabilities: []Capability{EventsMessages}})
	return source
}

// An answer can be lost on its way, so the program asks again with the cursor it has.
func TestLostAnswers(t *testing.T) {
	t.Parallel()
	listening := func(t *testing.T) (queue, int64) {
		q := newQueue(t)
		return q, q.listener(t, "Helper", "1", EventsMessages)
	}
	// two publishes m1 on an account whose connection can break, and the others on a second one.
	two := func(t *testing.T, others ...string) (queue, int64, func(sources.Status)) {
		q, id := listening(t)
		second := q.second(t, id)
		q.publish(t, q.theirs("m1", "one"), false)
		for _, message := range others {
			m := q.theirs(message, "more")
			m.SourceID = second
			q.publish(t, m, false)
		}
		return q, id, func(status sources.Status) { q.exec(t, `UPDATE sources SET status = ? WHERE id = ?`, status, q.source) }
	}

	t.Run("a gap where the lost event was", func(t *testing.T) {
		t.Parallel()
		q, id := listening(t)
		q.publish(t, q.theirs("m1", "one"), false)
		first := q.take(t, id, "")
		q.clock.Advance(25 * time.Hour)
		q.publish(t, q.theirs("m2", "two"), false)
		holds(t, q.take(t, id, first.Cursor), "gap", "m2")
		second := q.take(t, id, first.Cursor)
		holds(t, second, "gap", "m2")
		// Another loss before the program answers: the cursor it sends does not take the news of it.
		q.clock.Advance(25 * time.Hour)
		q.publish(t, q.theirs("m3", "three"), false)
		last := q.take(t, id, second.Cursor)
		holds(t, last, "gap", "m3")
		// A program that drops repeated ids must not take the second loss for the first.
		if last.Events[0].ID == second.Events[0].ID {
			t.Fatalf("both losses are %q", last.Events[0].ID)
		}
		holds(t, q.take(t, id, last.Cursor))
	})

	t.Run("an older one released after a later one", func(t *testing.T) {
		t.Parallel()
		q, id, connection := two(t, "m2")
		connection(sources.StatusError)
		first := q.take(t, id, "")
		holds(t, first, "m2")
		connection(sources.StatusConnected)
		holds(t, q.take(t, id, first.Cursor), "m1")
		holds(t, q.take(t, id, first.Cursor), "m1")
	})

	t.Run("handed out, then held", func(t *testing.T) {
		t.Parallel()
		q, id, connection := two(t, "m2")
		both := q.take(t, id, "") // lost
		holds(t, both, "m1", "m2")
		connection(sources.StatusError)
		first := q.take(t, id, "")
		holds(t, first, "m2")
		var public string
		if err := q.db.QueryRow(`SELECT public_id FROM integration_events WHERE message_id = 'm1'`).Scan(&public); err != nil {
			t.Fatal(err)
		}
		// It was handed out, so it can still be answered; whether that may be done is for Authorize.
		if _, err := q.hub.Received(context.Background(), id, public); err != nil {
			t.Fatalf("held event: %v", err)
		}
		holds(t, q.take(t, id, first.Cursor))
		connection(sources.StatusConnected)
		holds(t, q.take(t, id, first.Cursor), "m1")
	})

	t.Run("a cursor from another time or another integration", func(t *testing.T) {
		t.Parallel()
		q, id := listening(t)
		other := q.listener(t, "Other", "1", EventsMessages)
		var all []string
		for n := range 20 {
			all = append(all, strconv.Itoa(n))
			q.publish(t, q.theirs(all[n], "hi"), false)
		}
		theirs := q.take(t, other, "")
		// From before a restored backup, made up, or not this integration's: each sent again after a lost answer.
		for _, stale := range []string{"10", "999999", "evt_gone", theirs.Cursor} {
			holds(t, q.take(t, id, stale), all...)
			holds(t, q.take(t, id, stale), all...)
		}
		holds(t, q.take(t, other, ""), all...)
	})

	t.Run("two polls at once with an account in error in between", func(t *testing.T) {
		t.Parallel()
		q, id, connection := two(t, "m2")
		first, err := q.hub.Take(context.Background(), id, "", 1)
		if err != nil {
			t.Fatal(err)
		}
		holds(t, first, "m1")
		connection(sources.StatusError)
		holds(t, q.take(t, id, ""), "m2") // lost
		connection(sources.StatusConnected)
		holds(t, q.take(t, id, ""), "m1", "m2") // lost
		// The event the first cursor names was sent again under a later number, above one that never arrived.
		holds(t, q.take(t, id, first.Cursor), "m1", "m2")
	})

	t.Run("a smaller page", func(t *testing.T) {
		t.Parallel()
		q, id, connection := two(t, "m2", "m3")
		connection(sources.StatusError)
		holds(t, q.take(t, id, ""), "m2", "m3") // lost
		connection(sources.StatusConnected)
		page, err := q.hub.Take(context.Background(), id, "", 1)
		if err != nil {
			t.Fatal(err)
		}
		holds(t, page, "m1")
		holds(t, q.take(t, id, page.Cursor), "m2", "m3")
	})
}

func TestUnreadableEvent(t *testing.T) {
	t.Parallel()
	q := newQueue(t)
	id := q.listener(t, "Helper", "1", EventsMessages)
	for _, message := range []string{"m1", "m2", "m3"} {
		q.publish(t, q.theirs(message, "hi"), false)
	}
	q.exec(t, `UPDATE integration_events SET payload = x'00' WHERE message_id = 'm2'`)
	holds(t, q.take(t, id, ""), "m1", "gap", "m3")
	holds(t, q.take(t, id, ""), "m1", "gap", "m3")
	if n := q.count(t, "message_id = 'm2' AND state = 'dropped' AND payload IS NULL"); n != 1 {
		t.Fatalf("dropped = %d", n)
	}
}

// Route reads before the event is written, and what it read may be over by then.
func TestPublishChecksAgain(t *testing.T) {
	t.Parallel()
	q := newQueue(t)
	ctx := context.Background()
	id := q.listener(t, "Helper", "1", EventsCommands)
	m := q.said("m1", "!report")
	routing, err := q.gate.Route(ctx, inbound(m))
	if err != nil || len(routing.Deliveries) != 1 {
		t.Fatalf("routing = %+v, %v", routing, err)
	}
	if err := q.s.Pause(ctx, id, ""); err != nil {
		t.Fatal(err)
	}
	tx, err := q.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	queued, err := q.hub.enqueue(ctx, tx, q.clock.Now(), routing.Deliveries[0], m)
	if err != nil || queued {
		t.Fatalf("queued = %v, %v", queued, err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if n := q.count(t, "TRUE"); n != 0 {
		t.Fatalf("events = %d", n)
	}
}

// Every message of every chat passes by, so publishing tidies the queue only now and then.
func TestPublishSweepsSeldom(t *testing.T) {
	t.Parallel()
	q := newQueue(t)
	q.listener(t, "Helper", "1", EventsCommands, EventsMessages)
	expired := func(want int) {
		t.Helper()
		if n := q.count(t, "message_id = 'c1' AND payload IS NULL"); n != want {
			t.Fatalf("expired = %d, want %d", n, want)
		}
	}
	q.publish(t, q.said("c1", "!report"), true)
	q.clock.Advance(9*time.Minute + 59*time.Second)
	q.publish(t, q.theirs("m1", "hi"), false)
	q.clock.Advance(30 * time.Second)
	q.publish(t, q.theirs("m2", "hi"), false)
	expired(0)
	q.clock.Advance(31 * time.Second)
	uncovered := q.theirs("x1", "hi")
	uncovered.ChatRef = "2"
	q.publish(t, uncovered, false)
	expired(0)
	q.publish(t, q.theirs("m3", "hi"), false)
	expired(1)
}

func TestEventsExpire(t *testing.T) {
	t.Parallel()
	q := newQueue(t)
	ctx := context.Background()
	id := q.listener(t, "Helper", "1", EventsCommands, EventsMessages)
	other := q.listener(t, "Other", "2", EventsMessages)
	q.publish(t, q.said("c1", "!report"), true)
	q.publish(t, q.theirs("m1", "lunch?"), false)
	q.clock.Advance(10 * time.Minute)
	holds(t, q.take(t, id, ""), "m1")

	q.clock.Advance(24 * time.Hour)
	gap := q.take(t, id, "")
	holds(t, gap, "gap")
	if !strings.HasPrefix(gap.Events[0].ID, "evt_") || gap.Events[0].MessageID != "" {
		t.Fatalf("gap = %+v", gap.Events[0])
	}
	// Handed out is not yet known: a program that crashed is told again, however late.
	q.clock.Advance(25 * time.Hour)
	again := q.take(t, id, "")
	holds(t, again, "gap")
	holds(t, q.take(t, id, again.Cursor))

	q.publish(t, q.theirs("m2", "dinner?"), false)
	var public string
	if err := q.db.QueryRow(`SELECT public_id FROM integration_events WHERE message_id = 'm2'`).Scan(&public); err != nil {
		t.Fatal(err)
	}
	message := "msg_" + strings.TrimPrefix(public, "evt_")
	notFound := func(integration int64, publicID string) {
		t.Helper()
		if _, err := q.hub.Received(ctx, integration, publicID); !errors.Is(err, ErrNotFound) {
			t.Fatalf("Received(%d, %q): err = %v", integration, publicID, err)
		}
	}
	notFound(id, message) // not handed out yet
	page := q.take(t, id, "")
	holds(t, page, "m2")
	holds(t, q.take(t, id, page.Cursor))
	notFound(other, message)
	q.clock.Advance(23 * time.Hour)
	for _, publicID := range []string{message, public} {
		e, err := q.hub.Received(ctx, id, publicID)
		if err != nil {
			t.Fatal(err)
		}
		want := Received{IntegrationID: id, SourceID: q.source, ChatRef: "1", At: e.Message.SentAt}
		if e.Message.Text != "dinner?" || e.ID != public || e.MessageID != message || *e.Received() != want {
			t.Fatalf("event = %+v", e)
		}
	}
	q.clock.Advance(time.Hour)
	notFound(id, message)
}

func TestOverflow(t *testing.T) {
	t.Parallel()
	q := newQueue(t)
	id := q.listener(t, "Helper", "1", EventsMessages)
	for n := range MaxQueued + 1 {
		q.publish(t, q.theirs(strconv.Itoa(n), "hi"), false)
	}
	kept, gaps := q.count(t, "state = 'queued' AND type <> 'gap'"), q.count(t, "type = 'gap'")
	if kept != MaxQueued || gaps != 1 {
		t.Fatalf("kept %d, gaps %d", kept, gaps)
	}
	q.publish(t, q.theirs(strconv.Itoa(MaxQueued+1), "hi"), false)
	want := []string{"gap"}
	for n := 2; n <= MaxQueued+1; n++ {
		want = append(want, strconv.Itoa(n))
	}
	holds(t, q.take(t, id, ""), want...)

	// The gap takes no room in a page, or a queue that stays full would hand out nothing else.
	cursor := ""
	for n := range 3 {
		q.publish(t, q.theirs(strconv.Itoa(MaxQueued+2+n), "hi"), false)
		page, err := q.hub.Take(context.Background(), id, cursor, 1)
		if err != nil {
			t.Fatal(err)
		}
		holds(t, page, "gap", strconv.Itoa(3+n))
		cursor = page.Cursor
	}
}

func TestWait(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	type answer struct {
		page Page
		err  error
	}
	// wait starts a long poll and returns once the hub counts it.
	wait := func(t *testing.T, q queue, id int64, waiting int, again func(context.Context) error) <-chan answer {
		t.Helper()
		out := make(chan answer, 1)
		go func() {
			page, err := q.hub.Wait(ctx, id, "", 10, time.Minute, again)
			out <- answer{page, err}
		}()
		for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
			q.hub.mu.Lock()
			n := len(q.hub.waiters[id])
			q.hub.mu.Unlock()
			if n == waiting {
				return out
			}
			if time.Now().After(deadline) {
				t.Fatalf("%d polls waiting, want %d", n, waiting)
			}
		}
	}
	ended := func(t *testing.T, out <-chan answer) answer {
		t.Helper()
		select {
		case a := <-out:
			return a
		case <-time.After(5 * time.Second):
			t.Fatal("still waiting")
			return answer{}
		}
	}

	t.Run("queued, woken and timed out", func(t *testing.T) {
		t.Parallel()
		q := newQueue(t)
		id := q.listener(t, "Helper", "1", EventsMessages)
		empty, err := q.hub.Wait(ctx, id, "7", 10, 10*time.Millisecond, nil)
		if err != nil || len(empty.Events) != 0 || empty.Cursor != "7" {
			t.Fatalf("timed out: %+v, %v", empty, err)
		}
		out := wait(t, q, id, 1, nil)
		// Registered comes before the first look; give it time to find nothing.
		time.Sleep(50 * time.Millisecond)
		q.publish(t, q.theirs("m1", "hi"), false)
		a := ended(t, out)
		if a.err != nil {
			t.Fatal(a.err)
		}
		holds(t, a.page, "m1")
		page, err := q.hub.Wait(ctx, id, "", 10, time.Minute, nil)
		if err != nil {
			t.Fatal(err)
		}
		holds(t, page, "m1")
	})

	t.Run("again refuses", func(t *testing.T) {
		t.Parallel()
		q := newQueue(t)
		id := q.listener(t, "Helper", "1", EventsMessages)
		stop := errors.New("stop")
		// Something arrives just as the key stops working.
		out := wait(t, q, id, 1, func(context.Context) error {
			if _, err := q.hub.Publish(ctx, q.theirs("m1", "hi")); err != nil {
				return err
			}
			return stop
		})
		q.hub.wake(id)
		if a := ended(t, out); !errors.Is(a.err, stop) || len(a.page.Events) != 0 {
			t.Fatalf("answer = %+v", a)
		}
		if n := q.count(t, "state = 'queued'"); n != 1 {
			t.Fatalf("queued = %d", n)
		}
	})

	t.Run("again refuses when the wait runs out", func(t *testing.T) {
		t.Parallel()
		q := newQueue(t)
		id := q.listener(t, "Helper", "1", EventsMessages)
		stop := errors.New("stop")
		page, err := q.hub.Wait(ctx, id, "", 10, 10*time.Millisecond, func(context.Context) error { return stop })
		if !errors.Is(err, stop) || len(page.Events) != 0 {
			t.Fatalf("answer = %+v, %v", page, err)
		}
	})

	t.Run("busy and closed", func(t *testing.T) {
		t.Parallel()
		q := newQueue(t)
		id := q.listener(t, "Helper", "1", EventsMessages)
		first, second := wait(t, q, id, 1, nil), wait(t, q, id, 2, nil)
		if _, err := q.hub.Wait(ctx, id, "", 10, time.Minute, nil); !errors.Is(err, ErrBusy) {
			t.Fatalf("third poll: err = %v", err)
		}
		q.hub.Close()
		q.hub.Close()
		for _, out := range []<-chan answer{first, second} {
			if a := ended(t, out); a.err != nil || len(a.page.Events) != 0 {
				t.Fatalf("closed: %+v", a)
			}
		}
	})
}

func TestRefs(t *testing.T) {
	t.Parallel()
	q := newQueue(t)
	ctx := context.Background()
	a, b := q.listener(t, "A", "1", EventsMessages), q.listener(t, "B", "1", EventsMessages)
	public := func(id int64) string {
		t.Helper()
		got, err := q.hub.PublicID(ctx, id, "chat", q.source, "1")
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	first := public(a)
	if !strings.HasPrefix(first, "chat_") || public(a) != first || public(b) == first {
		t.Fatalf("ids = %q, %q, %q", first, public(a), public(b))
	}
	// An id that is there already is only read: a list of chats must not write one by one.
	changes := func() (n int) {
		t.Helper()
		if err := q.db.QueryRow(`SELECT total_changes()`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if before := changes(); public(a) != first || changes() != before {
		t.Fatal("asking again wrote")
	}
	kind, source, ref, err := q.hub.Ref(ctx, a, first)
	if err != nil || kind != "chat" || source != q.source || ref != "1" {
		t.Fatalf("ref = %q, %d, %q, %v", kind, source, ref, err)
	}
	for _, c := range []struct {
		id     int64
		public string
	}{{b, first}, {a, "chat_nope"}} {
		if _, _, _, err := q.hub.Ref(ctx, c.id, c.public); !errors.Is(err, ErrNotFound) {
			t.Fatalf("%q: err = %v", c.public, err)
		}
	}
}

func TestDeliveriesAreLogged(t *testing.T) {
	t.Parallel()
	q := newQueue(t)
	q.exec(t, `UPDATE source_chats SET name = 'Team' WHERE ref = '1'`)
	id := q.listener(t, "Helper", "1", EventsCommands, EventsMessages)
	delivered := func(want int) {
		t.Helper()
		entries, err := q.s.Log(context.Background(), &id, 50)
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, e := range entries {
			if e.Action != "delivered" {
				continue
			}
			n++
			if e.ChatRef != "1" || e.ChatName != "Team" || e.Result != "ok" || e.SourceID == nil || *e.SourceID != q.source {
				t.Fatalf("entry = %+v", e)
			}
		}
		if n != want {
			t.Fatalf("delivered entries = %d, want %d", n, want)
		}
	}
	q.publish(t, q.said("c1", "!report"), true)
	delivered(0)
	q.take(t, id, "")
	delivered(1)
	q.take(t, id, "")
	delivered(1)
	q.publish(t, q.said("c2", "!report"), true)
	q.take(t, id, "")
	delivered(2)

	q.clock.Advance(61 * time.Second)
	q.publish(t, q.theirs("m1", "hi"), false)
	q.publish(t, q.theirs("m2", "hi"), false)
	q.take(t, id, "")
	delivered(3)
	q.publish(t, q.theirs("m3", "hi"), false)
	q.take(t, id, "")
	delivered(3)
}
