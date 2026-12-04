package sync

import (
	"context"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func TestLocalWatcherDetectsNewFileAndDebounces(t *testing.T) {
	dir := t.TempDir()
	var fired atomic.Int32
	ch := make(chan string, 4)

	w := NewLocalWatcher(30*time.Millisecond, 60*time.Millisecond, func(pairID string) {
		fired.Add(1)
		ch <- pairID
	})
	w.SetRoots(map[string]string{"pair-1": dir})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	w.Start(ctx)
	defer w.Stop()

	// Wait for initial baseline capture.
	time.Sleep(70 * time.Millisecond)

	if err := os.WriteFile(filepath.Join(dir, "DSC0001.JPG"), []byte("photo-data"), 0644); err != nil {
		t.Fatal(err)
	}

	select {
	case id := <-ch:
		if id != "pair-1" {
			t.Fatalf("expected pair-1, got %q", id)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for watcher change callback")
	}
}

func TestLocalWatcherSuppressesEngineWrites(t *testing.T) {
	dir := t.TempDir()
	ch := make(chan string, 4)

	w := NewLocalWatcher(30*time.Millisecond, 60*time.Millisecond, func(pairID string) {
		ch <- pairID
	})
	w.SetRoots(map[string]string{"pair-1": dir})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	w.Start(ctx)
	defer w.Stop()

	time.Sleep(70 * time.Millisecond)

	target := filepath.Join(dir, "downloaded.ARW")
	w.Suppress(target, 2*time.Second)
	if err := os.WriteFile(target, []byte("remote-raw"), 0644); err != nil {
		t.Fatal(err)
	}

	select {
	case id := <-ch:
		t.Fatalf("expected suppressed write not to trigger callback, got %q", id)
	case <-time.After(250 * time.Millisecond):
	}
}

func TestLocalWatcherIgnoresHiddenAndTempFiles(t *testing.T) {
	dir := t.TempDir()
	ch := make(chan string, 4)

	w := NewLocalWatcher(30*time.Millisecond, 60*time.Millisecond, func(pairID string) {
		ch <- pairID
	})
	w.SetRoots(map[string]string{"pair-1": dir})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	w.Start(ctx)
	defer w.Stop()

	time.Sleep(70 * time.Millisecond)

	_ = os.WriteFile(filepath.Join(dir, ".DS_Store"), []byte("junk"), 0644)
	_ = os.WriteFile(filepath.Join(dir, ".lightdesk-dl-abc.part"), []byte("partial"), 0644)

	select {
	case id := <-ch:
		t.Fatalf("expected ignored files not to trigger callback, got %q", id)
	case <-time.After(250 * time.Millisecond):
	}
}
