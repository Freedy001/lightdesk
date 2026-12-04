package sync

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"

	"lightdesk/internal/transferrate"
)

// TrashFunc moves a local file or directory to the system trash.
type TrashFunc func(path string) (string, error)

// EngineOptions configures a SyncEngine instance.
type EngineOptions struct {
	Store          *Store
	Provider       RemoteProvider
	Config         Config
	TrashFile      TrashFunc
	OnSnapshot     func(EngineSnapshot)
	OnLocalChanged func(localRoot string)
	OnDeviceSync   func(accountID, deviceID string)
	WatchPoll      time.Duration
	WatchDebounce  time.Duration
}

// Engine coordinates multi-pair local <-> Google Drive synchronization, background watching,
// concurrent uploads/downloads, and conflict resolution.
type Engine struct {
	store          *Store
	trashFile      TrashFunc
	onSnapshot     func(EngineSnapshot)
	onLocalChanged func(localRoot string)
	onDeviceSync   func(accountID, deviceID string)

	mu              sync.RWMutex
	deviceAccount   string
	deviceEpoch     uint64
	deviceSuspended bool
	devicePending   deviceProgressUpdate
	deviceStoredID  string
	provider        RemoteProvider
	config          Config
	paused          bool
	running         bool
	syncing         bool
	activeUploads   int
	activeDownloads int
	doneFiles       int
	totalFiles      int
	bytesDone       int64
	bytesTotal      int64
	currentFile     string
	currentDir      TransferDirection
	lastError       string
	lastSyncAt      time.Time
	completedSeq    uint64
	pairStatus      map[string]PairStatus
	fileStates      map[string]FileSyncState
	conflicts       []ConflictItem
	speedStartedAt  time.Time
	samples         transferrate.Window[TransferDirection]
	inflightBytes   map[string]int64 // key: pairID+"\x00"+relPath -> reported bytes

	watcher   *LocalWatcher
	triggerCh chan string // "" = all pairs, non-empty = specific pairID
	runCancel context.CancelFunc
	syncMu    sync.Mutex // serializes sync passes & conflict resolutions
	wg        sync.WaitGroup
}

// NewEngine initializes a SyncEngine without starting background goroutines yet.
func NewEngine(opts EngineOptions) *Engine {
	cfg := opts.Config
	cfg.Normalize()
	trashFn := opts.TrashFile
	if trashFn == nil {
		trashFn = func(p string) (string, error) { return "", os.RemoveAll(p) }
	}
	e := &Engine{
		store:          opts.Store,
		provider:       opts.Provider,
		config:         cfg,
		trashFile:      trashFn,
		onSnapshot:     opts.OnSnapshot,
		onLocalChanged: opts.OnLocalChanged,
		onDeviceSync:   opts.OnDeviceSync,
		pairStatus:     make(map[string]PairStatus),
		fileStates:     make(map[string]FileSyncState),
		inflightBytes:  make(map[string]int64),
		triggerCh:      make(chan string, 16),
	}
	e.watcher = NewLocalWatcher(opts.WatchPoll, opts.WatchDebounce, func(pairID string) {
		e.SyncPairNow(pairID)
	})
	e.syncWatcherRootsLocked()
	e.hydrateInitialState()
	return e
}

func (e *Engine) hydrateInitialState() {
	if e.store == nil {
		return
	}
	ctx := context.Background()
	e.mu.Lock()
	defer e.mu.Unlock()
	if conflicts, err := e.store.ListConflicts(ctx, ""); err == nil {
		e.conflicts = conflicts
	}
	for _, pair := range e.config.Pairs {
		ps := PairStatus{
			PairID:     pair.ID,
			LocalRoot:  pair.LocalRoot,
			RemoteName: pair.RemoteRootName,
			Mode:       pair.Mode,
			Enabled:    pair.Enabled,
		}
		if cur, ok, err := e.store.GetPairCursor(ctx, pair.ID); err == nil && ok && cur.LastSyncAt > 0 {
			ps.LastSyncAt = time.Unix(cur.LastSyncAt, 0)
			if ps.LastSyncAt.After(e.lastSyncAt) {
				e.lastSyncAt = ps.LastSyncAt
			}
		}
		if entries, err := e.store.ListEntries(ctx, pair.ID); err == nil {
			for _, ent := range entries {
				if ent.IsDir {
					continue
				}
				ps.TotalFiles++
				absPath := filepath.Clean(filepath.Join(pair.LocalRoot, filepath.FromSlash(ent.RelPath)))
				switch ent.State {
				case EntrySynced:
					ps.SyncedFiles++
					e.fileStates[absPath] = FileStateSynced
				case EntryPendingUp, EntryUploading:
					ps.PendingUp++
					e.fileStates[absPath] = FileStateUnsynced
				case EntryPendingDown, EntryDownloading:
					ps.PendingDown++
					e.fileStates[absPath] = FileStateUnsynced
				case EntryConflict:
					ps.ConflictCount++
					e.fileStates[absPath] = FileStateConflict
				}
			}
		}
		e.pairStatus[pair.ID] = ps
	}
}

// Start launches the background sync loop, periodic remote polling, and local watcher.
func (e *Engine) Start(ctx context.Context) {
	e.mu.Lock()
	if e.running {
		e.mu.Unlock()
		return
	}
	runCtx, cancel := context.WithCancel(ctx)
	e.runCancel = cancel
	e.running = true
	e.mu.Unlock()

	e.watcher.Start(runCtx)
	e.emitSnapshot()

	e.wg.Go(func() {
		e.loop(runCtx)
	})

	// Kick an initial sync pass if authenticated and at least one pair is enabled.
	if e.hasActiveWork() {
		e.SyncNow()
	}
}

// Stop shuts down background workers and waits for them to exit.
func (e *Engine) Stop() {
	e.mu.Lock()
	cancel := e.runCancel
	e.runCancel = nil
	e.running = false
	e.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	e.watcher.Stop()
	e.wg.Wait()
}

// SetProvider replaces the active RemoteProvider (useful for tests or account switches).
func (e *Engine) SetProvider(p RemoteProvider) {
	e.mu.Lock()
	e.provider = p
	e.deviceAccount = ""
	e.deviceEpoch++
	e.devicePending = deviceProgressUpdate{}
	e.deviceStoredID = ""
	e.mu.Unlock()
	e.emitSnapshot()
}

// UpdateConfig applies a new Config, refreshes local watcher roots, and notifies subscribers.
func (e *Engine) UpdateConfig(cfg Config) {
	cfg.Normalize()
	e.mu.Lock()
	e.config = cfg
	// Prune pairStatus entries for removed pairs and ensure new pairs are tracked.
	activeIDs := make(map[string]bool, len(cfg.Pairs))
	for _, pair := range cfg.Pairs {
		activeIDs[pair.ID] = true
		ps := e.pairStatus[pair.ID]
		ps.PairID = pair.ID
		ps.LocalRoot = pair.LocalRoot
		ps.RemoteName = pair.RemoteRootName
		ps.Mode = pair.Mode
		ps.Enabled = pair.Enabled
		e.pairStatus[pair.ID] = ps
	}
	for id := range e.pairStatus {
		if !activeIDs[id] {
			delete(e.pairStatus, id)
		}
	}
	e.syncWatcherRootsLocked()
	e.mu.Unlock()
	e.emitSnapshot()
}

func (e *Engine) syncWatcherRootsLocked() {
	roots := make(map[string]string)
	for _, p := range e.config.Pairs {
		if p.Enabled && p.Mode != ModePullOnly && p.LocalRoot != "" {
			roots[p.ID] = p.LocalRoot
		}
	}
	e.watcher.SetRoots(roots)
}

// SyncNow schedules an immediate sync pass across all enabled pairs.
func (e *Engine) SyncNow() {
	e.SyncPairNow("")
}

// SyncPairNow schedules an immediate sync pass for pairID (or all pairs when empty).
func (e *Engine) SyncPairNow(pairID string) {
	select {
	case e.triggerCh <- pairID:
	default:
	}
}

// Pause pauses active and scheduled synchronization.
func (e *Engine) Pause() {
	e.mu.Lock()
	if !e.paused {
		e.deviceEpoch++
	}
	e.paused = true
	e.mu.Unlock()
	e.emitSnapshot()
}

// Resume unpauses synchronization and immediately triggers a sync pass.
func (e *Engine) Resume() {
	e.mu.Lock()
	e.paused = false
	e.mu.Unlock()
	e.emitSnapshot()
	e.SyncNow()
}

func (e *Engine) hasActiveWork() bool {
	e.mu.RLock()
	defer e.mu.RUnlock()
	if e.paused || e.provider == nil || !e.provider.IsAuthenticated() {
		return false
	}
	for _, p := range e.config.Pairs {
		if p.Enabled {
			return true
		}
	}
	return false
}

func (e *Engine) loop(ctx context.Context) {
	pollSec := e.pollIntervalSeconds()
	ticker := time.NewTicker(time.Duration(pollSec) * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case pairID := <-e.triggerCh:
			// Coalesce burst triggers briefly.
			for len(e.triggerCh) > 0 {
				next := <-e.triggerCh
				if next == "" {
					pairID = ""
				} else if pairID != "" && pairID != next {
					pairID = ""
				}
			}
			_ = e.RunOnce(ctx, pairID)
		case <-ticker.C:
			if newSec := e.pollIntervalSeconds(); newSec != pollSec {
				pollSec = newSec
				ticker.Reset(time.Duration(pollSec) * time.Second)
			}
			_ = e.RunOnce(ctx, "")
		}
	}
}

func (e *Engine) pollIntervalSeconds() int {
	e.mu.RLock()
	defer e.mu.RUnlock()
	if e.config.PollIntervalSec < 10 {
		return 30
	}
	return e.config.PollIntervalSec
}

// RunOnce executes a single synchronous sync pass for pairID (or all enabled pairs when pairID == "").
func (e *Engine) RunOnce(ctx context.Context, targetPairID string) error {
	e.syncMu.Lock()
	defer e.syncMu.Unlock()

	e.mu.RLock()
	paused := e.paused
	provider := e.provider
	cfg := e.config
	deviceEpoch := e.deviceEpoch
	e.mu.RUnlock()

	if paused || provider == nil || !provider.IsAuthenticated() {
		e.emitSnapshot()
		return nil
	}

	var pairs []SyncPair
	for _, p := range cfg.Pairs {
		if !p.Enabled {
			continue
		}
		if targetPairID != "" && p.ID != targetPairID {
			continue
		}
		pairs = append(pairs, p)
	}
	if len(pairs) == 0 {
		e.emitSnapshot()
		return nil
	}

	e.mu.Lock()
	e.syncing = true
	e.lastError = ""
	e.doneFiles = 0
	e.totalFiles = 0
	e.bytesDone = 0
	e.bytesTotal = 0
	e.currentFile = ""
	e.activeUploads = 0
	e.activeDownloads = 0
	e.speedStartedAt = time.Time{}
	e.samples.Reset()
	e.inflightBytes = make(map[string]int64)
	e.mu.Unlock()
	e.emitSnapshot()

	var firstErr error
	var hadTransfers bool
	var deviceChanged, deviceBlocked bool
	completedPairs := 0
	for _, pair := range pairs {
		if ctx.Err() != nil {
			firstErr = ctx.Err()
			break
		}
		e.mu.RLock()
		isPaused := e.paused
		e.mu.RUnlock()
		if isPaused {
			break
		}
		result, err := e.syncSinglePair(ctx, provider, cfg, pair)
		hadTransfers = hadTransfers || result.activity
		deviceChanged = deviceChanged || result.changed
		deviceBlocked = deviceBlocked || result.conflict
		if result.completed {
			completedPairs++
		}
		if err != nil && firstErr == nil {
			firstErr = err
		}
	}

	// Refresh conflict list from SQLite store.
	if e.store != nil {
		if conflicts, err := e.store.ListConflicts(ctx, ""); err == nil {
			e.mu.Lock()
			e.conflicts = conflicts
			e.mu.Unlock()
			for _, conflict := range conflicts {
				for _, pair := range pairs {
					if conflict.PairID == pair.ID {
						deviceBlocked = true
					}
				}
			}
		} else {
			deviceBlocked = true
		}
	}

	now := time.Now()
	e.mu.Lock()
	e.syncing = false
	e.activeUploads = 0
	e.activeDownloads = 0
	e.currentFile = ""
	if firstErr != nil && !errors.Is(firstErr, context.Canceled) {
		e.lastError = firstErr.Error()
	} else {
		e.lastError = ""
		e.lastSyncAt = now
		if hadTransfers {
			e.completedSeq++
		}
	}
	deviceSuccess := firstErr == nil && !e.paused && !deviceBlocked && completedPairs == len(pairs)
	e.mu.Unlock()
	if deviceSuccess {
		e.recordDeviceCompletion(ctx, cfg.DeviceID, deviceEpoch, now, deviceChanged)
	}
	e.emitSnapshot()
	return firstErr
}

func (e *Engine) isPaused() bool {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.paused
}
