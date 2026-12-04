package server

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"

	"lightdesk/internal/server/platform"
)

type FolderRename struct {
	From, To, Root string
	Moved          []MovedPhoto
}

// Path returns a path in the renamed tree at its new location.
func (r FolderRename) Path(path string) string {
	if path == "" {
		return path
	}
	rel, err := filepath.Rel(r.From, path)
	if err != nil || !filepath.IsLocal(rel) {
		return path
	}
	return filepath.Join(r.To, rel)
}

// RenameFolder renames a directory in the active source and updates its indexed photos.
func (l *Library) RenameFolder(ctx context.Context, folder, name string) (FolderRename, error) {
	name, err := folderName(name)
	if err != nil {
		return FolderRename{}, err
	}
	l.scanMu.Lock()
	defer l.scanMu.Unlock()
	root, from, scope, err := l.resolveTargetDir(folder)
	if err != nil {
		return FolderRename{}, err
	}
	if from != filepath.Clean(folder) || filepath.Dir(from) == from {
		return FolderRename{}, errors.New("不能重命名此文件夹")
	}
	if l.PhotoSource().ID != scope {
		return FolderRename{}, ErrPhotoSourceUnavailable
	}
	to := filepath.Join(filepath.Dir(from), name)
	result := FolderRename{From: from, To: to, Root: root}
	if from == to {
		return result, nil
	}
	info, err := os.Lstat(from)
	if err != nil {
		return FolderRename{}, err
	}
	if !info.IsDir() {
		return FolderRename{}, errors.New("来源文件夹已改变，请重新扫描")
	}
	destInfo, err := os.Lstat(to)
	sameFolder := err == nil && os.SameFile(info, destInfo)
	if err == nil && !sameFolder {
		return FolderRename{}, errors.New("已存在同名文件夹或文件")
	}
	if err != nil && !os.IsNotExist(err) {
		return FolderRename{}, err
	}
	if err := ctx.Err(); err != nil {
		return FolderRename{}, err
	}
	if sameFolder {
		// Case-only changes can refer to the same directory on a case-insensitive volume.
		err = os.Rename(from, to)
	} else {
		err = platform.RenameDirNoReplace(from, to)
	}
	if errors.Is(err, os.ErrExist) {
		return FolderRename{}, errors.New("已存在同名文件夹或文件")
	}
	if err != nil {
		return FolderRename{}, err
	}
	if from == root {
		result.Root = to
		scope = platform.SourceIdentity(to, info)
	}

	l.mu.Lock()
	photos := make(map[string]Photo, len(l.photos))
	for id, photo := range l.photos {
		if path := result.Path(photo.Path); path != photo.Path {
			photo.Path = path
			photo.relativePath, _ = filepath.Rel(result.Root, path)
			photo.ID = key(scope+"\x00"+photo.relativePath, photo.Size, photo.Modified)
			result.Moved = append(result.Moved, MovedPhoto{OldID: id, Photo: photo})
		}
		photos[photo.ID] = photo
	}
	l.root, l.photos = result.Root, photos
	l.photoSource.Root, l.photoSource.ID = result.Root, scope
	l.mu.Unlock()

	if l.cache != "" && len(result.Moved) > 0 {
		if db, err := l.openCache(ctx); err == nil {
			defer db.Close()
			moved := make([]Photo, 0, len(result.Moved))
			valid := make(map[string]bool, len(result.Moved))
			for _, item := range result.Moved {
				moved = append(moved, item.Photo)
				valid[item.Photo.ID] = true
			}
			_ = saveMetadata(ctx, db, scope, moved, valid, false, time.Now())
		}
	}
	return result, nil
}
