package results

import (
	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/ui"
	"lightdesk/internal/ui/icons"
	"lightdesk/internal/ui/state"
	"lightdesk/internal/ui/theme"
)

func glassDialog(c *ui.Context, open *bool, width float32, label string, p theme.Palette, onDismiss func(), body func()) {
	if !*open {
		return
	}
	sheetTint := ui.RGBA(255, 255, 255, 0.56)
	if p.Dark {
		sheetTint = ui.RGBA(34, 34, 38, 0.56)
	}
	dlg := ui.DialogBase(c, open, func(back, panel ui.Element) {
		back.Material(glass.Blur{Radius: 16}).Background(p.PreviewScrim)

		entered := ui.Local(panel, "dlg-entered", func() bool { return false })
		pose := ui.Pose{}
		if !*entered {
			pose, *entered = ui.Pose{Scale: 0.96, Fade: 1}, true
			c.Invalidate()
		}
		panel.Width(width).Padding(22, 24).Radius(24).Clip().
			Material(glass.Glass{Tint: sheetTint, Clarity: 0.14}).
			Border(1, p.CardHoverBdr).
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
	ui.Modal(c, &a.ResultsOpen, func() {
		ui.Column(c).Width(490).Gap(14).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(9).Children(func() {
				ui.Box(c).Size(30, 30).Radius(9).Center().Background(t.Accent.Alpha(0.15)).Children(func() {
					ui.Icon(c, icons.Check).FontSize(15).TextColor(t.Accent)
				})
				ui.Text(c, "复制结果").FontSize(19).Bold()
			})
			resultText(a, c, t, p)
			ui.Row(c).Justify(ui.End).Children(func() {
				closeBtn := ui.ButtonBase(c).Padding(7, 18).Radius(999).Cursor(ui.CursorPointer).Label("关闭").
					Material(glass.Glass{Tint: p.GlassAccent, Interactive: true}).
					OnClick(func() { a.ResultsOpen = false })
				closeBtn.Children(func() {
					ui.Text(c, "关闭").FontSize(12.5).FontWeight(600).TextColor(p.GlassText)
				})
			})
		})
	})
}

func resultText(a *state.Browser, c *ui.Context, t *ui.Theme, p theme.Palette) {
	ui.Scroll(c).FillWidth().MaxHeight(180).Shrink(1).Padding(12).Radius(12).
		Background(p.CardBg).Border(1, p.CardBorder).Children(func() {
		ui.Text(c, a.CopyResult).FontSize(13).Selectable()
	})
}
