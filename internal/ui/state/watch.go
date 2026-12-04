package state

import (
	"context"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"lightdesk/internal/server"
)

const (
	defaultLocalWatchPoll     = 2 * time.Second
	defaultLocalWatchDebounce = 600 * time.Millisecond
)

type localWatchEntry struct {
	size  int64
	mtime int64
	isDir bool
}

type localWatchState struct {
	enabled       bool
	root          string
	cancel        context.CancelFunc
	wg            sync.WaitGroup
	refreshCancel context.CancelFunc
	refreshSeq    uint64
	refreshing    bool
	dirty         bool
	retryPending  atomic.Bool
	pollInterval  time.Duration
	debounce      time.Duration
}

// StartLocalWatch enables background monitoring of the active local photo directory.
func (a *Browser) StartLocalWatch() {
	a.localWatch.enabled = true
	if !a.SystemPhotos.Active && a.Root != "" {
		a.watchLocalRoot(a.Root)
	}
}

// CloseLocalWatch stops the local directory watcher and waits for its goroutine to exit.
func (a *Browser) CloseLocalWatch() {
	a.localWatch.enabled = false
	a.stopLocalWatch()
	a.localWatch.wg.Wait()
}

// ConfigureLocalWatch sets custom poll and debounce intervals for the local root watcher (useful in tests).
func (a *Browser) ConfigureLocalWatch(pollInterval, debounce time.Duration) {
	a.localWatch.pollInterval = pollInterval
	a.localWatch.debounce = debounce
}

// RefreshCurrentSource reloads the active source (System Photos or current local directory).
func (a *Browser) RefreshCurrentSource() {
	if a.Task != "" || a.Picking {
		return
	}
	if a.SystemPhotos.Active {
		if !a.SystemPhotos.Loading {
			a.RetrySystemPhotos()
		}
		return
	}
	if a.Root != "" {
		a.Scan(a.Root)
	}
}

func sameLocalRoot(a, b string) bool {
	ca, cb := filepath.Clean(a), filepath.Clean(b)
	if ca == cb {
		return true
	}
	ra, errA := filepath.EvalSymlinks(ca)
	rb, errB := filepath.EvalSymlinks(cb)
	return errA == nil && errB == nil && filepath.Clean(ra) == filepath.Clean(rb)
}

// NotifyLocalRootChanged marks localRoot dirty and schedules a silent refresh when idle.
func (a *Browser) NotifyLocalRootChanged(localRoot string) {
	if a.SystemPhotos.Active || a.Root == "" || localRoot == "" {
		return
	}
	if !sameLocalRoot(a.Root, localRoot) {
		return
	}
	cleanRoot := filepath.Clean(a.Root)
	if a.localWatch.root != cleanRoot {
		a.watchLocalRoot(cleanRoot)
	}
	a.markLocalRootDirty(cleanRoot)
}

func (a *Browser) stopLocalWatch() {
	w := &a.localWatch
	if w.cancel != nil {
		w.cancel()
		w.cancel = nil
	}
	if w.refreshCancel != nil {
		w.refreshCancel()
		w.refreshCancel = nil
	}
	w.refreshSeq++
	w.root = ""
	w.refreshing = false
	w.dirty = false
	w.retryPending.Store(false)
}

func (a *Browser) cancelInFlightLocalRefresh() {
	w := &a.localWatch
	if w.refreshCancel != nil {
		w.refreshCancel()
		w.refreshCancel = nil
	}
	w.refreshSeq++
	w.refreshing = false
	w.dirty = false
	w.retryPending.Store(false)
}

func (a *Browser) watchLocalRoot(root string) {
	clean := filepath.Clean(strings.TrimSpace(root))
	if clean == "" || clean == "." || a.SystemPhotos.Active {
		a.stopLocalWatch()
		return
	}
	if !a.localWatch.enabled || a.Update == nil || a.Lib == nil || a.Ctx == nil {
		a.localWatch.root = clean
		return
	}
	w := &a.localWatch
	if w.root == clean && w.cancel != nil {
		return
	}
	a.stopLocalWatch()

	ctx, cancel := context.WithCancel(a.Ctx)
	w.root = clean
	w.cancel = cancel

	poll := w.pollInterval
	if poll <= 0 {
		poll = defaultLocalWatchPoll
	}
	debounce := w.debounce
	if debounce <= 0 {
		debounce = defaultLocalWatchDebounce
	}

	w.wg.Go(func() {
		defer cancel()
		a.runLocalWatchLoop(ctx, clean, poll, debounce)
	})
}

func (a *Browser) runLocalWatchLoop(ctx context.Context, root string, poll, debounce time.Duration) {
	prev, prevErr := captureLocalMediaSnapshot(root)
	offline := prevErr != nil

	ticker := time.NewTicker(poll)
	defer ticker.Stop()

	var settleTimer *time.Timer
	var settleC <-chan time.Time
	stopSettle := func() {
		if settleTimer != nil {
			if !settleTimer.Stop() {
				select {
				case <-settleTimer.C:
				default:
				}
			}
			settleTimer = nil
			settleC = nil
		}
	}
	defer stopSettle()

	armSettle := func() {
		if settleTimer == nil {
			settleTimer = time.NewTimer(debounce)
			settleC = settleTimer.C
			return
		}
		if !settleTimer.Stop() {
			select {
			case <-settleTimer.C:
			default:
			}
		}
		settleTimer.Reset(debounce)
	}

	notifyDirty := func() {
		a.Update(func() {
			if ctx.Err() != nil {
				return
			}
			a.markLocalRootDirty(root)
		})
	}

	notifyOffline := func() {
		a.Update(func() {
			if ctx.Err() != nil || a.SystemPhotos.Active || filepath.Clean(a.Root) != root {
				return
			}
			if !a.Search.Offline {
				a.markSearchOffline()
			}
		})
	}

	for {
		select {
		case <-ctx.Done():
			return

		case <-settleC:
			settleTimer = nil
			settleC = nil
			snap, err := captureLocalMediaSnapshot(root)
			if err != nil {
				if !offline {
					offline = true
					prev = nil
					notifyOffline()
				}
				continue
			}
			if offline || !maps.Equal(prev, snap) {
				offline = false
				prev = snap
				armSettle()
				continue
			}
			notifyDirty()

		case <-ticker.C:
			snap, err := captureLocalMediaSnapshot(root)
			if err != nil {
				if !offline {
					offline = true
					prev = nil
					stopSettle()
					notifyOffline()
				}
				continue
			}
			if offline {
				offline = false
				prev = snap
				stopSettle()
				notifyDirty()
				continue
			}
			if !maps.Equal(prev, snap) {
				prev = snap
				armSettle()
				continue
			}
			if settleTimer == nil && a.localWatch.retryPending.Load() {
				a.Update(func() {
					if ctx.Err() != nil {
						return
					}
					a.trySilentLocalRefresh()
				})
			}
		}
	}
}

func captureLocalMediaSnapshot(root string) (map[string]localWatchEntry, error) {
	st, err := os.Stat(root)
	if err != nil {
		return nil, err
	}
	if !st.IsDir() {
		return nil, os.ErrNotExist
	}
	snap := make(map[string]localWatchEntry)
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			if p == root {
				return walkErr
			}
			return nil
		}
		if p == root {
			return nil
		}
		if d.IsDir() {
			if strings.HasPrefix(d.Name(), ".") {
				return filepath.SkipDir
			}
			rel, err := filepath.Rel(root, p)
			if err == nil {
				// Track directory presence without mtime so ignored/temp files never trigger false rescans.
				snap[rel] = localWatchEntry{isDir: true}
			}
			return nil
		}
		if strings.HasPrefix(d.Name(), "._") || d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		if !server.IsSupportedMedia(d.Name()) {
			return nil
		}
		info, err := d.Info()
		if err != nil || !info.Mode().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return nil
		}
		snap[rel] = localWatchEntry{
			size:  info.Size(),
			mtime: info.ModTime().UnixNano(),
		}
		return nil
	})
	return snap, err
}

func (a *Browser) markLocalRootDirty(root string) {
	if a.SystemPhotos.Active || a.Root == "" || filepath.Clean(a.Root) != filepath.Clean(root) {
		return
	}
	a.localWatch.dirty = true
	a.trySilentLocalRefresh()
}

func (a *Browser) canSilentRefreshLocal(root string) bool {
	if a.SystemPhotos.Active || a.Root == "" || root == "" {
		return false
	}
	if filepath.Clean(a.Root) != filepath.Clean(root) {
		return false
	}
	return a.Lib != nil && a.Update != nil && a.Task == "" && !a.Picking &&
		a.fileOpsPending == 0 && a.Gallery.Drag == nil && a.Folders.Rename == nil &&
		!a.localWatch.refreshing
}

func (a *Browser) trySilentLocalRefresh() {
	w := &a.localWatch
	if !w.dirty {
		w.retryPending.Store(false)
		return
	}
	root := w.root
	if root == "" && a.Root != "" {
		root = filepath.Clean(a.Root)
	}
	if !a.canSilentRefreshLocal(root) {
		w.retryPending.Store(true)
		return
	}

	w.dirty = false
	w.refreshing = true
	w.retryPending.Store(false)
	w.refreshSeq++
	seq := w.refreshSeq

	ctx, cancel := context.WithCancel(a.Ctx)
	w.refreshCancel = cancel

	a.Jobs.Go(func() {
		defer cancel()
		result, err := a.Lib.Scan(ctx, root, func(server.Progress) {})
		if ctx.Err() != nil {
			return
		}
		a.Update(func() {
			if w.refreshSeq != seq || a.Ctx.Err() != nil {
				return
			}
			w.refreshCancel = nil
			w.refreshing = false
			if a.SystemPhotos.Active || filepath.Clean(a.Root) != filepath.Clean(root) {
				return
			}
			if err != nil {
				if errors.Is(err, os.ErrNotExist) && !a.Search.Offline {
					a.markSearchOffline()
				}
				return
			}
			if a.Task != "" || a.Picking || a.fileOpsPending > 0 || a.Gallery.Drag != nil || a.Folders.Rename != nil {
				w.dirty = true
				w.retryPending.Store(true)
				return
			}
			a.applyLocalRefresh(result)
			if w.dirty {
				a.trySilentLocalRefresh()
			}
		})
	})
}

func (a *Browser) applyLocalRefresh(result server.Result) bool {
	samePhotos := slices.Equal(a.Photos, result.Photos)
	sameDirs := equalStringSets(a.Folders.AllFolders(a.Root), result.Directories)
	wasOffline := a.Search.Offline
	if !wasOffline && samePhotos && sameDirs {
		a.Warnings = result.Warnings
		return false
	}

	selected := make(map[string]uint64, len(a.Selected))
	for i, order := range a.Selected {
		if i >= 0 && i < len(a.Photos) {
			selected[a.Photos[i].Path] = order
		}
	}
	var cursorPath, anchorPath string
	if a.Cursor >= 0 && a.Cursor < len(a.Filtered) {
		cursorPath = a.Photos[a.Filtered[a.Cursor]].Path
	}
	if a.Anchor >= 0 && a.Anchor < len(a.Filtered) {
		anchorPath = a.Photos[a.Filtered[a.Anchor]].Path
	}
	var active server.Photo
	if a.Preview.Open && a.Preview.Photo >= 0 && a.Preview.Photo < len(a.Photos) {
		active = a.Photos[a.Preview.Photo]
	}

	dates, dateAnchor := maps.Clone(a.SelectedDates), a.dateAnchor
	selectedFolder := a.Folders.Selected
	var openFolders []string
	for _, dir := range a.Folders.AllFolders(a.Root) {
		if a.Folders.Outline.Open.Has(dir) {
			openFolders = append(openFolders, dir)
		}
	}
	scroll, datesScroll := a.Gallery.Scroll.Y, a.Gallery.Dates.Y

	a.replaceLibrary(result)

	dirSet := make(map[string]bool, len(result.Directories))
	for _, dir := range result.Directories {
		dirSet[dir] = true
	}
	for _, dir := range openFolders {
		if dirSet[dir] {
			a.Folders.Outline.Open.Add(dir)
		}
	}
	if selectedFolder != "" && dirSet[selectedFolder] {
		a.Folders.Selected = selectedFolder
		a.Folders.PendingSelect = selectedFolder
	}

	for date := range dates {
		if a.dateCounts[date] == 0 {
			delete(dates, date)
		}
	}
	a.SelectedDates = dates
	if a.dateCounts[dateAnchor] != 0 {
		a.dateAnchor = dateAnchor
	}

	a.applyBrowseFilters()
	a.Gallery.Scroll.Y, a.Gallery.Dates.Y = scroll, datesScroll

	previewIdx := -1
	for i, photo := range a.Photos {
		if order := selected[photo.Path]; order != 0 {
			a.Selected[i] = order
			a.SelectedBytes += photo.Size
		}
		if active.Path != "" && photo.Path == active.Path {
			previewIdx = i
		}
	}

	if cursorPath != "" || anchorPath != "" {
		for pos, idx := range a.Filtered {
			p := a.Photos[idx].Path
			if cursorPath != "" && p == cursorPath {
				a.Cursor = pos
			}
			if anchorPath != "" && p == anchorPath {
				a.Anchor = pos
			}
		}
	}

	if active.Path != "" {
		pos := slices.Index(a.Filtered, previewIdx)
		switch {
		case pos < 0:
			a.ClosePreview()
		case a.Photos[previewIdx].ID != active.ID:
			a.OpenPreview(previewIdx, pos)
		default:
			a.Preview.Photo, a.Preview.At = previewIdx, pos
		}
	}

	a.finishSearchScan(true)
	return true
}

func equalStringSets(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	ca := slices.Clone(a)
	cb := slices.Clone(b)
	slices.Sort(ca)
	slices.Sort(cb)
	return slices.Equal(ca, cb)
}
