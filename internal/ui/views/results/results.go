package results

import (
	"path/filepath"

	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/ui"
	"lightdesk/internal/ui/icons"
	"lightdesk/internal/ui/state"
	"lightdesk/internal/ui/theme"
)

func glassDialog(c *ui.Context, open *bool, width float32, label string, p theme.Palette, onDismiss func(), body func()) {
	glassDialogPadded(c, open, width, 22, 24, 22, 24, label, p, onDismiss, body)
}

func glassDialogPadded(c *ui.Context, open *bool, width, padTop, padRight, padBottom, padLeft float32, label string, p theme.Palette, onDismiss func(), body func()) {
	if !*open {
		return
	}
	sheetTint := ui.RGBA(246, 247, 250, 0.88)
	panelBorder := ui.RGBA(15, 23, 42, 0.18)
	scrim := ui.RGBA(15, 23, 42, 0.34)
	if p.Dark {
		sheetTint = ui.RGBA(26, 26, 30, 0.88)
		panelBorder = ui.RGBA(255, 255, 255, 0.18)
		scrim = p.PreviewScrim
	}
	dlg := ui.DialogBase(c, open, func(back, panel ui.Element) {
		back.Material(glass.Blur{Radius: 16}).Background(scrim)

		entered := ui.Local(panel, "dlg-entered", func() bool { return false })
		pose := ui.Pose{}
		if !*entered {
			pose, *entered = ui.Pose{Scale: 0.96, Fade: 1}, true
			c.Invalidate()
		}
		panel.Width(width).Padding(padTop, padRight, padBottom, padLeft).Radius(24).Clip().
			Material(glass.Glass{Tint: sheetTint, Clarity: 0.04}).
			Border(1, panelBorder).
			Shadow(0, 22, 56, 0, p.PreviewShadow).
			InsetShadow(0, 1, 0, 0, p.CardInsetHi).
			AnimatePose(pose, ui.Snappy).
			Label(label)
		body()
	})
	if dlg.Dismissed() && onDismiss != nil {
		onDismiss()
	}
}

func Dialog(a *state.Browser, c *ui.Context, t *ui.Theme, p theme.Palette) {
	glassDialog(c, &a.ResultsOpen, 490, "复制结果", p, nil, func() {
		ui.Column(c).FillWidth().Gap(14).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(10).Children(func() {
				ui.Box(c).Size(32, 32).Radius(10).Center().
					Material(glass.Glass{Tint: t.Accent.Alpha(0.22)}).
					Children(func() {
						ui.Icon(c, icons.Check).FontSize(15).TextColor(t.Accent)
					})
				ui.Text(c, "复制结果").FontSize(18).Bold()
			})
			resultText(a, c, t, p)
			ui.Row(c).Justify(ui.End).Children(func() {
				closeBtn := ui.ButtonBase(c).Padding(8, 20).Radius(999).Cursor(ui.CursorPointer).Label("关闭").
					Material(glass.Glass{Tint: p.GlassAccent, Interactive: true}).
					Shadow(0, 4, 14, 0, t.Accent.Alpha(0.30)).
					OnClick(func() { a.ResultsOpen = false })
				closeBtn.Children(func() {
					ui.Text(c, "关闭").FontSize(12.5).FontWeight(600).TextColor(p.GlassText)
				})
			})
		})
	})
}

func NewFolderDialog(a *state.Browser, c *ui.Context, t *ui.Theme, p theme.Palette) {
	glassDialog(c, &a.NewFolderOpen, 420, "新建文件夹", p, a.CancelNewFolder, func() {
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

func resultText(a *state.Browser, c *ui.Context, t *ui.Theme, p theme.Palette) {
	ui.Scroll(c).FillWidth().MaxHeight(180).Shrink(1).Padding(12).Radius(14).
		Background(p.PillBg).Border(1, p.CardBorder).Children(func() {
		ui.Text(c, a.CopyResult).FontSize(13).Selectable()
	})
}
