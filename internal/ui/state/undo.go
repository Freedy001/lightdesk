package state

import (
	"fmt"
	"path/filepath"
	"slices"

	"lightdesk/internal/search"
	"lightdesk/internal/library"
)

const maxUndoDepth = 20

// UndoCommand encapsulates a reversible browser operation.
type UndoCommand interface {
	Undo(*Browser)
	Kind() string
}

// UndoManager stores the most recent commands in operation order.
type UndoManager struct {
	commands []UndoCommand
}

func (m *UndoManager) Push(cmd UndoCommand) {
	if len(m.commands) == maxUndoDepth {
		m.commands = slices.Delete(m.commands, 0, 1)
	}
	m.commands = append(m.commands, cmd)
}

func (m *UndoManager) Pop() UndoCommand {
	if !m.CanUndo() {
		return nil
	}
	i := len(m.commands) - 1
	cmd := m.commands[i]
	m.commands = slices.Delete(m.commands, i, i+1)
	return cmd
}

func (m *UndoManager) CanUndo() bool { return m.Len() > 0 }
func (m *UndoManager) Len() int      { return len(m.commands) }
func (m *UndoManager) Clear()        { m.commands = nil }

const burstAutoPickUndoKind = "burst-auto-pick"

func (m *UndoManager) latestBurstPick() int {
	for i, cmd := range slices.Backward(m.commands) {
		if cmd.Kind() == burstAutoPickUndoKind {
			return i
		}
	}
	return -1
}

// CanUndo reports whether the latest command can be executed now.
func (a *Browser) CanUndo() bool {
	if !a.UndoHistory.CanUndo() {
		return false
	}
	cmd := a.UndoHistory.commands[a.UndoHistory.Len()-1]
	return cmd.Kind() == burstAutoPickUndoKind ||
		a.SourceCaps().MutableFiles && a.Lib != nil && a.Task == "" && !a.Picking
}

// Undo reverses the most recent operation.
func (a *Browser) Undo() {
	if !a.CanUndo() {
		return
	}
	cmd := a.UndoHistory.commands[a.UndoHistory.Len()-1]
	if cmd.Kind() != burstAutoPickUndoKind && a.Update == nil {
		return
	}
	a.UndoHistory.Pop().Undo(a)
}

func (a *Browser) CanUndoBurstAutoPick() bool {
	return a.UndoHistory.latestBurstPick() >= 0
}

// UndoBurstAutoPick consumes the latest burst command, leaving file commands in order.
func (a *Browser) UndoBurstAutoPick() bool {
	i := a.UndoHistory.latestBurstPick()
	if i < 0 {
		return false
	}
	cmd := a.UndoHistory.commands[i]
	a.UndoHistory.commands = slices.Delete(a.UndoHistory.commands, i, i+1)
	cmd.Undo(a)
	return true
}

type burstAutoPickUndoCmd struct {
	selected map[string]uint64
}

func (a *Browser) captureBurstAutoPick() *burstAutoPickUndoCmd {
	selected := make(map[string]uint64, len(a.Selected))
	for i, order := range a.Selected {
		selected[a.Photos[i].ID] = order
	}
	return &burstAutoPickUndoCmd{selected: selected}
}

func (*burstAutoPickUndoCmd) Kind() string { return burstAutoPickUndoKind }

func (cmd *burstAutoPickUndoCmd) Undo(a *Browser) {
	a.ClearSelection()
	for i, photo := range a.Photos {
		if order := cmd.selected[photo.ID]; order != 0 {
			a.Selected[i] = order
			a.SelectedBytes += photo.Size
		}
	}
	a.Cull.ToastText = ""
	a.rebuildDisplayItems()
}

func (m *UndoManager) rebaseBurstSelections(moved map[string]library.Photo) {
	for _, cmd := range m.commands {
		pick, ok := cmd.(*burstAutoPickUndoCmd)
		if !ok {
			continue
		}
		for id, order := range pick.selected {
			if photo, ok := moved[id]; ok && photo.ID != id {
				delete(pick.selected, id)
				pick.selected[photo.ID] = order
			}
		}
	}
}

type deletePhotosUndoCmd struct {
	trashed []library.TrashedPhoto
}

func (*deletePhotosUndoCmd) Kind() string { return "delete-photos" }

type deleteFolderUndoCmd struct {
	folder, trashedPath string
	subfolders          []string
	photos              []library.Photo
}

func (*deleteFolderUndoCmd) Kind() string { return "delete-folder" }

type undoMovedItem struct {
	PhotoID string
	FromDir string
}

type movePhotosUndoCmd struct {
	moved []undoMovedItem
}

func (*movePhotosUndoCmd) Kind() string { return "move-photos" }

func (m *UndoManager) rebaseFolders(rename library.FolderRename) {
	ids := make(map[string]string, len(rename.Moved))
	for _, moved := range rename.Moved {
		ids[moved.OldID] = moved.Photo.ID
	}
	for _, cmd := range m.commands {
		if cmd, ok := cmd.(interface {
			rebaseFolders(library.FolderRename, map[string]string)
		}); ok {
			cmd.rebaseFolders(rename, ids)
		}
	}
}

func (cmd *deletePhotosUndoCmd) rebaseFolders(rename library.FolderRename, _ map[string]string) {
	for i := range cmd.trashed {
		cmd.trashed[i].Photo.Path = rename.Path(cmd.trashed[i].Photo.Path)
	}
}

func (cmd *deleteFolderUndoCmd) rebaseFolders(rename library.FolderRename, _ map[string]string) {
	cmd.folder = rename.Path(cmd.folder)
	for i := range cmd.subfolders {
		cmd.subfolders[i] = rename.Path(cmd.subfolders[i])
	}
	for i := range cmd.photos {
		cmd.photos[i].Path = rename.Path(cmd.photos[i].Path)
	}
}

func (cmd *movePhotosUndoCmd) rebaseFolders(rename library.FolderRename, ids map[string]string) {
	for i := range cmd.moved {
		moved := &cmd.moved[i]
		moved.FromDir = rename.Path(moved.FromDir)
		if id := ids[moved.PhotoID]; id != "" {
			moved.PhotoID = id
		}
	}
}

func (cmd *deletePhotosUndoCmd) Undo(a *Browser) {
	a.runLocalFileOp(func(update func(func())) {
		res, err := a.Lib.RestorePhotos(a.Ctx, cmd.trashed)
		update(func() {
			if err != nil {
				a.Status = "撤销删除失败：" + err.Error()
				return
			}
			if len(res.Restored) > 0 {
				a.AppendScanPhotos(res.Restored)
				a.refreshSearchIndex(search.IndexOptions{})
				if !a.ContentResultsActive() {
					restoredIDs := make(map[string]bool, len(res.Restored))
					for _, p := range res.Restored {
						restoredIDs[p.ID] = true
					}
					a.ClearSelection()
					for i, p := range a.Photos {
						if restoredIDs[p.ID] {
							a.SetSelected(i, true)
						}
					}
				}
				a.Status = fmt.Sprintf("已撤销删除，恢复 %d 张照片", len(res.Restored))
			} else if len(res.Errors) > 0 {
				a.Status = "撤销删除失败：" + res.Errors[0]
			}
		})
	})
}

func (cmd *deleteFolderUndoCmd) Undo(a *Browser) {
	name := filepath.Base(cmd.folder)
	a.runLocalFileOp(func(update func(func())) {
		restored, err := a.Lib.RestoreFolder(a.Ctx, cmd.folder, cmd.trashedPath, cmd.photos)
		update(func() {
			if err != nil {
				a.Status = "撤销删除文件夹失败：" + err.Error()
				return
			}
			if a.Folders != nil {
				dirs := cmd.subfolders
				if len(dirs) == 0 {
					dirs = []string{cmd.folder}
				}
				for _, dir := range dirs {
					a.Folders.AddFolder(filepath.Dir(dir), dir)
				}
				a.Folders.Selected = cmd.folder
				a.Folders.PendingSelect = cmd.folder
			}
			a.SidebarTab = FoldersTab
			if len(restored) > 0 {
				a.AppendScanPhotos(restored)
				a.refreshSearchIndex(search.IndexOptions{})
			}
			a.ApplyFilters()
			a.Status = "已撤销删除，恢复文件夹 " + name
		})
	})
}

func (cmd *movePhotosUndoCmd) Undo(a *Browser) {
	byDir := make(map[string][]string)
	var dirs []string
	for _, m := range cmd.moved {
		if _, ok := byDir[m.FromDir]; !ok {
			dirs = append(dirs, m.FromDir)
		}
		byDir[m.FromDir] = append(byDir[m.FromDir], m.PhotoID)
	}
	a.runLocalFileOp(func(update func(func())) {
		var allMoved []library.MovedPhoto
		var firstErr error
		for _, dir := range dirs {
			res, err := a.Lib.MoveFiles(a.Ctx, byDir[dir], dir)
			if err != nil && firstErr == nil {
				firstErr = err
			}
			allMoved = append(allMoved, res.Moved...)
		}
		update(func() {
			if len(allMoved) > 0 {
				a.applyMovedPhotos(allMoved)
				a.Status = fmt.Sprintf("已撤销移动，还原 %d 张照片", len(allMoved))
			} else if firstErr != nil {
				a.Status = "撤销移动失败：" + firstErr.Error()
			}
		})
	})
}
