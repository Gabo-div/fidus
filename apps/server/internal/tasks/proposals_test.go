package tasks

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/activity"
	"github.com/Gabo-div/n8n-assistant/server/internal/testutil"
)

func storeWithDB(t *testing.T) (*Store, *sql.DB) {
	conn := testutil.DB(t)
	return NewStore(conn, testutil.NewClock().Now), conn
}

func addSource(t *testing.T, conn *sql.DB) int64 {
	t.Helper()
	var id int64
	if err := conn.QueryRow(`INSERT INTO sources (name, kind, enabled, area, created_at, updated_at) VALUES ('Gmail trabajo', 'gmail', 0, '', 0, 0) RETURNING id`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func kinds(t *testing.T, conn *sql.DB) []activity.Kind {
	t.Helper()
	list, err := activity.NewStore(conn, nil).List(context.Background(), 50)
	if err != nil {
		t.Fatal(err)
	}
	out := make([]activity.Kind, len(list))
	for i, e := range list {
		out[len(list)-1-i] = e.Kind
	}
	return out
}

func TestProposedTaskKeepsItsSourceAndContext(t *testing.T) {
	s, conn := storeWithDB(t)
	ctx := context.Background()
	src := addSource(t, conn)
	sent := time.Date(2026, 12, 11, 13, 14, 0, 0, time.UTC)
	task, err := s.Create(ctx, New{Title: "Revisar presupuesto", SourceID: &src, Context: []Context{
		{Kind: ContextEmail, Author: "Laura", Subject: "Presupuesto Q1", Body: "antes del viernes", Link: "https://mail.google.com/mail/u/0/#all/abc", SentAt: sent},
		{Kind: ContextMessage, Author: "Laura", Body: "¿Pudiste mirarlo?", SentAt: sent.Add(-time.Hour)},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if task.Status != StatusReview || task.SourceID == nil || *task.SourceID != src {
		t.Fatalf("task %+v", task)
	}
	got, items, err := s.Detail(ctx, task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != task.ID || len(items) != 2 {
		t.Fatalf("detail %+v %+v", got, items)
	}
	if items[0].Kind != ContextEmail || items[0].Subject != "Presupuesto Q1" || !items[0].SentAt.Equal(sent) || *items[0].SourceID != src {
		t.Fatalf("first item %+v", items[0])
	}
	if k := kinds(t, conn); len(k) != 1 || k[0] != activity.KindTaskProposed {
		t.Fatalf("activity %v", k)
	}
}

func TestOwnerTaskHasNoContext(t *testing.T) {
	s, conn := storeWithDB(t)
	ctx := context.Background()
	task, _ := s.Create(ctx, New{Title: "mine", Status: StatusTodo})
	_, items, err := s.Detail(ctx, task.ID)
	if err != nil || len(items) != 0 {
		t.Fatalf("items %+v err %v", items, err)
	}
	if k := kinds(t, conn); len(k) != 1 || k[0] != activity.KindTaskCreated {
		t.Fatalf("activity %v", k)
	}
	if _, _, err := s.Detail(ctx, 999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing: %v", err)
	}
}

func TestAcceptMovesAProposalToTheTopOfTodo(t *testing.T) {
	s, conn := storeWithDB(t)
	ctx := context.Background()
	existing, _ := s.Create(ctx, New{Title: "existing", Status: StatusTodo})
	proposal, _ := s.Create(ctx, New{Title: "proposal"})
	accepted, err := s.Accept(ctx, proposal.ID)
	if err != nil {
		t.Fatal(err)
	}
	if accepted.Status != StatusTodo || accepted.Position >= existing.Position {
		t.Fatalf("accepted %+v existing %+v", accepted, existing)
	}
	if _, err := s.Accept(ctx, proposal.ID); !errors.Is(err, ErrNotProposal) {
		t.Fatalf("second accept: %v", err)
	}
	if _, err := s.Accept(ctx, 999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing: %v", err)
	}
	if k := kinds(t, conn); k[len(k)-1] != activity.KindTaskAccepted {
		t.Fatalf("activity %v", k)
	}
}

func TestDiscardDeletesOnlyProposals(t *testing.T) {
	s, conn := storeWithDB(t)
	ctx := context.Background()
	mine, _ := s.Create(ctx, New{Title: "mine", Status: StatusTodo})
	if err := s.Discard(ctx, mine.ID); !errors.Is(err, ErrNotProposal) {
		t.Fatalf("discard owner task: %v", err)
	}
	proposal, _ := s.Create(ctx, New{Title: "noise", Context: []Context{{Kind: ContextMessage, Body: "hola", SentAt: time.Unix(1, 0)}}})
	if err := s.Discard(ctx, proposal.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(ctx, proposal.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("still there: %v", err)
	}
	var left int
	conn.QueryRow(`SELECT COUNT(*) FROM task_context`).Scan(&left)
	if left != 0 {
		t.Fatalf("context left behind: %d", left)
	}
	list, _ := activity.NewStore(conn, nil).List(ctx, 1)
	if list[0].Kind != activity.KindTaskDiscarded || list[0].Subject != "noise" {
		t.Fatalf("activity %+v", list[0])
	}
}

func TestMovingToAnotherColumnIsRecorded(t *testing.T) {
	s, conn := storeWithDB(t)
	ctx := context.Background()
	task, _ := s.Create(ctx, New{Title: "a", Status: StatusTodo})
	if _, err := s.Move(ctx, task.ID, StatusTodo, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Move(ctx, task.ID, StatusDoing, nil); err != nil {
		t.Fatal(err)
	}
	list, _ := activity.NewStore(conn, nil).List(ctx, 10)
	if len(list) != 2 || list[0].Kind != activity.KindTaskMoved || list[0].Detail != "doing" {
		t.Fatalf("activity %+v", list)
	}
}
