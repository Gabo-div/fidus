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
	decisions := []func(context.Context, int64, Manifest) error{s.ApprovePending, s.RejectPending}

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
	if i.Pending == nil || i.Pending.Description != "Reports" || !i.Manifest.same(base) {
		t.Fatalf("after deciding on a swapped request: %+v", i)
	}

	if err := s.RejectPending(ctx, id, described); err != nil {
		t.Fatal(err)
	}
	if i = declare(described); i.Pending != nil || !i.Manifest.same(base) {
		t.Fatalf("rejected request came back: %+v", i)
	}
	if i = declare(wider); i.Pending == nil || !i.Manifest.same(base) {
		t.Fatalf("a different request: %+v", i)
	}
	if err := s.ApprovePending(ctx, id, wider); err != nil {
		t.Fatal(err)
	}
	if i = get(t, s, id); i.Pending != nil || !i.Manifest.same(wider) {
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
		if err := s.SetLimits(ctx, id, l); !errors.Is(err, ErrLimits) {
			t.Errorf("%+v: err = %v", l, err)
		}
	}
	highest := Limits{60, 5000, 30, 20}
	if err := s.SetLimits(ctx, id, highest); err != nil {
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
	if err := s.Delete(ctx, id); err != nil {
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
