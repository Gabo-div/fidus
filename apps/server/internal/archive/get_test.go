package archive

import (
	"context"
	"testing"
	"time"
)

func TestGetOpensOnlyKeptMessagesFromTheSourcesItIsGiven(t *testing.T) {
	s, clock, a, b, _ := setup(t)
	ctx := context.Background()
	s.Add(ctx, a, 30, []Entry{entry("wa-new", "Familia", "Laura", "hoy", clock.Now().Add(-time.Hour)), entry("wa-old", "Familia", "Laura", "hace mucho", clock.Now().Add(-20*24*time.Hour))})
	s.Add(ctx, b, 30, []Entry{entry("mail-1", "Inbox", "Ana", "otra fuente", clock.Now().Add(-time.Hour))})
	all, _ := s.Search(ctx, []Scope{{SourceID: a, Days: 30}, {SourceID: b, Days: 30}}, Query{})
	ids := make([]int64, len(all))
	for i, f := range all {
		ids[i] = f.ID
	}
	got, err := s.Get(ctx, []Scope{{SourceID: a, Days: 7}}, ids)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ExternalID != "wa-new" || got[0].Body != "hoy" || got[0].SourceID != a {
		t.Fatalf("got %+v", got)
	}
}
