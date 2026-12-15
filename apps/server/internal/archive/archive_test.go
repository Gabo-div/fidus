package archive

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/secretbox"
	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
	"github.com/Gabo-div/n8n-assistant/server/internal/testutil"
)

func setup(t *testing.T) (*Store, *testutil.Clock, int64, int64, func(string) string) {
	t.Helper()
	conn := testutil.DB(t)
	clock := testutil.NewClock()
	box, _ := secretbox.New(bytes.Repeat([]byte{2}, secretbox.KeySize))
	srcs := sources.NewStore(conn, clock.Now)
	a, _ := srcs.Create(context.Background(), sources.New{Name: "WhatsApp", Kind: sources.KindWhatsApp})
	b, _ := srcs.Create(context.Background(), sources.New{Name: "Gmail", Kind: sources.KindGmail})
	raw := func(q string) string {
		var out []byte
		conn.QueryRow(q).Scan(&out)
		return string(out)
	}
	return New(conn, box, clock.Now), clock, a.ID, b.ID, raw
}

func entry(id, chat, author, body string, at time.Time) Entry {
	return Entry{ExternalID: id, ChatRef: chat + "-ref", ChatName: chat, Author: author, Body: body, SentAt: at}
}

func TestMessagesAreKeptSealedAndOnce(t *testing.T) {
	s, clock, a, _, raw := setup(t)
	ctx := context.Background()
	m := entry("wa-1", "Familia", "Laura", "El asado es el sábado", clock.Now().Add(-time.Hour))
	m.Link = "https://example.com/1"
	if err := s.Add(ctx, a, 30, []Entry{m, m}); err != nil {
		t.Fatal(err)
	}
	if err := s.Add(ctx, a, 30, []Entry{m}); err != nil {
		t.Fatal(err)
	}
	if n, _ := s.Count(ctx, []int64{a}); n != 1 {
		t.Fatalf("kept %d", n)
	}
	if blob := raw(`SELECT sealed FROM archived_messages`); strings.Contains(blob, "asado") || strings.Contains(blob, "Laura") || strings.Contains(blob, "Familia") {
		t.Fatal("the message is stored in the clear")
	}
	got, err := s.Search(ctx, []Scope{{SourceID: a, Days: 30}}, Query{Words: "ASADO"})
	if err != nil || len(got) != 1 {
		t.Fatalf("search %+v %v", got, err)
	}
	f := got[0]
	if f.ExternalID != "wa-1" || f.ChatName != "Familia" || f.Author != "Laura" || f.Link != "https://example.com/1" || f.SourceID != a || !f.SentAt.Equal(m.SentAt) {
		t.Fatalf("found %+v", f)
	}
}

func TestSearchStaysInTheSourcesItIsGiven(t *testing.T) {
	s, clock, a, b, _ := setup(t)
	ctx := context.Background()
	s.Add(ctx, a, 30, []Entry{entry("1", "Familia", "Laura", "factura del gas", clock.Now())})
	s.Add(ctx, b, 30, []Entry{entry("2", "Inbox", "Banco", "factura de la tarjeta", clock.Now())})
	got, _ := s.Search(ctx, []Scope{{SourceID: a, Days: 30}}, Query{Words: "factura"})
	if len(got) != 1 || got[0].ExternalID != "1" {
		t.Fatalf("found %+v", got)
	}
	if got, _ := s.Search(ctx, nil, Query{Words: "factura"}); len(got) != 0 {
		t.Fatalf("no sources found %+v", got)
	}
}

func TestSearchFiltersByWordsChatAndDaysNewestFirst(t *testing.T) {
	s, clock, a, _, _ := setup(t)
	ctx := context.Background()
	now := clock.Now()
	s.Add(ctx, a, 30, []Entry{
		entry("old", "Trabajo", "Ana", "reunión de presupuesto", now.Add(-10*24*time.Hour)),
		entry("new", "Trabajo", "Ana", "Reunión mañana, presupuesto listo", now.Add(-time.Hour)),
		entry("fam", "Familia", "Laura", "presupuesto del viaje", now.Add(-2*time.Hour)),
	})
	got, _ := s.Search(ctx, []Scope{{SourceID: a, Days: 30}}, Query{Words: "presupuesto reunión"})
	if len(got) != 2 || got[0].ExternalID != "new" || got[1].ExternalID != "old" {
		t.Fatalf("words %+v", got)
	}
	if got, _ := s.Search(ctx, []Scope{{SourceID: a, Days: 30}}, Query{Words: "presupuesto", Chat: "famil"}); len(got) != 1 || got[0].ExternalID != "fam" {
		t.Fatalf("chat %+v", got)
	}
	if got, _ := s.Search(ctx, []Scope{{SourceID: a, Days: 30}}, Query{Days: 3}); len(got) != 2 {
		t.Fatalf("days %+v", got)
	}
	if got, _ := s.Search(ctx, []Scope{{SourceID: a, Days: 30}}, Query{Limit: 1}); len(got) != 1 || got[0].ExternalID != "new" {
		t.Fatalf("limit %+v", got)
	}
}

func TestOldMessagesGoAndAZeroRetentionKeepsNothing(t *testing.T) {
	s, clock, a, b, _ := setup(t)
	ctx := context.Background()
	now := clock.Now()
	s.Add(ctx, a, 7, []Entry{entry("too-old", "x", "y", "z", now.Add(-8*24*time.Hour)), entry("fresh", "x", "y", "z", now)})
	if n, _ := s.Count(ctx, []int64{a}); n != 1 {
		t.Fatalf("kept %d", n)
	}
	s.Add(ctx, b, 0, []Entry{entry("1", "x", "y", "z", now)})
	if n, _ := s.Count(ctx, []int64{b}); n != 0 {
		t.Fatalf("a source that keeps nothing kept %d", n)
	}
	clock.Advance(3 * 24 * time.Hour)
	if got, _ := s.Search(ctx, []Scope{{SourceID: a, Days: 2}}, Query{}); len(got) != 0 {
		t.Fatalf("a shorter retention still shows %+v", got)
	}
	if n, _ := s.Count(ctx, []int64{a}); n != 0 {
		t.Fatalf("what the retention left out is still on disk: %d", n)
	}
}
