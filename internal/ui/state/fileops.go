package state

import (
	"fmt"
	"path/filepath"
	"slices"
	"sort"
	"time"

	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
	"lightdesk/internal/search"
	"lightdesk/internal/server"
)

// startFileOp tracks filesystem work until its result has been applied to the browser.
func (a *Browser) startFileOp(run func(update func(func()))) {
	a.fileOpsPending++
	a.Jobs.Go(func() {
		run(func(apply func()) {
			a.Update(func() {
				a.fileOpsPending--
				apply()
				if a.fileOpsPending == 0 {
					a.trySilentLocalRefresh()
				}
			})
		})
	})
}

func (a *Browser) selectedIndicesOrdered() []int {
	if len(a.Selected) == 0 {
		return nil
	}
	chosen := make([]int, 0, len(a.Selected))
	for i := range a.Selected {
		if i >= 0 && i < len(a.Photos) {
			chosen = append(chosen, i)
		}
	}
	sort.Slice(chosen, func(i, j int) bool { return a.Selected[chosen[i]] < a.Selected[chosen[j]] })
	return chosen
}

// SelectedPhotoPaths returns absolute paths for the selected photos (or the
// active preview photo when nothing is selected in the grid).
func (a *Browser) SelectedPhotoPaths() []string {
	if a.SystemPhotos.Active {
		return nil
	}
	chosen := a.selectedIndicesOrdered()
	if len(chosen) == 0 && a.Preview.Open && a.Preview.Photo >= 0 && a.Preview.Photo < len(a.Photos) {
		return []string{a.Photos[a.Preview.Photo].Path}
	}
	paths := make([]string, 0, len(chosen))
	for _, i := range chosen {
		paths = append(paths, a.Photos[i].Path)
	}
	return paths
}

// CopySelectionToClipboard prepares files for pasting into Finder or another app.
func (a *Browser) CopySelectionToClipboard(c *ui.Context) bool {
	if a.SystemPhotos.Active {
		return a.copySystemPhotosToClipboard(c.Services())
	}
	paths := a.SelectedPhotoPaths()
	if len(paths) == 0 {
		return false
	}
	data, err := transfer.FileData(paths...)
	if err != nil {
		a.Status = "复制失败：" + err.Error()
		return false
	}
	c.Services().WriteClipboardData(data)
	if len(paths) == 1 {
		a.Status = fmt.Sprintf("已复制 %s 到剪贴板", filepath.Base(paths[0]))
	} else {
		a.Status = fmt.Sprintf("已复制 %d 张照片到剪贴板", len(paths))
	}
	return true
}

// CanImportToFolder reports whether paste and external drag-and-drop are allowed.
// Only a specific folder selected in the Folders tab accepts pasted/dropped photos;
// Shooting Dates and unfiltered views do not.
func (a *Browser) CanImportToFolder() bool {
	return a.ActiveFolder() != "" && a.Root != "" && a.Lib != nil && a.Task == "" && !a.Picking
}

// PasteFromClipboard pastes image files or raw PNG image data from the system
// clipboard into the currently selected folder.
func (a *Browser) PasteFromClipboard(c *ui.Context) {
	if a.SystemPhotos.Active {
		return
	}
	if a.ActiveFolder() == "" {
		a.Status = "当前页面不支持粘贴，请先在「文件夹」中选择目标文件夹"
		return
	}
	if !a.CanImportToFolder() {
		return
	}
	data := c.Services().ReadClipboardData(transfer.FileList, transfer.URIList, transfer.PNG)
	if files, err := data.Files(); err == nil && len(files) > 0 {
		a.ImportFilesToActiveFolder(files)
		return
	}
	if pngBytes, err := data.Read(transfer.PNG); err == nil && len(pngBytes) > 0 {
		a.ImportImageBytesToActiveFolder(pngBytes, ".png")
		return
	}
	a.Status = "剪贴板中没有可粘贴的图片"
}

// ImportFilesToActiveFolder copies dropped or pasted files into the currently
// selected folder and updates the library view.
func (a *Browser) ImportFilesToActiveFolder(paths []string) {
	if len(paths) == 0 {
		return
	}
	target := a.ActiveFolder()
	if target == "" {
		a.Status = "当前页面不支持导入，请先在「文件夹」中选择目标文件夹"
		return
	}
	if !a.CanImportToFolder() || a.Update == nil {
		return
	}
	folderName := filepath.Base(target)
	copiedPaths := slices.Clone(paths)
	a.startFileOp(func(update func(func())) {
		res, err := a.Lib.ImportFiles(a.Ctx, target, copiedPaths)
		update(func() {
			if a.Ctx.Err() != nil || a.SystemPhotos.Active {
				return
			}
			a.applyImportResult(folderName, res, err)
		})
	})
}

// ImportImageBytesToActiveFolder saves raw clipboard image bytes into the
// currently selected folder and updates the library view.
func (a *Browser) ImportImageBytesToActiveFolder(data []byte, ext string) {
	if len(data) == 0 {
		return
	}
	target := a.ActiveFolder()
	if target == "" {
		a.Status = "当前页面不支持粘贴，请先在「文件夹」中选择目标文件夹"
		return
	}
	if !a.CanImportToFolder() || a.Update == nil {
		return
	}
	folderName := filepath.Base(target)
	baseName := "粘贴图片_" + time.Now().Format("20060102_150405")
	payload := slices.Clone(data)
	a.startFileOp(func(update func(func())) {
		res, err := a.Lib.ImportImageBytes(a.Ctx, target, payload, baseName, ext)
		update(func() {
			if a.Ctx.Err() != nil || a.SystemPhotos.Active {
				return
			}
			a.applyImportResult(folderName, res, err)
		})
	})
}

func (a *Browser) applyImportResult(folderName string, res server.ImportResult, err error) {
	if err != nil {
		a.Status = "导入失败：" + err.Error()
		return
	}
	if len(res.Added) > 0 {
		a.AppendScanPhotos(res.Added)
		a.refreshSearchIndex(search.IndexOptions{})
		if !a.ContentResultsActive() {
			addedIDs := make(map[string]bool, len(res.Added))
			for _, p := range res.Added {
				addedIDs[p.ID] = true
			}
			a.ClearSelection()
			for i, p := range a.Photos {
				if addedIDs[p.ID] {
					a.SetSelected(i, true)
				}
			}
		}
	}
	switch {
	case len(res.Added) > 0 && res.Skipped > 0:
		a.Status = fmt.Sprintf("已导入 %d 张照片到 %s（跳过 %d 个不支持的文件）", len(res.Added), folderName, res.Skipped)
	case len(res.Added) > 0 && len(res.Errors) > 0:
		a.Status = fmt.Sprintf("已导入 %d 张照片到 %s，%d 个失败", len(res.Added), folderName, len(res.Errors))
	case len(res.Added) > 0:
		a.Status = fmt.Sprintf("已导入 %d 张照片到 %s", len(res.Added), folderName)
	case len(res.Errors) > 0:
		a.Status = "导入失败：" + res.Errors[0]
	case res.Skipped > 0:
		a.Status = "没有可导入的图片文件"
	}
}

// UndoKind identifies a reversible file operation on Browser.UndoStack.
type UndoKind uint8

const (
	UndoDeletePhotos UndoKind = iota + 1
	UndoDeleteFolder
	UndoMovePhotos
)

// UndoMovedItem records a moved photo's new ID and original folder for Undo.
type UndoMovedItem struct {
	PhotoID string
	FromDir string
}

// UndoEntry stores enough metadata to reverse a delete or move operation on Cmd+Z.
type UndoEntry struct {
	Kind        UndoKind
	Trashed     []server.TrashedPhoto
	Folder      string
	TrashedPath string
	Subfolders  []string
	Photos      []server.Photo
	Moved       []UndoMovedItem
}

const maxUndoDepth = 20

func (a *Browser) pushUndo(entry UndoEntry) {
	a.UndoStack = append(a.UndoStack, entry)
	if len(a.UndoStack) > maxUndoDepth {
		a.UndoStack = a.UndoStack[len(a.UndoStack)-maxUndoDepth:]
	}
}

// CanUndo reports whether there is a reversible operation on the undo stack.
func (a *Browser) CanUndo() bool {
	return len(a.UndoStack) > 0 && a.Lib != nil && a.Task == "" && !a.Picking
}

// DeleteSelected immediately moves the selected photos to Trash and pushes an
// undo entry so Cmd+Z can restore them.
func (a *Browser) DeleteSelected() {
	if a.SystemPhotos.Active || a.Task != "" || a.Picking || a.Lib == nil || a.Update == nil {
		return
	}
	chosen := a.selectedIndicesOrdered()
	if len(chosen) == 0 {
		return
	}
	ids := make([]string, 0, len(chosen))
	for _, i := range chosen {
		ids = append(ids, a.Photos[i].ID)
	}
	a.startFileOp(func(update func(func())) {
		res, err := a.Lib.Delete(a.Ctx, ids)
		update(func() {
			if a.Ctx.Err() != nil || a.SystemPhotos.Active {
				return
			}
			if err != nil {
				a.Status = "删除失败：" + err.Error()
				return
			}
			if len(res.Deleted) > 0 {
				a.RemovePhotosByID(res.Deleted)
			}
			if len(res.Trashed) > 0 {
				a.pushUndo(UndoEntry{Kind: UndoDeletePhotos, Trashed: res.Trashed})
			}
			switch {
			case len(res.Deleted) > 0 && len(res.Errors) > 0:
				a.Status = fmt.Sprintf("已删除 %d 张照片，%d 张失败", len(res.Deleted), len(res.Errors))
			case len(res.Trashed) > 0:
				a.Status = fmt.Sprintf("已将 %d 张照片移到废纸篓（⌘Z 可撤销）", len(res.Deleted))
			case len(res.Deleted) > 0:
				a.Status = fmt.Sprintf("已删除 %d 张照片", len(res.Deleted))
			case len(res.Errors) > 0:
				a.Status = "删除失败：" + res.Errors[0]
			}
		})
	})
}

// RemovePhotosByID removes deleted photos from browser state while preserving
// active filters and scroll position.
func (a *Browser) RemovePhotosByID(ids []string) {
	if len(ids) == 0 {
		return
	}
	removed := make(map[string]bool, len(ids))
	for _, id := range ids {
		removed[id] = true
	}
	if a.Preview.Open && a.Preview.Photo >= 0 && a.Preview.Photo < len(a.Photos) && removed[a.Photos[a.Preview.Photo].ID] {
		a.ClosePreview()
	}
	a.ResetPreviewCache()

	kept := make([]server.Photo, 0, len(a.Photos))
	keptSelected := make(map[int]uint64)
	a.dateCounts = make(map[string]int)
	if a.Folders != nil {
		a.Folders.Counts = make(map[string]int)
	}
	a.TotalBytes = 0
	a.SelectedBytes = 0

	for i, p := range a.Photos {
		if removed[p.ID] {
			continue
		}
		newIdx := len(kept)
		kept = append(kept, p)
		a.dateCounts[p.Date]++
		if a.Folders != nil {
			a.Folders.Counts[filepath.Dir(p.Path)]++
		}
		a.TotalBytes += p.Size
		if seq := a.Selected[i]; seq != 0 {
			keptSelected[newIdx] = seq
			a.SelectedBytes += p.Size
		}
	}

	a.Photos = kept
	a.Selected = keptSelected
	a.Dates = a.Dates[:0]
	for day, count := range a.dateCounts {
		a.Dates = append(a.Dates, DateGroup{day, count})
	}
	sort.Slice(a.Dates, func(i, j int) bool { return a.Dates[i].Date > a.Dates[j].Date })

	scrollY := a.Gallery.Scroll.Y
	a.ApplyFilters()
	a.Gallery.Scroll.Y = scrollY
	a.refreshSearchIndex(search.IndexOptions{})
}

// RequestNewFolder opens the Liquid Glass dialog to create a subfolder inside parent.
func (a *Browser) RequestNewFolder(parent string) {
	if a.Root == "" || a.Lib == nil || a.Task != "" || a.Picking {
		return
	}
	if parent == "" {
		parent = a.Root
	}
	a.NewFolderParent = parent
	a.NewFolderName = ""
	a.NewFolderErr = ""
	a.NewFolderOpen = true
}

// CancelNewFolder closes the new-folder dialog without creating anything.
func (a *Browser) CancelNewFolder() {
	a.NewFolderOpen = false
	a.NewFolderParent = ""
	a.NewFolderName = ""
	a.NewFolderErr = ""
}

// ConfirmNewFolder creates the requested folder on disk, registers it in the
// sidebar tree, and selects it.
func (a *Browser) ConfirmNewFolder() {
	if a.Lib == nil || !a.NewFolderOpen || a.Task != "" || a.Picking {
		return
	}
	parent := a.NewFolderParent
	if parent == "" {
		parent = a.Root
	}
	newPath, err := a.Lib.CreateFolder(parent, a.NewFolderName)
	if err != nil {
		a.NewFolderErr = err.Error()
		return
	}
	a.CancelNewFolder()
	if a.Folders != nil {
		a.Folders.AddFolder(parent, newPath)
		a.Folders.Selected = newPath
		a.Folders.PendingSelect = newPath
	}
	a.SidebarTab = FoldersTab
	a.ApplyFilters()
	a.Status = "已创建文件夹 " + filepath.Base(newPath)
}

// DeleteFolder immediately moves folderDir (and its contents) to Trash and
// pushes an undo entry so Cmd+Z can restore the folder and all its photos.
func (a *Browser) DeleteFolder(folderDir string) {
	if folderDir == "" || folderDir == a.Root || a.Lib == nil || a.Update == nil || a.Task != "" || a.Picking {
		return
	}
	name := filepath.Base(folderDir)
	var subfolders []string
	if a.Folders != nil {
		subfolders = a.Folders.SubtreeFolders(folderDir)
	}
	a.startFileOp(func(update func(func())) {
		res, err := a.Lib.DeleteFolder(a.Ctx, folderDir)
		update(func() {
			if a.Ctx.Err() != nil || a.SystemPhotos.Active {
				return
			}
			if err != nil {
				a.Status = "删除文件夹失败：" + err.Error()
				return
			}
			if a.Folders != nil {
				if sel := a.Folders.Selected; sel == folderDir || (sel != "" && isSubpath(folderDir, sel)) {
					parent := filepath.Dir(folderDir)
					if parent == a.Root || parent == "" {
						a.Folders.Outline.List.Choose(-1)
						a.Folders.Selected = ""
					} else {
						a.Folders.Selected = parent
						a.Folders.PendingSelect = parent
					}
				}
				a.Folders.RemoveFolder(folderDir)
			}
			if len(res.DeletedIDs) > 0 {
				a.RemovePhotosByID(res.DeletedIDs)
			} else {
				a.ApplyFilters()
			}
			if res.TrashedPath != "" {
				a.pushUndo(UndoEntry{
					Kind:        UndoDeleteFolder,
					Folder:      res.Folder,
					TrashedPath: res.TrashedPath,
					Subfolders:  subfolders,
					Photos:      res.Photos,
				})
				a.Status = "已将文件夹 " + name + " 移到废纸篓（⌘Z 可撤销）"
			} else {
				a.Status = "已删除文件夹 " + name
			}
		})
	})
}

// Undo reverses the most recent delete or move operation on Browser.UndoStack.
func (a *Browser) Undo() {
	if !a.CanUndo() || a.Update == nil {
		return
	}
	entry := a.UndoStack[len(a.UndoStack)-1]
	a.UndoStack = a.UndoStack[:len(a.UndoStack)-1]

	switch entry.Kind {
	case UndoDeletePhotos:
		a.startFileOp(func(update func(func())) {
			res, err := a.Lib.RestorePhotos(a.Ctx, entry.Trashed)
			update(func() {
				if a.Ctx.Err() != nil || a.SystemPhotos.Active {
					return
				}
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

	case UndoDeleteFolder:
		name := filepath.Base(entry.Folder)
		a.startFileOp(func(update func(func())) {
			restored, err := a.Lib.RestoreFolder(a.Ctx, entry.Folder, entry.TrashedPath, entry.Photos)
			update(func() {
				if a.Ctx.Err() != nil || a.SystemPhotos.Active {
					return
				}
				if err != nil {
					a.Status = "撤销删除文件夹失败：" + err.Error()
					return
				}
				if a.Folders != nil {
					dirs := entry.Subfolders
					if len(dirs) == 0 {
						dirs = []string{entry.Folder}
					}
					for _, dir := range dirs {
						a.Folders.AddFolder(filepath.Dir(dir), dir)
					}
					a.Folders.Selected = entry.Folder
					a.Folders.PendingSelect = entry.Folder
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

	case UndoMovePhotos:
		byDir := make(map[string][]string)
		var dirs []string
		for _, m := range entry.Moved {
			if _, ok := byDir[m.FromDir]; !ok {
				dirs = append(dirs, m.FromDir)
			}
			byDir[m.FromDir] = append(byDir[m.FromDir], m.PhotoID)
		}
		a.startFileOp(func(update func(func())) {
			var allMoved []server.MovedPhoto
			var firstErr error
			for _, dir := range dirs {
				res, err := a.Lib.MoveFiles(a.Ctx, byDir[dir], dir)
				if err != nil && firstErr == nil {
					firstErr = err
				}
				allMoved = append(allMoved, res.Moved...)
			}
			update(func() {
				if a.Ctx.Err() != nil || a.SystemPhotos.Active {
					return
				}
				if len(allMoved) > 0 {
					a.applyMovedPhotos(allMoved)
					a.Status = fmt.Sprintf("已撤销移动，还原 %d 张照片", len(allMoved))
				} else if firstErr != nil {
					a.Status = "撤销移动失败：" + firstErr.Error()
				}
			})
		})
	}
}

func isSubpath(base, target string) bool {
	rel, err := filepath.Rel(base, target)
	return err == nil && rel != "." && rel != ".." && !filepath.IsAbs(rel) && len(rel) > 0 && rel[0] != '.'
}

// PasteToFolder pastes clipboard files or PNG image bytes directly into targetDir.
func (a *Browser) PasteToFolder(c *ui.Context, targetDir string) {
	if targetDir == "" || a.Root == "" || a.Lib == nil || a.Task != "" || a.Picking || a.Update == nil {
		return
	}
	data := c.Services().ReadClipboardData(transfer.FileList, transfer.URIList, transfer.PNG)
	if files, err := data.Files(); err == nil && len(files) > 0 {
		a.importFilesToFolder(targetDir, files)
		return
	}
	if pngBytes, err := data.Read(transfer.PNG); err == nil && len(pngBytes) > 0 {
		a.importImageBytesToFolder(targetDir, pngBytes, ".png")
		return
	}
	a.Status = "剪贴板中没有可粘贴的图片"
}

func (a *Browser) importFilesToFolder(target string, paths []string) {
	folderName := filepath.Base(target)
	copiedPaths := slices.Clone(paths)
	a.startFileOp(func(update func(func())) {
		res, err := a.Lib.ImportFiles(a.Ctx, target, copiedPaths)
		update(func() {
			if a.Ctx.Err() != nil || a.SystemPhotos.Active {
				return
			}
			a.applyImportResult(folderName, res, err)
		})
	})
}

func (a *Browser) importImageBytesToFolder(target string, data []byte, ext string) {
	folderName := filepath.Base(target)
	baseName := "粘贴图片_" + time.Now().Format("20060102_150405")
	payload := slices.Clone(data)
	a.startFileOp(func(update func(func())) {
		res, err := a.Lib.ImportImageBytes(a.Ctx, target, payload, baseName, ext)
		update(func() {
			if a.Ctx.Err() != nil || a.SystemPhotos.Active {
				return
			}
			a.applyImportResult(folderName, res, err)
		})
	})
}

// MoveSelectedToFolder moves all selected photos into targetDir inside the library.
func (a *Browser) MoveSelectedToFolder(targetDir string) {
	if a.SystemPhotos.Active || targetDir == "" || a.Lib == nil || a.Update == nil || a.Task != "" || a.Picking {
		return
	}
	chosen := a.selectedIndicesOrdered()
	if len(chosen) == 0 {
		return
	}
	ids := make([]string, 0, len(chosen))
	origDirs := make(map[string]string, len(chosen))
	for _, i := range chosen {
		ids = append(ids, a.Photos[i].ID)
		origDirs[a.Photos[i].ID] = filepath.Dir(a.Photos[i].Path)
	}
	folderName := filepath.Base(targetDir)
	a.startFileOp(func(update func(func())) {
		res, err := a.Lib.MoveFiles(a.Ctx, ids, targetDir)
		update(func() {
			if a.Ctx.Err() != nil || a.SystemPhotos.Active {
				return
			}
			if err != nil {
				a.Status = "移动失败：" + err.Error()
				return
			}
			if len(res.Moved) > 0 {
				a.applyMovedPhotos(res.Moved)
				undoMoved := make([]UndoMovedItem, 0, len(res.Moved))
				for _, m := range res.Moved {
					if from := origDirs[m.OldID]; from != "" {
						undoMoved = append(undoMoved, UndoMovedItem{PhotoID: m.Photo.ID, FromDir: from})
					}
				}
				if len(undoMoved) > 0 {
					a.pushUndo(UndoEntry{Kind: UndoMovePhotos, Moved: undoMoved})
				}
			}
			switch {
			case len(res.Moved) > 0 && len(res.Errors) > 0:
				a.Status = fmt.Sprintf("已移动 %d 张照片到 %s，%d 张失败", len(res.Moved), folderName, len(res.Errors))
			case len(res.Moved) > 0:
				a.Status = fmt.Sprintf("已移动 %d 张照片到 %s（⌘Z 可撤销）", len(res.Moved), folderName)
			case res.Skipped > 0 && len(res.Errors) == 0:
				a.Status = fmt.Sprintf("所选照片已在 %s 中", folderName)
			case len(res.Errors) > 0:
				a.Status = "移动失败：" + res.Errors[0]
			}
		})
	})
}

// CopySelectedToFolder copies all selected photos into targetDir inside the library.
func (a *Browser) CopySelectedToFolder(targetDir string) {
	if a.SystemPhotos.Active || targetDir == "" || a.Lib == nil || a.Update == nil || a.Task != "" || a.Picking {
		return
	}
	chosen := a.selectedIndicesOrdered()
	if len(chosen) == 0 {
		return
	}
	ids := make([]string, 0, len(chosen))
	for _, i := range chosen {
		ids = append(ids, a.Photos[i].ID)
	}
	folderName := filepath.Base(targetDir)
	a.startFileOp(func(update func(func())) {
		res, err := a.Lib.CopyToFolder(a.Ctx, ids, targetDir)
		update(func() {
			if a.Ctx.Err() != nil || a.SystemPhotos.Active {
				return
			}
			if err != nil {
				a.Status = "复制失败：" + err.Error()
				return
			}
			if len(res.Added) > 0 {
				a.AppendScanPhotos(res.Added)
				a.refreshSearchIndex(search.IndexOptions{})
			}
			switch {
			case len(res.Added) > 0 && len(res.Errors) > 0:
				a.Status = fmt.Sprintf("已复制 %d 张照片到 %s，%d 张失败", len(res.Added), folderName, len(res.Errors))
			case len(res.Added) > 0:
				a.Status = fmt.Sprintf("已复制 %d 张照片到 %s", len(res.Added), folderName)
			case len(res.Errors) > 0:
				a.Status = "复制失败：" + res.Errors[0]
			}
		})
	})
}

func (a *Browser) applyMovedPhotos(moved []server.MovedPhoto) {
	if len(moved) == 0 {
		return
	}
	byOld := make(map[string]server.Photo, len(moved))
	for _, m := range moved {
		byOld[m.OldID] = m.Photo
		if bmp := a.Thumbnails.Bitmap(m.OldID); bmp != nil {
			a.Thumbnails.Put(m.Photo.ID, bmp)
		}
	}
	if a.Preview.Open && a.Preview.Photo >= 0 && a.Preview.Photo < len(a.Photos) {
		if _, ok := byOld[a.Photos[a.Preview.Photo].ID]; ok {
			a.ClosePreview()
		}
	}
	a.ResetPreviewCache()

	if a.Folders != nil {
		a.Folders.Counts = make(map[string]int)
	}
	for i, p := range a.Photos {
		if updated, ok := byOld[p.ID]; ok {
			a.Photos[i] = updated
			p = updated
		}
		if a.Folders != nil {
			a.Folders.Counts[filepath.Dir(p.Path)]++
		}
	}
	// Deselect photos that moved out of the current folder view so selection stays consistent.
	if folder := a.ActiveFolder(); folder != "" {
		for idx := range a.Selected {
			if idx >= 0 && idx < len(a.Photos) && filepath.Dir(a.Photos[idx].Path) != folder {
				a.SetSelected(idx, false)
			}
		}
	}
	scrollY := a.Gallery.Scroll.Y
	a.ApplyFilters()
	a.Gallery.Scroll.Y = scrollY
	a.refreshSearchIndex(search.IndexOptions{})
}
