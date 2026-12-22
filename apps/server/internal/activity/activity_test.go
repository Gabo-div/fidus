package activity

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/testutil"
)

func source(t *testing.T, conn *sql.DB, name string) int64 {
	t.Helper()
	var id int64
	if err := conn.QueryRow(`INSERT INTO sources (name, kind, enabled, created_at, updated_at) VALUES (?, 'gmail', 0, 0, 0) RETURNING id`, name).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestRecordAndListNewestFirst(t *testing.T) {
	conn := testutil.DB(t)
	ctx := context.Background()
	base := testutil.NewClock().Now()
	for i, s := range []string{"first", "second", "third"} {
		if err := Record(ctx, conn, base.Add(time.Duration(i)*time.Minute), Entry{Kind: KindTaskCreated, Subject: s}); err != nil {
			t.Fatal(err)
		}
	}
	list, err := NewStore(conn, nil).List(ctx, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || list[0].Subject != "third" || list[1].Subject != "second" {
		t.Fatalf("got %+v", list)
	}
	if !list[0].At.Equal(base.Add(2 * time.Minute)) {
		t.Fatalf("at %v", list[0].At)
	}
}

func TestProposalsPerDayInTheOwnerTimezone(t *testing.T) {
	conn := testutil.DB(t)
	ctx := context.Background()
	caracas, _ := time.LoadLocation("America/Caracas")
	gmail := source(t, conn, "Gmail")
	tg := source(t, conn, "Telegram")
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, caracas)
	rec := func(at time.Time, kind Kind, src int64) {
		t.Helper()
		if err := Record(ctx, conn, at, Entry{Kind: kind, Subject: "x", SourceID: &src}); err != nil {
			t.Fatal(err)
		}
	}
	rec(now, KindTaskProposed, gmail)
	rec(now.Add(-time.Hour), KindFactProposed, tg)
	rec(time.Date(2026, 12, 10, 23, 30, 0, 0, caracas), KindTaskProposed, gmail)
	rec(time.Date(2026, 12, 1, 9, 0, 0, 0, caracas), KindTaskProposed, gmail)
	if err := Record(ctx, conn, now, Entry{Kind: KindTaskCreated, Subject: "owner"}); err != nil {
		t.Fatal(err)
	}

	s := NewStore(conn, func() time.Time { return now })
	stats, err := s.Proposals(ctx, 3, caracas)
	if err != nil {
		t.Fatal(err)
	}
	want := []Day{{Date: "2026-12-09", Count: 0}, {Date: "2026-12-10", Count: 1}, {Date: "2026-12-11", Count: 2}}
	if len(stats.Days) != 3 {
		t.Fatalf("days %+v", stats.Days)
	}
	for i := range want {
		if stats.Days[i] != want[i] {
			t.Fatalf("day %d: got %+v want %+v", i, stats.Days[i], want[i])
		}
	}
	bySource := map[int64]SourceCount{}
	for _, c := range stats.Sources {
		bySource[c.SourceID] = c
	}
	if bySource[gmail].Tasks != 2 || bySource[gmail].Facts != 0 || bySource[tg].Facts != 1 {
		t.Fatalf("sources %+v", stats.Sources)
	}
}

func TestOfTaskListsEveryKindNewestFirst(t *testing.T) {
	conn := testutil.DB(t)
	ctx := context.Background()
	base := testutil.NewClock().Now()
	var one, two int64
	for _, id := range []*int64{&one, &two} {
		if err := conn.QueryRow(`INSERT INTO tasks (title, status, position, created_at, updated_at) VALUES ('t', 'todo', 1, 0, 0) RETURNING id`).Scan(id); err != nil {
			t.Fatal(err)
		}
	}
	for i, e := range []Entry{
		{Kind: KindTaskCreated, Subject: "created", TaskID: &one},
		{Kind: KindTaskUpdated, Subject: "updated", TaskID: &one},
		{Kind: KindTaskCreated, Subject: "other task", TaskID: &two},
		{Kind: KindTaskMoved, Subject: "moved", TaskID: &one},
	} {
		if err := Record(ctx, conn, base.Add(time.Duration(i)*time.Minute), e); err != nil {
			t.Fatal(err)
		}
	}
	list, err := NewStore(conn, nil).OfTask(ctx, one)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 3 || list[0].Subject != "moved" || list[1].Subject != "updated" || list[2].Subject != "created" {
		t.Fatalf("got %+v", list)
	}
}
