package export

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"lightdesk/internal/platform"
)

func TestCopySystemPhotosOriginals(t *testing.T) {
	dest := t.TempDir()
	const date = "2026-01-02"
	photos := []SystemPhoto{{AssetID: "first", Date: date}, {AssetID: "second", Date: date}, {AssetID: "failed", Date: date}}
	read := func(_ context.Context, id string, receive platform.ReceivePhotoOriginal) error {
		name := "original.HEIC"
		if id == "failed" {
			name = "failed.HEIC"
		}
		return receive(name, func(w io.Writer) error {
			_, err := io.WriteString(w, id)
			if id == "failed" {
				return errors.New("iCloud offline")
			}
			return err
		})
	}
	var progress Progress
	result, _, err := CopySystemPhotosWithReader(t.Context(), photos, dest, true, false, func(p Progress) { progress = p }, read)
	if err != nil || result.Copied != 1 || result.Skipped != 1 || len(result.Errors) != 1 || progress.Done != 3 {
		t.Fatalf("copy: %+v, progress: %+v, err: %v", result, progress, err)
	}
	if data, err := os.ReadFile(filepath.Join(dest, date, "original.HEIC")); err != nil || string(data) != "first" {
		t.Fatalf("original data: %q, %v", data, err)
	}
	entries, err := os.ReadDir(filepath.Join(dest, date))
	if err != nil || len(entries) != 1 {
		t.Fatalf("partial file left behind: %v, %v", entries, err)
	}

	result, paths, err := CopySystemPhotosWithReader(t.Context(), photos[:2], dest, false, true, nil, read)
	if err != nil || result.Copied != 2 || len(paths) != 2 || paths[0] == paths[1] {
		t.Fatalf("clipboard copy: %+v, paths: %v, err: %v", result, paths, err)
	}
	for i, path := range paths {
		if data, err := os.ReadFile(path); err != nil || string(data) != photos[i].AssetID {
			t.Fatalf("clipboard data: %q, %v", data, err)
		}
	}
}

func TestCopySystemPhotosCancelKeepsCompletedOriginals(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	dest := t.TempDir()
	photos := []SystemPhoto{{AssetID: "first"}, {AssetID: "cancelled"}, {AssetID: "pending"}}
	read := func(_ context.Context, id string, receive platform.ReceivePhotoOriginal) error {
		return receive(id+".jpg", func(w io.Writer) error {
			_, err := io.WriteString(w, id)
			if id == "cancelled" {
				cancel()
			}
			return err
		})
	}
	result, _, err := CopySystemPhotosWithReader(ctx, photos, dest, false, false, nil, read)
	if err != nil || !result.Cancelled || result.Copied != 1 {
		t.Fatalf("cancelled copy: %+v, %v", result, err)
	}
	entries, err := os.ReadDir(dest)
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	if err != nil || !slices.Equal(names, []string{"first.jpg"}) {
		t.Fatalf("remaining files: %v, %v", names, err)
	}
}
