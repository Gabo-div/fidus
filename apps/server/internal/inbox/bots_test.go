package inbox

import (
	"context"
	"testing"

	"github.com/Gabo-div/n8n-assistant/server/internal/testutil"
)

func TestABotNeverEntersTheInbox(t *testing.T) {
	conn := testutil.DB(t)
	s := NewStore(conn, testutil.NewClock().Now)
	ctx := context.Background()
	var bot int64
	if err := conn.QueryRow(`INSERT INTO sources (name, kind, enabled, created_at, updated_at)
		VALUES ('@b', 'telegram_bot', 1, 0, 0) RETURNING id`).Scan(&bot); err != nil {
		t.Fatal(err)
	}
	if err := s.Add(ctx, bot, msg("1")); err == nil {
		t.Error("Add took it")
	}
	if added, err := s.AddIfEnabled(ctx, bot, msg("2")); err != nil || added {
		t.Errorf("AddIfEnabled = %v, %v", added, err)
	}
	if n := s.count(ctx, bot); n != 0 {
		t.Fatalf("%d rows", n)
	}
}
