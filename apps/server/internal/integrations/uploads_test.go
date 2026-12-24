package integrations

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/transport"
)

func TestUploads(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	upload := func(t *testing.T, d desk, id int64, data []byte) Upload {
		t.Helper()
		u, err := d.out.Upload(id, "image/png", "a.png", data)
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	send := func(d desk, id int64, key, chat, file string) error {
		_, err := d.out.Send(ctx, id, SendInput{Key: key, Chat: chat, File: file, Kind: transport.KindImage}, settles)
		return err
	}
	full := func(t *testing.T, d desk, id int64, data []byte) {
		t.Helper()
		if _, err := d.out.Upload(id, "image/png", "a.png", data); !errors.Is(err, ErrUploads) {
			t.Fatalf("err = %v", err)
		}
	}

	t.Run("one integration's, used once, for ten minutes", func(t *testing.T) {
		t.Parallel()
		d := newDesk(t)
		a := d.program(t, "A", nil, SendStart, SendMedia)
		b := d.program(t, "B", nil, SendStart, SendMedia)
		u := upload(t, d, a, []byte("png"))
		if !strings.HasPrefix(u.ID, "file_") || u.Size != 3 || !u.ExpiresAt.Equal(d.clock.Now().Add(10*time.Minute)) {
			t.Fatalf("upload = %+v", u)
		}
		if err := send(d, b, "k", d.chat(t, b, "1"), u.ID); !errors.Is(err, ErrNotFound) {
			t.Fatalf("another's: %v", err)
		}
		if err := send(d, a, "k1", d.chat(t, a, "1"), u.ID); err != nil {
			t.Fatal(err)
		}
		if err := send(d, a, "k2", d.chat(t, a, "1"), u.ID); !errors.Is(err, ErrNotFound) {
			t.Fatalf("used twice: %v", err)
		}
		// The same request again is answered, though its file is gone.
		if err := send(d, a, "k1", d.chat(t, a, "1"), u.ID); err != nil || d.platform.calls() != 1 {
			t.Fatalf("again: %v, calls = %d", err, d.platform.calls())
		}
		u = upload(t, d, a, []byte("png"))
		d.clock.Advance(10 * time.Minute)
		if err := send(d, a, "k3", d.chat(t, a, "1"), u.ID); !errors.Is(err, ErrNotFound) {
			t.Fatalf("expired: %v", err)
		}
	})

	t.Run("room", func(t *testing.T) {
		t.Parallel()
		d := newDesk(t)
		var ids []int64
		for n := range 5 {
			ids = append(ids, d.program(t, strconv.Itoa(n), nil, SendStart, SendMedia))
		}
		var bad InputError
		for _, data := range [][]byte{nil, make([]byte, 16<<20+1)} {
			if _, err := d.out.Upload(ids[0], "image/png", "a", data); !errors.As(err, &bad) {
				t.Fatalf("%d bytes: %v", len(data), err)
			}
		}
		upload(t, d, ids[0], []byte("a"))
		upload(t, d, ids[0], []byte("b"))
		full(t, d, ids[0], []byte("c"))
		d.clock.Advance(10 * time.Minute)
		first := upload(t, d, ids[0], []byte("a"))

		// The same 16 MiB over and over: what counts is what is held.
		big := make([]byte, 16<<20)
		upload(t, d, ids[1], big)
		upload(t, d, ids[1], big)
		upload(t, d, ids[2], big)
		full(t, d, ids[2], big)
		// A file that waits for its turn to go out still takes room.
		release := d.platform.hold()
		defer release()
		d.post(t, ids[0], SendInput{Key: "a", Chat: d.chat(t, ids[0], "1"), File: first.ID, Kind: transport.KindImage}, 0)
		<-d.platform.entered
		held := upload(t, d, ids[3], big[:16<<20-1])
		full(t, d, ids[3], []byte("x"))
		d.post(t, ids[3], SendInput{Key: "a", Chat: d.chat(t, ids[3], "1"), File: held.ID, Kind: transport.KindImage}, 0)
		full(t, d, ids[4], []byte("x"))
		release()
		eventually(t, func() bool { _, err := d.out.Upload(ids[4], "image/png", "a", big); return err == nil })
	})

	t.Run("pausing and deleting drop them", func(t *testing.T) {
		t.Parallel()
		for name, stop := range map[string]func(desk, int64) error{
			"paused":     func(d desk, id int64) error { return d.s.Pause(ctx, id, "") },
			"all paused": func(d desk, _ int64) error { return d.s.PauseAll(ctx, true) },
			"deleted":    func(d desk, id int64) error { return d.s.Delete(ctx, id) },
		} {
			d := newDesk(t)
			id := d.program(t, "A", nil, SendStart)
			upload(t, d, id, []byte("a"))
			upload(t, d, id, []byte("b"))
			if err := stop(d, id); err != nil {
				t.Fatal(err)
			}
			d.out.mu.Lock()
			left, held := len(d.out.uploads), d.out.held
			d.out.mu.Unlock()
			if left != 0 || held != 0 {
				t.Errorf("%s: %d uploads, %d bytes", name, left, held)
			}
		}
	})
}
