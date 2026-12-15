package sources

import (
	"context"
	"errors"
	"testing"
)

func TestASourceKeepsItsMessagesForTheDaysTheOwnerChose(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	src, _ := s.Create(ctx, New{Name: "WhatsApp", Kind: KindWhatsApp})
	if src.ArchiveDays != DefaultArchiveDays {
		t.Fatalf("default %d", src.ArchiveDays)
	}
	week := 7
	if src, _ = s.Update(ctx, src.ID, Patch{ArchiveDays: &week}); src.ArchiveDays != 7 {
		t.Fatalf("updated %d", src.ArchiveDays)
	}
	none := 0
	if src, _ = s.Update(ctx, src.ID, Patch{ArchiveDays: &none}); src.ArchiveDays != 0 {
		t.Fatalf("off %d", src.ArchiveDays)
	}
	for _, bad := range []int{-1, 366} {
		if _, err := s.Update(ctx, src.ID, Patch{ArchiveDays: &bad}); !errors.Is(err, ErrBadArchive) {
			t.Fatalf("%d: %v", bad, err)
		}
	}
}
