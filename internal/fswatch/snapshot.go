package fswatch

import (
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// EntryMode controls how an entry is included in snapshots.
type EntryMode uint8

const (
	// Skip ignores an entry and prunes its subtree if it is a directory.
	Skip EntryMode = iota
	// Track compares an entry's size, modification time, and type.
	Track
	// PresenceOnly compares an entry's presence and type.
	PresenceOnly
)

type fingerprint struct {
	size  int64
	mtime int64
	isDir bool
}

type snapshot map[string]fingerprint

func (w *Watcher) capture(root string) (snapshot, error) {
	info, err := os.Stat(root)
	if err != nil {
		return nil, err
	}
	next := make(snapshot)
	if !info.IsDir() {
		// Availability-aware callers treat a file replacing the root as offline.
		if w.opts.OnOffline != nil {
			return nil, os.ErrNotExist
		}
		return next, nil
	}
	err = filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if path == root {
			if w.opts.OnOffline != nil {
				return walkErr
			}
			return nil
		}
		if walkErr != nil || entry.Type()&fs.ModeSymlink != 0 {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return nil
		}
		if w.opts.Normalize != nil {
			rel = w.opts.Normalize(rel)
		}
		mode := Track
		if w.opts.Filter != nil {
			mode = w.opts.Filter(rel, entry)
		}
		switch mode {
		case Skip:
			if entry.IsDir() {
				return filepath.SkipDir
			}
		case PresenceOnly:
			next[rel] = fingerprint{isDir: entry.IsDir()}
		case Track:
			if info, err := entry.Info(); err == nil {
				next[rel] = fingerprint{size: info.Size(), mtime: info.ModTime().UnixNano(), isDir: entry.IsDir()}
			}
		}
		return nil
	})
	return next, err
}

// changed is called with the watcher lock held.
func (w *Watcher) changed(root string, previous, next snapshot, now time.Time) bool {
	for rel, entry := range next {
		if old, ok := previous[rel]; (!ok || old != entry) && !w.isSuppressed(root, rel, now) {
			return true
		}
	}
	for rel := range previous {
		if _, ok := next[rel]; !ok && !w.isSuppressed(root, rel, now) {
			return true
		}
	}
	return false
}

func (w *Watcher) isSuppressed(root, rel string, now time.Time) bool {
	path := filepath.Join(root, filepath.FromSlash(rel))
	return now.Before(w.suppressed[path])
}
