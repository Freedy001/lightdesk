package sync

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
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

const transferSpeedWindow = 4 * time.Second

type speedSample struct {
	at        time.Time
	bytes     int64
	elapsed   time.Duration
	direction TransferDirection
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
	samples         []speedSample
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

// FileState returns the latest FileSyncState for a native absolute file path.
func (e *Engine) FileState(absPath string) FileSyncState {
	clean := filepath.Clean(absPath)
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.fileStates[clean]
}

// Snapshot returns a thread-safe copy of current engine state for UI rendering.
func (e *Engine) Snapshot() EngineSnapshot {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.buildSnapshotLocked()
}

func (e *Engine) buildSnapshotLocked() EngineSnapshot {
	pairs := make([]PairStatus, 0, len(e.config.Pairs))
	enabledCount := 0
	for _, pair := range e.config.Pairs {
		if pair.Enabled {
			enabledCount++
		}
		ps, ok := e.pairStatus[pair.ID]
		if !ok {
			ps = PairStatus{
				PairID:     pair.ID,
				LocalRoot:  pair.LocalRoot,
				RemoteName: pair.RemoteRootName,
				Mode:       pair.Mode,
				Enabled:    pair.Enabled,
			}
		}
		pairs = append(pairs, ps)
	}
	conflicts := make([]ConflictItem, len(e.conflicts))
	copy(conflicts, e.conflicts)
	fileStates := make(map[string]FileSyncState, len(e.fileStates))
	for k, v := range e.fileStates {
		fileStates[k] = v
	}

	phase := PhaseIdle
	authenticated := e.provider != nil && e.provider.IsAuthenticated()
	switch {
	case !authenticated || enabledCount == 0:
		phase = PhaseDisabled
	case e.paused:
		phase = PhasePaused
	case e.syncing:
		phase = PhaseSyncing
	case len(conflicts) > 0:
		phase = PhaseConflict
	case e.lastError != "":
		phase = PhaseError
	default:
		phase = PhaseIdle
	}
	var speedBPS float64
	if phase == PhaseSyncing && e.activeUploads+e.activeDownloads > 0 {
		speedBPS = e.computeSpeedLocked(time.Now())
	}

	return EngineSnapshot{
		Phase:            phase,
		Paused:           e.paused,
		ActiveUploads:    e.activeUploads,
		ActiveDownloads:  e.activeDownloads,
		DoneFiles:        e.doneFiles,
		TotalFiles:       e.totalFiles,
		BytesDone:        e.bytesDone,
		BytesTotal:       e.bytesTotal,
		SpeedBPS:         speedBPS,
		CurrentFile:      e.currentFile,
		CurrentDirection: e.currentDir,
		LastError:        e.lastError,
		LastSyncAt:       e.lastSyncAt,
		CompletedSeq:     e.completedSeq,
		Pairs:            pairs,
		Conflicts:        conflicts,
		FileStates:       fileStates,
	}
}

func (e *Engine) emitSnapshot() {
	if e.onSnapshot == nil {
		return
	}
	e.onSnapshot(e.Snapshot())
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
	e.samples = nil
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

type pairSyncResult struct {
	activity  bool
	changed   bool
	conflict  bool
	completed bool
}

func (e *Engine) syncSinglePair(ctx context.Context, provider RemoteProvider, cfg Config, pair SyncPair) (pairSyncResult, error) {
	e.setPairSyncing(pair.ID, true, "")
	defer func() {
		e.watcher.RefreshBaseline(pair.ID)
	}()

	result := pairSyncResult{completed: true}
	// Verify local directory exists (for pull_only, create it if missing).
	if info, err := os.Stat(pair.LocalRoot); err != nil {
		if pair.Mode == ModePullOnly && errors.Is(err, os.ErrNotExist) {
			if mkErr := os.MkdirAll(pair.LocalRoot, 0755); mkErr != nil {
				e.setPairSyncing(pair.ID, false, "无法创建本地目录："+mkErr.Error())
				return pairSyncResult{}, mkErr
			}
			result.changed = true
		} else {
			msg := "本地目录不可访问：" + pair.LocalRoot
			e.setPairSyncing(pair.ID, false, msg)
			return pairSyncResult{}, errors.New(msg)
		}
	} else if !info.IsDir() {
		msg := "本地路径不是目录：" + pair.LocalRoot
		e.setPairSyncing(pair.ID, false, msg)
		return pairSyncResult{}, errors.New(msg)
	}

	// Load cursor & resolve RemoteRootID.
	var cursor PairCursor
	if e.store != nil {
		if saved, ok, err := e.store.GetPairCursor(ctx, pair.ID); err == nil && ok {
			cursor = saved
		}
	}
	remoteRootID := pair.RemoteRootID
	if remoteRootID == "" {
		remoteRootID = cursor.RemoteRootID
	}
	if remoteRootID == "" {
		appRoot, err := provider.EnsureAppRoot(ctx)
		if err != nil {
			e.setPairSyncing(pair.ID, false, "初始化云端根目录失败："+err.Error())
			return pairSyncResult{}, err
		}
		folderName := strings.TrimSpace(pair.RemoteRootName)
		if folderName == "" {
			folderName = filepath.Base(pair.LocalRoot)
		}
		folderName = strings.TrimPrefix(folderName, "Lightdesk Photos/")
		folderName = strings.TrimPrefix(folderName, "Lightdesk Photos / ")
		folderName = strings.TrimSpace(folderName)
		if folderName == "" || folderName == "." {
			folderName = "Photos"
		}
		pairFolder, err := provider.EnsurePairFolder(ctx, appRoot.ID, folderName)
		if err != nil {
			e.setPairSyncing(pair.ID, false, "初始化云端映射目录失败："+err.Error())
			return pairSyncResult{}, err
		}
		remoteRootID = pairFolder.ID
		result.changed = result.changed || pairFolder.Created
	}

	// Load baseline entries.
	baseMap := make(map[string]SyncEntry)
	if e.store != nil {
		entries, err := e.store.ListEntries(ctx, pair.ID)
		if err != nil {
			e.setPairSyncing(pair.ID, false, "读取同步基线失败："+err.Error())
			return pairSyncResult{}, err
		}
		for _, ent := range entries {
			baseMap[ent.RelPath] = ent
		}
	}

	// Fetch remote state using incremental changes.list when a change token exists.
	remoteMap, nextToken, err := e.fetchRemoteState(ctx, provider, remoteRootID, cursor.ChangeToken, baseMap)
	if err != nil {
		e.setPairSyncing(pair.ID, false, "拉取云端变更失败："+err.Error())
		return pairSyncResult{}, err
	}

	// Scan local filesystem tree.
	localMap, _, err := ScanLocalTree(pair.LocalRoot)
	if err != nil {
		e.setPairSyncing(pair.ID, false, "扫描本地目录失败："+err.Error())
		return pairSyncResult{}, err
	}

	// Compute three-way diff plan.
	actions, err := ComputePlan(localMap, baseMap, remoteMap, DiffOptions{
		Mode:       pair.Mode,
		SafeDelete: cfg.SafeDelete,
	})
	if err != nil {
		e.setPairSyncing(pair.ID, false, "计算同步计划失败："+err.Error())
		return pairSyncResult{}, err
	}

	// Classify actions and seed pending UI state.
	var (
		dirActions    []SyncAction
		uploads       []SyncAction
		downloads     []SyncAction
		deletes       []SyncAction
		immediateActs []SyncAction
		plannedBytes  int64
	)
	for _, act := range actions {
		switch act.Kind {
		case ActionEnsureRemoteDir, ActionEnsureLocalDir:
			dirActions = append(dirActions, act)
		case ActionUpload:
			uploads = append(uploads, act)
			if act.Local != nil {
				plannedBytes += act.Local.Size
			}
			e.setFileState(filepath.Join(pair.LocalRoot, filepath.FromSlash(act.RelPath)), FileStateUnsynced)
		case ActionDownload:
			downloads = append(downloads, act)
			if act.Remote != nil {
				plannedBytes += act.Remote.Size
			}
			e.setFileState(filepath.Join(pair.LocalRoot, filepath.FromSlash(act.RelPath)), FileStateUnsynced)
		case ActionTrashRemote, ActionTrashLocal:
			deletes = append(deletes, act)
		case ActionConverge, ActionConflict, ActionPruneBase:
			immediateActs = append(immediateActs, act)
		}
	}

	transferCount := len(uploads) + len(downloads)
	e.mu.Lock()
	e.totalFiles += transferCount
	e.bytesTotal += plannedBytes
	e.mu.Unlock()
	e.emitSnapshot()

	// Build directory ID lookup from remoteMap + baseMap.
	remoteDirIDs := map[string]string{"": remoteRootID}
	for rel, item := range remoteMap {
		if item.IsDir && !item.Trashed && item.ID != "" {
			remoteDirIDs[rel] = item.ID
		}
	}
	for rel, ent := range baseMap {
		if ent.IsDir && ent.DriveFileID != "" {
			if _, exists := remoteDirIDs[rel]; !exists {
				remoteDirIDs[rel] = ent.DriveFileID
			}
		}
	}

	var (
		pairErr      error
		localChanged bool
	)

	// 1. Directory operations top-down.
	for _, act := range dirActions {
		if ctx.Err() != nil {
			pairErr = ctx.Err()
			break
		}
		switch act.Kind {
		case ActionEnsureRemoteDir:
			parentID, err := e.ensureRemoteParentDir(ctx, provider, pair.ID, cfg.DeviceID, remoteDirIDs, path.Dir(act.RelPath))
			if err != nil {
				pairErr = err
				continue
			}
			item, err := provider.EnsureFolder(ctx, parentID, path.Base(act.RelPath), cfg.DeviceID, RelPathHash(act.RelPath))
			if err != nil {
				pairErr = err
				continue
			}
			remoteDirIDs[act.RelPath] = item.ID
			e.saveDirBaseline(ctx, pair.ID, act.RelPath, item.ID, parentID)
			result.changed = true
		case ActionEnsureLocalDir:
			absDir := filepath.Join(pair.LocalRoot, filepath.FromSlash(act.RelPath))
			e.watcher.Suppress(absDir, 5*time.Second)
			if err := os.MkdirAll(absDir, 0755); err != nil {
				pairErr = err
				continue
			}
			driveID, parentID := "", ""
			if act.Remote != nil {
				driveID, parentID = act.Remote.ID, act.Remote.ParentID
			}
			e.saveDirBaseline(ctx, pair.ID, act.RelPath, driveID, parentID)
			localChanged = true
			result.changed = true
		}
	}

	// 2. Immediate metadata convergence / conflicts / base pruning.
	for _, act := range immediateActs {
		absPath := filepath.Join(pair.LocalRoot, filepath.FromSlash(act.RelPath))
		switch act.Kind {
		case ActionConverge:
			e.commitSyncedEntry(ctx, pair.ID, act.RelPath, act.Local, act.Remote)
			e.setFileState(absPath, FileStateSynced)
			if e.store != nil {
				_ = e.store.DeleteConflictByPath(ctx, pair.ID, act.RelPath)
			}
		case ActionConflict:
			result.conflict = true
			e.recordConflict(ctx, pair, act)
			e.setFileState(absPath, FileStateConflict)
		case ActionPruneBase:
			if e.store != nil {
				_ = e.store.DeleteEntry(ctx, pair.ID, act.RelPath)
				_ = e.store.DeleteConflictByPath(ctx, pair.ID, act.RelPath)
			}
			e.clearFileState(absPath)
		}
	}

	// 3. Concurrent upload & download pools.
	var dirMu sync.Mutex
	ensureParent := func(relPath string) (string, error) {
		dirMu.Lock()
		defer dirMu.Unlock()
		return e.ensureRemoteParentDir(ctx, provider, pair.ID, cfg.DeviceID, remoteDirIDs, path.Dir(relPath))
	}

	var transferErrMu sync.Mutex
	setTransferErr := func(err error) {
		if err == nil {
			return
		}
		transferErrMu.Lock()
		if pairErr == nil {
			pairErr = err
		}
		transferErrMu.Unlock()
	}

	var resultMu sync.Mutex
	markChanged := func(local bool) {
		resultMu.Lock()
		result.changed = true
		localChanged = localChanged || local
		resultMu.Unlock()
	}
	markIncomplete := func() {
		resultMu.Lock()
		result.completed = false
		resultMu.Unlock()
	}

	// Run uploads and downloads concurrently in bounded worker pools.
	var poolWG sync.WaitGroup
	if len(uploads) > 0 && ctx.Err() == nil {
		conc := cfg.UploadConcurrency
		if conc < 1 {
			conc = 2
		}
		jobs := make(chan SyncAction, len(uploads))
		for _, u := range uploads {
			jobs <- u
		}
		close(jobs)
		for w := 0; w < min(conc, len(uploads)); w++ {
			poolWG.Add(1)
			go func() {
				defer poolWG.Done()
				for act := range jobs {
					if ctx.Err() != nil || e.isPaused() {
						markIncomplete()
						return
					}
					if err := e.executeUpload(ctx, provider, cfg, pair, act, ensureParent); err != nil {
						setTransferErr(err)
					} else {
						markChanged(false)
					}
				}
			}()
		}
	}

	if len(downloads) > 0 && ctx.Err() == nil {
		dlConc := min(4, max(2, cfg.UploadConcurrency+1))
		jobs := make(chan SyncAction, len(downloads))
		for _, d := range downloads {
			jobs <- d
		}
		close(jobs)
		for w := 0; w < min(dlConc, len(downloads)); w++ {
			poolWG.Add(1)
			go func() {
				defer poolWG.Done()
				for act := range jobs {
					if ctx.Err() != nil || e.isPaused() {
						markIncomplete()
						return
					}
					if err := e.executeDownload(ctx, provider, pair, act); err != nil {
						setTransferErr(err)
					} else {
						markChanged(true)
					}
				}
			}()
		}
	}
	if transferCount > 0 {
		e.waitForTransfers(&poolWG)
	}

	// 4. Delete operations bottom-up (safe trash only).
	for _, act := range deletes {
		if ctx.Err() != nil || e.isPaused() {
			result.completed = false
			break
		}
		absPath := filepath.Join(pair.LocalRoot, filepath.FromSlash(act.RelPath))
		switch act.Kind {
		case ActionTrashRemote:
			if act.Remote != nil && act.Remote.ID != "" {
				if err := provider.TrashFile(ctx, act.Remote.ID); err != nil {
					setTransferErr(err)
					continue
				}
				result.changed = true
			}
			if e.store != nil {
				_ = e.store.DeleteEntry(ctx, pair.ID, act.RelPath)
				_ = e.store.DeleteConflictByPath(ctx, pair.ID, act.RelPath)
			}
			e.clearFileState(absPath)
		case ActionTrashLocal:
			e.watcher.Suppress(absPath, 5*time.Second)
			if _, statErr := os.Stat(absPath); statErr == nil {
				if _, err := e.trashFile(absPath); err != nil {
					setTransferErr(err)
					continue
				}
				localChanged = true
				result.changed = true
			}
			if e.store != nil {
				_ = e.store.DeleteEntry(ctx, pair.ID, act.RelPath)
				_ = e.store.DeleteConflictByPath(ctx, pair.ID, act.RelPath)
			}
			e.clearFileState(absPath)
		}
	}

	// 5. Refresh pair statistics and persist cursor.
	now := time.Now()
	if e.store != nil && pairErr == nil && !e.isPaused() {
		cursor = PairCursor{
			PairID:         pair.ID,
			AccountID:      cfg.Account.Email,
			LocalRoot:      pair.LocalRoot,
			RemoteRootID:   remoteRootID,
			RemoteRootName: pair.RemoteRootName,
			Mode:           pair.Mode,
			ChangeToken:    nextToken,
			LastSyncAt:     now.Unix(),
		}
		_ = e.store.SavePairCursor(ctx, cursor)
	}
	e.refreshPairMetrics(ctx, pair, now, pairErr)

	if localChanged && e.onLocalChanged != nil {
		e.onLocalChanged(pair.LocalRoot)
	}
	result.activity = transferCount > 0 || localChanged
	result.completed = result.completed && pairErr == nil && ctx.Err() == nil && !e.isPaused()
	return result, pairErr
}

func (e *Engine) fetchRemoteState(ctx context.Context, provider RemoteProvider, remoteRootID, prevToken string, base map[string]SyncEntry) (map[string]RemoteItem, string, error) {
	if prevToken != "" {
		page, err := provider.ListChanges(ctx, prevToken)
		if err == nil && len(page.Changes) == 0 {
			// Fast path: remote Drive has zero changes since prevToken; reconstruct remote map from baseline.
			remote := make(map[string]RemoteItem, len(base))
			for rel, ent := range base {
				if ent.DriveFileID == "" {
					continue
				}
				remote[rel] = RemoteItem{
					ID:           ent.DriveFileID,
					ParentID:     ent.DriveParentID,
					Name:         path.Base(rel),
					RelPath:      rel,
					IsDir:        ent.IsDir,
					Size:         ent.BaseSize,
					MD5:          ent.BaseMD5,
					ModifiedTime: time.Unix(0, ent.BaseRemoteMtime),
					Revision:     ent.DriveRevision,
				}
			}
			nextTok := page.NextPageToken
			if nextTok == "" {
				nextTok = prevToken
			}
			return remote, nextTok, nil
		}
		// Any change or expired token falls through to a fresh full tree listing for exact RelPath accuracy.
	}

	startToken, err := provider.GetStartPageToken(ctx)
	if err != nil {
		return nil, "", err
	}
	items, err := provider.ListTree(ctx, remoteRootID)
	if err != nil {
		return nil, "", err
	}
	remote := make(map[string]RemoteItem, len(items))
	for _, item := range items {
		if item.Trashed {
			continue
		}
		rel := NormalizeRelPath(item.RelPath)
		if rel == "" || ShouldIgnorePath(rel) {
			continue
		}
		item.RelPath = rel
		remote[rel] = item
	}
	return remote, startToken, nil
}

func (e *Engine) ensureRemoteParentDir(ctx context.Context, provider RemoteProvider, pairID, deviceID string, dirIDs map[string]string, relDir string) (string, error) {
	relDir = NormalizeRelPath(relDir)
	if relDir == "" || relDir == "." {
		return dirIDs[""], nil
	}
	if id, ok := dirIDs[relDir]; ok && id != "" {
		return id, nil
	}
	parentID, err := e.ensureRemoteParentDir(ctx, provider, pairID, deviceID, dirIDs, path.Dir(relDir))
	if err != nil {
		return "", err
	}
	item, err := provider.EnsureFolder(ctx, parentID, path.Base(relDir), deviceID, RelPathHash(relDir))
	if err != nil {
		return "", err
	}
	dirIDs[relDir] = item.ID
	e.saveDirBaseline(ctx, pairID, relDir, item.ID, parentID)
	return item.ID, nil
}

func (e *Engine) saveDirBaseline(ctx context.Context, pairID, relPath, driveID, parentID string) {
	if e.store == nil {
		return
	}
	_ = e.store.UpsertEntry(ctx, SyncEntry{
		PairID:        pairID,
		RelPath:       relPath,
		IsDir:         true,
		DriveFileID:   driveID,
		DriveParentID: parentID,
		State:         EntrySynced,
		UpdatedAt:     time.Now().UnixNano(),
	})
}

func (e *Engine) executeUpload(ctx context.Context, provider RemoteProvider, cfg Config, pair SyncPair, act SyncAction, ensureParent func(string) (string, error)) error {
	if act.Local == nil {
		return nil
	}
	absPath := act.Local.AbsPath
	if absPath == "" {
		absPath = filepath.Join(pair.LocalRoot, filepath.FromSlash(act.RelPath))
	}
	parentID, err := ensureParent(act.RelPath)
	if err != nil {
		return err
	}
	md5Hex := act.Local.MD5
	if md5Hex == "" {
		md5Hex, err = FileMD5(absPath)
		if err != nil {
			return err
		}
	}
	var existingID string
	if act.Remote != nil {
		existingID = act.Remote.ID
	} else if act.Base != nil {
		existingID = act.Base.DriveFileID
	}

	var resume *TransferSession
	if e.store != nil {
		if sess, ok, err := e.store.GetTransferSession(ctx, pair.ID, act.RelPath, DirectionUpload); err == nil && ok {
			if sess.FileSize == act.Local.Size && sess.FileMtime == act.Local.Mtime {
				sCopy := sess
				resume = &sCopy
			}
		}
	}

	key := pair.ID + "\x00" + act.RelPath
	e.setFileState(absPath, FileStateUploading)
	e.mu.Lock()
	e.activeUploads++
	if e.speedStartedAt.IsZero() {
		e.speedStartedAt = time.Now()
	}
	e.currentFile = path.Base(act.RelPath)
	e.currentDir = DirectionUpload
	e.mu.Unlock()

	defer func() {
		e.mu.Lock()
		if e.activeUploads > 0 {
			e.activeUploads--
		}
		delete(e.inflightBytes, key)
		e.mu.Unlock()
	}()

	chunkBytes := int64(cfg.ChunkSizeMB) * 1024 * 1024
	if chunkBytes <= 0 {
		chunkBytes = 8 * 1024 * 1024
	}
	item, err := provider.UploadFile(ctx, UploadRequest{
		PairID:       pair.ID,
		RelPath:      act.RelPath,
		LocalPath:    absPath,
		ParentID:     parentID,
		ExistingID:   existingID,
		Name:         path.Base(act.RelPath),
		Size:         act.Local.Size,
		ModTime:      time.Unix(0, act.Local.Mtime),
		MD5:          md5Hex,
		OriginDevice: cfg.DeviceID,
		ChunkSize:    chunkBytes,
		Resume:       resume,
		SaveSession: func(sess TransferSession) error {
			if e.store == nil {
				return nil
			}
			return e.store.SaveTransferSession(ctx, sess)
		},
		OnProgress: func(done, total int64) {
			e.recordTransferProgress(key, path.Base(act.RelPath), DirectionUpload, done)
		},
		OnTransferBytes: func(bytes int64, elapsed time.Duration) {
			e.recordTransferBytes(DirectionUpload, bytes, elapsed)
		},
	})
	if err != nil {
		e.setFileState(absPath, FileStateUnsynced)
		if e.store != nil {
			_ = e.store.UpdateEntryState(ctx, pair.ID, act.RelPath, EntryError, err.Error())
		}
		return err
	}

	if e.store != nil {
		_ = e.store.DeleteTransferSession(ctx, pair.ID, act.RelPath, DirectionUpload)
		_ = e.store.DeleteConflictByPath(ctx, pair.ID, act.RelPath)
	}
	localCopy := *act.Local
	localCopy.MD5 = md5Hex
	e.commitSyncedEntry(ctx, pair.ID, act.RelPath, &localCopy, &item)
	e.setFileState(absPath, FileStateSynced)

	e.mu.Lock()
	e.doneFiles++
	e.updateTransferProgressLocked(key, localCopy.Size)
	e.mu.Unlock()
	return nil
}

func (e *Engine) executeDownload(ctx context.Context, provider RemoteProvider, pair SyncPair, act SyncAction) error {
	if act.Remote == nil {
		return nil
	}
	absPath := filepath.Join(pair.LocalRoot, filepath.FromSlash(act.RelPath))
	if err := os.MkdirAll(filepath.Dir(absPath), 0755); err != nil {
		return err
	}

	var resume *TransferSession
	if e.store != nil {
		if sess, ok, err := e.store.GetTransferSession(ctx, pair.ID, act.RelPath, DirectionDownload); err == nil && ok {
			if sess.ExpectedMD5 == act.Remote.MD5 {
				sCopy := sess
				resume = &sCopy
			}
		}
	}

	key := pair.ID + "\x00" + act.RelPath
	e.setFileState(absPath, FileStateDownloading)
	e.mu.Lock()
	e.activeDownloads++
	if e.speedStartedAt.IsZero() {
		e.speedStartedAt = time.Now()
	}
	e.currentFile = path.Base(act.RelPath)
	e.currentDir = DirectionDownload
	e.mu.Unlock()

	defer func() {
		e.mu.Lock()
		if e.activeDownloads > 0 {
			e.activeDownloads--
		}
		delete(e.inflightBytes, key)
		e.mu.Unlock()
	}()

	e.watcher.Suppress(absPath, 10*time.Second)
	err := provider.DownloadFile(ctx, DownloadRequest{
		PairID:      pair.ID,
		RelPath:     act.RelPath,
		RemoteID:    act.Remote.ID,
		DestPath:    absPath,
		ExpectedMD5: act.Remote.MD5,
		Size:        act.Remote.Size,
		ModTime:     act.Remote.ModifiedTime,
		Resume:      resume,
		SaveSession: func(sess TransferSession) error {
			if e.store == nil {
				return nil
			}
			return e.store.SaveTransferSession(ctx, sess)
		},
		OnProgress: func(done, total int64) {
			e.recordTransferProgress(key, path.Base(act.RelPath), DirectionDownload, done)
		},
		OnTransferBytes: func(bytes int64, elapsed time.Duration) {
			e.recordTransferBytes(DirectionDownload, bytes, elapsed)
		},
	})
	if err != nil {
		e.setFileState(absPath, FileStateUnsynced)
		if e.store != nil {
			_ = e.store.UpdateEntryState(ctx, pair.ID, act.RelPath, EntryError, err.Error())
		}
		return err
	}
	e.watcher.Suppress(absPath, 5*time.Second)

	fi, statErr := os.Stat(absPath)
	local := LocalFile{
		RelPath: act.RelPath,
		AbsPath: absPath,
		Size:    act.Remote.Size,
		Mtime:   act.Remote.ModifiedTime.UnixNano(),
		MD5:     act.Remote.MD5,
	}
	if statErr == nil {
		local.Size = fi.Size()
		local.Mtime = fi.ModTime().UnixNano()
	}
	if local.MD5 == "" {
		if md5Hex, err := FileMD5(absPath); err == nil {
			local.MD5 = md5Hex
		}
	}
	if e.store != nil {
		_ = e.store.DeleteTransferSession(ctx, pair.ID, act.RelPath, DirectionDownload)
		_ = e.store.DeleteConflictByPath(ctx, pair.ID, act.RelPath)
	}
	e.commitSyncedEntry(ctx, pair.ID, act.RelPath, &local, act.Remote)
	e.setFileState(absPath, FileStateSynced)

	e.mu.Lock()
	e.doneFiles++
	e.updateTransferProgressLocked(key, act.Remote.Size)
	e.mu.Unlock()
	return nil
}

func (e *Engine) commitSyncedEntry(ctx context.Context, pairID, relPath string, local *LocalFile, remote *RemoteItem) {
	if e.store == nil {
		return
	}
	ent := SyncEntry{
		PairID:    pairID,
		RelPath:   relPath,
		State:     EntrySynced,
		UpdatedAt: time.Now().UnixNano(),
	}
	if local != nil {
		ent.IsDir = local.IsDir
		ent.BaseSize = local.Size
		ent.BaseMD5 = local.MD5
		ent.BaseLocalMtime = local.Mtime
	}
	if remote != nil {
		ent.IsDir = remote.IsDir
		ent.DriveFileID = remote.ID
		ent.DriveParentID = remote.ParentID
		if ent.BaseSize == 0 {
			ent.BaseSize = remote.Size
		}
		if ent.BaseMD5 == "" {
			ent.BaseMD5 = remote.MD5
		}
		ent.BaseRemoteMtime = remote.ModifiedTime.UnixNano()
		ent.DriveRevision = remote.Revision
	}
	_ = e.store.UpsertEntry(ctx, ent)
}

func (e *Engine) recordConflict(ctx context.Context, pair SyncPair, act SyncAction) {
	if e.store == nil {
		return
	}
	conflictID := pair.ID + ":" + act.RelPath
	item := ConflictItem{
		ID:         conflictID,
		PairID:     pair.ID,
		LocalRoot:  pair.LocalRoot,
		RelPath:    act.RelPath,
		DetectedAt: time.Now().Unix(),
	}
	if act.Local != nil {
		item.LocalSize = act.Local.Size
		item.LocalMtime = act.Local.Mtime
		item.LocalMD5 = act.Local.MD5
	}
	if act.Remote != nil {
		item.DriveFileID = act.Remote.ID
		item.RemoteSize = act.Remote.Size
		item.RemoteMtime = act.Remote.ModifiedTime.UnixNano()
		item.RemoteMD5 = act.Remote.MD5
		item.RemoteDevice = act.Remote.OriginDevice
	}
	_ = e.store.UpsertConflict(ctx, item)

	ent := SyncEntry{
		PairID:    pair.ID,
		RelPath:   act.RelPath,
		State:     EntryConflict,
		LastError: act.Reason,
		UpdatedAt: time.Now().UnixNano(),
	}
	if act.Base != nil {
		ent = *act.Base
		ent.State = EntryConflict
		ent.LastError = act.Reason
		ent.UpdatedAt = time.Now().UnixNano()
	}
	if item.DriveFileID != "" {
		ent.DriveFileID = item.DriveFileID
	}
	_ = e.store.UpsertEntry(ctx, ent)
}

// ResolveConflict resolves a single pending conflict according to user choice:
//   - ResolveKeepBoth: renames local copy to `<stem> (冲突-<device>-<YYYYMMDD-HHMM>)<ext>`,
//     downloads the remote version to the original path, and triggers sync so both copies exist on all devices.
//   - ResolveUseLocal: uploads local file over the remote file ID.
//   - ResolveUseRemote: moves the local file safely to system Trash and downloads the remote version.
func (e *Engine) ResolveConflict(ctx context.Context, conflictID string, resolution ConflictResolution) error {
	e.syncMu.Lock()
	defer e.syncMu.Unlock()

	if e.store == nil {
		return errors.New("同步状态库未初始化")
	}
	e.mu.RLock()
	provider := e.provider
	cfg := e.config
	deviceEpoch := e.deviceEpoch
	e.mu.RUnlock()
	if provider == nil || !provider.IsAuthenticated() {
		return errors.New("请先登录 Google Drive 账号")
	}

	conflicts, err := e.store.ListConflicts(ctx, "")
	if err != nil {
		return err
	}
	var target *ConflictItem
	for i := range conflicts {
		if conflicts[i].ID == conflictID {
			target = &conflicts[i]
			break
		}
	}
	if target == nil {
		return nil
	}

	var pair SyncPair
	foundPair := false
	for _, p := range cfg.Pairs {
		if p.ID == target.PairID {
			pair = p
			foundPair = true
			break
		}
	}
	if !foundPair {
		pair = SyncPair{ID: target.PairID, LocalRoot: target.LocalRoot, Mode: ModeMirror, Enabled: true}
	}

	localChanged, err := e.resolveSingleConflictLocked(ctx, provider, cfg, pair, *target, resolution)
	if err != nil {
		return err
	}

	if updated, err := e.store.ListConflicts(ctx, ""); err == nil {
		e.mu.Lock()
		e.conflicts = updated
		e.mu.Unlock()
	}
	now := time.Now()
	e.refreshPairMetrics(ctx, pair, now, nil)
	e.recordDeviceCompletion(ctx, cfg.DeviceID, deviceEpoch, now, true)
	e.emitSnapshot()

	if localChanged && e.onLocalChanged != nil {
		e.onLocalChanged(pair.LocalRoot)
	}
	if resolution == ResolveKeepBoth {
		e.SyncPairNow(pair.ID)
	}
	return nil
}

// ResolveAllConflicts applies resolution to all currently pending conflicts.
func (e *Engine) ResolveAllConflicts(ctx context.Context, resolution ConflictResolution) error {
	if e.store == nil {
		return nil
	}
	conflicts, err := e.store.ListConflicts(ctx, "")
	if err != nil {
		return err
	}
	var firstErr error
	for _, c := range conflicts {
		if err := e.ResolveConflict(ctx, c.ID, resolution); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

func (e *Engine) resolveSingleConflictLocked(ctx context.Context, provider RemoteProvider, cfg Config, pair SyncPair, item ConflictItem, resolution ConflictResolution) (bool, error) {
	absPath := item.LocalPath()
	switch resolution {
	case ResolveKeepBoth:
		conflictCopyPath := makeConflictCopyPath(absPath, cfg.DeviceName, time.Now())
		e.watcher.Suppress(absPath, 10*time.Second)
		e.watcher.Suppress(conflictCopyPath, 10*time.Second)
		if _, err := os.Stat(absPath); err == nil {
			if err := os.Rename(absPath, conflictCopyPath); err != nil {
				return false, fmt.Errorf("重命名本机冲突副本失败：%w", err)
			}
		}
		if err := provider.DownloadFile(ctx, DownloadRequest{
			PairID:      item.PairID,
			RelPath:     item.RelPath,
			RemoteID:    item.DriveFileID,
			DestPath:    absPath,
			ExpectedMD5: item.RemoteMD5,
			Size:        item.RemoteSize,
			ModTime:     time.Unix(0, item.RemoteMtime),
		}); err != nil {
			// Roll back local rename if remote download failed so original file stays intact.
			_ = os.Rename(conflictCopyPath, absPath)
			return false, fmt.Errorf("下载云端版本失败：%w", err)
		}
		fi, _ := os.Stat(absPath)
		local := LocalFile{RelPath: item.RelPath, AbsPath: absPath, Size: item.RemoteSize, Mtime: item.RemoteMtime, MD5: item.RemoteMD5}
		if fi != nil {
			local.Size = fi.Size()
			local.Mtime = fi.ModTime().UnixNano()
		}
		remote := RemoteItem{ID: item.DriveFileID, RelPath: item.RelPath, Size: item.RemoteSize, MD5: item.RemoteMD5, ModifiedTime: time.Unix(0, item.RemoteMtime)}
		e.commitSyncedEntry(ctx, item.PairID, item.RelPath, &local, &remote)
		_ = e.store.DeleteConflict(ctx, item.ID)
		e.setFileState(absPath, FileStateSynced)
		e.setFileState(conflictCopyPath, FileStateUnsynced)
		return true, nil

	case ResolveUseLocal:
		fi, err := os.Stat(absPath)
		if err != nil {
			return false, fmt.Errorf("无法读取本机文件：%w", err)
		}
		md5Hex, err := FileMD5(absPath)
		if err != nil {
			return false, err
		}
		var parentID string
		if ent, ok, err := e.store.GetEntry(ctx, item.PairID, item.RelPath); err == nil && ok {
			parentID = ent.DriveParentID
		}
		chunkBytes := int64(cfg.ChunkSizeMB) * 1024 * 1024
		if chunkBytes <= 0 {
			chunkBytes = 8 * 1024 * 1024
		}
		uploaded, err := provider.UploadFile(ctx, UploadRequest{
			PairID:       item.PairID,
			RelPath:      item.RelPath,
			LocalPath:    absPath,
			ParentID:     parentID,
			ExistingID:   item.DriveFileID,
			Name:         path.Base(item.RelPath),
			Size:         fi.Size(),
			ModTime:      fi.ModTime(),
			MD5:          md5Hex,
			OriginDevice: cfg.DeviceID,
			ChunkSize:    chunkBytes,
		})
		if err != nil {
			return false, fmt.Errorf("上传本机版本覆盖云端失败：%w", err)
		}
		local := LocalFile{RelPath: item.RelPath, AbsPath: absPath, Size: fi.Size(), Mtime: fi.ModTime().UnixNano(), MD5: md5Hex}
		e.commitSyncedEntry(ctx, item.PairID, item.RelPath, &local, &uploaded)
		_ = e.store.DeleteConflict(ctx, item.ID)
		e.setFileState(absPath, FileStateSynced)
		return false, nil

	case ResolveUseRemote:
		e.watcher.Suppress(absPath, 10*time.Second)
		if _, err := os.Stat(absPath); err == nil {
			if _, err := e.trashFile(absPath); err != nil {
				return false, fmt.Errorf("移入本机旧版本到废纸篓失败：%w", err)
			}
		}
		if err := provider.DownloadFile(ctx, DownloadRequest{
			PairID:      item.PairID,
			RelPath:     item.RelPath,
			RemoteID:    item.DriveFileID,
			DestPath:    absPath,
			ExpectedMD5: item.RemoteMD5,
			Size:        item.RemoteSize,
			ModTime:     time.Unix(0, item.RemoteMtime),
		}); err != nil {
			return false, fmt.Errorf("下载云端版本失败：%w", err)
		}
		fi, _ := os.Stat(absPath)
		local := LocalFile{RelPath: item.RelPath, AbsPath: absPath, Size: item.RemoteSize, Mtime: item.RemoteMtime, MD5: item.RemoteMD5}
		if fi != nil {
			local.Size = fi.Size()
			local.Mtime = fi.ModTime().UnixNano()
		}
		remote := RemoteItem{ID: item.DriveFileID, RelPath: item.RelPath, Size: item.RemoteSize, MD5: item.RemoteMD5, ModifiedTime: time.Unix(0, item.RemoteMtime)}
		e.commitSyncedEntry(ctx, item.PairID, item.RelPath, &local, &remote)
		_ = e.store.DeleteConflict(ctx, item.ID)
		e.setFileState(absPath, FileStateSynced)
		return true, nil

	default:
		return false, fmt.Errorf("未知的冲突处理策略：%s", resolution)
	}
}

func makeConflictCopyPath(absPath, deviceName string, now time.Time) string {
	dir := filepath.Dir(absPath)
	base := filepath.Base(absPath)
	ext := filepath.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	dev := strings.TrimSpace(deviceName)
	if dev == "" {
		dev = "Lightdesk"
	}
	dev = strings.Map(func(r rune) rune {
		if strings.ContainsRune(`<>:"/\|?*`, r) {
			return '-'
		}
		return r
	}, dev)
	stamp := now.Format("20060102-1504")
	candidate := filepath.Join(dir, fmt.Sprintf("%s (冲突-%s-%s)%s", stem, dev, stamp, ext))
	for i := 2; ; i++ {
		if _, err := os.Stat(candidate); errors.Is(err, os.ErrNotExist) {
			return candidate
		}
		candidate = filepath.Join(dir, fmt.Sprintf("%s (冲突-%s-%s-%d)%s", stem, dev, stamp, i, ext))
	}
}

func (e *Engine) refreshPairMetrics(ctx context.Context, pair SyncPair, now time.Time, syncErr error) {
	ps := PairStatus{
		PairID:     pair.ID,
		LocalRoot:  pair.LocalRoot,
		RemoteName: pair.RemoteRootName,
		Mode:       pair.Mode,
		Enabled:    pair.Enabled,
		Syncing:    false,
	}
	if syncErr != nil {
		ps.LastError = syncErr.Error()
	} else {
		ps.LastSyncAt = now
	}
	if e.store != nil {
		if entries, err := e.store.ListEntries(ctx, pair.ID); err == nil {
			for _, ent := range entries {
				if ent.IsDir {
					continue
				}
				ps.TotalFiles++
				switch ent.State {
				case EntrySynced:
					ps.SyncedFiles++
				case EntryPendingUp, EntryUploading:
					ps.PendingUp++
				case EntryPendingDown, EntryDownloading:
					ps.PendingDown++
				case EntryConflict:
					ps.ConflictCount++
				}
			}
		}
	}
	e.mu.Lock()
	if prev, ok := e.pairStatus[pair.ID]; ok && ps.LastSyncAt.IsZero() {
		ps.LastSyncAt = prev.LastSyncAt
	}
	e.pairStatus[pair.ID] = ps
	e.mu.Unlock()
}

func (e *Engine) setPairSyncing(pairID string, syncing bool, errMsg string) {
	e.mu.Lock()
	ps := e.pairStatus[pairID]
	ps.Syncing = syncing
	ps.LastError = errMsg
	e.pairStatus[pairID] = ps
	e.mu.Unlock()
	e.emitSnapshot()
}

func (e *Engine) setFileState(absPath string, st FileSyncState) {
	clean := filepath.Clean(absPath)
	e.mu.Lock()
	e.fileStates[clean] = st
	e.mu.Unlock()
}

func (e *Engine) clearFileState(absPath string) {
	clean := filepath.Clean(absPath)
	e.mu.Lock()
	delete(e.fileStates, clean)
	e.mu.Unlock()
}

func (e *Engine) isPaused() bool {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.paused
}

func (e *Engine) waitForTransfers(workers *sync.WaitGroup) {
	if e.onSnapshot == nil {
		workers.Wait()
		return
	}
	done := make(chan struct{})
	go func() {
		workers.Wait()
		close(done)
	}()
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-done:
			e.emitSnapshot()
			return
		case <-ticker.C:
			e.emitSnapshot()
		}
	}
}

func (e *Engine) recordTransferProgress(key, filename string, dir TransferDirection, done int64) {
	e.mu.Lock()
	e.updateTransferProgressLocked(key, done)
	e.currentFile = filename
	e.currentDir = dir
	e.mu.Unlock()
}

func (e *Engine) updateTransferProgressLocked(key string, done int64) {
	if prev := e.inflightBytes[key]; done > prev {
		e.bytesDone += done - prev
		e.inflightBytes[key] = done
	}
}

func (e *Engine) recordTransferBytes(dir TransferDirection, bytes int64, elapsed time.Duration) {
	e.mu.Lock()
	defer e.mu.Unlock()
	now := time.Now()
	cutoff := now.Add(-transferSpeedWindow)
	for len(e.samples) > 0 && !e.samples[0].at.After(cutoff) {
		e.samples = e.samples[1:]
	}
	e.samples = append(e.samples, speedSample{at: now, bytes: bytes, elapsed: elapsed, direction: dir})
}

func (e *Engine) computeSpeedLocked(now time.Time) float64 {
	window := min(transferSpeedWindow, now.Sub(e.speedStartedAt))
	if e.speedStartedAt.IsZero() || window < time.Second {
		return 0
	}
	var bytes float64
	cutoff := now.Add(-window)
	for _, sample := range e.samples {
		if !sample.at.After(cutoff) ||
			(sample.direction == DirectionUpload && e.activeUploads == 0) ||
			(sample.direction == DirectionDownload && e.activeDownloads == 0) {
			continue
		}
		// Acknowledged chunks represent the whole request interval, including time before the window.
		if overlap := sample.at.Sub(cutoff); sample.elapsed > overlap {
			bytes += float64(sample.bytes) * float64(overlap) / float64(sample.elapsed)
		} else {
			bytes += float64(sample.bytes)
		}
	}
	return bytes / window.Seconds()
}

// SortedPairLocalRoots returns a deterministic list of configured local roots.
func (c Config) SortedPairLocalRoots() []string {
	out := make([]string, 0, len(c.Pairs))
	for _, p := range c.Pairs {
		out = append(out, p.LocalRoot)
	}
	sort.Strings(out)
	return out
}
