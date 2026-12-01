package toolbar

import (
	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/ui"
	"lightdesk/internal/ui/icons"
	"lightdesk/internal/ui/state"
	"lightdesk/internal/ui/theme"
)

// View renders the unified single-row floating Liquid Glass command bar and optional warnings.
func View(a *state.Browser, c *ui.Context, t *ui.Theme, p theme.Palette) {
	winW, _ := c.Size()
	compact := winW > 0 && winW < 1040
	sidePad := float32(20)
	if compact {
		sidePad = 12
	}
	ui.Column(c).Absolute().Top(0).Left(0).Right(0).
		MinHeight(state.TopBarHeight).Padding(12, sidePad, 0, sidePad).Gap(8).DragWindow().Children(func() {
		commandRow(a, c, t, p, compact)
		if len(a.Warnings) > 0 {
			ui.Row(c.Key("warning")).FillWidth().AlignItems(ui.Center).Gap(8).
				Padding(6, 12).Radius(12).
				Material(glass.Glass{Tint: t.Warning.Alpha(0.22)}).
				Border(1, t.Warning.Alpha(0.35)).
				Transition(theme.PillMotion).
				Tooltip(a.Warnings[0]).Children(func() {
				ui.Icon(c, icons.Alert).FontSize(13).TextColor(t.Warning)
				ui.Text(c, a.Warnings[0]).Grow(1).MinWidth(0).SingleLine().FontSize(12).TextColor(t.Text)
			})
		}
	})
}

func commandRow(a *state.Browser, c *ui.Context, t *ui.Theme, p theme.Palette, compact bool) {
	gap := float32(10)
	if compact {
		gap = 6
	}
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(gap).Children(func() {
		stageTitle(a, c, t, p, compact)
		unifiedGlassBar(a, c, t, p, compact)
		rightUtilityCluster(a, c, t, p, compact)
	})
}
