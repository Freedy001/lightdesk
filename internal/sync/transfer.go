package sync

import (
	"context"
	"os"
	"path"
	"path/filepath"
	"sync"
	"time"
)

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
