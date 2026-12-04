package server

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"lightdesk/internal/server/platform"
)

// ImportResult reports photos added into a library folder via paste or drag-and-drop.
type ImportResult struct {
	Added   []Photo
	Skipped int
	Errors  []string
}

// TrashedPhoto pairs a deleted photo's metadata with its resulting path in Trash
// so it can be restored on Undo (Cmd+Z).
type TrashedPhoto struct {
	Photo       Photo
	TrashedPath string
}

// DeleteResult reports photos moved to Trash (or removed) from the library.
type DeleteResult struct {
	Deleted []string
	Trashed []TrashedPhoto
	Errors  []string
}

// DeleteFolderResult reports a folder moved to Trash along with its photos and
// Trash path for Undo (Cmd+Z).
type DeleteFolderResult struct {
	Folder      string
	TrashedPath string
	Photos      []Photo
	DeletedIDs  []string
}

// RestoreResult reports photos restored from Trash back into the library.
type RestoreResult struct {
	Restored []Photo
	Errors   []string
}

// MovedPhoto links a photo's previous ID to its updated metadata after moving.
type MovedPhoto struct {
	OldID string
	Photo Photo
}

// MoveResult reports photos moved between folders inside the library.
type MoveResult struct {
	Moved   []MovedPhoto
	Skipped int
	Errors  []string
}

// CreateFolder creates a new subfolder named name inside parentDir (which must
// lie within the scanned library root) and returns its canonical path.
func (l *Library) CreateFolder(parentDir, name string) (string, error) {
	name, err := folderName(name)
	if err != nil {
		return "", err
	}
	_, realParent, _, err := l.resolveTargetDir(parentDir)
	if err != nil {
		return "", err
	}
	newPath := filepath.Join(realParent, name)
	if _, err := os.Lstat(newPath); err == nil {
		return "", errors.New("已存在同名文件夹或文件")
	} else if !os.IsNotExist(err) {
		return "", err
	}
	if err := os.Mkdir(newPath, 0755); err != nil {
		if os.IsExist(err) {
			return "", errors.New("已存在同名文件夹或文件")
		}
		return "", err
	}
	return newPath, nil
}

func folderName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", errors.New("请输入文件夹名称")
	}
	if strings.HasPrefix(name, ".") || strings.ContainsAny(name, `/\:`+"\x00") {
		return "", errors.New("文件夹名称不能包含斜杠、冒号或以点开头")
	}
	return name, nil
}

// DeleteFolder moves a subfolder inside the scanned library root to Trash
// (along with its contents) and returns its trashed path and removed photos.
func (l *Library) DeleteFolder(ctx context.Context, folderDir string) (DeleteFolderResult, error) {
	res := DeleteFolderResult{}
	if err := ctx.Err(); err != nil {
		return res, err
	}
	root, realTarget, _, err := l.resolveTargetDir(folderDir)
	if err != nil {
		return res, err
	}
	if realTarget == root {
		return res, errors.New("不能删除图库根目录")
	}
	trash := l.TrashFile
	if trash == nil {
		trash = platform.TrashFile
	}
	trashedPath, err := trash(realTarget)
	if err != nil {
		return res, err
	}
	res.Folder = realTarget
	res.TrashedPath = trashedPath

	l.mu.Lock()
	for id, p := range l.photos {
		if inside(realTarget, p.Path) {
			delete(l.photos, id)
			res.DeletedIDs = append(res.DeletedIDs, id)
			res.Photos = append(res.Photos, p)
		}
	}
	l.mu.Unlock()
	return res, nil
}

// RestorePhotos moves trashed photos back to their original paths and registers them in l.
func (l *Library) RestorePhotos(ctx context.Context, items []TrashedPhoto) (RestoreResult, error) {
	result := RestoreResult{}
	l.mu.RLock()
	root := l.root
	l.mu.RUnlock()
	if root == "" {
		return result, errors.New("尚未打开照片来源")
	}
	rootStat, err := os.Stat(root)
	if err != nil {
		return result, err
	}
	scope := platform.SourceIdentity(root, rootStat)
	buf := make([]byte, 512*1024)
	valid := make(map[string]bool, len(items))

	for _, item := range items {
		if ctx.Err() != nil {
			return result, ctx.Err()
		}
		if item.TrashedPath == "" {
			result.Errors = append(result.Errors, item.Photo.Name+": 该文件未保存在废纸篓，无法撤销")
			continue
		}
		if !inside(root, item.Photo.Path) {
			result.Errors = append(result.Errors, item.Photo.Name+": 目标路径不在当前图库中")
			continue
		}
		parent := filepath.Dir(item.Photo.Path)
		if err := os.MkdirAll(parent, 0755); err != nil {
			result.Errors = append(result.Errors, item.Photo.Name+": "+err.Error())
			continue
		}
		dstPath, err := moveIntoFolder(ctx, item.TrashedPath, parent, filepath.Base(item.Photo.Path), time.Unix(0, item.Photo.Modified), buf)
		if err != nil {
			result.Errors = append(result.Errors, item.Photo.Name+": "+err.Error())
			continue
		}
		restored, err := buildPhoto(root, scope, dstPath, item.Photo.Kind)
		if err != nil {
			result.Errors = append(result.Errors, item.Photo.Name+": "+err.Error())
			continue
		}
		restored.Date = item.Photo.Date
		restored.Taken = item.Photo.Taken
		restored.DateSource = item.Photo.DateSource
		restored.Orientation = item.Photo.Orientation
		restored.PreviewStart = item.Photo.PreviewStart
		restored.PreviewLength = item.Photo.PreviewLength
		result.Restored = append(result.Restored, restored)
		valid[restored.ID] = true
	}

	if len(result.Restored) > 0 {
		l.mu.Lock()
		for _, p := range result.Restored {
			l.photos[p.ID] = p
		}
		l.mu.Unlock()
		if l.cache != "" {
			if db, err := l.openCache(ctx); err == nil {
				defer db.Close()
				_ = saveMetadata(ctx, db, scope, result.Restored, valid, false, time.Now())
			}
		}
	}
	return result, nil
}

// RestoreFolder moves a trashed folder back to its original path inside l.root
// and re-registers all photos that were inside it.
func (l *Library) RestoreFolder(ctx context.Context, folderPath, trashedPath string, photos []Photo) ([]Photo, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if trashedPath == "" {
		return nil, errors.New("该文件夹未保存在废纸篓，无法撤销")
	}
	l.mu.RLock()
	root := l.root
	l.mu.RUnlock()
	if root == "" {
		return nil, errors.New("尚未打开照片来源")
	}
	if !inside(root, folderPath) || folderPath == root {
		return nil, errors.New("目标文件夹不在当前图库中")
	}
	if _, err := os.Lstat(folderPath); err == nil {
		return nil, errors.New("原位置已存在同名文件夹，无法恢复")
	}
	if err := os.MkdirAll(filepath.Dir(folderPath), 0755); err != nil {
		return nil, err
	}
	if err := os.Rename(trashedPath, folderPath); err != nil {
		return nil, err
	}

	rootStat, err := os.Stat(root)
	if err != nil {
		return nil, err
	}
	scope := platform.SourceIdentity(root, rootStat)
	var restored []Photo
	valid := make(map[string]bool, len(photos))
	for _, p := range photos {
		if _, err := os.Stat(p.Path); err != nil {
			continue
		}
		rebuilt, err := buildPhoto(root, scope, p.Path, p.Kind)
		if err != nil {
			continue
		}
		rebuilt.Date = p.Date
		rebuilt.Taken = p.Taken
		rebuilt.DateSource = p.DateSource
		rebuilt.Orientation = p.Orientation
		rebuilt.PreviewStart = p.PreviewStart
		rebuilt.PreviewLength = p.PreviewLength
		restored = append(restored, rebuilt)
		valid[rebuilt.ID] = true
	}
	if len(restored) > 0 {
		l.mu.Lock()
		for _, p := range restored {
			l.photos[p.ID] = p
		}
		l.mu.Unlock()
		if l.cache != "" {
			if db, err := l.openCache(ctx); err == nil {
				defer db.Close()
				_ = saveMetadata(ctx, db, scope, restored, valid, false, time.Now())
			}
		}
	}
	return restored, nil
}

// MoveFiles moves the specified photos into targetDir inside the scanned library
// root, preserving metadata and preview cache entries.
func (l *Library) MoveFiles(ctx context.Context, ids []string, targetDir string) (MoveResult, error) {
	result := MoveResult{}
	if len(ids) == 0 {
		return result, errors.New("请先选择照片")
	}
	root, realTarget, scope, err := l.resolveTargetDir(targetDir)
	if err != nil {
		return result, err
	}

	l.mu.RLock()
	photos := make(map[string]Photo, len(ids))
	for _, id := range ids {
		if p, ok := l.photos[id]; ok {
			photos[id] = p
		}
	}
	l.mu.RUnlock()

	buf := make([]byte, 512*1024)
	seen := make(map[string]bool, len(ids))
	var movedPhotos []Photo
	valid := make(map[string]bool, len(ids))

	for _, id := range ids {
		if ctx.Err() != nil {
			return result, ctx.Err()
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		p, ok := photos[id]
		if !ok {
			result.Errors = append(result.Errors, "未知文件，请重新扫描")
			continue
		}
		src, err := source(root, p)
		if err != nil {
			result.Errors = append(result.Errors, p.Name+": "+err.Error())
			continue
		}
		src.Close()

		if filepath.Dir(p.Path) == realTarget {
			result.Skipped++
			continue
		}

		dstPath, err := moveIntoFolder(ctx, p.Path, realTarget, p.Name, time.Unix(0, p.Modified), buf)
		if err != nil {
			if ctx.Err() != nil {
				return result, ctx.Err()
			}
			result.Errors = append(result.Errors, p.Name+": "+err.Error())
			continue
		}
		updated, err := buildPhoto(root, scope, dstPath, p.Kind)
		if err != nil {
			result.Errors = append(result.Errors, p.Name+": "+err.Error())
			continue
		}
		// Carry forward already-known EXIF metadata without re-running ExifTool.
		updated.Date = p.Date
		updated.Taken = p.Taken
		updated.DateSource = p.DateSource
		updated.Orientation = p.Orientation
		updated.PreviewStart = p.PreviewStart
		updated.PreviewLength = p.PreviewLength

		result.Moved = append(result.Moved, MovedPhoto{OldID: id, Photo: updated})
		movedPhotos = append(movedPhotos, updated)
		valid[updated.ID] = true
	}

	if len(result.Moved) > 0 {
		l.mu.Lock()
		for _, m := range result.Moved {
			delete(l.photos, m.OldID)
			l.photos[m.Photo.ID] = m.Photo
		}
		l.mu.Unlock()
		if l.cache != "" {
			for _, m := range result.Moved {
				_ = os.Rename(l.previewCachePath(m.OldID), l.previewCachePath(m.Photo.ID))
			}
			if db, err := l.openCache(ctx); err == nil {
				defer db.Close()
				_ = saveMetadata(ctx, db, scope, movedPhotos, valid, false, time.Now())
			}
		}
	}
	return result, nil
}

// CopyToFolder copies the specified photos in the current scan into targetDir
// inside the scanned library root, indexing and registering the new copies.
func (l *Library) CopyToFolder(ctx context.Context, ids []string, targetDir string) (ImportResult, error) {
	if len(ids) == 0 {
		return ImportResult{}, errors.New("请先选择照片")
	}
	l.mu.RLock()
	paths := make([]string, 0, len(ids))
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		if p, ok := l.photos[id]; ok {
			paths = append(paths, p.Path)
		}
	}
	l.mu.RUnlock()
	if len(paths) == 0 {
		return ImportResult{}, errors.New("未找到可复制的照片")
	}
	return l.ImportFiles(ctx, targetDir, paths)
}

func moveIntoFolder(ctx context.Context, srcPath, targetDir, name string, modTime time.Time, buf []byte) (string, error) {
	for attempt := 0; attempt < 32; attempt++ {
		dst, err := uniqueDestPath(targetDir, name)
		if err != nil {
			return "", err
		}
		if err := os.Rename(srcPath, dst); err == nil {
			return dst, nil
		} else if os.IsExist(err) {
			continue
		}
		// Fallback for cross-device moves: copy safely then remove source.
		copied, err := copyIntoFolder(ctx, srcPath, targetDir, name, modTime, buf)
		if err != nil {
			return "", err
		}
		if err := os.Remove(srcPath); err != nil {
			_ = os.Remove(copied)
			return "", err
		}
		return copied, nil
	}
	return "", errors.New("目标文件冲突过多")
}

// Supported reports whether filename has a supported photo extension.
func Supported(filename string) bool {
	return supported(filename) != ""
}

// ImportFiles copies supported image files from srcPaths into targetDir inside
// the scanned library root, indexes their metadata, and registers them in l.
func (l *Library) ImportFiles(ctx context.Context, targetDir string, srcPaths []string) (ImportResult, error) {
	result := ImportResult{}
	root, realTarget, scope, err := l.resolveTargetDir(targetDir)
	if err != nil {
		return result, err
	}

	buf := make([]byte, 512*1024)
	for _, raw := range srcPaths {
		if ctx.Err() != nil {
			return result, ctx.Err()
		}
		srcPath := strings.TrimSpace(raw)
		if srcPath == "" {
			continue
		}
		info, err := os.Stat(srcPath)
		if err != nil {
			result.Errors = append(result.Errors, filepath.Base(srcPath)+": "+err.Error())
			continue
		}
		if !info.Mode().IsRegular() {
			result.Skipped++
			continue
		}
		name := filepath.Base(srcPath)
		kind := supported(name)
		if kind == "" {
			result.Skipped++
			continue
		}
		dstPath, err := copyIntoFolder(ctx, srcPath, realTarget, name, info.ModTime(), buf)
		if err != nil {
			if ctx.Err() != nil {
				return result, ctx.Err()
			}
			result.Errors = append(result.Errors, name+": "+err.Error())
			continue
		}
		photo, err := buildPhoto(root, scope, dstPath, kind)
		if err != nil {
			result.Errors = append(result.Errors, name+": "+err.Error())
			continue
		}
		result.Added = append(result.Added, photo)
	}

	l.finalizeImported(ctx, scope, result.Added)
	return result, nil
}

// ImportImageBytes writes encoded image bytes (such as a pasted clipboard PNG)
// into targetDir inside the scanned library root and registers it in l.
func (l *Library) ImportImageBytes(ctx context.Context, targetDir string, data []byte, baseName, ext string) (ImportResult, error) {
	result := ImportResult{}
	if len(data) == 0 {
		return result, errors.New("没有可粘贴的图片数据")
	}
	root, realTarget, scope, err := l.resolveTargetDir(targetDir)
	if err != nil {
		return result, err
	}
	if !strings.HasPrefix(ext, ".") {
		ext = "." + ext
	}
	kind := supported("image" + ext)
	if kind == "" || kind == VideoKind {
		return result, errors.New("不支持的图片格式")
	}
	if strings.TrimSpace(baseName) == "" {
		baseName = "粘贴图片_" + time.Now().Format("20060102_150405")
	}

	dstPath, err := writeBytesIntoFolder(realTarget, baseName+ext, data)
	if err != nil {
		return result, err
	}
	photo, err := buildPhoto(root, scope, dstPath, kind)
	if err != nil {
		return result, err
	}
	result.Added = append(result.Added, photo)
	l.finalizeImported(ctx, scope, result.Added)
	return result, nil
}

// Delete moves the specified photos in the current scan to Trash (or removes
// them when the volume does not support Trash) and unregisters them from l.
func (l *Library) Delete(ctx context.Context, ids []string) (DeleteResult, error) {
	result := DeleteResult{}
	if len(ids) == 0 {
		return result, errors.New("请先选择照片")
	}
	l.mu.RLock()
	root := l.root
	photos := make(map[string]Photo, len(ids))
	for _, id := range ids {
		if p, ok := l.photos[id]; ok {
			photos[id] = p
		}
	}
	l.mu.RUnlock()
	if root == "" {
		return result, errors.New("尚未打开照片来源")
	}

	trash := l.TrashFile
	if trash == nil {
		trash = platform.TrashFile
	}

	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		if ctx.Err() != nil {
			return result, ctx.Err()
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		p, ok := photos[id]
		if !ok {
			result.Errors = append(result.Errors, "未知文件，请重新扫描")
			continue
		}
		src, err := source(root, p)
		if err != nil {
			result.Errors = append(result.Errors, p.Name+": "+err.Error())
			continue
		}
		src.Close()
		trashedPath, err := trash(p.Path)
		if err != nil {
			result.Errors = append(result.Errors, p.Name+": "+err.Error())
			continue
		}
		result.Deleted = append(result.Deleted, id)
		if trashedPath != "" {
			result.Trashed = append(result.Trashed, TrashedPhoto{Photo: p, TrashedPath: trashedPath})
		}
	}

	if len(result.Deleted) > 0 {
		l.mu.Lock()
		for _, id := range result.Deleted {
			delete(l.photos, id)
		}
		l.mu.Unlock()
	}
	return result, nil
}

func (l *Library) resolveTargetDir(targetDir string) (root, realTarget, scope string, err error) {
	l.mu.RLock()
	root = l.root
	l.mu.RUnlock()
	if root == "" {
		return "", "", "", errors.New("尚未打开照片来源")
	}
	if strings.TrimSpace(targetDir) == "" {
		return "", "", "", errors.New("请先选择目标文件夹")
	}
	absTarget, err := filepath.Abs(targetDir)
	if err != nil {
		return "", "", "", err
	}
	realTarget, err = filepath.EvalSymlinks(absTarget)
	if err != nil {
		return "", "", "", err
	}
	st, err := os.Stat(realTarget)
	if err != nil || !st.IsDir() {
		return "", "", "", errors.New("目标必须是已有文件夹")
	}
	if !inside(root, realTarget) {
		return "", "", "", errors.New("目标文件夹不在当前图库目录中")
	}
	rootStat, err := os.Stat(root)
	if err != nil {
		return "", "", "", err
	}
	scope = platform.SourceIdentity(root, rootStat)
	return root, realTarget, scope, nil
}

func (l *Library) finalizeImported(ctx context.Context, scope string, added []Photo) {
	if len(added) == 0 {
		return
	}
	valid := make(map[string]bool, len(added))
	if tool := Exiftool(); tool != "" {
		indices := make([]int, len(added))
		for i := range added {
			indices[i] = i
		}
		_ = readMetadata(ctx, tool, added, indices, valid)
	}
	for i := range added {
		readVideoMetadata(ctx, &added[i], valid)
	}
	l.mu.Lock()
	for _, p := range added {
		l.photos[p.ID] = p
	}
	l.mu.Unlock()
	if l.cache != "" && len(valid) > 0 {
		if db, err := l.openCache(ctx); err == nil {
			defer db.Close()
			_ = saveMetadata(ctx, db, scope, added, valid, false, time.Now())
		}
	}
}

func buildPhoto(root, scope, path, kind string) (Photo, error) {
	info, err := os.Stat(path)
	if err != nil {
		return Photo{}, err
	}
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return Photo{}, err
	}
	t := info.ModTime()
	return Photo{
		ID:           key(scope+"\x00"+rel, info.Size(), t.UnixNano()),
		Name:         filepath.Base(path),
		Path:         path,
		relativePath: rel,
		Kind:         kind,
		Size:         info.Size(),
		Modified:     t.UnixNano(),
		Date:         t.Format("2006-01-02"),
		Taken:        t.Format("2006-01-02 15:04:05"),
		DateSource:   "文件修改时间",
	}, nil
}

func uniqueDestPath(dir, name string) (string, error) {
	candidate := filepath.Join(dir, name)
	if _, err := os.Lstat(candidate); os.IsNotExist(err) {
		return candidate, nil
	} else if err != nil {
		return "", err
	}
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	for n := 2; n < 10000; n++ {
		candidate = filepath.Join(dir, fmt.Sprintf("%s %d%s", stem, n, ext))
		if _, err := os.Lstat(candidate); os.IsNotExist(err) {
			return candidate, nil
		} else if err != nil {
			return "", err
		}
	}
	return "", errors.New("无法生成唯一文件名")
}

func copyIntoFolder(ctx context.Context, srcPath, targetDir, name string, modTime time.Time, buf []byte) (string, error) {
	src, err := os.Open(srcPath)
	if err != nil {
		return "", err
	}
	defer src.Close()

	tmp, err := os.CreateTemp(targetDir, ".lightdesk-import-*")
	if err != nil {
		return "", err
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	defer tmp.Close()

	for {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		n, re := src.Read(buf)
		if n > 0 {
			wn, we := tmp.Write(buf[:n])
			if we != nil {
				return "", we
			}
			if wn != n {
				return "", io.ErrShortWrite
			}
		}
		if re == io.EOF {
			break
		}
		if re != nil {
			return "", re
		}
	}
	if err := tmp.Sync(); err != nil {
		return "", err
	}
	if err := tmp.Close(); err != nil {
		return "", err
	}
	_ = os.Chtimes(tmpPath, time.Now(), modTime)

	for attempt := 0; attempt < 32; attempt++ {
		dst, err := uniqueDestPath(targetDir, name)
		if err != nil {
			return "", err
		}
		if err := os.Link(tmpPath, dst); err == nil {
			return dst, nil
		} else if os.IsExist(err) {
			continue
		}
		// Fallback for filesystems without hard links (FAT/exFAT).
		if err := os.Rename(tmpPath, dst); err == nil {
			return dst, nil
		} else if os.IsExist(err) {
			continue
		} else {
			return "", err
		}
	}
	return "", errors.New("目标文件冲突过多")
}

func writeBytesIntoFolder(targetDir, name string, data []byte) (string, error) {
	tmp, err := os.CreateTemp(targetDir, ".lightdesk-paste-*")
	if err != nil {
		return "", err
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return "", err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return "", err
	}
	if err := tmp.Close(); err != nil {
		return "", err
	}

	for attempt := 0; attempt < 32; attempt++ {
		dst, err := uniqueDestPath(targetDir, name)
		if err != nil {
			return "", err
		}
		if err := os.Link(tmpPath, dst); err == nil {
			return dst, nil
		} else if os.IsExist(err) {
			continue
		}
		if err := os.Rename(tmpPath, dst); err == nil {
			return dst, nil
		} else if os.IsExist(err) {
			continue
		} else {
			return "", err
		}
	}
	return "", errors.New("目标文件冲突过多")
}
