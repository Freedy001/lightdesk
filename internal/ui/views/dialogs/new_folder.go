package dialogs

import (
	"path/filepath"

	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/ui"
	"lightdesk/internal/ui/components"
	"lightdesk/internal/ui/icons"
	"lightdesk/internal/ui/state"
	"lightdesk/internal/ui/theme"
)

func NewFolderDialog(a *state.Browser, c *ui.Context, t *ui.Theme, p theme.Palette) {
	components.GlassDialog(c, &a.NewFolderOpen, 420, "新建文件夹", p, a.CancelNewFolder, func() {
		parentName := filepath.Base(a.NewFolderParent)
		if parentName == "" || parentName == "." {
			parentName = filepath.Base(a.Root)
		}
		ui.Column(c).FillWidth().Gap(14).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(11).Children(func() {
				ui.Box(c).Size(36, 36).Radius(11).Center().
					Material(glass.Glass{Tint: t.Accent.Alpha(0.22)}).
					Children(func() {
						ui.Icon(c, icons.Folder).FontSize(17).TextColor(t.Accent)
					})
				ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
					ui.Text(c, "新建文件夹").FontSize(17).Bold().SingleLine()
					ui.Text(c, "位于「"+parentName+"」中").FontSize(11.5).TextColor(t.TextMuted).SingleLine().TruncateMiddle()
				})
			})

			ui.Column(c).FillWidth().Gap(6).Children(func() {
				ui.TextInput(c, &a.NewFolderName).FillWidth().Padding(9, 12).Radius(12).
					Placeholder("输入文件夹名称…").Label("文件夹名称").AutoFocus().
					OnChange(func() { a.NewFolderErr = "" }).
					OnSubmit(a.ConfirmNewFolder)
				if a.NewFolderErr != "" {
					ui.Text(c, a.NewFolderErr).FontSize(11.5).TextColor(t.Danger)
				}
			})

			ui.Row(c).Justify(ui.End).Gap(8).Children(func() {
				cancelBtn := ui.ButtonBase(c).Padding(8, 18).Radius(999).Cursor(ui.CursorPointer).Label("取消").
					Material(glass.Glass{Tint: p.GlassTint, Interactive: true}).
					OnClick(a.CancelNewFolder)
				cancelBtn.Children(func() {
					ui.Text(c, "取消").FontSize(12.5).FontWeight(500).TextColor(t.Text)
				})

				okBtn := ui.ButtonBase(c).Padding(8, 20).Radius(999).Cursor(ui.CursorPointer).Label("确认创建").
					Material(glass.Glass{Tint: p.GlassAccent, Interactive: true}).
					Shadow(0, 6, 18, 0, t.Accent.Alpha(0.32)).
					OnClick(a.ConfirmNewFolder)
				okBtn.Children(func() {
					ui.Text(c, "创建").FontSize(12.5).FontWeight(600).TextColor(p.GlassText)
				})
			})
		})
	})
}
