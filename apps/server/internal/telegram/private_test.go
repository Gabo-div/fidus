package telegram

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/Gabo-div/n8n-assistant/server/internal/inbox"
	"github.com/Gabo-div/n8n-assistant/server/internal/secretbox"
	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
	"github.com/Gabo-div/n8n-assistant/server/internal/testutil"
)

func TestStartTightensTheStateDirectoryAndFiles(t *testing.T) {
	conn := testutil.DB(t)
	clock := testutil.NewClock()
	box, _ := secretbox.New(bytes.Repeat([]byte{4}, secretbox.KeySize))
	dir := filepath.Join(t.TempDir(), "telegram")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	state := filepath.Join(dir, "7.json")
	if err := os.WriteFile(state, []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(state, 0o644); err != nil {
		t.Fatal(err)
	}

	m := NewManager(1, "hash", dir, sources.NewStore(conn, clock.Now), box, inbox.NewStore(conn, clock.Now), clock.Now)
	t.Cleanup(m.Stop)
	m.Start(context.Background())

	for path, want := range map[string]os.FileMode{dir: 0o700, state: 0o600} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != want {
			t.Fatalf("%s mode = %o, want %o", filepath.Base(path), got, want)
		}
	}
}
