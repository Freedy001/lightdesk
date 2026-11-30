package ui

import (
	"context"
	"image"
	"image/color"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"lightdesk/internal/server"
	"lightdesk/internal/ui/state"
)

func TestPreviewWheelZoomDoubleClickAndDragPan(t *testing.T) {
	a := state.New(t.Context(), nil)
	photos := []server.Photo{
		{ID: "p1", Name: "DSC00001.jpg", Path: "/photos/DSC00001.jpg", Date: "2026-10-25", Taken: "2026-10-25 12:00:00", DateSource: "EXIF 拍摄时间", Kind: "JPEG", Size: 10 << 20},
		{ID: "p2", Name: "DSC00002.jpg", Path: "/photos/DSC00002.jpg", Date: "2026-10-25", Taken: "2026-10-25 12:01:00", DateSource: "EXIF 拍摄时间", Kind: "JPEG", Size: 10 << 20},
	}
	img := image.NewRGBA(image.Rect(0, 0, 1200, 800))
	for y := range 800 {
		for x := range 1200 {
			img.SetRGBA(x, y, color.RGBA{R: 70, G: 110, B: 170, A: 255})
		}
	}
	bmp := ui.NewBitmap(img)
	a.SetLibrary(server.Result{Root: "/photos", Photos: photos})
	a.Thumbnails.Put(photos[0].ID, bmp)
	a.Thumbnails.Put(photos[1].ID, bmp)

	tt := ui.NewTesterWith(rootView(a), 1400, 920, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	a.OpenPreview(a.Filtered[0], 0)
	// Thumbnail placeholder should be shown immediately before full image finishes.
	if a.PreviewBitmap() == nil {
		t.Fatal("expected cached grid thumbnail placeholder immediately on OpenPreview")
	}
	a.Preview.Image = bmp
	tt.Frame()
	tt.Advance(time.Second)

	panel, ok := tt.AccessByRole(ui.RoleDialog, "照片预览")
	if !ok {
		t.Fatal("missing preview dialog")
	}
	if panel.Bounds.W != 1400 || panel.Bounds.H != 920 {
		t.Fatalf("preview dialog size = %.0fx%.0f, want full window 1400x920", panel.Bounds.W, panel.Bounds.H)
	}
	if tt.HasText("EXIF 拍摄时间") {
		t.Fatal("preview header should not show DateSource text")
	}
	cx, cy := panel.Bounds.X+panel.Bounds.W/2, panel.Bounds.Y+panel.Bounds.H/2

	// 1. Mouse wheel up zooms in; wheel down zooms back out.
	tt.Wheel(cx, cy, 0, -120)
	tt.Frame()
	if a.Preview.Zoom <= 1.2 {
		t.Fatalf("wheel up did not zoom in: zoom = %.2f", a.Preview.Zoom)
	}
	zoomedIn := a.Preview.Zoom
	tt.Wheel(cx, cy, 0, 120)
	tt.Frame()
	if a.Preview.Zoom >= zoomedIn {
		t.Fatalf("wheel down did not zoom out: zoom = %.2f (was %.2f)", a.Preview.Zoom, zoomedIn)
	}

	// 2. Reset via double-click toggle: when at 1x, double-click zooms in to 2.5x.
	a.ResetPreviewView()
	tt.Frame()
	tt.ClickAt(cx+60, cy-40)
	tt.ClickAt(cx+60, cy-40)
	tt.Frame()
	if a.Preview.Zoom < 2.4 {
		t.Fatalf("double-click did not zoom in: zoom = %.2f", a.Preview.Zoom)
	}
	if a.Preview.PanX == 0 && a.Preview.PanY == 0 {
		t.Fatal("double-click off-center should anchor pan toward clicked point")
	}

	// 3. Single-button mouse drag pans the zoomed image.
	panBeforeX, panBeforeY := a.Preview.PanX, a.Preview.PanY
	tt.Advance(600 * time.Millisecond) // avoid counting as triple-click
	tt.Press(cx, cy)
	tt.Move(cx+80, cy+50)
	if !a.Preview.Panning {
		t.Fatal("expected Panning=true during pointer drag")
	}
	tt.Release(cx+80, cy+50)
	tt.Frame()
	if a.Preview.Panning {
		t.Fatal("expected Panning=false after release")
	}
	if a.Preview.PanX == panBeforeX && a.Preview.PanY == panBeforeY {
		t.Fatalf("drag did not pan image: pan = (%.1f, %.1f)", a.Preview.PanX, a.Preview.PanY)
	}

	// 4. Double-click while zoomed resets back to 1x fit.
	tt.Advance(600 * time.Millisecond)
	tt.ClickAt(cx, cy)
	tt.ClickAt(cx, cy)
	tt.Frame()
	if a.Preview.Zoom != state.PreviewMinZoom || a.Preview.PanX != 0 || a.Preview.PanY != 0 {
		t.Fatalf("second double-click did not reset view: zoom=%.2f pan=(%.1f,%.1f)", a.Preview.Zoom, a.Preview.PanX, a.Preview.PanY)
	}

	// 5. Stepping to next photo resets zoom/pan.
	tt.Wheel(cx, cy, 0, -160)
	tt.Frame()
	tt.Key(0, ui.KeyRight)
	tt.Frame()
	if a.Preview.Photo != a.Filtered[1] || a.Preview.Zoom != state.PreviewMinZoom {
		t.Fatalf("step preview failed to reset zoom: photo=%d want=%d zoom=%.2f", a.Preview.Photo, a.Filtered[1], a.Preview.Zoom)
	}
}

func TestPreviewCacheInstantReopenAndPrefetch(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a := state.New(ctx, server.New(t.TempDir()))
	updates := make(chan func(), 64)
	a.Update = func(fn func()) { updates <- fn }

	source := nativePhotoFixture(t)
	a.Scan(source)
	waitFor := func(done func() bool) {
		t.Helper()
		deadline := time.NewTimer(10 * time.Second)
		defer deadline.Stop()
		for !done() {
			select {
			case fn := <-updates:
				fn()
			case <-deadline.C:
				t.Fatal("timed out waiting for preview update")
			}
		}
	}
	waitFor(func() bool { return a.Task == "" })

	// Open photo 0 and wait for decode + prefetch of photo 1.
	a.OpenPreview(a.Filtered[0], 0)
	waitFor(func() bool { return a.Preview.Image != nil })

	// Close and reopen photo 0: must hit LRU cache synchronously (instant).
	a.ClosePreview()
	a.OpenPreview(a.Filtered[0], 0)
	if a.Preview.Image == nil {
		t.Fatal("reopening cached photo was not instantaneous")
	}

	// Drain prefetch updates briefly, then step to photo 1.
	drainDeadline := time.NewTimer(2 * time.Second)
	defer drainDeadline.Stop()
	for len(updates) > 0 {
		(<-updates)()
	}
	a.StepPreview(1)
	waitFor(func() bool { return a.Preview.Image != nil })
	a.ClosePreview()
}
