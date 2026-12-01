package theme

import (
	"github.com/egoist/mygo/ui"
)

// Palette holds design tokens layered on top of ui.Theme for the Optical Light-Table
// (daylight) and Calibrated Darkroom Graphite (dark) visual system.
type Palette struct {
	Dark bool

	Canvas         ui.Color
	SidebarBg      ui.Color
	SidebarBorder  ui.Color
	SidebarCardBg  ui.Color
	SurfaceMuted   ui.Color
	SurfaceHover   ui.Color
	Hairline       ui.Color
	HairlineStrong ui.Color
	InkSecondary   ui.Color
	InkFaint       ui.Color
	Cobalt         ui.Color
	CobaltHover    ui.Color
	CobaltSoft     ui.Color
	CobaltRing     ui.Color
	Emerald        ui.Color
	Violet         ui.Color
	Amber          ui.Color
	AmberSoft      ui.Color
	DangerSoft     ui.Color
	RingTrack      ui.Color
	PlateBg        ui.Color
	PlateHover     ui.Color
	PlateReady     ui.Color
	BrandStart     ui.Color
	BrandEnd       ui.Color

	CardBg          ui.Color
	CardHoverBg     ui.Color
	CardBorder      ui.Color
	CardHoverBdr    ui.Color
	CardShadow      ui.Color
	CardHoverShd    ui.Color
	CardInsetHi     ui.Color
	PhotoBg         ui.Color
	PreviewBg       ui.Color
	PreviewScrim    ui.Color
	PreviewShadow   ui.Color
	PreviewPhotoShd ui.Color
	PillBg          ui.Color
	PillText        ui.Color
	RawBg           ui.Color
	RawText         ui.Color
	JpegBg          ui.Color
	JpegText        ui.Color
	GlassTint       ui.Color
	GlassBorder     ui.Color
	GlassAccent     ui.Color
	GlassText       ui.Color
	SegmentTrackBg  ui.Color
	SegmentPillTint ui.Color
	SegmentPillBdr  ui.Color
	SegmentPillHi   ui.Color
	SegmentPillShd  ui.Color
	ShimmerBase     ui.Color
	ShimmerHi       ui.Color
	ScrollEdgeBg    ui.Color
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
		base.Background = ui.Hex("#141415")
		base.Surface = ui.Hex("#232326")
		base.SurfaceHover = ui.Hex("#2C2C30")
		base.SurfacePressed = ui.Hex("#34343A")
		base.Border = ui.RGBA(255, 255, 255, 0.08)
		base.Text = ui.Hex("#F4F4F5")
		base.TextMuted = ui.Hex("#8E8E93")
		base.Accent = ui.Hex("#2E8BFF")
		base.AccentHover = ui.Hex("#529FFF")
		base.AccentPressed = ui.Hex("#1A75EB")
		base.AccentText = ui.Hex("#FFFFFF")
		base.Danger = ui.Hex("#FF5B52")
		base.Warning = ui.Hex("#F5A623")
		base.Success = ui.Hex("#2DD4A8")
		base.Selection = ui.RGBA(46, 139, 255, 0.30)
		base.Focus = ui.RGBA(82, 159, 255, 0.65)
		base.Scrollbar = ui.RGBA(255, 255, 255, 0.22)
		base.Inverse = ui.Hex("#2C2C30")
		base.InverseText = ui.Hex("#F4F4F5")

		p = Palette{
			Dark:            true,
			Canvas:          ui.Hex("#141415"),
			SidebarBg:       ui.Hex("#1B1B1D"),
			SidebarBorder:   ui.RGBA(255, 255, 255, 0.075),
			SidebarCardBg:   ui.Hex("#232326"),
			SurfaceMuted:    ui.Hex("#1E1E21"),
			SurfaceHover:    ui.RGBA(255, 255, 255, 0.055),
			Hairline:        ui.RGBA(255, 255, 255, 0.075),
			HairlineStrong:  ui.RGBA(255, 255, 255, 0.16),
			InkSecondary:    ui.Hex("#C4C4CA"),
			InkFaint:        ui.Hex("#636366"),
			Cobalt:          ui.Hex("#2E8BFF"),
			CobaltHover:     ui.Hex("#529FFF"),
			CobaltSoft:      ui.RGBA(46, 139, 255, 0.17),
			CobaltRing:      ui.RGBA(46, 139, 255, 0.36),
			Emerald:         ui.Hex("#2DD4A8"),
			Violet:          ui.Hex("#A78BFA"),
			Amber:           ui.Hex("#F5A623"),
			AmberSoft:       ui.RGBA(245, 166, 35, 0.16),
			DangerSoft:      ui.RGBA(255, 91, 82, 0.16),
			RingTrack:       ui.RGBA(255, 255, 255, 0.12),
			PlateBg:         ui.RGBA(255, 255, 255, 0.025),
			PlateHover:      ui.RGBA(46, 139, 255, 0.07),
			PlateReady:      ui.RGBA(255, 255, 255, 0.045),
			BrandStart:      ui.Hex("#3A3A40"),
			BrandEnd:        ui.Hex("#242428"),
			CardBg:          ui.Hex("#1E1E21"),
			CardHoverBg:     ui.Hex("#252529"),
			CardBorder:      ui.RGBA(255, 255, 255, 0.075),
			CardHoverBdr:    ui.RGBA(255, 255, 255, 0.16),
			CardShadow:      ui.RGBA(0, 0, 0, 0.28),
			CardHoverShd:    ui.RGBA(0, 0, 0, 0.44),
			CardInsetHi:     ui.RGBA(255, 255, 255, 0.06),
			PhotoBg:         ui.Hex("#000000"),
			PreviewBg:       ui.Hex("#141416"),
			PreviewScrim:    ui.RGBA(0, 0, 0, 0.58),
			PreviewShadow:   ui.RGBA(0, 0, 0, 0.56),
			PreviewPhotoShd: ui.RGBA(0, 0, 0, 0.48),
			PillBg:          ui.RGBA(255, 255, 255, 0.075),
			PillText:        ui.Hex("#C4C4CA"),
			RawBg:           ui.RGBA(245, 166, 35, 0.18),
			RawText:         ui.Hex("#F5A623"),
			JpegBg:          ui.RGBA(46, 139, 255, 0.18),
			JpegText:        ui.Hex("#78B7FF"),
			GlassTint:       ui.RGBA(34, 34, 38, 0.56),
			GlassBorder:     ui.RGBA(255, 255, 255, 0.13),
			GlassAccent:     ui.RGBA(46, 139, 255, 0.84),
			GlassText:       ui.Hex("#FFFFFF"),
			SegmentTrackBg:  ui.RGBA(0, 0, 0, 0.28),
			SegmentPillTint: ui.RGBA(255, 255, 255, 0.26),
			SegmentPillBdr:  ui.RGBA(255, 255, 255, 0.28),
			SegmentPillHi:   ui.RGBA(255, 255, 255, 0.36),
			SegmentPillShd:  ui.RGBA(0, 0, 0, 0.42),
			ShimmerBase:     ui.Hex("#1C1C1F"),
			ShimmerHi:       ui.Hex("#2C2C30"),
			ScrollEdgeBg:    ui.Hex("#141415"),
		}
	} else {
		base = ui.LightTheme()
		base.Background = ui.Hex("#F5F5F4")
		base.Surface = ui.Hex("#FFFFFF")
		base.SurfaceHover = ui.Hex("#F0F0EE")
		base.SurfacePressed = ui.Hex("#E7E7E4")
		base.Border = ui.RGBA(24, 24, 27, 0.085)
		base.Text = ui.Hex("#18181B")
		base.TextMuted = ui.Hex("#71717A")
		base.Accent = ui.Hex("#0066E6")
		base.AccentHover = ui.Hex("#0055C4")
		base.AccentPressed = ui.Hex("#0047A8")
		base.AccentText = ui.Hex("#FFFFFF")
		base.Danger = ui.Hex("#DC2626")
		base.Warning = ui.Hex("#C26B0E")
		base.Success = ui.Hex("#0F9D78")
		base.Selection = ui.RGBA(0, 102, 230, 0.18)
		base.Focus = ui.RGBA(0, 102, 230, 0.50)
		base.Scrollbar = ui.RGBA(24, 24, 27, 0.22)
		base.Inverse = ui.Hex("#18181B")
		base.InverseText = ui.Hex("#FFFFFF")

		p = Palette{
			Dark:            false,
			Canvas:          ui.Hex("#F5F5F4"),
			SidebarBg:       ui.Hex("#ECECEB"),
			SidebarBorder:   ui.RGBA(24, 24, 27, 0.08),
			SidebarCardBg:   ui.Hex("#FFFFFF"),
			SurfaceMuted:    ui.Hex("#F0F0EE"),
			SurfaceHover:    ui.RGBA(24, 24, 27, 0.045),
			Hairline:        ui.RGBA(24, 24, 27, 0.08),
			HairlineStrong:  ui.RGBA(24, 24, 27, 0.16),
			InkSecondary:    ui.Hex("#52525B"),
			InkFaint:        ui.Hex("#A1A1AA"),
			Cobalt:          ui.Hex("#0066E6"),
			CobaltHover:     ui.Hex("#0055C4"),
			CobaltSoft:      ui.RGBA(0, 102, 230, 0.10),
			CobaltRing:      ui.RGBA(0, 102, 230, 0.28),
			Emerald:         ui.Hex("#0F9D78"),
			Violet:          ui.Hex("#7C3AED"),
			Amber:           ui.Hex("#C26B0E"),
			AmberSoft:       ui.RGBA(194, 107, 14, 0.12),
			DangerSoft:      ui.RGBA(220, 38, 38, 0.10),
			RingTrack:       ui.RGBA(24, 24, 27, 0.10),
			PlateBg:         ui.RGBA(24, 24, 27, 0.02),
			PlateHover:      ui.RGBA(0, 102, 230, 0.04),
			PlateReady:      ui.Hex("#FFFFFF"),
			BrandStart:      ui.Hex("#27272A"),
			BrandEnd:        ui.Hex("#18181B"),
			CardBg:          ui.Hex("#FFFFFF"),
			CardHoverBg:     ui.Hex("#FFFFFF"),
			CardBorder:      ui.RGBA(24, 24, 27, 0.075),
			CardHoverBdr:    ui.RGBA(24, 24, 27, 0.15),
			CardShadow:      ui.RGBA(24, 24, 27, 0.045),
			CardHoverShd:    ui.RGBA(24, 24, 27, 0.10),
			CardInsetHi:     ui.RGBA(255, 255, 255, 0.90),
			PhotoBg:         ui.Hex("#FFFFFF"),
			PreviewBg:       ui.Hex("#F2F2F5"),
			PreviewScrim:    ui.RGBA(24, 24, 27, 0.30),
			PreviewShadow:   ui.RGBA(24, 24, 27, 0.18),
			PreviewPhotoShd: ui.RGBA(24, 24, 27, 0.14),
			PillBg:          ui.RGBA(24, 24, 27, 0.05),
			PillText:        ui.Hex("#52525B"),
			RawBg:           ui.RGBA(194, 107, 14, 0.12),
			RawText:         ui.Hex("#C26B0E"),
			JpegBg:          ui.RGBA(0, 102, 230, 0.10),
			JpegText:        ui.Hex("#0066E6"),
			GlassTint:       ui.RGBA(255, 255, 255, 0.62),
			GlassBorder:     ui.RGBA(24, 24, 27, 0.08),
			GlassAccent:     ui.RGBA(0, 102, 230, 0.90),
			GlassText:       ui.Hex("#FFFFFF"),
			SegmentTrackBg:  ui.RGBA(24, 24, 27, 0.06),
			SegmentPillTint: ui.RGBA(255, 255, 255, 0.88),
			SegmentPillBdr:  ui.RGBA(24, 24, 27, 0.08),
			SegmentPillHi:   ui.RGBA(255, 255, 255, 0.96),
			SegmentPillShd:  ui.RGBA(24, 24, 27, 0.12),
			ShimmerBase:     ui.Hex("#ECECE9"),
			ShimmerHi:       ui.Hex("#FAF9F7"),
			ScrollEdgeBg:    ui.Hex("#F5F5F4"),
		}
	}

	base.Radius = 9
	base.Spacing = 4
	base.ScrollbarWidth = 5
	t := base.WithPreferences(prefs)
	// Align glass accent with desktop accent when the user configured a custom macOS accent color.
	if prefs.Accent.A > 0 {
		p.Cobalt = t.Accent
		p.CobaltHover = t.AccentHover
		if dark {
			p.CobaltSoft = t.Accent.Alpha(0.18)
			p.CobaltRing = t.Accent.Alpha(0.36)
			p.GlassAccent = t.Accent.Alpha(0.84)
		} else {
			p.CobaltSoft = t.Accent.Alpha(0.10)
			p.CobaltRing = t.Accent.Alpha(0.28)
			p.GlassAccent = t.Accent.Alpha(0.90)
		}
	}
	c.SetTheme(t)
	return t, p
}
