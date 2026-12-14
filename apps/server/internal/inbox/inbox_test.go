package inbox

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/ingest"
	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
	"github.com/Gabo-div/n8n-assistant/server/internal/tasks"
	"github.com/Gabo-div/n8n-assistant/server/internal/testutil"
)

func setup(t *testing.T) (*Store, sources.Source, sources.Source) {
	t.Helper()
	conn := testutil.DB(t)
	clock := testutil.NewClock()
	srcs := sources.NewStore(conn, clock.Now)
	ctx := context.Background()
	a, _ := srcs.Create(ctx, sources.New{Name: "Phone", Kind: sources.KindWhatsApp})
	b, _ := srcs.Create(ctx, sources.New{Name: "Work phone", Kind: sources.KindWhatsApp})
	return NewStore(conn, clock.Now), a, b
}

func msg(id string) ingest.Message {
	return ingest.Message{ExternalID: id, ChatRef: "c1", ChatName: "Ana", ChatKind: sources.ChatPerson, Author: "Ana", Body: "hi " + id,
		SentAt: time.Date(2026, 12, 11, 9, 0, 0, 0, time.UTC), Kind: tasks.ContextMessage}
}

func TestPollReturnsWhatArrivedForThatSourceInOrder(t *testing.T) {
	s, a, b := setup(t)
	ctx := context.Background()
	s.Add(ctx, a.ID, msg("1"))
	s.Add(ctx, b.ID, msg("other"))
	s.Add(ctx, a.ID, msg("2"))

	batch, err := s.Poll(ctx, a, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(batch.Messages) != 2 || batch.Messages[0].ExternalID != "1" || batch.Messages[1].ExternalID != "2" {
		t.Fatalf("messages %+v", batch.Messages)
	}
	if got := batch.Messages[0]; got.Body != "hi 1" || got.ChatKind != sources.ChatPerson || !got.SentAt.Equal(msg("1").SentAt) {
		t.Fatalf("round trip lost fields: %+v", got)
	}
	if batch.Cursor == "" || batch.Credentials != nil || !batch.Buffered {
		t.Fatalf("batch %+v", batch)
	}
}

func TestPollKeepsMessagesUntilTheCursorMovesPastThem(t *testing.T) {
	s, a, _ := setup(t)
	ctx := context.Background()
	s.Add(ctx, a.ID, msg("1"))

	first, _ := s.Poll(ctx, a, nil, "")
	again, _ := s.Poll(ctx, a, nil, "")
	if len(again.Messages) != 1 || again.Cursor != first.Cursor {
		t.Fatalf("an unacknowledged message must be returned again: %+v", again)
	}

	s.Add(ctx, a.ID, msg("2"))
	next, _ := s.Poll(ctx, a, nil, first.Cursor)
	if len(next.Messages) != 1 || next.Messages[0].ExternalID != "2" {
		t.Fatalf("after the cursor only new messages: %+v", next.Messages)
	}
	if n := s.count(ctx, a.ID); n != 1 {
		t.Fatalf("acknowledged rows should be pruned, %d left", n)
	}
}

func TestPollWithNothingNewKeepsTheCursor(t *testing.T) {
	s, a, _ := setup(t)
	batch, err := s.Poll(context.Background(), a, nil, "7")
	if err != nil || len(batch.Messages) != 0 || batch.Cursor != "7" {
		t.Fatalf("batch %+v err %v", batch, err)
	}
}

func TestPollReturnsAtMostOneLimit(t *testing.T) {
	s, a, _ := setup(t)
	ctx := context.Background()
	for i := 0; i < Limit+3; i++ {
		s.Add(ctx, a.ID, msg("x"))
	}
	first, _ := s.Poll(ctx, a, nil, "")
	rest, _ := s.Poll(ctx, a, nil, first.Cursor)
	if len(first.Messages) != Limit || len(rest.Messages) != 3 {
		t.Fatalf("got %d then %d", len(first.Messages), len(rest.Messages))
	}
}

func TestClearDropsEverythingForASource(t *testing.T) {
	s, a, b := setup(t)
	ctx := context.Background()
	s.Add(ctx, a.ID, msg("1"))
	s.Add(ctx, b.ID, msg("2"))
	if err := s.Clear(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	if s.count(ctx, a.ID) != 0 || s.count(ctx, b.ID) != 1 {
		t.Fatal("clear touched the wrong source")
	}
}

func (s *Store) count(ctx context.Context, sourceID int64) int {
	var n int
	s.db.QueryRowContext(ctx, `SELECT count(*) FROM inbox WHERE source_id = ?`, sourceID).Scan(&n)
	return n
}

func TestPollStopsAtTheSizeLimit(t *testing.T) {
	s, a, _ := setup(t)
	ctx := context.Background()
	m := msg("x")
	m.Body = strings.Repeat("a", 400)
	payload, _ := json.Marshal(m)
	s.maxBytes = 2*len(payload) + 10
	for i := 0; i < 5; i++ {
		s.Add(ctx, a.ID, m)
	}
	first, _ := s.Poll(ctx, a, nil, "")
	rest, _ := s.Poll(ctx, a, nil, first.Cursor)
	if len(first.Messages) != 2 || len(rest.Messages) != 2 {
		t.Fatalf("got %d then %d", len(first.Messages), len(rest.Messages))
	}
	s.maxBytes = 10
	one, _ := s.Poll(ctx, a, nil, rest.Cursor)
	if len(one.Messages) != 1 {
		t.Fatalf("a message larger than the limit still goes alone: %d", len(one.Messages))
	}
}
