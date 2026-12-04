package state

import (
	"context"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"path/filepath"
	"testing"
	"time"

	"lightdesk/internal/library"
)

func writeTestJPEG(t *testing.T, path string, r uint8, stamp time.Time) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	img := image.NewRGBA(image.Rect(0, 0, 32, 24))
	for y := range 24 {
		for x := range 32 {
			img.SetRGBA(x, y, color.RGBA{R: r, G: uint8(x * 4), B: uint8(y * 4), A: 255})
		}
	}
	err = jpeg.Encode(f, img, nil)
	f.Close()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, stamp, stamp); err != nil {
		t.Fatal(err)
	}
}

func runUpdatesUntil(t *testing.T, updates <-chan func(), timeout time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	for !cond() {
		select {
		case fn := <-updates:
			fn()
		case <-deadline.C:
			t.Fatalf("timed out waiting for condition after %v", timeout)
		}
	}
}

func TestLocalWatchAutoRefreshesAndPreservesState(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	a := New(ctx, library.New(t.TempDir()))
	defer func() {
		cancel()
		a.CloseLocalWatch()
		a.Jobs.Wait()
	}()
	a.ConfigureLocalWatch(20*time.Millisecond, 30*time.Millisecond)
	updates := make(chan func(), 128)
	a.Update = func(fn func()) { updates <- fn }
	a.StartLocalWatch()

	root := t.TempDir()
	t1 := time.Date(2026, time.October, 25, 12, 0, 0, 0, time.Local)
	t2 := time.Date(2026, time.October, 26, 12, 0, 0, 0, time.Local)
	p1 := filepath.Join(root, "IMG_001.JPG")
	p2 := filepath.Join(root, "IMG_002.JPG")
	writeTestJPEG(t, p1, 40, t1)
	writeTestJPEG(t, p2, 80, t2)

	a.Scan(root)
	runUpdatesUntil(t, updates, 5*time.Second, func() bool {
		return a.Task == "" && len(a.Photos) == 2
	})

	// Select IMG_001, open preview on IMG_002, and scroll down.
	idx1, idx2 := -1, -1
	for i, p := range a.Photos {
		switch p.Name {
		case "IMG_001.JPG":
			idx1 = i
		case "IMG_002.JPG":
			idx2 = i
		}
	}
	if idx1 < 0 || idx2 < 0 {
		t.Fatalf("missing scanned photos: %+v", a.Photos)
	}
	a.SetSelected(idx1, true)
	a.Gallery.Scroll.Y = 120
	a.Preview.Open = true
	a.Preview.Photo = idx2
	a.Preview.At = 0

	// Adding an external photo should automatically refresh while keeping selection, scroll, and preview.
	p3 := filepath.Join(root, "sub", "IMG_003.JPG")
	writeTestJPEG(t, p3, 140, t2.Add(time.Minute))

	runUpdatesUntil(t, updates, 5*time.Second, func() bool {
		return len(a.Photos) == 3
	})

	if len(a.Selected) != 1 {
		t.Fatalf("expected 1 preserved selection, got %v", a.Selected)
	}
	for selIdx := range a.Selected {
		if a.Photos[selIdx].Name != "IMG_001.JPG" {
			t.Fatalf("selected photo changed to %s", a.Photos[selIdx].Name)
		}
		if a.SelectedBytes != a.Photos[selIdx].Size {
			t.Fatalf("selected bytes = %d, want %d", a.SelectedBytes, a.Photos[selIdx].Size)
		}
	}
	if !a.Preview.Open || a.Photos[a.Preview.Photo].Name != "IMG_002.JPG" {
		t.Fatalf("preview was disrupted: open=%v, photo=%d", a.Preview.Open, a.Preview.Photo)
	}
	if a.Gallery.Scroll.Y != 120 {
		t.Fatalf("scroll position = %.1f, want 120", a.Gallery.Scroll.Y)
	}
	if len(a.Folders.AllFolders(a.Root)) != 2 {
		t.Fatalf("new subfolder missing from navigation: %v", a.Folders.AllFolders(a.Root))
	}

	// Deleting a photo externally should also propagate automatically.
	if err := os.Remove(p3); err != nil {
		t.Fatal(err)
	}
	runUpdatesUntil(t, updates, 5*time.Second, func() bool {
		return len(a.Photos) == 2
	})
}

func TestLocalWatchRetriesDirtyRefreshAfterBusy(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	a := New(ctx, library.New(t.TempDir()))
	defer func() {
		cancel()
		a.CloseLocalWatch()
		a.Jobs.Wait()
	}()
	a.ConfigureLocalWatch(20*time.Millisecond, 30*time.Millisecond)
	updates := make(chan func(), 128)
	a.Update = func(fn func()) { updates <- fn }
	a.StartLocalWatch()

	root := t.TempDir()
	stamp := time.Date(2026, time.October, 26, 12, 0, 0, 0, time.Local)
	writeTestJPEG(t, filepath.Join(root, "IMG_001.JPG"), 30, stamp)

	a.Scan(root)
	runUpdatesUntil(t, updates, 5*time.Second, func() bool {
		return a.Task == "" && len(a.Photos) == 1
	})

	// Simulate an active foreground task when sync downloads a new file.
	a.Task = CopyTask
	writeTestJPEG(t, filepath.Join(root, "IMG_002.JPG"), 90, stamp.Add(time.Minute))
	a.NotifyLocalRootChanged(root)

	if len(a.Photos) != 1 || !a.localWatch.dirty {
		t.Fatalf("expected refresh to defer while busy: photos=%d, dirty=%v", len(a.Photos), a.localWatch.dirty)
	}

	// Once the task ends, the deferred dirty refresh must run automatically without dropping.
	a.Task = ""
	runUpdatesUntil(t, updates, 5*time.Second, func() bool {
		return len(a.Photos) == 2
	})
}

func TestLocalWatchRecoversAfterRootUnavailable(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	a := New(ctx, library.New(t.TempDir()))
	defer func() {
		cancel()
		a.CloseLocalWatch()
		a.Jobs.Wait()
	}()
	a.ConfigureLocalWatch(20*time.Millisecond, 30*time.Millisecond)
	updates := make(chan func(), 128)
	a.Update = func(fn func()) { updates <- fn }
	a.StartLocalWatch()

	parent := t.TempDir()
	mount := filepath.Join(parent, "SDCARD")
	stamp := time.Date(2026, time.October, 26, 12, 0, 0, 0, time.Local)
	writeTestJPEG(t, filepath.Join(mount, "IMG_001.JPG"), 50, stamp)

	a.Scan(mount)
	runUpdatesUntil(t, updates, 5*time.Second, func() bool {
		return a.Task == "" && len(a.Photos) == 1
	})

	// Unmount / remove the directory and wait for offline detection.
	if err := os.RemoveAll(mount); err != nil {
		t.Fatal(err)
	}
	runUpdatesUntil(t, updates, 5*time.Second, func() bool {
		return a.Search.Offline
	})

	// Re-mount with a new photo; watcher should automatically refresh and come back online.
	writeTestJPEG(t, filepath.Join(mount, "IMG_001.JPG"), 50, stamp)
	writeTestJPEG(t, filepath.Join(mount, "IMG_002.JPG"), 120, stamp.Add(time.Minute))
	runUpdatesUntil(t, updates, 5*time.Second, func() bool {
		return len(a.Photos) == 2 && !a.Search.Offline
	})
}
