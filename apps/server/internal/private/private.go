// Package private keeps the files that hold sessions and keys readable only by the user Fidus runs as.
// The WhatsApp device keys and the Telegram update state are stored in clear, so file modes are their only guard.
package private

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

const (
	dirMode  fs.FileMode = 0o700
	fileMode fs.FileMode = 0o600
)

// Dir creates path if needed and makes it and the regular files directly inside it private.
func Dir(path string) error {
	if err := os.MkdirAll(path, dirMode); err != nil {
		return err
	}
	if err := os.Chmod(path, dirMode); err != nil {
		return err
	}
	entries, err := os.ReadDir(path)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if e.Type().IsRegular() {
			if err := os.Chmod(filepath.Join(path, e.Name()), fileMode); err != nil {
				return err
			}
		}
	}
	return nil
}

// File creates a SQLite database file as private before SQLite opens it, and tightens it and its journals.
// SQLite gives new -wal, -shm and -journal files the mode of the database file.
func File(path string) error {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, fileMode)
	if err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	for _, p := range []string{path, path + "-wal", path + "-shm", path + "-journal"} {
		info, err := os.Lstat(p)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if info.Mode().IsRegular() {
			if err := os.Chmod(p, fileMode); err != nil {
				return err
			}
		}
	}
	return nil
}
