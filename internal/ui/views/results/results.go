package results

import (
	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/ui"
	"lightdesk/internal/ui/icons"
	"lightdesk/internal/ui/state"
	"lightdesk/internal/ui/theme"
)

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
