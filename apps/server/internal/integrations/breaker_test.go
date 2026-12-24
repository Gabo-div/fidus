package integrations

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/transport"
)

func TestBreaker(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	// writer sends n messages to chat "1", slowly enough for the limits.
	writer := func(t *testing.T) (desk, int64, func(int)) {
		t.Helper()
		d := newDesk(t)
		id := d.program(t, "Helper", []string{"1"}, SendStart)
		chat := d.chat(t, id, "1")
		keys := 0
		return d, id, func(n int) {
			t.Helper()
			for range n {
				keys++
				d.clock.Advance(7 * time.Second)
				d.post(t, id, SendInput{Key: strconv.Itoa(keys), Chat: chat, Text: "ping"}, settles)
			}
		}
	}
	paused := func(t *testing.T, d desk, id int64, want bool) string {
		t.Helper()
		i, err := d.s.Get(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if i.Paused != want {
			t.Fatalf("paused = %v (%q), want %v", i.Paused, i.PauseReason, want)
		}
		return i.PauseReason
	}
	named := func(t *testing.T, reason string) {
		t.Helper()
		if reason == "" || strings.Contains(reason, "Team") {
			t.Fatalf("reason = %q", reason)
		}
	}
	resume := func(t *testing.T, d desk, id int64) {
		t.Helper()
		if err := d.s.Resume(ctx, id); err != nil {
			t.Fatal(err)
		}
	}

	t.Run("nobody writing", func(t *testing.T) {
		t.Parallel()
		d, id, send := writer(t)
		send(19)
		d.publish(t, d.theirs("m1", "hi"), false)
		send(19)
		d.publish(t, d.said("own1", "hi"), false)
		send(19)
		// Its own message coming back is nobody writing.
		d.publish(t, d.said("s57", "ping"), true)
		paused(t, d, id, false)
		send(1)
		named(t, paused(t, d, id, true))
		if d.platform.calls() != 58 {
			t.Fatalf("calls = %d", d.platform.calls())
		}
		resume(t, d, id)
		send(19)
		paused(t, d, id, false)
	})

	t.Run("failures in a row", func(t *testing.T) {
		t.Parallel()
		d, id, send := writer(t)
		d.platform.fail(transport.ErrRefused)
		send(9)
		d.platform.fail(nil)
		send(1)
		d.platform.fail(transport.ErrRefused)
		send(9)
		d.platform.fail(context.DeadlineExceeded)
		send(1)
		paused(t, d, id, false)
		// Nothing the platform refused.
		for _, err := range []error{transport.ErrNotConnected, transport.ErrNotSent, transport.ErrUnknownChat} {
			d.platform.fail(err)
			send(1)
		}
		paused(t, d, id, false)
		d.platform.fail(transport.ErrRefused)
		send(1)
		named(t, paused(t, d, id, true))
		resume(t, d, id)
		send(9)
		paused(t, d, id, false)
	})

	t.Run("what was not granted", func(t *testing.T) {
		t.Parallel()
		d, id, _ := writer(t)
		ask := func(n int) {
			t.Helper()
			for k := range n {
				d.clock.Advance(time.Second)
				call := d.send(id, "1")
				call.Op = OpHistory // not granted
				if k%2 == 0 {
					call = d.send(id, "2")
				}
				d.authorize(t, call)
			}
		}
		ask(19)
		d.clock.Advance(10 * time.Minute)
		ask(19)
		paused(t, d, id, false)
		ask(1)
		named(t, paused(t, d, id, true))
		resume(t, d, id)
		ask(19)
		paused(t, d, id, false)
		if _, err := d.out.Send(ctx, id, SendInput{Key: "x", Chat: d.chat(t, id, "2"), Text: "hi"}, 0); !refusedFor(err, "chat_not_granted") {
			t.Fatalf("err = %v", err)
		}
		named(t, paused(t, d, id, true))
	})

	t.Run("a deleted integration's count", func(t *testing.T) {
		t.Parallel()
		d, id, _ := writer(t)
		for range 19 {
			d.authorize(t, d.send(id, "2"))
		}
		if _, err := d.s.Delete(ctx, id); err != nil {
			t.Fatal(err)
		}
		next := d.program(t, "Next", []string{"1"}, SendStart)
		if next != id {
			t.Fatalf("id = %d, want %d again", next, id)
		}
		d.authorize(t, d.send(next, "2"))
		paused(t, d, next, false)
	})

	t.Run("a stranger costs no write", func(t *testing.T) {
		t.Parallel()
		d := newDesk(t)
		d.exec(t, `PRAGMA query_only = ON`)
		m := d.theirs("m1", "hi")
		m.ChatRef = "2"
		d.publish(t, m, false)
		d.publish(t, d.theirs("m2", "hi"), false)
	})

	t.Run("an earlier reason stays", func(t *testing.T) {
		t.Parallel()
		d, id, send := writer(t)
		send(19)
		release := d.platform.hold()
		got := d.post(t, id, SendInput{Key: "last", Chat: d.chat(t, id, "1"), Text: "ping"}, 0)
		for range 20 {
			<-d.platform.entered
		}
		if err := d.s.Pause(ctx, id, "mine"); err != nil {
			t.Fatal(err)
		}
		release()
		eventually(t, func() bool {
			now, err := d.out.Get(ctx, id, got.ID)
			if err != nil {
				t.Fatal(err)
			}
			return now.State == StateSent
		})
		if reason := paused(t, d, id, true); reason != "mine" {
			t.Fatalf("reason = %q", reason)
		}
	})
}
