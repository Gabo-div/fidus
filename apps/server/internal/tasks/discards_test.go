package tasks

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/testutil"
)

func addAgent(t *testing.T, conn *sql.DB, name string) int64 {
	t.Helper()
	var id int64
	if err := conn.QueryRow(`INSERT INTO ai_providers (name, kind, base_url, model, created_at, updated_at) VALUES (?, 'openai', 'x', 'm', 0, 0) RETURNING id`, name).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func routedSource(t *testing.T, conn *sql.DB, agent int64) int64 {
	t.Helper()
	id := addSource(t, conn)
	if _, err := conn.Exec(`UPDATE sources SET provider_id = ? WHERE id = ?`, agent, id); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestDiscardIsKeptForTheAgentThatProposedIt(t *testing.T) {
	clock := testutil.NewClock()
	conn := testutil.DB(t)
	s := NewStore(conn, clock.Now)
	ctx := context.Background()
	work, home := addAgent(t, conn, "work"), addAgent(t, conn, "home")
	src := routedSource(t, conn, work)

	fromSource, _ := s.Create(ctx, New{Title: "newsletter promo", SourceID: &src})
	fromChat, _ := s.Create(ctx, New{Title: "buy milk", AgentID: &home})
	orphan, _ := s.Create(ctx, New{Title: "no agent"})
	for _, id := range []int64{fromSource.ID, fromChat.ID, orphan.ID} {
		if err := s.Discard(ctx, id); err != nil {
			t.Fatal(err)
		}
		clock.Advance(time.Minute)
	}

	got, err := s.Discards(ctx, work, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Title != "newsletter promo" || got[0].AgentID != work || got[0].Reason != ReasonNone {
		t.Fatalf("work discards %+v", got)
	}
	if got, _ := s.Discards(ctx, home, 10); len(got) != 1 || got[0].Title != "buy milk" {
		t.Fatalf("home discards %+v", got)
	}
	var n int
	conn.QueryRow(`SELECT COUNT(*) FROM discards`).Scan(&n)
	if n != 2 {
		t.Fatalf("a task no agent proposed taught nothing, got %d rows", n)
	}
}

func TestTheOwnerSaysWhyRightAfterDiscarding(t *testing.T) {
	clock := testutil.NewClock()
	conn := testutil.DB(t)
	s := NewStore(conn, clock.Now)
	ctx := context.Background()
	agent := addAgent(t, conn, "work")
	src := routedSource(t, conn, agent)
	p, _ := s.Create(ctx, New{Title: "promo", SourceID: &src})
	if err := s.Discard(ctx, p.ID); err != nil {
		t.Fatal(err)
	}

	if err := s.Explain(ctx, p.ID, "spam", ""); !errors.Is(err, ErrBadReason) {
		t.Fatalf("unknown reason: %v", err)
	}
	if err := s.Explain(ctx, p.ID, ReasonNoise, "  newsletters are never tasks  "); err != nil {
		t.Fatal(err)
	}
	got, _ := s.Discards(ctx, agent, 10)
	if got[0].Reason != ReasonNoise || got[0].Note != "newsletters are never tasks" {
		t.Fatalf("explained %+v", got[0])
	}
	if err := s.Explain(ctx, 999, ReasonNoise, ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("never discarded: %v", err)
	}

	clock.Advance(ExplainWindow + time.Second)
	if err := s.Explain(ctx, p.ID, ReasonDone, ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("too late to explain: %v", err)
	}
}

func TestDiscardsAreNewestFirstBoundedAndForgettable(t *testing.T) {
	clock := testutil.NewClock()
	conn := testutil.DB(t)
	s := NewStore(conn, clock.Now)
	ctx := context.Background()
	agent := addAgent(t, conn, "work")
	src := routedSource(t, conn, agent)
	for i := range MaxDiscards + 5 {
		p, _ := s.Create(ctx, New{Title: fmt.Sprintf("noise %d", i), SourceID: &src})
		if err := s.Discard(ctx, p.ID); err != nil {
			t.Fatal(err)
		}
		clock.Advance(time.Minute)
	}
	all, _ := s.Discards(ctx, agent, 1000)
	if len(all) != MaxDiscards || all[0].Title != fmt.Sprintf("noise %d", MaxDiscards+4) {
		t.Fatalf("kept %d, newest %q", len(all), all[0].Title)
	}
	if top, _ := s.Discards(ctx, agent, 3); len(top) != 3 {
		t.Fatalf("limit: %d", len(top))
	}

	if err := s.Forget(ctx, all[0].ID); err != nil {
		t.Fatal(err)
	}
	if err := s.Forget(ctx, all[0].ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("forget twice: %v", err)
	}
	if left, _ := s.Discards(ctx, agent, 1000); len(left) != MaxDiscards-1 {
		t.Fatalf("after forgetting: %d", len(left))
	}
}
