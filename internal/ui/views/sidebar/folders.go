package sidebar

import (
	"fmt"
	"path/filepath"

	"github.com/egoist/mygo/ui"
	"lightdesk/internal/ui/icons"
	"lightdesk/internal/ui/state"
	"lightdesk/internal/ui/theme"
)

func folderTree(a *state.Browser, c *ui.Context, t *ui.Theme, p theme.Palette) {
	if a.Root == "" {
		ui.Box(c).Grow(1)
		return
	}
	f := a.Folders
	f.ResetRowRects()
	renameSelected := func() {
		if f.Selected != "" && !a.FolderRenameField.FocusWithin(c) {
			f.Outline.List.ScrollIntoView(f.Row)
			a.RequestRenameFolder(f.Selected)
		}
	}
	outline := ui.Outline(c.Key("folders"), &f.Outline, []string{a.Root}, func(path string) []string {
		return f.Children[path]
	}, func(path string) {
		isDrop := f.DropTarget == path
		row := ui.Row(c).Grow(1).MinWidth(0).Gap(6).Padding(2, 4).Radius(8).
			AlignItems(ui.Center).Tooltip(path)
		if isDrop {
			row.Background(t.Accent.Alpha(0.22)).Border(1.5, t.Accent)
		}
		row.DrawOver(func(_ *ui.Painter, r ui.Rect) {
			f.RecordRowRect(path, r)
		})
		row.ContextMenu(func(m *ui.Menu) {
			busy := a.Task != "" || a.Picking
			if m.Item("新建子文件夹…").Disabled(busy).Chosen() {
				a.RequestNewFolder(path)
			}
			if m.Item("重命名").Disabled(!a.CanRenameFolder(path)).Chosen() {
				a.RequestRenameFolder(path)
			}
			if m.Item("粘贴到此文件夹").Shortcut(ui.Cmd, ui.KeyV).Disabled(busy).Chosen() {
				a.PasteToFolder(c, path)
			}
			if n := len(a.Selected); n > 0 {
				m.Separator()
				if m.Item(fmt.Sprintf("移动所选 %d 张到此文件夹", n)).Disabled(busy).Chosen() {
					a.MoveSelectedToFolder(path)
				}
				if m.Item(fmt.Sprintf("复制所选 %d 张到此文件夹", n)).Disabled(busy).Chosen() {
					a.CopySelectedToFolder(path)
				}
			}
			if path != a.Root {
				m.Separator()
				if m.Item("删除文件夹").Danger().Disabled(busy).Chosen() {
					a.DeleteFolder(path)
				}
			}
		})
		row.Children(func() {
			iconCol := t.TextMuted
			if isDrop {
				iconCol = t.Accent
			}
			ui.Icon(c, icons.Folder).FontSize(13).TextColor(iconCol)
			if edit := f.Rename; edit != nil && edit.Path == path {
				folderRenameInput(a, c, t, edit)
				return
			}
			ui.Text(c, filepath.Base(path)).Grow(1).MinWidth(0).
				FontSize(12.5).SingleLine().TruncateMiddle()
			ui.Box(c).Padding(1.5, 6).Radius(999).Background(p.PillBg).Children(func() {
				ui.Text(c, fmt.Sprint(f.Counts[path])).FontSize(10.5).SingleLine()
			})
		})
	}).Grow(1).MinHeight(0).FillWidth().Label("文件夹列表").OnChange(func() {
		path := ""
		if f.Row >= 0 && f.Row < f.Outline.Rows() {
			path = f.Outline.Item(f.Row)
		}
		if f.Selected != path {
			f.Selected = path
			a.ApplyFilters()
		}
	}).OnShortcut(0, ui.KeyF2, renameSelected).OnSubmit(renameSelected)
	outline.ContextMenu(func(m *ui.Menu) {
		parent := a.ActiveFolder()
		if parent == "" {
			parent = a.Root
		}
		if m.Item("新建文件夹…").Disabled(a.Task != "" || a.Picking).Chosen() {
			a.RequestNewFolder(parent)
		}
	})

	// Sync the outline row highlight once after programmatically creating/selecting a folder.
	if f.PendingSelect != "" {
		for idx := range f.Outline.Rows() {
			if f.Outline.Item(idx) == f.PendingSelect {
				f.Outline.List.Choose(idx)
				f.PendingSelect = ""
				break
			}
		}
	}
	if edit := f.Rename; edit != nil && edit.Error != "" {
		ui.Text(c, edit.Error).FillWidth().Padding(3, 4).FontSize(11).TextColor(t.Danger)
	}
}

func folderRenameInput(a *state.Browser, c *ui.Context, t *ui.Theme, edit *state.FolderRenameEdit) {
	border := t.Accent
	if edit.Error != "" {
		border = t.Danger
	}
	input := ui.TextInputBase(c.Key("folder-name"), &edit.Name).Bind(&a.FolderRenameField).
		Grow(1).MinWidth(0).Padding(1, 4).Radius(4).FontSize(12.5).
		Background(t.Background).Border(1, border).TextColor(t.Text).
		Label("文件夹名称").Description("按回车保存，按 Esc 取消").ReadOnly(edit.Saving).
		OnChange(func() { edit.Error = "" }).OnSubmit(a.ConfirmFolderRename).
		OnShortcut(0, ui.KeyEscape, func() {
			if !edit.Saving {
				a.CancelFolderRename()
				a.Folders.Outline.List.Focus(c)
			}
		})
	if input.FocusLeft() && !edit.Saving {
		a.CancelFolderRename()
	}
}
