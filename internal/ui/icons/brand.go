package icons

import (
	"time"

	"github.com/egoist/mygo/ui"
	appassets "lightdesk/build"
)

var logoAperture = ui.MustParseSVG([]byte(appassets.ApertureSVG))

// Logo draws the Lightdesk mark in the current app theme.
func Logo(c *ui.Context, size float32) ui.Element {
	bg, fg, edge := ui.Hex("#FFFFFF"), ui.Hex("#1A1A1D"), ui.RGBA(26, 26, 29, 0.15)
	if c.Theme().Dark {
		bg, fg, edge = ui.Hex("#101012"), ui.Hex("#FFFFFF"), ui.RGBA(255, 255, 255, 0.20)
	}
	return ui.Box(c).Size(size, size).Shrink(0).Radius(size*0.23).
		Background(bg).Border(1, edge).PassThrough().AccessHidden(true).
		Draw(func(p *ui.Painter, r ui.Rect) {
			// The artwork includes transparent padding. Match the Icon Composer layer scale.
			p.Icon(logoAperture, ui.Rect{
				X: r.X - r.W*0.125, Y: r.Y - r.H*0.125,
				W: r.W * 1.25, H: r.H * 1.25,
			}, fg)
		})
}

// LoadingLogo pulses during indeterminate work and can announce its status.
func LoadingLogo(c *ui.Context, size float32, label string) ui.Element {
	logo := Logo(c, size)
	if label != "" {
		logo.AccessHidden(false).Role(ui.RoleStatus).Label(label)
	}
	if !c.Preferences().ReduceMotion {
		pulse := logo.Loop("logo-pulse", 1350*time.Millisecond, ui.Bounce(ui.EaseInOut))
		logo.Opacity(0.74 + 0.26*pulse)
	}
	return logo
}
