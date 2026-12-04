// Package fswatch polls directory snapshots and debounces filesystem changes.
package fswatch

import (
	"context"
	"io/fs"
	"maps"
	"path/filepath"
	"sync"
	"time"
)

// Options selects snapshot and notification policies for a watcher.
type Options struct {
	PollInterval time.Duration
	Debounce     time.Duration

	// CaptureOnStart takes an initial baseline before the first poll.
	CaptureOnStart bool
	// SettleOnTimer rechecks pending changes when the debounce duration elapses.
	// Otherwise, changes settle only on a poll that finds no further changes.
	SettleOnTimer bool
	Normalize     func(rel string) string
	Filter        func(rel string, entry fs.DirEntry) EntryMode

	OnChange func(ctx context.Context, id string)
	// OnOffline enables availability tracking. The initial capture establishes
	// availability silently. Recovery from an unavailable root calls OnChange.
	// Without availability tracking, failed snapshots leave the baseline intact.
	OnOffline func(ctx context.Context, id string)
	// OnIdle runs on polls of an available, unchanged root with no pending changes.
	OnIdle func(ctx context.Context, id string)
}

type watchedRoot struct {
	path     string
	snapshot snapshot
	seen     bool
	pending  time.Time
	revision uint64
}

// Watcher holds the roots and baselines for one polling loop.
type Watcher struct {
	opts       Options
	mu         sync.Mutex
	roots      map[string]*watchedRoot
	suppressed map[string]time.Time
}

func New(opts Options) *Watcher {
	if opts.PollInterval <= 0 {
		opts.PollInterval = 2 * time.Second
	}
	if opts.Debounce <= 0 {
		opts.Debounce = 2 * time.Second
	}
	return &Watcher{
		opts:       opts,
		roots:      make(map[string]*watchedRoot),
		suppressed: make(map[string]time.Time),
	}
}

// SetRoots replaces the watched root ID to path mapping, retaining unchanged baselines.
func (w *Watcher) SetRoots(roots map[string]string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	next := make(map[string]*watchedRoot, len(roots))
	for id, path := range roots {
		path = filepath.Clean(path)
		if path == "." {
			continue
		}
		if prev := w.roots[id]; prev != nil && prev.path == path {
			next[id] = prev
		} else {
			next[id] = &watchedRoot{path: path}
		}
	}
	w.roots = next
}

// Suppress temporarily ignores changes to an individual absolute path.
func (w *Watcher) Suppress(path string, ttl time.Duration) {
	if ttl <= 0 {
		ttl = 5 * time.Second
	}
	w.mu.Lock()
	w.suppressed[filepath.Clean(path)] = time.Now().Add(ttl)
	w.mu.Unlock()
}

// RefreshBaseline captures a new baseline and clears pending changes for id.
func (w *Watcher) RefreshBaseline(id string) {
	w.mu.Lock()
	root := w.roots[id]
	w.mu.Unlock()
	if root == nil {
		return
	}
	snap, err := w.capture(root.path)
	if err != nil {
		return
	}
	w.mu.Lock()
	if w.roots[id] == root {
		root.snapshot, root.seen = snap, true
		root.pending = time.Time{}
		root.revision++
	}
	w.mu.Unlock()
}

// Run polls until ctx is cancelled. Calls to Run on the same Watcher must be sequential.
func (w *Watcher) Run(ctx context.Context) {
	if w.opts.CaptureOnStart && ctx.Err() == nil {
		w.check(ctx, time.Now(), false, true)
	}
	ticker := time.NewTicker(w.opts.PollInterval)
	defer ticker.Stop()

	var timer *time.Timer
	defer func() {
		if timer != nil {
			timer.Stop()
		}
	}()
	for {
		var settle <-chan time.Time
		if w.opts.SettleOnTimer {
			if due := w.nextDeadline(); !due.IsZero() {
				if timer == nil {
					timer = time.NewTimer(time.Until(due))
				} else {
					timer.Reset(time.Until(due))
				}
				settle = timer.C
			}
		}
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			w.check(ctx, now, false, false)
		case now := <-settle:
			w.check(ctx, now, true, false)
		}
	}
}

func (w *Watcher) nextDeadline() time.Time {
	w.mu.Lock()
	defer w.mu.Unlock()
	var next time.Time
	for _, root := range w.roots {
		if !root.pending.IsZero() {
			due := root.pending.Add(w.opts.Debounce)
			if next.IsZero() || due.Before(next) {
				next = due
			}
		}
	}
	return next
}

func (w *Watcher) check(ctx context.Context, now time.Time, settling, initial bool) {
	w.mu.Lock()
	roots := maps.Clone(w.roots)
	for path, until := range w.suppressed {
		if now.After(until) {
			delete(w.suppressed, path)
		}
	}
	w.mu.Unlock()

	type notification struct {
		id   string
		hook func(context.Context, string)
	}
	var notify []notification
	for id, root := range roots {
		hook := w.checkRoot(id, root, now, settling, initial)
		if hook != nil {
			notify = append(notify, notification{id, hook})
		}
	}
	for _, event := range notify {
		event.hook(ctx, event.id)
	}
}

func (w *Watcher) checkRoot(id string, root *watchedRoot, now time.Time, settling, initial bool) func(context.Context, string) {
	w.mu.Lock()
	revision := root.revision
	due := !root.pending.IsZero() && now.Sub(root.pending) >= w.opts.Debounce
	skip := (settling && !due) || (initial && root.seen)
	w.mu.Unlock()
	if skip {
		return nil
	}
	snap, err := w.capture(root.path)
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.roots[id] != root || root.revision != revision {
		return nil
	}

	if err != nil {
		if w.opts.OnOffline == nil {
			return nil
		}
		wasOnline := root.snapshot != nil
		root.snapshot, root.seen, root.pending = nil, true, time.Time{}
		if wasOnline {
			return w.opts.OnOffline
		}
		return nil
	}
	if !root.seen {
		root.snapshot, root.seen = snap, true
		return nil
	}
	recovered := root.snapshot == nil
	changed := w.changed(root.path, root.snapshot, snap, now)
	root.snapshot = snap
	if recovered && !settling {
		root.pending = time.Time{}
		return w.opts.OnChange
	}
	if changed || recovered {
		if w.opts.SettleOnTimer {
			now = time.Now()
		}
		root.pending = now
		return nil
	}
	if !root.pending.IsZero() {
		if due && (settling || !w.opts.SettleOnTimer) {
			root.pending = time.Time{}
			return w.opts.OnChange
		}
		return nil
	}
	if !settling {
		return w.opts.OnIdle
	}
	return nil
}
