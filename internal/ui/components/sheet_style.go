package components

import (
	"github.com/egoist/mygo/ui"
	"lightdesk/internal/ui/theme"
)

// SheetStyle contains the shared colors for settings sheets and dialogs.
type SheetStyle struct {
	TextPrimary   ui.Color
	TextSecondary ui.Color
	TextMuted     ui.Color
	TextFaint     ui.Color
	Divider       ui.Color
	BorderStrong  ui.Color

	Surface      ui.Color
	SurfaceMuted ui.Color
	SidebarBg    ui.Color
	Canvas       ui.Color
	HoverBg      ui.Color

	Cobalt      ui.Color
	CobaltHover ui.Color
	Emerald     ui.Color
	Violet      ui.Color
	Amber       ui.Color
	Danger      ui.Color
	DangerSoft  ui.Color

	PlateBg    ui.Color
	PlateHover ui.Color
	PlateReady ui.Color
	RingTrack  ui.Color

	ScrollThumb       ui.Color
	ScrollThumbHover  ui.Color
	ScrollThumbActive ui.Color
}

// NewSheetStyle derives the sheet colors from the current theme and palette.
func NewSheetStyle(t *ui.Theme, p theme.Palette) SheetStyle {
	scrollThumb := ui.RGBA(24, 24, 27, 0.22)
	scrollHover := ui.RGBA(24, 24, 27, 0.38)
	scrollActive := ui.RGBA(24, 24, 27, 0.54)
	sidebarBg := ui.RGBA(15, 23, 42, 0.038)
	if p.Dark {
		scrollThumb = ui.RGBA(255, 255, 255, 0.24)
		scrollHover = ui.RGBA(255, 255, 255, 0.40)
		scrollActive = ui.RGBA(255, 255, 255, 0.56)
		sidebarBg = ui.RGBA(0, 0, 0, 0.22)
	}
	return SheetStyle{
		TextPrimary:       t.Text,
		TextSecondary:     p.InkSecondary,
		TextMuted:         t.TextMuted,
		TextFaint:         p.InkFaint,
		Divider:           p.Hairline,
		BorderStrong:      p.HairlineStrong,
		Surface:           t.Surface,
		SurfaceMuted:      p.SurfaceMuted,
		SidebarBg:         sidebarBg,
		Canvas:            p.Canvas,
		HoverBg:           p.SurfaceHover,
		Cobalt:            p.Cobalt,
		CobaltHover:       p.CobaltHover,
		Emerald:           p.Emerald,
		Violet:            p.Violet,
		Amber:             p.Amber,
		Danger:            t.Danger,
		DangerSoft:        p.DangerSoft,
		PlateBg:           p.PlateBg,
		PlateHover:        p.PlateHover,
		PlateReady:        p.PlateReady,
		RingTrack:         p.RingTrack,
		ScrollThumb:       scrollThumb,
		ScrollThumbHover:  scrollHover,
		ScrollThumbActive: scrollActive,
	}
}
