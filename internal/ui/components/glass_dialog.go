package components

import (
	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/ui"
	"lightdesk/internal/ui/theme"
)

// GlassDialog renders a modal glass panel with the default padding.
func GlassDialog(c *ui.Context, open *bool, width float32, label string, p theme.Palette, onDismiss func(), body func()) {
	GlassDialogPadded(c, open, width, 22, 24, 22, 24, label, p, onDismiss, body)
}

// GlassDialogPadded renders a modal glass panel with custom padding on each side.
func GlassDialogPadded(c *ui.Context, open *bool, width, padTop, padRight, padBottom, padLeft float32, label string, p theme.Palette, onDismiss func(), body func()) {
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
