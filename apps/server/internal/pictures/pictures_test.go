package pictures

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/testutil"
)

func TestPicturesAreFetchedOnceAndKeptForAWhile(t *testing.T) {
	clock := testutil.NewClock()
	c := &Cache{Dir: t.TempDir(), TTL: 24 * time.Hour, Now: clock.Now}
	calls := 0
	fetch := func(context.Context) ([]byte, error) {
		calls++
		return []byte("jpeg"), nil
	}
	ctx := context.Background()
	for range 2 {
		got, err := c.Get(ctx, 1, "123@s.whatsapp.net", fetch)
		if err != nil || string(got) != "jpeg" {
			t.Fatalf("%q %v", got, err)
		}
	}
	if calls != 1 {
		t.Fatalf("fetched %d times", calls)
	}
	clock.Advance(25 * time.Hour)
	c.Get(ctx, 1, "123@s.whatsapp.net", fetch)
	if calls != 2 {
		t.Fatal("an old picture is fetched again")
	}
	if _, err := c.Get(ctx, 2, "123@s.whatsapp.net", fetch); err != nil || calls != 3 {
		t.Fatal("each source keeps its own pictures")
	}
}

func TestAChatWithoutAPictureIsRemembered(t *testing.T) {
	c := &Cache{Dir: t.TempDir(), TTL: time.Hour, Now: testutil.NewClock().Now}
	calls := 0
	none := func(context.Context) ([]byte, error) {
		calls++
		return nil, ErrNone
	}
	ctx := context.Background()
	for range 2 {
		if _, err := c.Get(ctx, 1, "x", none); !errors.Is(err, ErrNone) {
			t.Fatalf("err %v", err)
		}
	}
	if calls != 1 {
		t.Fatalf("asked %d times", calls)
	}
}

func TestFailuresAreNotRemembered(t *testing.T) {
	c := &Cache{Dir: t.TempDir(), TTL: time.Hour, Now: testutil.NewClock().Now}
	calls := 0
	broken := func(context.Context) ([]byte, error) {
		calls++
		return nil, errors.New("offline")
	}
	ctx := context.Background()
	c.Get(ctx, 1, "x", broken)
	c.Get(ctx, 1, "x", broken)
	if calls != 2 {
		t.Fatal("a failure is tried again next time")
	}
}

func TestOversizedPicturesAreRefused(t *testing.T) {
	c := &Cache{Dir: t.TempDir(), TTL: time.Hour, Now: testutil.NewClock().Now}
	big := func(context.Context) ([]byte, error) { return make([]byte, MaxBytes+1), nil }
	if _, err := c.Get(context.Background(), 1, "x", big); err == nil {
		t.Fatal("expected an error")
	}
}

func TestDownloadOnlyFromTheAllowedHosts(t *testing.T) {
	if _, err := Download(context.Background(), nil, "https://evil.example/x.jpg", ".whatsapp.net"); err == nil {
		t.Fatal("another host is refused")
	}
	if _, err := Download(context.Background(), nil, "http://pps.whatsapp.net/x.jpg", ".whatsapp.net"); err == nil {
		t.Fatal("plain http is refused")
	}
	if _, err := Download(context.Background(), nil, "", ".whatsapp.net"); !errors.Is(err, ErrNone) {
		t.Fatal("no address means no picture")
	}
}
