package integrations

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
	"github.com/Gabo-div/n8n-assistant/server/internal/testutil"
)

func setup(t *testing.T) (*Store, *sql.DB, *testutil.Clock) {
	t.Helper()
	db := testutil.DB(t)
	clock := testutil.NewClock()
	return NewStore(db, clock.Now), db, clock
}

func create(t *testing.T, s *Store, name string) Integration {
	t.Helper()
	i, err := s.Create(context.Background(), name, report())
	if err != nil {
		t.Fatal(err)
	}
	return i
}

func get(t *testing.T, s *Store, id int64) Integration {
	t.Helper()
	i, err := s.Get(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return i
}

func actions(t *testing.T, s *Store, id *int64) []string {
	t.Helper()
	entries, err := s.Log(context.Background(), id, 50)
	if err != nil {
		t.Fatal(err)
	}
	out := []string{}
	for _, e := range entries {
		out = append(out, e.Action+" "+e.IntegrationName)
	}
	return out
}

func TestCreate(t *testing.T) {
	t.Parallel()
	s, _, _ := setup(t)
	ctx := context.Background()
	for _, name := range []string{"  ", strings.Repeat("é", 61), "a\nb", "a\u202eb", "a\u200bb"} {
		if _, err := s.Create(ctx, name, report()); !errors.Is(err, ErrName) {
			t.Fatalf("name %q: err = %v", name, err)
		}
	}
	var refused ManifestError
	if _, err := s.Create(ctx, "Helper", commands("report")); !errors.As(err, &refused) {
		t.Fatalf("invalid manifest: err = %v", err)
	}
	i := create(t, s, "  Report helper ")
	if i.Name != "Report helper" || i.Paused || i.Pending != nil {
		t.Fatalf("integration = %+v", i)
	}
	if want := (Limits{PerMinute: 20, PerDay: 500, PerChatMinute: 10, NewChatsPerHour: 5}); i.Limits != want {
		t.Fatalf("limits = %+v", i.Limits)
	}
	for n := 2; n <= 20; n++ {
		create(t, s, fmt.Sprintf("Helper %d", n))
	}
	if _, err := s.Create(ctx, "One more", report()); !errors.Is(err, ErrTooMany) {
		t.Fatalf("21st: err = %v", err)
	}
}

func TestDeclareChangesNothingUntilApproved(t *testing.T) {
	t.Parallel()
	s, _, _ := setup(t)
	ctx := context.Background()
	two := func(first, second string, caps ...Capability) Manifest {
		return Manifest{Commands: []Command{{Name: first}, {Name: second}}, Capabilities: caps}
	}
	base := two("!a", "!b", EventsCommands, SendReply)
	reordered := two("!b", "!a", SendReply, EventsCommands)
	helped := two("!a", "!b", EventsCommands, SendReply)
	helped.Commands[0].Help = "Weekly report"
	wider := two("!a", "!b", EventsCommands, SendReply, SendStart)
	described := two("!a", "!b", EventsCommands, SendReply)
	described.Description = "Reports"

	created, err := s.Create(ctx, "Helper", base)
	if err != nil {
		t.Fatal(err)
	}
	id := created.ID
	declare := func(m Manifest) Integration {
		t.Helper()
		if err := s.Declare(ctx, id, m); err != nil {
			t.Fatal(err)
		}
		return get(t, s, id)
	}
	approve := func(ctx context.Context, id int64, seen Manifest) error {
		return s.ApprovePending(ctx, id, seen, WithCode)
	}
	decisions := []func(context.Context, int64, Manifest) error{approve, s.RejectPending}

	if i := declare(reordered); i.Pending != nil {
		t.Fatalf("order alone is pending: %+v", i.Pending)
	}
	for _, decide := range decisions {
		if err := decide(ctx, id, base); !errors.Is(err, ErrNoPending) {
			t.Fatalf("nothing pending: err = %v", err)
		}
	}
	var refused ManifestError
	if err := s.Declare(ctx, id, commands("report")); !errors.As(err, &refused) || get(t, s, id).Pending != nil {
		t.Fatalf("invalid manifest: err = %v", err)
	}
	if i := declare(helped); i.Pending == nil {
		t.Fatal("a new help text is not pending")
	}
	if i := declare(base); i.Pending != nil {
		t.Fatalf("withdrawn request is still pending: %+v", i.Pending)
	}

	declare(wider)
	declare(wider)
	// The program swaps the request after the owner has read it.
	declare(described)
	for _, decide := range decisions {
		if err := decide(ctx, id, wider); !errors.Is(err, ErrChanged) {
			t.Fatalf("swapped request: err = %v", err)
		}
	}
	i := get(t, s, id)
	if i.Pending == nil || i.Pending.Description != "Reports" || !i.Manifest.Same(base) {
		t.Fatalf("after deciding on a swapped request: %+v", i)
	}

	if err := s.RejectPending(ctx, id, described); err != nil {
		t.Fatal(err)
	}
	if i = declare(described); i.Pending != nil || !i.Manifest.Same(base) {
		t.Fatalf("rejected request came back: %+v", i)
	}
	if i = declare(wider); i.Pending == nil || !i.Manifest.Same(base) {
		t.Fatalf("a different request: %+v", i)
	}
	if err := s.ApprovePending(ctx, id, wider, WithCode); err != nil {
		t.Fatal(err)
	}
	if i = get(t, s, id); i.Pending != nil || !i.Manifest.Same(wider) {
		t.Fatalf("after approval: %+v", i)
	}
	// The rejection was judged against the manifest that has just been replaced.
	if i = declare(described); i.Pending == nil {
		t.Fatal("a request rejected before the approval is not pending")
	}

	want := []string{
		"created", "change_requested", "change_withdrawn", "change_requested", "change_requested",
		"change_rejected", "change_requested", "change_approved", "change_requested",
	}
	for n := range want {
		want[n] += " Helper"
	}
	slices.Reverse(want)
	if got := actions(t, s, &id); !slices.Equal(got, want) {
		t.Fatalf("log = %v", got)
	}
}

func TestPause(t *testing.T) {
	t.Parallel()
	s, db, clock := setup(t)
	ctx := context.Background()
	id := create(t, s, "Helper").ID
	if err := s.Pause(ctx, id, "too many failed sends"); err != nil {
		t.Fatal(err)
	}
	if i := get(t, s, id); !i.Paused || i.PauseReason != "too many failed sends" {
		t.Fatalf("paused = %+v", i)
	}
	if err := s.Resume(ctx, id); err != nil {
		t.Fatal(err)
	}
	if i := get(t, s, id); i.Paused || i.PauseReason != "" {
		t.Fatalf("resumed = %+v", i)
	}
	if err := s.PauseAll(ctx, true); err != nil {
		t.Fatal(err)
	}
	on, err := NewStore(db, clock.Now).AllPaused(ctx)
	if err != nil || !on {
		t.Fatalf("all paused = %v, %v", on, err)
	}
	if get(t, s, id).Paused {
		t.Fatal("pausing everything changed the integration's own state")
	}
}

func TestLimits(t *testing.T) {
	t.Parallel()
	s, _, _ := setup(t)
	ctx := context.Background()
	id := create(t, s, "Helper").ID
	for _, l := range []Limits{
		{61, 500, 10, 5}, {20, 5001, 10, 5}, {20, 500, 31, 5}, {20, 500, 10, 21}, {0, 500, 10, 5},
	} {
		for _, code := range []Code{NoCode, WithCode} {
			if err := s.SetLimits(ctx, id, l, code); !errors.Is(err, ErrLimits) {
				t.Errorf("%+v, code %v: err = %v", l, code, err)
			}
		}
	}
	highest := Limits{60, 5000, 30, 20}
	if err := s.SetLimits(ctx, id, highest, WithCode); err != nil {
		t.Fatal(err)
	}
	if got := get(t, s, id).Limits; got != highest {
		t.Fatalf("limits = %+v", got)
	}
}

func TestDeleteKeepsTheLog(t *testing.T) {
	t.Parallel()
	s, _, _ := setup(t)
	ctx := context.Background()
	id := create(t, s, "Helper").ID
	other := create(t, s, "Other").ID
	if got := actions(t, s, &id); !slices.Equal(got, []string{"created Helper"}) {
		t.Fatalf("one integration's log = %v", got)
	}
	if _, err := s.Delete(ctx, id); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(ctx, id); !errors.Is(err, ErrNotFound) {
		t.Fatalf("get: err = %v", err)
	}
	list, err := s.List(ctx)
	if err != nil || len(list) != 1 || list[0].ID != other {
		t.Fatalf("list = %+v, %v", list, err)
	}
	if got := actions(t, s, nil); !slices.Equal(got, []string{"deleted Helper", "created Other", "created Helper"}) {
		t.Fatalf("log = %v", got)
	}
}

func TestLogIsPruned(t *testing.T) {
	t.Parallel()
	s, _, clock := setup(t)
	ctx := context.Background()
	id := create(t, s, "Helper").ID
	clock.Advance(2 * 24 * time.Hour)
	if err := s.Pause(ctx, id, ""); err != nil {
		t.Fatal(err)
	}
	// Now the first entry is 91 days old and the second 89.
	clock.Advance(89 * 24 * time.Hour)
	if err := s.Resume(ctx, id); err != nil {
		t.Fatal(err)
	}
	if got := actions(t, s, nil); !slices.Equal(got, []string{"resumed Helper", "paused Helper"}) {
		t.Fatalf("log = %v", got)
	}
}

func TestApprovalNeedsACode(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	asking := func(commands []Command, caps ...Capability) Manifest {
		return Manifest{Commands: commands, Capabilities: caps}
	}
	ab := []Command{{Name: "!a"}, {Name: "!b"}}
	abc := append(slices.Clone(ab), Command{Name: "!c"})
	base := asking(ab, EventsCommands, SendReply, EventsMine)
	described := base
	described.Description = "Reports"
	helped := asking([]Command{{Name: "!a", Help: "Weekly"}, {Name: "!b"}}, base.Capabilities...)
	noReply := asking(ab, EventsCommands, EventsMine)
	oneCommand := asking(ab[:1], base.Capabilities...)

	// subject has base approved and a grant that lists all of it.
	subject := func(t *testing.T) (*Store, int64, int64) {
		t.Helper()
		s, db, clock := setup(t)
		wa := account(t, db, clock, sources.KindWhatsApp, group("1"))
		id := declaring(t, s, "Helper", base)
		grant(t, s, id, GrantInput{SourceID: wa, Chats: []string{"1"}, Capabilities: base.Capabilities})
		return s, id, wa
	}
	declare := func(t *testing.T, s *Store, id int64, m Manifest) {
		t.Helper()
		if err := s.Declare(ctx, id, m); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		name    string
		dropped *Manifest // approved before the request
		next    Manifest
		needs   bool
	}{
		{name: "a new command", next: asking(abc, base.Capabilities...), needs: true},
		{name: "a new capability", next: asking(ab, EventsCommands, SendReply, EventsMine, SendStart), needs: true},
		{name: "a dropped capability back", dropped: &noReply, next: base, needs: true},
		{name: "a dropped command back", dropped: &oneCommand, next: base, needs: true},
		{name: "a capability dropped", next: noReply},
		{name: "a command dropped", next: oneCommand},
		{name: "another description", next: described},
		{name: "another help text", next: helped},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			s, id, _ := subject(t)
			if c.dropped != nil {
				declare(t, s, id, *c.dropped)
				if err := s.ApprovePending(ctx, id, *c.dropped, NoCode); err != nil {
					t.Fatal(err)
				}
			}
			declare(t, s, id, c.next)
			before, logged := get(t, s, id), actions(t, s, &id)
			err := s.ApprovePending(ctx, id, c.next, NoCode)
			if c.needs {
				if !errors.Is(err, ErrNeedsCode) {
					t.Fatalf("err = %v", err)
				}
				after := get(t, s, id)
				if after.Pending == nil || !after.Manifest.Same(before.Manifest) || !slices.Equal(actions(t, s, &id), logged) {
					t.Fatalf("a refused approval changed things: %+v", after)
				}
				err = s.ApprovePending(ctx, id, c.next, WithCode)
			}
			if err != nil {
				t.Fatal(err)
			}
			if after := get(t, s, id); after.Pending != nil || !after.Manifest.Same(c.next) {
				t.Fatalf("after approval: %+v", after)
			}
		})
	}

	t.Run("other refusals come first", func(t *testing.T) {
		t.Parallel()
		s, id, wa := subject(t)
		wider := asking(abc, base.Capabilities...)
		holder := declaring(t, s, "Holder", asking(abc[2:], EventsCommands))
		grant(t, s, holder, GrantInput{SourceID: wa, Chats: []string{"1"}, Capabilities: []Capability{EventsCommands}})
		declare(t, s, id, wider)
		if err := s.ApprovePending(ctx, id, described, NoCode); !errors.Is(err, ErrChanged) {
			t.Fatalf("a request not read: err = %v", err)
		}
		var clash ClashError
		if err := s.ApprovePending(ctx, id, wider, NoCode); !errors.As(err, &clash) {
			t.Fatalf("a clash: err = %v", err)
		}
	})
}

func TestRaisingALimitNeedsACode(t *testing.T) {
	t.Parallel()
	s, _, _ := setup(t)
	ctx := context.Background()
	// A new integration has 20, 500, 10 and 5.
	for name, c := range map[string]struct {
		limits Limits
		needs  bool
	}{
		"more a minute":           {Limits{21, 500, 10, 5}, true},
		"more a day":              {Limits{20, 501, 10, 5}, true},
		"more a minute in a chat": {Limits{20, 500, 11, 5}, true},
		"more new chats":          {Limits{20, 500, 10, 6}, true},
		"one lower, one higher":   {Limits{19, 501, 10, 5}, true},
		"all lower":               {Limits{19, 499, 9, 4}, false},
		"the same":                {Limits{20, 500, 10, 5}, false},
	} {
		i := create(t, s, name)
		err := s.SetLimits(ctx, i.ID, c.limits, NoCode)
		if !c.needs {
			if got := get(t, s, i.ID).Limits; err != nil || got != c.limits {
				t.Errorf("%s: limits = %+v, err = %v", name, got, err)
			}
			continue
		}
		if got := get(t, s, i.ID).Limits; !errors.Is(err, ErrNeedsCode) || got != i.Limits {
			t.Errorf("%s: limits = %+v, err = %v", name, got, err)
		}
		if err := s.SetLimits(ctx, i.ID, c.limits, WithCode); err != nil || get(t, s, i.ID).Limits != c.limits {
			t.Errorf("%s with a code: %v", name, err)
		}
	}
}

func TestPausingTwiceKeepsTheReason(t *testing.T) {
	t.Parallel()
	s, _, _ := setup(t)
	ctx := context.Background()
	id := create(t, s, "Helper").ID
	for _, reason := range []string{"too many failed sends", ""} {
		if err := s.Pause(ctx, id, reason); err != nil {
			t.Fatal(err)
		}
	}
	if got := get(t, s, id).PauseReason; got != "too many failed sends" {
		t.Fatalf("reason = %q", got)
	}
	if got := actions(t, s, &id); !slices.Equal(got, []string{"paused Helper", "created Helper"}) {
		t.Fatalf("log = %v", got)
	}
}

func TestDeclareIsLimited(t *testing.T) {
	t.Parallel()
	s, _, clock := setup(t)
	ctx := context.Background()
	id := create(t, s, "Helper").ID
	wider := report()
	wider.Description = "Reports"
	// Each pair is a request and its withdrawal.
	for range 5 {
		for _, m := range []Manifest{wider, report()} {
			if err := s.Declare(ctx, id, m); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := s.Declare(ctx, id, wider); !errors.Is(err, ErrDeclares) {
		t.Fatalf("11th change: err = %v", err)
	}
	if i := get(t, s, id); i.Pending != nil {
		t.Fatalf("pending = %+v", i.Pending)
	}
	if err := s.Declare(ctx, id, report()); err != nil {
		t.Fatalf("the approved manifest: %v", err)
	}
	clock.Advance(time.Hour + time.Second)
	if err := s.Declare(ctx, id, wider); err != nil {
		t.Fatalf("an hour later: %v", err)
	}
}

// errOf is the error of a call that also answers something.
func errOf(_ int64, err error) error { return err }
