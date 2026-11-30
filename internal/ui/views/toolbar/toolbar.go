package toolbar

import (
	"strings"

	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/ui"
	"lightdesk/internal/ui/icons"
	"lightdesk/internal/ui/state"
	"lightdesk/internal/ui/theme"
)

// View renders the floating top Liquid Glass header, filter bar, selection bar, and warnings.
func View(a *state.Browser, c *ui.Context, t *ui.Theme, p theme.Palette) {
	ui.Column(c).Absolute().Top(0).Left(0).Right(0).
		Padding(12, 20, 0, 20).Gap(8).PassThrough().Children(func() {
		header(a, c, t, p)
		ui.Column(c).FillWidth().Gap(4).Padding(0, 0, 4, 0).PassThrough().Children(func() {
			filterBar(a, c, t, p)
			if a.Search.Mode == state.ContentSearch && a.Root != "" {
				contentIndexBar(a, c, t, p)
			}
			selectionBar(a, c, t, p)
		})
		if len(a.Warnings) > 0 {
			ui.Row(c.Key("warning")).FillWidth().AlignItems(ui.Center).Gap(8).
				Padding(7, 12).Radius(12).
				Material(glass.Glass{Tint: t.Warning.Alpha(0.24)}).
				Border(1, t.Warning.Alpha(0.35)).
				Transition(theme.PillMotion).
				Tooltip(strings.Join(a.Warnings, "\n")).Children(func() {
				ui.Icon(c, icons.Alert).FontSize(13).TextColor(t.Warning)
				ui.Text(c, a.Warnings[0]).Grow(1).MinWidth(0).SingleLine().FontSize(12).TextColor(t.Text)
			})
		}
	})
}
