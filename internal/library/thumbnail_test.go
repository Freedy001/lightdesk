package library

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"lightdesk/internal/library/media"
)

func TestJPEGThumbnailDiskCache(t *testing.T) {
	root, cache := t.TempDir(), t.TempDir()
	images := filepath.Join(cache, "images")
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
	cached, err := filepath.Glob(filepath.Join(images, "*.jpg"))
	if err != nil || len(cached) != 1 {
		t.Fatalf("expected one cached thumbnail, got %v (%v)", cached, err)
	}
	if flat, err := filepath.Glob(filepath.Join(cache, "*.jpg")); err != nil || len(flat) != 0 {
		t.Fatalf("found JPEGs alongside the databases: %v (%v)", flat, err)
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
	if err != nil || media.DecodeJPEGThumbnail(repaired, 512) == nil {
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
	cached, err = filepath.Glob(filepath.Join(images, "*.jpg"))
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

func pngThumbnailFixture(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 1024, 512))
	for y := range img.Bounds().Dy() {
		for x := range img.Bounds().Dx() {
			a := uint8(255)
			if x < 64 {
				a = 128 // Exercise alpha channel handling on PNGs.
			}
			img.SetRGBA(x, y, color.RGBA{R: uint8(x / 4), G: uint8(y / 2), B: 180, A: a})
		}
	}
	var data bytes.Buffer
	if err := png.Encode(&data, img); err != nil {
		t.Fatal(err)
	}
	return data.Bytes()
}

func TestGridThumbnailUnifiedCacheAndSourceIndependence(t *testing.T) {
	root, cache := t.TempDir(), t.TempDir()
	images := filepath.Join(cache, "images")
	jpgPath := filepath.Join(root, "photo.jpg")
	pngPath := filepath.Join(root, "moon.png")
	if err := os.WriteFile(jpgPath, jpegThumbnailFixture(t), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(pngPath, pngThumbnailFixture(t), 0600); err != nil {
		t.Fatal(err)
	}

	lib := New(cache)
	result, err := lib.Scan(t.Context(), root, func(Progress) {})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Photos) != 2 {
		t.Fatalf("found %d photos, want 2", len(result.Photos))
	}

	// Cold load at 256px populates the canonical 512px disk cache for BOTH JPEG and PNG.
	for _, p := range result.Photos {
		rgba, err := lib.GridThumbnail(t.Context(), p.ID, 256)
		if err != nil {
			t.Fatalf("%s cold GridThumbnail: %v", p.Name, err)
		}
		if got := rgba.Bounds().Size(); got != (image.Point{256, 128}) {
			t.Fatalf("%s cold size = %v, want (256,128)", p.Name, got)
		}
	}

	cachedFiles, err := filepath.Glob(filepath.Join(images, "*.jpg"))
	if err != nil || len(cachedFiles) != 2 {
		t.Fatalf("expected 2 cached thumbnails (JPEG + PNG), got %v (%v)", cachedFiles, err)
	}

	// Remove original source files: cache hits must NOT touch the source volume,
	// and the same 512px disk file must serve both 256px and 512px requests.
	if err := os.Remove(jpgPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(pngPath); err != nil {
		t.Fatal(err)
	}
	for _, p := range result.Photos {
		img256, err := lib.GridThumbnail(t.Context(), p.ID, 256)
		if err != nil {
			t.Fatalf("%s cached 256px hit touched source: %v", p.Name, err)
		}
		if got := img256.Bounds().Size(); got != (image.Point{256, 128}) {
			t.Fatalf("%s cached 256px size = %v, want (256,128)", p.Name, got)
		}
		img512, err := lib.GridThumbnail(t.Context(), p.ID, 512)
		if err != nil {
			t.Fatalf("%s cached 512px hit touched source: %v", p.Name, err)
		}
		if got := img512.Bounds().Size(); got != (image.Point{512, 256}) {
			t.Fatalf("%s cached 512px size = %v, want (512,256)", p.Name, got)
		}
	}

	// PruneCache must recognize and remove both jpeg-thumbnail-v1 and grid-thumbnail-v1 files.
	oldTime := time.Now().AddDate(0, 0, -CacheRetentionDays-1)
	for _, f := range cachedFiles {
		if err := os.Chtimes(f, oldTime, oldTime); err != nil {
			t.Fatal(err)
		}
	}
	if err := lib.PruneCache(t.Context(), time.Now().AddDate(0, 0, -CacheRetentionDays)); err != nil {
		t.Fatal(err)
	}
	remaining, err := filepath.Glob(filepath.Join(images, "*.jpg"))
	if err != nil || len(remaining) != 0 {
		t.Fatalf("expected all expired grid thumbnails pruned, remaining=%v (%v)", remaining, err)
	}
}

func TestGridThumbnailConcurrentNativeDecode(t *testing.T) {
	root, cache := t.TempDir(), t.TempDir()
	jpgData := jpegThumbnailFixture(t)
	pngData := pngThumbnailFixture(t)
	const total = 66
	for i := range total {
		name := fmt.Sprintf("DSC%05d.JPG", i)
		data := jpgData
		if i%10 == 0 {
			name = fmt.Sprintf("MOON%03d.PNG", i)
			data = pngData
		}
		if err := os.WriteFile(filepath.Join(root, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}

	lib := New(cache)
	res, err := lib.Scan(t.Context(), root, func(Progress) {})
	if err != nil || len(res.Photos) != total {
		t.Fatalf("scan: %v, count=%d", err, len(res.Photos))
	}

	// Warm disk cache once.
	for _, p := range res.Photos {
		if _, err := lib.GridThumbnail(t.Context(), p.ID, 256); err != nil {
			t.Fatalf("warm %s: %v", p.Name, err)
		}
	}

	// Measure concurrent full-screen (66 photos) decode from disk cache across 8 workers.
	start := time.Now()
	jobs := make(chan Photo, total)
	for _, p := range res.Photos {
		jobs <- p
	}
	close(jobs)

	var wg sync.WaitGroup
	errs := make(chan error, total)
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for p := range jobs {
				img, err := lib.GridThumbnail(t.Context(), p.ID, 256)
				if err != nil {
					errs <- fmt.Errorf("%s: %w", p.Name, err)
					return
				}
				if got := img.Bounds().Size(); got != (image.Point{256, 128}) {
					errs <- fmt.Errorf("%s size=%v", p.Name, got)
					return
				}
			}
		}()
	}
	wg.Wait()
	close(errs)
	elapsed := time.Since(start)
	for err := range errs {
		t.Fatal(err)
	}
	t.Logf("66 cached thumbnails (JPEG+PNG) decoded across 8 workers in %v", elapsed)
}

type slotWaitContext struct {
	context.Context
	waiting chan struct{}
	once    sync.Once
}

func (c *slotWaitContext) Done() <-chan struct{} {
	c.once.Do(func() { close(c.waiting) })
	return c.Context.Done()
}

func TestGridThumbnailRechecksCacheAfterSlot(t *testing.T) {
	lib, scan, _ := fixture(t)
	photo := scan.Photos[0]
	lib.thumbGenSlots = make(chan struct{}, 1)
	lib.thumbGenSlots <- struct{}{}

	ctx := &slotWaitContext{Context: t.Context(), waiting: make(chan struct{})}
	done := make(chan error, 1)
	go func() {
		img, err := lib.GridThumbnail(ctx, photo.ID, 256)
		if err == nil && img.Bounds().Size() != (image.Point{256, 128}) {
			err = fmt.Errorf("thumbnail size = %v", img.Bounds().Size())
		}
		done <- err
	}()
	select {
	case <-ctx.waiting:
	case <-time.After(5 * time.Second):
		t.Fatal("thumbnail did not wait for a generation slot")
	}

	// Another worker populated the cache while this request waited. Removing
	// the source ensures the second cache check is the only successful route.
	cache := gridThumbnailCachePath(lib.imageCache, photo.Kind, photo.ID, GridThumbnailCacheSide)
	media.WriteJPEGThumbnail(cache, jpegThumbnailFixture(t), nil)
	if err := os.Remove(photo.Path); err != nil {
		t.Fatal(err)
	}
	<-lib.thumbGenSlots
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("thumbnail request did not finish")
	}
}

func TestGridThumbnailHEICPreviewFallback(t *testing.T) {
	lib := New(t.TempDir())
	photo := Photo{ID: "heic-photo", Kind: "HEIC"}
	lib.photos[photo.ID] = photo

	// A previous preview can serve the fallback without opening the original.
	preview := lib.previewCachePath(photo.ID)
	media.WriteJPEGThumbnail(preview, jpegThumbnailFixture(t), nil)
	req := gridThumbnailRequest{library: lib, photo: photo, id: photo.ID, diskSide: GridThumbnailCacheSide}
	result, err := req.decodeHEICPreview(t.Context())
	if err != nil || result.rgba == nil {
		t.Fatalf("preview fallback did not decode: %v", err)
	}
	if got := result.rgba.Bounds().Size(); got != (image.Point{512, 256}) {
		t.Fatalf("preview fallback size = %v", got)
	}
}
