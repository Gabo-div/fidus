package sources

import (
	"context"
	"testing"
)

func TestEachSourceHasItsOwnSyncInterval(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	src, err := s.Create(ctx, New{Name: "Gmail", Kind: KindGmail, SyncMinutes: ptr(30)})
	if err != nil || src.SyncMinutes == nil || *src.SyncMinutes != 30 {
		t.Fatalf("created %+v %v", src, err)
	}
	plain, _ := s.Create(ctx, New{Name: "Other", Kind: KindGmail})
	if plain.SyncMinutes != nil {
		t.Fatalf("no interval means the default: %+v", plain)
	}

	src, _ = s.Update(ctx, src.ID, Patch{SyncMinutes: ptr(5)})
	if *src.SyncMinutes != 5 {
		t.Fatalf("updated %+v", src)
	}
	src, _ = s.Update(ctx, src.ID, Patch{Name: ptr("Renamed")})
	if src.SyncMinutes == nil || *src.SyncMinutes != 5 {
		t.Fatalf("an unrelated patch keeps the interval: %+v", src)
	}
	src, _ = s.Update(ctx, src.ID, Patch{ClearSyncMinutes: true})
	if src.SyncMinutes != nil {
		t.Fatalf("cleared %+v", src)
	}
}

func TestSyncIntervalMustBeSane(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	for _, bad := range []int{0, -1, 1441} {
		if _, err := s.Create(ctx, New{Name: "x", Kind: KindGmail, SyncMinutes: ptr(bad)}); err == nil {
			t.Errorf("%d minutes must be rejected", bad)
		}
	}
}

func TestSourcesKeepTheOwnersInstructions(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	src, err := s.Create(ctx, New{Name: "Work", Kind: KindGmail, Instructions: "I'm on support this week: HPC tickets first."})
	if err != nil || src.Instructions != "I'm on support this week: HPC tickets first." {
		t.Fatalf("%+v %v", src, err)
	}
	src, _ = s.Update(ctx, src.ID, Patch{Instructions: ptr("")})
	if src.Instructions != "" {
		t.Fatalf("cleared %+v", src)
	}
}
