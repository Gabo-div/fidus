package integrations

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func (d desk) confirm(t *testing.T, id int64, description string) (Confirmation, int64) {
	t.Helper()
	c, err := d.out.Confirm(context.Background(), id, description)
	if err != nil {
		t.Fatal(err)
	}
	list := d.approvals(t)
	return c, list[len(list)-1].ID
}

func (d desk) collected(t *testing.T, id int64, confirmation string, wait time.Duration) Confirmation {
	t.Helper()
	c, err := d.out.Confirmation(context.Background(), id, confirmation, wait, nil)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestConfirmations(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	must := func(t *testing.T, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}

	t.Run("who and what", func(t *testing.T) {
		t.Parallel()
		d := newDesk(t)
		id := d.program(t, "Helper", nil, SendReply)
		for name, description := range map[string]string{
			"nothing": "", "spaces": "   ", "too long": strings.Repeat("é", 501), "two lines": "a\nb", "invisible": "a\u202eb",
			// Neither control nor format characters, and they break a line or show as nothing.
			"line separator": "a\u2028b", "paragraph separator": "a\u2029b", "joiner": "a\u034fb", "leading filler": "a\u115fb",
			"vowel filler": "a\u1160b", "filler": "a\u3164b", "half filler": "a\uffa0b", "blank braille": "a\u2800b",
		} {
			var bad InputError
			if _, err := d.out.Confirm(ctx, id, description); !errors.As(err, &bad) || bad.Msg == "" {
				t.Errorf("%s: err = %v", name, err)
			}
		}
		keyless := d.integration(t, "No key", false, nil, SendReply)
		grantless := declaring(t, d.s, "No grant", report())
		if _, _, err := d.s.IssueKey(ctx, grantless, 0, WithCode); err != nil {
			t.Fatal(err)
		}
		for _, who := range []int64{keyless, grantless} {
			if _, err := d.out.Confirm(ctx, who, "do it"); !refusedFor(err, "capability") {
				t.Errorf("%d: err = %v", who, err)
			}
		}
		if _, err := d.out.Confirm(ctx, 999, "do it"); !errors.Is(err, ErrNotFound) {
			t.Errorf("no integration: %v", err)
		}
		long := strings.Repeat("é", 500)
		c, request := d.confirm(t, id, long)
		if !strings.HasPrefix(c.ID, "conf_") || c.State != ConfirmationWaiting || c.Description != long ||
			!c.ExpiresAt.Equal(d.clock.Now().Add(10*time.Minute)) {
			t.Fatalf("confirmation = %+v", c)
		}
		list := d.approvals(t)
		if a := list[0]; len(list) != 1 || a.ID != request || a.Kind != ApprovalConfirmation || a.Text != long || a.IntegrationName != "Helper" ||
			a.SourceID != nil || a.SourceName != "" || a.ChatName != "" || a.File != nil {
			t.Fatalf("approvals = %+v", list)
		}
		other := d.program(t, "Other", nil, SendReply)
		for who, confirmation := range map[int64]string{other: c.ID, id: "conf_nope"} {
			if _, err := d.out.Confirmation(ctx, who, confirmation, 0, nil); !errors.Is(err, ErrNotFound) {
				t.Errorf("%s: err = %v", confirmation, err)
			}
		}
	})

	t.Run("answers", func(t *testing.T) {
		t.Parallel()
		d := newDesk(t)
		id := d.program(t, "Helper", nil, SendReply)
		c, request := d.confirm(t, id, "restart the server")
		if got := d.collected(t, id, c.ID, time.Millisecond); got.State != ConfirmationWaiting {
			t.Fatalf("got = %+v", got)
		}
		// Two polls at once: one of them gets to use it.
		var wg sync.WaitGroup
		got := make([]Confirmation, 2)
		errs := make([]error, 2)
		for n := range got {
			wg.Go(func() { got[n], errs[n] = d.out.Confirmation(ctx, id, c.ID, settles, nil) })
		}
		time.Sleep(20 * time.Millisecond)
		began := time.Now()
		must(t, d.out.Approve(ctx, request))
		wg.Wait()
		if time.Since(began) > 10*time.Second || errs[0] != nil || errs[1] != nil {
			t.Fatalf("not woken: %v %v", time.Since(began), errs)
		}
		states := map[ConfirmationState]int{got[0].State: 1}
		states[got[1].State]++
		if states[ConfirmationApproved] != 1 || states[ConfirmationUsed] != 1 {
			t.Fatalf("got = %+v", got)
		}
		for _, g := range got {
			if g.State == ConfirmationApproved && (g.Description != "restart the server" || g.ID != c.ID) {
				t.Fatalf("approved = %+v", g)
			}
		}
		if got := d.collected(t, id, c.ID, settles); got.State != ConfirmationUsed {
			t.Fatalf("again = %+v", got)
		}

		no, request := d.confirm(t, id, "delete it all")
		must(t, d.out.Reject(ctx, request))
		late, _ := d.confirm(t, id, "too slow")
		uncollected, request := d.confirm(t, id, "approved and left")
		must(t, d.out.Approve(ctx, request))
		d.clock.Advance(10 * time.Minute)
		for _, c := range []struct {
			id   string
			want ConfirmationState
		}{{no.ID, ConfirmationRejected}, {late.ID, ConfirmationExpired}, {uncollected.ID, ConfirmationExpired}} {
			for range 2 {
				if got := d.collected(t, id, c.id, 0); got.State != c.want {
					t.Errorf("got = %+v, want %s", got, c.want)
				}
			}
		}

		// The words go 10 minutes after the decision, and the row after a day.
		count := func(where string) (n int) {
			must(t, d.db.QueryRow(`SELECT COUNT(*) FROM integration_approvals WHERE `+where).Scan(&n))
			return n
		}
		d.clock.Advance(10 * time.Minute)
		must(t, d.s.Tidy(ctx))
		if n := count(`content IS NOT NULL`); n != 0 || count(`TRUE`) != 4 {
			t.Fatalf("content kept by %d of %d", n, count(`TRUE`))
		}
		d.clock.Advance(24 * time.Hour)
		must(t, d.s.Tidy(ctx))
		if n := count(`TRUE`); n != 0 {
			t.Fatalf("rows = %d", n)
		}
	})

	t.Run("worth nothing after a change", func(t *testing.T) {
		t.Parallel()
		for _, c := range []struct {
			name   string
			change func(*testing.T, *desk, int64)
		}{
			{"paused and resumed", func(t *testing.T, d *desk, id int64) {
				must(t, d.s.Pause(ctx, id, ""))
				_, err := d.out.Confirm(ctx, id, "while paused")
				if !refusedFor(err, "paused") {
					t.Fatalf("asking while paused: %v", err)
				}
				var waiting string
				must(t, d.db.QueryRow(`SELECT public_id FROM integration_approvals`).Scan(&waiting))
				if _, err := d.out.Confirmation(ctx, id, waiting, 0, nil); !refusedFor(err, "paused") {
					t.Fatalf("collecting while paused: %v", err)
				}
				must(t, d.s.Resume(ctx, id))
			}},
			{"all paused and resumed", func(t *testing.T, d *desk, _ int64) {
				must(t, d.s.PauseAll(ctx, true))
				must(t, d.s.PauseAll(ctx, false))
			}},
			{"grant narrowed", func(t *testing.T, d *desk, id int64) {
				d.grantOn(t, id, d.source, true, []string{"1"}, SendReply)
			}},
			{"grant removed and given again", func(t *testing.T, d *desk, id int64) {
				must(t, d.s.RemoveGrant(ctx, id, d.source))
				d.grantOn(t, id, d.source, true, nil, SendReply)
			}},
			{"key revoked and another issued", func(t *testing.T, d *desk, id int64) {
				must(t, d.s.RevokeKeys(ctx, id))
				_, _, err := d.s.IssueKey(ctx, id, 0, WithCode)
				must(t, err)
			}},
			{"account switched", func(t *testing.T, d *desk, id int64) {
				store := d.accounts
				d.exec(t, `UPDATE sources SET account = '+1000'`)
				_, err := store.Connect(ctx, d.source, "+2000", nil)
				must(t, err)
				d.exec(t, `INSERT INTO source_chats (source_id, ref, name, kind) VALUES (?, '1', 'Team', 'group')`, d.source)
				d.grantOn(t, id, d.source, true, nil, SendReply)
			}},
			{"source deleted", func(t *testing.T, d *desk, id int64) {
				second := d.another(t)
				d.grantOn(t, id, second, true, nil, SendReply)
				must(t, d.accounts.Delete(ctx, d.source))
			}},
			{"restart", func(t *testing.T, d *desk, _ int64) {
				d.out = d.outbox()
				start(t, d.out)
			}},
		} {
			t.Run(c.name, func(t *testing.T) {
				t.Parallel()
				desk := newDesk(t)
				d := &desk
				id := d.program(t, "Helper", nil, SendReply, SendStart)
				approved, request := d.confirm(t, id, "restart the server")
				must(t, d.out.Approve(ctx, request))
				c.change(t, d, id)
				if got := d.collected(t, id, approved.ID, 0); got.State != ConfirmationExpired {
					t.Fatalf("got = %+v", got)
				}
			})
		}
	})

	t.Run("thirty an hour", func(t *testing.T) {
		t.Parallel()
		d := newDesk(t)
		id := d.program(t, "Helper", nil, SendReply)
		for n := range 30 {
			_, request := d.confirm(t, id, "step "+strconv.Itoa(n))
			must(t, d.out.Approve(ctx, request))
		}
		if _, err := d.out.Confirm(ctx, id, "one more"); !refusedFor(err, "rate") {
			t.Fatalf("31st: %v", err)
		}
		d.clock.Advance(time.Hour)
		d.confirm(t, id, "one more")
	})
}
