package server

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestJPEGThumbnailDiskCache(t *testing.T) {
	root, cache := t.TempDir(), t.TempDir()
	original := filepath.Join(root, "photo.jpg")
	if err := os.WriteFile(original, jpegThumbnailFixture(t), 0600); err != nil {
		t.Fatal(err)
	}
	scan := func(lib *Library) Photo {
		t.Helper()
		result, err := lib.Scan(t.Context(), root, func(Progress) {})
		if err != nil {
			t.Fatal(err)
		}
		if len(result.Photos) != 1 {
			t.Fatalf("found %d photos", len(result.Photos))
		}
		return result.Photos[0]
	}
	checkThumbnail := func(lib *Library, id string) {
		t.Helper()
		img, err := lib.JPEGThumbnail(t.Context(), id, 512)
		if err != nil {
			t.Fatal(err)
		}
		if size := img.Bounds().Size(); size != (image.Point{512, 256}) {
			t.Fatalf("thumbnail size = %v", size)
		}
	}

	lib := New(cache)
	photo := scan(lib)
	checkThumbnail(lib, photo.ID)
	cached, err := filepath.Glob(filepath.Join(cache, "*.jpg"))
	if err != nil || len(cached) != 1 {
		t.Fatalf("expected one cached thumbnail, got %v (%v)", cached, err)
	}
	oldTime := time.Unix(1000, 0)
	if err := os.Chtimes(cached[0], oldTime, oldTime); err != nil {
		t.Fatal(err)
	}

	reopened := New(cache)
	photo = scan(reopened)
	checkThumbnail(reopened, photo.ID)
	info, err := os.Stat(cached[0])
	if err != nil {
		t.Fatal(err)
	}
	if !info.ModTime().Equal(oldTime) {
		t.Fatal("existing thumbnail was regenerated on reopen")
	}

	if err := os.WriteFile(cached[0], []byte("corrupt"), 0600); err != nil {
		t.Fatal(err)
	}
	checkThumbnail(reopened, photo.ID)
	repaired, err := os.ReadFile(cached[0])
	if err != nil || decodeJPEGThumbnail(repaired, 512) == nil {
		t.Fatalf("cache repair failed: %v", err)
	}
	if err := os.Chtimes(cached[0], oldTime, oldTime); err != nil {
		t.Fatal(err)
	}

	modified := time.Now().Add(-time.Hour)
	if err := os.Chtimes(original, modified, modified); err != nil {
		t.Fatal(err)
	}
	if _, err := reopened.JPEGThumbnail(t.Context(), photo.ID, 512); err == nil {
		t.Fatal("served a cached thumbnail after the source changed")
	}
	changed := scan(reopened)
	if changed.ID == photo.ID {
		t.Fatal("source modification did not invalidate the photo ID")
	}
	checkThumbnail(reopened, changed.ID)
	if err := reopened.PruneCache(t.Context(), time.Now().AddDate(0, 0, -CacheRetentionDays)); err != nil {
		t.Fatal(err)
	}
	cached, err = filepath.Glob(filepath.Join(cache, "*.jpg"))
	if err != nil || len(cached) != 1 {
		t.Fatalf("expected only the current thumbnail after pruning, got %v (%v)", cached, err)
	}
}

func jpegThumbnailFixture(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 1024, 512))
	for y := range img.Bounds().Dy() {
		for x := range img.Bounds().Dx() {
			img.SetRGBA(x, y, color.RGBA{R: uint8(x / 4), G: uint8(y / 2), A: 255})
		}
	}
	var data bytes.Buffer
	if err := jpeg.Encode(&data, img, nil); err != nil {
		t.Fatal(err)
	}
	return data.Bytes()
}
