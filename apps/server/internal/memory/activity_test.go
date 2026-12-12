package memory

import (
	"context"
	"testing"

	"github.com/Gabo-div/n8n-assistant/server/internal/activity"
	"github.com/Gabo-div/n8n-assistant/server/internal/testutil"
)

func TestProposedFactsKeepTheirSourceAndAreRecorded(t *testing.T) {
	conn := testutil.DB(t)
	s := NewStore(conn, testutil.NewClock().Now)
	ctx := context.Background()
	var src int64
	if err := conn.QueryRow(`INSERT INTO sources (name, kind, enabled, area, created_at, updated_at) VALUES ('Telegram', 'telegram', 0, '', 0, 0) RETURNING id`).Scan(&src); err != nil {
		t.Fatal(err)
	}
	f, err := s.Create(ctx, New{Text: "Su hermana cumple el 3 de marzo", Source: "Telegram", SourceID: &src})
	if err != nil {
		t.Fatal(err)
	}
	if f.SourceID == nil || *f.SourceID != src || f.Status != StatusProposed {
		t.Fatalf("fact %+v", f)
	}
	if _, err := s.Confirm(ctx, f.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Create(ctx, New{Text: "owner fact", Status: StatusConfirmed, Source: "owner"}); err != nil {
		t.Fatal(err)
	}
	list, _ := activity.NewStore(conn, nil).List(ctx, 10)
	if len(list) != 2 || list[1].Kind != activity.KindFactProposed || list[0].Kind != activity.KindFactConfirmed || *list[1].SourceID != src {
		t.Fatalf("activity %+v", list)
	}
}
