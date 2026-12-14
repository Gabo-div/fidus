package whatsapp

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/Gabo-div/n8n-assistant/server/internal/inbox"
	"github.com/Gabo-div/n8n-assistant/server/internal/secretbox"
	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
	"github.com/Gabo-div/n8n-assistant/server/internal/testutil"
)

func TestTheDeviceStoreIsPrivateToItsUser(t *testing.T) {
	conn := testutil.DB(t)
	clock := testutil.NewClock()
	box, _ := secretbox.New(bytes.Repeat([]byte{3}, secretbox.KeySize))
	path := filepath.Join(t.TempDir(), "whatsapp.db")
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	m, err := NewManager(path, sources.NewStore(conn, clock.Now), box, inbox.NewStore(conn, clock.Now))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Stop)
	for _, p := range []string{path, path + "-wal", path + "-shm"} {
		info, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != 0o600 {
			t.Fatalf("%s mode = %o, want 600", filepath.Base(p), got)
		}
	}
}
