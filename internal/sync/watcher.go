package sync

import (
	"context"
	"io/fs"
	"sync"
	"time"

	"lightdesk/internal/fswatch"
)

// LocalWatcher monitors bound local roots with debouncing and suppression
// for files modified by the sync engine itself.
type LocalWatcher struct {
	watcher *fswatch.Watcher
	mu      sync.Mutex
	cancel  context.CancelFunc
	done    chan struct{}
}

// NewLocalWatcher creates a LocalWatcher that invokes onChange(pairID) after changes settle.
func NewLocalWatcher(pollInterval, debounce time.Duration, onChange func(pairID string)) *LocalWatcher {
	return &LocalWatcher{watcher: fswatch.New(fswatch.Options{
		PollInterval: pollInterval,
		Debounce:     debounce,
		Normalize:    NormalizeRelPath,
		Filter: func(rel string, _ fs.DirEntry) fswatch.EntryMode {
			if ShouldIgnorePath(rel) {
				return fswatch.Skip
			}
			return fswatch.Track
		},
		OnChange: func(_ context.Context, id string) {
			if onChange != nil {
				onChange(id)
			}
		},
	})}
}

// SetRoots replaces the watched pair ID to local directory mapping.
func (w *LocalWatcher) SetRoots(roots map[string]string) { w.watcher.SetRoots(roots) }

// Suppress ignores changes to absPath for ttl.
func (w *LocalWatcher) Suppress(absPath string, ttl time.Duration) { w.watcher.Suppress(absPath, ttl) }

// RefreshBaseline captures the current filesystem state after an engine sync pass.
func (w *LocalWatcher) RefreshBaseline(pairID string) { w.watcher.RefreshBaseline(pairID) }

// Start begins polling watched directories until ctx is cancelled or Stop is called.
func (w *LocalWatcher) Start(ctx context.Context) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.done != nil {
		return
	}
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	w.cancel, w.done = cancel, done
	go func() {
		defer close(done)
		w.watcher.Run(ctx)
	}()
}

// Stop terminates the watcher loop and waits for it to exit.
func (w *LocalWatcher) Stop() {
	w.mu.Lock()
	done := w.done
	if done != nil {
		w.cancel()
	}
	w.mu.Unlock()
	if done == nil {
		return
	}
	<-done
	w.mu.Lock()
	if w.done == done {
		w.cancel, w.done = nil, nil
	}
	w.mu.Unlock()
}
