package sync

import (
	"context"
	"path/filepath"
	"time"
)

const transferSpeedWindow = 4 * time.Second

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
	manualSync := ManualSyncNone
	if phase != PhaseDisabled && phase != PhasePaused {
		switch {
		case e.manualSyncing:
			manualSync = ManualSyncRunning
		case e.pendingSync != nil && e.pendingSync.manual:
			manualSync = ManualSyncPending
		}
	}

	return EngineSnapshot{
		Phase:            phase,
		ManualSync:       manualSync,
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
	e.samples.RecordDelta(time.Now(), bytes, elapsed, dir, transferSpeedWindow)
}

func (e *Engine) computeSpeedLocked(now time.Time) float64 {
	return e.samples.DeltaRate(now, e.speedStartedAt, transferSpeedWindow, time.Second, func(dir TransferDirection) bool {
		return (dir != DirectionUpload || e.activeUploads > 0) &&
			(dir != DirectionDownload || e.activeDownloads > 0)
	})
}
