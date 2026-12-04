package platform

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestRenameDirWithReservation(t *testing.T) {
	root := t.TempDir()
	from, to := filepath.Join(root, "from"), filepath.Join(root, "to")
	for _, path := range []string{from, to} {
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(from, "photo.jpg"), []byte("photo"), 0600); err != nil {
		t.Fatal(err)
	}
	original, err := os.Lstat(to)
	if err != nil {
		t.Fatal(err)
	}
	if err := renameDirWithReservation(from, to); !errors.Is(err, os.ErrExist) {
		t.Fatalf("rename to an existing empty directory: %v", err)
	}
	if current, err := os.Lstat(to); err != nil || !os.SameFile(original, current) {
		t.Fatalf("existing destination was changed: %v", err)
	}
	if err := os.Remove(to); err != nil {
		t.Fatal(err)
	}
	if err := renameDirWithReservation(from, to); err != nil {
		t.Fatal(err)
	}
	if content, err := os.ReadFile(filepath.Join(to, "photo.jpg")); err != nil || string(content) != "photo" {
		t.Fatalf("renamed folder lost its file: %q, %v", content, err)
	}
	if err := renameDirWithReservation(filepath.Join(root, "missing"), from); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("rename a missing folder: %v", err)
	}
	if _, err := os.Lstat(from); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("failed rename left a reserved destination: %v", err)
	}
}
