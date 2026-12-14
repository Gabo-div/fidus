package app

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"
)

func TestStartupTightensALooseDataDirectory(t *testing.T) {
	setEnv(t)
	dir := os.Getenv("ASSISTANT_DATA_DIR")
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	stray := filepath.Join(dir, "assistant.db-wal")
	if err := os.WriteFile(stray, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(stray, 0o644); err != nil {
		t.Fatal(err)
	}
	app := fxtest.New(t, Core(), fx.Invoke(func(*sql.DB) {}))
	app.RequireStart()
	defer app.RequireStop()
	for path, want := range map[string]os.FileMode{dir: 0o700, stray: 0o600} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != want {
			t.Fatalf("%s mode = %o, want %o", filepath.Base(path), got, want)
		}
	}
}
