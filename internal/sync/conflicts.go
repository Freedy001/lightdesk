package sync

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
)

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
