package sync

import (
	"context"
	"errors"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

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

// SortedPairLocalRoots returns a deterministic list of configured local roots.
func (c Config) SortedPairLocalRoots() []string {
	out := make([]string, 0, len(c.Pairs))
	for _, p := range c.Pairs {
		out = append(out, p.LocalRoot)
	}
	sort.Strings(out)
	return out
}
