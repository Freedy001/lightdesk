package thumbnails

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"golang.org/x/image/bmp"
	"golang.org/x/image/tiff"
	"lightdesk/internal/library"
)

func TestBrowseCommonImageFormats(t *testing.T) {
	root := t.TempDir()
	img := image.NewRGBA(image.Rect(0, 0, 2, 1))
	formats := []struct {
		name   string
		kind   string
		encode func(io.Writer) error
	}{
		{"example.GIF", "GIF", func(w io.Writer) error { return gif.Encode(w, img, nil) }},
		{"example.BMP", "BMP", func(w io.Writer) error { return bmp.Encode(w, img) }},
		{"example.TIF", "TIFF", func(w io.Writer) error { return tiff.Encode(w, img, nil) }},
		{"example.tiff", "TIFF", func(w io.Writer) error { return tiff.Encode(w, img, nil) }},
	}
	kinds := map[string]string{"example.WebP": "WebP"}
	for _, format := range formats {
		var data bytes.Buffer
		if err := format.encode(&data); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, format.name), data.Bytes(), 0600); err != nil {
			t.Fatal(err)
		}
		kinds[format.name] = format.kind
	}
	// A lossless 2×1 WebP fixture. The Go WebP package provides a decoder only.
	webp, err := base64.StdEncoding.DecodeString("UklGRiIAAABXRUJQVlA4TBUAAAAvAQAAAA8wZJ/5v0f4/McSKhDR/wAA")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "example.WebP"), webp, 0600); err != nil {
		t.Fatal(err)
	}

	lib := library.New(t.TempDir())
	result, err := lib.Scan(t.Context(), root, func(library.Progress) {})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Photos) != len(kinds) {
		t.Fatalf("found %d images, want %d", len(result.Photos), len(kinds))
	}
	for _, photo := range result.Photos {
		if photo.Kind != kinds[photo.Name] {
			t.Errorf("%s kind = %q, want %q", photo.Name, photo.Kind, kinds[photo.Name])
		}
		bitmap, err := ReadBitmap(t.Context(), lib, photo.ID, 512)
		if err != nil {
			t.Errorf("%s preview: %v", photo.Name, err)
			continue
		}
		if w, h := bitmap.Size(); w != 2 || h != 1 {
			t.Errorf("%s preview size = %d×%d, want 2×1", photo.Name, w, h)
		}
	}
}

func makeFixtureImages(t *testing.T, root string, count int) {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 800, 534))
	for y := range 534 {
		for x := range 800 {
			img.SetRGBA(x, y, color.RGBA{R: uint8(x), G: uint8(y), B: 120, A: 255})
		}
	}
	var jpgBuf, pngBuf bytes.Buffer
	if err := jpeg.Encode(&jpgBuf, img, &jpeg.Options{Quality: 85}); err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(&pngBuf, img); err != nil {
		t.Fatal(err)
	}
	for i := range count {
		name := fmt.Sprintf("IMG_%04d.JPG", i)
		data := jpgBuf.Bytes()
		if i%12 == 0 {
			name = fmt.Sprintf("PNG_%04d.PNG", i)
			data = pngBuf.Bytes()
		}
		if err := os.WriteFile(filepath.Join(root, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestWorkerPoolLoadsFullScreenWithoutFrameGating(t *testing.T) {
	root, cacheDir := t.TempDir(), t.TempDir()
	const count = 66
	makeFixtureImages(t, root, count)

	lib := library.New(cacheDir)
	res, err := lib.Scan(t.Context(), root, func(library.Progress) {})
	if err != nil || len(res.Photos) != count {
		t.Fatalf("scan: %v, len=%d", err, len(res.Photos))
	}
	// Pre-populate disk caches to simulate steady-state scrolling.
	for _, p := range res.Photos {
		if _, err := lib.GridThumbnail(t.Context(), p.ID, 256); err != nil {
			t.Fatalf("warm %s: %v", p.Name, err)
		}
	}

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var cache Cache
	cache.Reset(ctx)

	updates := make(chan func(), 128)
	var updatePosts atomic.Int64
	update := func(fn func()) {
		updatePosts.Add(1)
		updates <- fn
	}

	// Call RequestGrid ONLY ONCE (no per-frame re-requests!): the worker pool
	// must drain all 66 thumbnails on its own without VSync gating.
	start := time.Now()
	cache.RequestGrid(res.Photos, nil, 256, 8, lib, update)

	loaded := func() int {
		n := 0
		for _, p := range res.Photos {
			if cache.Bitmap(p.ID) != nil {
				n++
			}
		}
		return n
	}

	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	for loaded() < count {
		select {
		case fn := <-updates:
			fn()
		case <-deadline.C:
			t.Fatalf("timed out: loaded %d/%d thumbnails", loaded(), count)
		}
	}
	elapsed := time.Since(start)
	t.Logf("single RequestGrid loaded all %d cached thumbnails in %v (%d update callbacks)", count, elapsed, updatePosts.Load())
}

func TestCachePrefetchUpgradeAndByteBudgetLRU(t *testing.T) {
	root, cacheDir := t.TempDir(), t.TempDir()
	makeFixtureImages(t, root, 4)

	lib := library.New(cacheDir)
	res, err := lib.Scan(t.Context(), root, func(library.Progress) {})
	if err != nil || len(res.Photos) != 4 {
		t.Fatalf("scan: %v, len=%d", err, len(res.Photos))
	}

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var cache Cache
	cache.Reset(ctx)
	updates := make(chan func(), 32)
	update := func(fn func()) { updates <- fn }

	waitUntil := func(cond func() bool) {
		t.Helper()
		timer := time.NewTimer(5 * time.Second)
		defer timer.Stop()
		for !cond() {
			select {
			case fn := <-updates:
				fn()
			case <-timer.C:
				t.Fatal("timed out waiting for thumbnails")
			}
		}
	}

	// Request 2 visible + 2 prefetch at 256px.
	cache.RequestGrid(res.Photos[:2], res.Photos[2:], 256, 4, lib, update)
	waitUntil(func() bool {
		for _, p := range res.Photos {
			if cache.Bitmap(p.ID) == nil {
				return false
			}
		}
		return true
	})

	// Requesting a larger size (512px) keeps the 256px bitmap visible immediately while upgrading.
	cache.RequestGrid(res.Photos[:1], nil, 512, 4, lib, update)
	if cache.Bitmap(res.Photos[0].ID) == nil {
		t.Fatal("bitmap flashed nil while upgrading resolution")
	}
	waitUntil(func() bool {
		bmp := cache.Bitmap(res.Photos[0].ID)
		if bmp == nil {
			return false
		}
		w, h := bmp.Size()
		return max(w, h) == 512
	})

	// Test O(1) LRU byte budget eviction + pinning of visible items.
	var lru Cache
	lru.MaxBytes = 100 * 100 * 4 * 2 // room for 2 bitmaps of 100x100
	lru.Reset(ctx)
	mkBmp := func() *ui.Bitmap {
		return ui.NewBitmap(image.NewRGBA(image.Rect(0, 0, 100, 100)))
	}
	lru.Put("a", mkBmp())
	lru.Put("b", mkBmp())
	// Pin "a" as visible so inserting "c" evicts "b" instead of pinned "a".
	lru.pinned["a"] = struct{}{}
	lru.Put("c", mkBmp())
	if lru.Bitmap("a") == nil {
		t.Fatal("pinned visible item was evicted")
	}
	if lru.Bitmap("b") != nil {
		t.Fatal("oldest unpinned item was not evicted")
	}
	if lru.Bitmap("c") == nil {
		t.Fatal("newly inserted item missing")
	}
}

func TestCacheScrollReplacementAndResetIsolation(t *testing.T) {
	root, cacheDir := t.TempDir(), t.TempDir()
	makeFixtureImages(t, root, 24)

	lib := library.New(cacheDir)
	res, err := lib.Scan(t.Context(), root, func(library.Progress) {})
	if err != nil || len(res.Photos) != 24 {
		t.Fatalf("scan: %v, len=%d", err, len(res.Photos))
	}

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var cache Cache
	cache.Reset(ctx)
	updates := make(chan func(), 128)
	update := func(fn func()) { updates <- fn }

	// Queue first page, then immediately jump to the last page before it completes.
	cache.RequestGrid(res.Photos[:12], nil, 256, 4, lib, update)
	cache.RequestGrid(res.Photos[12:], nil, 256, 4, lib, update)

	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	lastLoaded := func() bool {
		for _, p := range res.Photos[12:] {
			if cache.Bitmap(p.ID) == nil {
				return false
			}
		}
		return true
	}
	for !lastLoaded() {
		select {
		case fn := <-updates:
			fn()
		case <-deadline.C:
			t.Fatal("timed out waiting for scrolled-to page")
		}
	}

	// Reset mid-flight must isolate stale completions from the new generation.
	cache.Reset(ctx)
	cache.RequestGrid(res.Photos[:12], nil, 256, 4, lib, update)
	cache.Reset(ctx)
	// Drain any queued callbacks from before the second Reset.
	for len(updates) > 0 {
		(<-updates)()
	}
	for _, p := range res.Photos {
		if cache.Bitmap(p.ID) != nil {
			t.Fatalf("stale bitmap %s leaked across Reset", p.Name)
		}
	}
}
