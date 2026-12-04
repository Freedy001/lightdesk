package state

import (
	"context"
	"path/filepath"

	"lightdesk/internal/server"
)

type FolderRenameEdit struct {
	Path, Name, Error string
	Saving            bool
}

func (a *Browser) CanRenameFolder(folder string) bool {
	return folder != "" && filepath.Dir(folder) != folder && !a.SystemPhotos.Active && a.Root != "" &&
		a.Lib != nil && a.Update != nil && a.Task == "" && !a.Picking && a.fileOpsPending == 0 && a.Gallery.Drag == nil
}

func (a *Browser) RequestRenameFolder(folder string) {
	if !a.CanRenameFolder(folder) {
		return
	}
	a.Folders.Rename = &FolderRenameEdit{Path: folder, Name: filepath.Base(folder)}
	a.FolderRenameField.SelectAll()
}

func (a *Browser) CancelFolderRename() {
	if edit := a.Folders.Rename; edit != nil && !edit.Saving {
		a.Folders.Rename = nil
		a.FolderRenameField.CancelFocus()
		a.trySilentLocalRefresh()
	}
}

func (a *Browser) ConfirmFolderRename() {
	edit := a.Folders.Rename
	if edit == nil || !a.CanRenameFolder(edit.Path) {
		return
	}
	folder, name := edit.Path, edit.Name
	if name == filepath.Base(folder) {
		a.CancelFolderRename()
		return
	}
	edit.Saving, edit.Error = true, ""
	a.suspendSearchForScan()
	a.Search.photoIndexState.stop()
	a.runTask("重命名文件夹", func(ctx context.Context, _ func(server.Progress)) func() {
		rename, err := a.Lib.RenameFolder(ctx, folder, name)
		return func() {
			defer a.finishSearchScan(true)
			edit.Saving = false
			if err != nil {
				edit.Error, a.Status = err.Error(), err.Error()
				if a.SidebarTab != FoldersTab {
					a.CancelFolderRename()
				}
				return
			}
			a.CancelFolderRename()
			if rename.From != rename.To {
				a.applyFolderRename(rename)
			}
		}
	})
}

func (a *Browser) applyFolderRename(rename server.FolderRename) {
	previousRoot := a.Root
	a.Root = rename.Root
	a.Folders.applyRename(previousRoot, rename)
	a.rebaseFolderUndo(rename)
	if len(rename.Moved) > 0 {
		if target := a.Search.SimilarPhoto; target != nil {
			for _, move := range rename.Moved {
				if move.OldID == target.ID {
					photo := move.Photo
					a.Search.SimilarPhoto = &photo
					break
				}
			}
		}
		a.applyMovedPhotos(rename.Moved)
	}
	a.Status = "已重命名文件夹为 " + filepath.Base(rename.To)
	paths := make([]string, 0, len(a.History.Paths))
	seen := make(map[string]bool, len(a.History.Paths))
	historyChanged := a.Root != previousRoot
	for _, path := range a.History.Paths {
		updated := rename.Path(path)
		historyChanged = historyChanged || updated != path
		if !seen[updated] {
			paths = append(paths, updated)
			seen[updated] = true
		}
	}
	if historyChanged {
		a.History.Paths = paths
		if err := a.History.Record(a.Root); err != nil {
			a.Status += " · 无法保存目录历史"
		}
	}
	if a.Root != previousRoot {
		a.watchLocalRoot(a.Root)
	}
}

func (a *Browser) rebaseFolderUndo(rename server.FolderRename) {
	ids := make(map[string]string, len(rename.Moved))
	for _, moved := range rename.Moved {
		ids[moved.OldID] = moved.Photo.ID
	}
	for i := range a.UndoStack {
		entry := &a.UndoStack[i]
		entry.Folder = rename.Path(entry.Folder)
		for j := range entry.Subfolders {
			entry.Subfolders[j] = rename.Path(entry.Subfolders[j])
		}
		for j := range entry.Photos {
			entry.Photos[j].Path = rename.Path(entry.Photos[j].Path)
		}
		for j := range entry.Trashed {
			entry.Trashed[j].Photo.Path = rename.Path(entry.Trashed[j].Photo.Path)
		}
		for j := range entry.Moved {
			moved := &entry.Moved[j]
			moved.FromDir = rename.Path(moved.FromDir)
			if id := ids[moved.PhotoID]; id != "" {
				moved.PhotoID = id
			}
		}
	}
}
