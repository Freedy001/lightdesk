package sync

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"time"
)

type fileFingerprint struct {
	size  int64
	mtime int64
	isDir bool
}

// LocalWatcher monitors bound local roots for filesystem changes with debouncing
// and write-back suppression for files modified by the sync engine itself.
type LocalWatcher struct {
	mu           sync.Mutex
	roots        map[string]string // pairID -> cleaned localRoot
	snapshots    map[string]map[string]fileFingerprint
	suppressed   map[string]time.Time // cleaned absPath -> suppress until
	pendingSince map[string]time.Time // pairID -> last detected change time
	pollInterval time.Duration
	debounce     time.Duration
	onChange     func(pairID string)
	cancel       context.CancelFunc
	wg           sync.WaitGroup
}

// NewLocalWatcher creates a LocalWatcher that invokes onChange(pairID) after changes settle.
func NewLocalWatcher(pollInterval, debounce time.Duration, onChange func(pairID string)) *LocalWatcher {
	if pollInterval <= 0 {
		pollInterval = 2 * time.Second
	}
	if debounce <= 0 {
		debounce = 2 * time.Second
	}
	return &LocalWatcher{
		roots:        make(map[string]string),
		snapshots:    make(map[string]map[string]fileFingerprint),
		suppressed:   make(map[string]time.Time),
		pendingSince: make(map[string]time.Time),
		pollInterval: pollInterval,
		debounce:     debounce,
		onChange:     onChange,
	}
}

// SetRoots replaces the watched pairID -> localRoot mapping.
func (w *LocalWatcher) SetRoots(roots map[string]string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	next := make(map[string]string, len(roots))
	for id, root := range roots {
		clean := filepath.Clean(root)
		if clean == "" || clean == "." {
			continue
		}
		next[id] = clean
		if prev, ok := w.roots[id]; !ok || prev != clean {
			delete(w.snapshots, id)
			delete(w.pendingSince, id)
		}
	}
	for id := range w.snapshots {
		if _, ok := next[id]; !ok {
			delete(w.snapshots, id)
			delete(w.pendingSince, id)
		}
	}
	w.roots = next
}

// Suppress temporarily ignores changes to absPath (used before engine writes/deletes local files).
func (w *LocalWatcher) Suppress(absPath string, ttl time.Duration) {
	if ttl <= 0 {
		ttl = 5 * time.Second
	}
	clean := filepath.Clean(absPath)
	w.mu.Lock()
	w.suppressed[clean] = time.Now().Add(ttl)
	w.mu.Unlock()
}

// RefreshBaseline re-captures the current filesystem state for pairID after an engine sync pass,
// preventing self-inflicted re-triggers.
func (w *LocalWatcher) RefreshBaseline(pairID string) {
	w.mu.Lock()
	root := w.roots[pairID]
	w.mu.Unlock()
	if root == "" {
		return
	}
	snap, err := captureDirSnapshot(root)
	if err != nil {
		return
	}
	w.mu.Lock()
	if w.roots[pairID] == root {
		w.snapshots[pairID] = snap
		delete(w.pendingSince, pairID)
	}
	w.mu.Unlock()
}

// Start begins polling watched directories until ctx is cancelled or Stop is called.
func (w *LocalWatcher) Start(ctx context.Context) {
	w.mu.Lock()
	if w.cancel != nil {
		w.mu.Unlock()
		return
	}
	watchCtx, cancel := context.WithCancel(ctx)
	w.cancel = cancel
	w.mu.Unlock()

	w.wg.Add(1)
	go func() {
		defer w.wg.Done()
		ticker := time.NewTicker(w.pollInterval)
		defer ticker.Stop()
		for {
			select {
			case <-watchCtx.Done():
				return
			case now := <-ticker.C:
				w.pollOnce(now)
			}
		}
	}()
}

// Stop terminates the watcher loop and waits for it to exit.
func (w *LocalWatcher) Stop() {
	w.mu.Lock()
	cancel := w.cancel
	w.cancel = nil
	w.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	w.wg.Wait()
}

func (w *LocalWatcher) pollOnce(now time.Time) {
	w.mu.Lock()
	rootsCopy := make(map[string]string, len(w.roots))
	for id, r := range w.roots {
		rootsCopy[id] = r
	}
	// Prune expired suppressions.
	for path, until := range w.suppressed {
		if now.After(until) {
			delete(w.suppressed, path)
		}
	}
	w.mu.Unlock()

	var toFire []string
	for pairID, root := range rootsCopy {
		snap, err := captureDirSnapshot(root)
		if err != nil {
			continue
		}
		w.mu.Lock()
		if w.roots[pairID] != root {
			w.mu.Unlock()
			continue
		}
		prev, hasPrev := w.snapshots[pairID]
		if !hasPrev {
			w.snapshots[pairID] = snap
			w.mu.Unlock()
			continue
		}
		changed := false
		for rel, fp := range snap {
			oldFP, ok := prev[rel]
			if !ok || oldFP != fp {
				abs := filepath.Join(root, filepath.FromSlash(rel))
				if until, sup := w.suppressed[filepath.Clean(abs)]; sup && now.Before(until) {
					continue
				}
				changed = true
				break
			}
		}
		if !changed {
			for rel := range prev {
				if _, ok := snap[rel]; !ok {
					abs := filepath.Join(root, filepath.FromSlash(rel))
					if until, sup := w.suppressed[filepath.Clean(abs)]; sup && now.Before(until) {
						continue
					}
					changed = true
					break
				}
			}
		}
		w.snapshots[pairID] = snap
		if changed {
			w.pendingSince[pairID] = now
		} else if since, pending := w.pendingSince[pairID]; pending && now.Sub(since) >= w.debounce {
			delete(w.pendingSince, pairID)
			toFire = append(toFire, pairID)
		}
		w.mu.Unlock()
	}

	if w.onChange != nil {
		for _, pairID := range toFire {
			w.onChange(pairID)
		}
	}
}

func captureDirSnapshot(root string) (map[string]fileFingerprint, error) {
	info, err := os.Stat(root)
	if err != nil || !info.IsDir() {
		return nil, err
	}
	snap := make(map[string]fileFingerprint)
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		if p == root {
			return nil
		}
		if d.Type()&fs.ModeSymlink != 0 {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return nil
		}
		normRel := NormalizeRelPath(rel)
		if ShouldIgnorePath(normRel) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		fi, err := d.Info()
		if err != nil {
			return nil
		}
		snap[normRel] = fileFingerprint{
			size:  fi.Size(),
			mtime: fi.ModTime().UnixNano(),
			isDir: d.IsDir(),
		}
		return nil
	})
	return snap, err
}
