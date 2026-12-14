package private

import (
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func mode(t *testing.T, path string) fs.FileMode {
	t.Helper()
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info.Mode().Perm()
}

func TestDirCreatesAndTightensTheDirectoryAndItsFiles(t *testing.T) {
	root := t.TempDir()
	fresh := filepath.Join(root, "fresh", "telegram")
	if err := Dir(fresh); err != nil {
		t.Fatal(err)
	}
	if got := mode(t, fresh); got != 0o700 {
		t.Fatalf("new dir mode = %o, want 700", got)
	}

	loose := filepath.Join(root, "loose")
	if err := os.Mkdir(loose, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(loose, 0o755); err != nil {
		t.Fatal(err)
	}
	state := filepath.Join(loose, "42.json")
	if err := os.WriteFile(state, []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(state, 0o644); err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(loose, "pictures")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}

	if err := Dir(loose); err != nil {
		t.Fatal(err)
	}
	if got := mode(t, loose); got != 0o700 {
		t.Fatalf("existing dir mode = %o, want 700", got)
	}
	if got := mode(t, state); got != 0o600 {
		t.Fatalf("state file mode = %o, want 600", got)
	}
}

func TestDirLeavesSymlinkTargetsAlone(t *testing.T) {
	root := t.TempDir()
	outside := filepath.Join(root, "outside")
	if err := os.WriteFile(outside, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(outside, 0o644); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, "data")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	if err := Dir(dir); err != nil {
		t.Fatal(err)
	}
	if got := mode(t, outside); got != 0o644 {
		t.Fatalf("symlink target mode = %o, want it untouched at 644", got)
	}
}

func TestFileCreatesTheDatabaseAndTightensItsCompanions(t *testing.T) {
	dir := t.TempDir()
	fresh := filepath.Join(dir, "new.db")
	if err := File(fresh); err != nil {
		t.Fatal(err)
	}
	if got := mode(t, fresh); got != 0o600 {
		t.Fatalf("new file mode = %o, want 600", got)
	}

	db := filepath.Join(dir, "whatsapp.db")
	paths := []string{db, db + "-wal", db + "-shm", db + "-journal"}
	for _, p := range paths {
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(p, 0o666); err != nil {
			t.Fatal(err)
		}
	}
	if err := File(db); err != nil {
		t.Fatal(err)
	}
	for _, p := range paths {
		if got := mode(t, p); got != 0o600 {
			t.Fatalf("%s mode = %o, want 600", filepath.Base(p), got)
		}
	}
	if data, err := os.ReadFile(db); err != nil || string(data) != "x" {
		t.Fatalf("existing file content changed: %q, %v", data, err)
	}
}
