package theme

import (
	"github.com/egoist/mygo/ui"
)

// Palette holds design tokens layered on top of ui.Theme for Liquid Glass chrome,
// elevated photo cards, format pills, and subtle prism accents in both appearances.
type Palette struct {
	Dark bool

	Canvas         ui.Color
	SidebarBg      ui.Color
	SidebarBorder  ui.Color
	SidebarCardBg  ui.Color
	SidebarCardBdr ui.Color
	SidebarBtnBg   ui.Color
	SidebarBtnHov  ui.Color
	CardBg         ui.Color
	CardHoverBg    ui.Color
	CardSelected   ui.Color
	CardBorder     ui.Color
	CardHoverBdr   ui.Color
	CardShadow     ui.Color
	CardHoverShd   ui.Color
	CardInsetHi    ui.Color
	PhotoBg         ui.Color
	PreviewBg       ui.Color
	PreviewChrome   ui.Color
	PreviewScrim    ui.Color
	PreviewShadow   ui.Color
	PreviewPhotoShd ui.Color
	PillBg          ui.Color
	PillText       ui.Color
	RawBg          ui.Color
	RawText        ui.Color
	JpegBg         ui.Color
	JpegText       ui.Color
	GlassTint      ui.Color
	GlassAccent    ui.Color
	GlassText      ui.Color
	Scrim          ui.Color
	ShimmerBase    ui.Color
	ShimmerHi      ui.Color
	ScrollEdgeBg   ui.Color
}

var PrismStops = []ui.GradientStop{
	{Color: ui.Hex("#FF385C"), At: 0.00},
	{Color: ui.Hex("#FF7A26"), At: 0.18},
	{Color: ui.Hex("#FFCA18"), At: 0.36},
	{Color: ui.Hex("#20C95A"), At: 0.54},
	{Color: ui.Hex("#06B6D4"), At: 0.72},
	{Color: ui.Hex("#3B82F6"), At: 0.86},
	{Color: ui.Hex("#8B5CF6"), At: 1.00},
}

// Apply installs the app theme for mode and returns it with the matching Palette.
func Apply(c *ui.Context, mode Mode) (*ui.Theme, Palette) {
	dark := mode.Dark(c.Theme().Dark)
	prefs := c.Preferences()

	var base *ui.Theme
	var p Palette
	if dark {
		base = ui.DarkTheme()
		base.Background = ui.Hex("#1A1A1C")
		base.Surface = ui.Hex("#242426")
		base.SurfaceHover = ui.Hex("#2E2E31")
		base.SurfacePressed = ui.Hex("#38383C")
		base.Border = ui.RGBA(255, 255, 255, 0.10)
		base.Text = ui.Hex("#F5F5F7")
		base.TextMuted = ui.Hex("#98989D")
		base.Accent = ui.Hex("#0A84FF")
		base.AccentHover = ui.Hex("#409CFF")
		base.AccentPressed = ui.Hex("#006BE0")
		base.AccentText = ui.Hex("#FFFFFF")
		base.Danger = ui.Hex("#FF453A")
		base.Warning = ui.Hex("#FF9F0A")
		base.Success = ui.Hex("#30D158")
		base.Selection = ui.RGBA(10, 132, 255, 0.34)
		base.Focus = ui.RGBA(64, 156, 255, 0.65)
		base.Scrollbar = ui.RGBA(255, 255, 255, 0.24)
		base.Inverse = ui.Hex("#2C2C2E")
		base.InverseText = ui.Hex("#F5F5F7")

		p = Palette{
			Dark:           true,
			Canvas:         ui.Hex("#1A1A1C"),
			SidebarBg:      ui.Hex("#222224"),
			SidebarBorder:  ui.RGBA(255, 255, 255, 0.08),
			SidebarCardBg:  ui.RGBA(255, 255, 255, 0.06),
			SidebarCardBdr: ui.RGBA(255, 255, 255, 0.11),
			SidebarBtnBg:   ui.RGBA(255, 255, 255, 0.08),
			SidebarBtnHov:  ui.RGBA(255, 255, 255, 0.15),
			CardBg:         ui.Hex("#232326"),
			CardHoverBg:    ui.Hex("#2B2B2F"),
			CardSelected:   ui.RGBA(10, 132, 255, 0.18),
			CardBorder:     ui.RGBA(255, 255, 255, 0.08),
			CardHoverBdr:   ui.RGBA(255, 255, 255, 0.18),
			CardShadow:     ui.RGBA(0, 0, 0, 0.28),
			CardHoverShd:   ui.RGBA(0, 0, 0, 0.46),
			CardInsetHi:    ui.RGBA(255, 255, 255, 0.06),
			PhotoBg:         ui.Hex("#000000"),
			PreviewBg:       ui.Hex("#141416"),
			PreviewChrome:   ui.Hex("#1F1F22"),
			PreviewScrim:    ui.RGBA(0, 0, 0, 0.62),
			PreviewShadow:   ui.RGBA(0, 0, 0, 0.60),
			PreviewPhotoShd: ui.RGBA(0, 0, 0, 0.48),
			PillBg:          ui.RGBA(255, 255, 255, 0.08),
			PillText:       ui.Hex("#C7C7CC"),
			RawBg:          ui.RGBA(255, 159, 10, 0.22),
			RawText:        ui.Hex("#FFB340"),
			JpegBg:         ui.RGBA(10, 132, 255, 0.22),
			JpegText:       ui.Hex("#64B5FF"),
			GlassTint:      ui.RGBA(38, 38, 40, 0.32),
			GlassAccent:    ui.RGBA(10, 132, 255, 0.68),
			GlassText:      ui.Hex("#FFFFFF"),
			Scrim:          ui.RGBA(0, 0, 0, 0.72),
			ShimmerBase:    ui.Hex("#1C1C1F"),
			ShimmerHi:      ui.Hex("#303034"),
			ScrollEdgeBg:   ui.Hex("#1A1A1C"),
		}
	} else {
		base = ui.LightTheme()
		base.Background = ui.Hex("#F7F7F8")
		base.Surface = ui.Hex("#FFFFFF")
		base.SurfaceHover = ui.Hex("#F1F1F4")
		base.SurfacePressed = ui.Hex("#E5E5EA")
		base.Border = ui.RGBA(0, 0, 0, 0.09)
		base.Text = ui.Hex("#1D1D1F")
		base.TextMuted = ui.Hex("#6E6E73")
		base.Accent = ui.Hex("#007AFF")
		base.AccentHover = ui.Hex("#0066D6")
		base.AccentPressed = ui.Hex("#0055B3")
		base.AccentText = ui.Hex("#FFFFFF")
		base.Danger = ui.Hex("#FF3B30")
		base.Warning = ui.Hex("#FF9500")
		base.Success = ui.Hex("#34C759")
		base.Selection = ui.RGBA(0, 122, 255, 0.20)
		base.Focus = ui.RGBA(0, 122, 255, 0.55)
		base.Scrollbar = ui.RGBA(0, 0, 0, 0.24)
		base.Inverse = ui.Hex("#2C2C2E")
		base.InverseText = ui.Hex("#F5F5F7")

		p = Palette{
			Dark:           false,
			Canvas:         ui.Hex("#F7F7F8"),
			SidebarBg:      ui.Hex("#EFEFF1"),
			SidebarBorder:  ui.RGBA(0, 0, 0, 0.08),
			SidebarCardBg:  ui.RGBA(255, 255, 255, 0.62),
			SidebarCardBdr: ui.RGBA(0, 0, 0, 0.08),
			SidebarBtnBg:   ui.RGBA(255, 255, 255, 0.80),
			SidebarBtnHov:  ui.RGBA(255, 255, 255, 0.98),
			CardBg:         ui.Hex("#FFFFFF"),
			CardHoverBg:    ui.Hex("#FFFFFF"),
			CardSelected:   ui.RGBA(0, 122, 255, 0.09),
			CardBorder:     ui.RGBA(0, 0, 0, 0.07),
			CardHoverBdr:   ui.RGBA(0, 0, 0, 0.15),
			CardShadow:     ui.RGBA(0, 0, 0, 0.05),
			CardHoverShd:   ui.RGBA(0, 0, 0, 0.12),
			CardInsetHi:    ui.RGBA(255, 255, 255, 0.85),
			PhotoBg:         ui.Hex("#FFFFFF"),
			PreviewBg:       ui.Hex("#F2F2F5"),
			PreviewChrome:   ui.Hex("#FBFBFD"),
			PreviewScrim:    ui.RGBA(20, 22, 28, 0.28),
			PreviewShadow:   ui.RGBA(0, 0, 0, 0.20),
			PreviewPhotoShd: ui.RGBA(0, 0, 0, 0.14),
			PillBg:          ui.RGBA(0, 0, 0, 0.055),
			PillText:       ui.Hex("#525257"),
			RawBg:          ui.RGBA(245, 158, 11, 0.16),
			RawText:        ui.Hex("#B45309"),
			JpegBg:         ui.RGBA(0, 122, 255, 0.12),
			JpegText:       ui.Hex("#0369A1"),
			GlassTint:      ui.RGBA(255, 255, 255, 0.26),
			GlassAccent:    ui.RGBA(0, 122, 255, 0.78),
			GlassText:      ui.Hex("#FFFFFF"),
			Scrim:          ui.RGBA(0, 0, 0, 0.56),
			ShimmerBase:    ui.Hex("#EFEFF2"),
			ShimmerHi:      ui.Hex("#FFFFFF"),
			ScrollEdgeBg:   ui.Hex("#F7F7F8"),
		}
	}

	base.Radius = 9
	base.Spacing = 4
	base.ScrollbarWidth = 6
	t := base.WithPreferences(prefs)
	// Align glass accent with desktop accent when the user configured a custom macOS accent color.
	if prefs.Accent.A > 0 {
		if dark {
			p.GlassAccent = t.Accent.Alpha(0.72)
			p.CardSelected = t.Accent.Alpha(0.18)
		} else {
			p.GlassAccent = t.Accent.Alpha(0.82)
			p.CardSelected = t.Accent.Alpha(0.10)
		}
	}
	c.SetTheme(t)
	return t, p
}
