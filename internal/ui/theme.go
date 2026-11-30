package ui

import (
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

type themeMode uint8

const (
	themeSystem themeMode = iota
	themeLight
	themeDark
)

// palette holds design tokens layered on top of ui.Theme for Liquid Glass chrome,
// elevated photo cards, format pills, and subtle prism accents in both appearances.
type palette struct {
	dark bool

	canvas         ui.Color
	sidebarBg      ui.Color
	sidebarBorder  ui.Color
	sidebarCardBg  ui.Color
	sidebarCardBdr ui.Color
	sidebarBtnBg   ui.Color
	sidebarBtnHov  ui.Color
	cardBg         ui.Color
	cardHoverBg   ui.Color
	cardSelected  ui.Color
	cardBorder    ui.Color
	cardHoverBdr  ui.Color
	cardShadow    ui.Color
	cardHoverShd  ui.Color
	cardInsetHi   ui.Color
	thumbBg       ui.Color
	pillBg        ui.Color
	pillText      ui.Color
	rawBg         ui.Color
	rawText       ui.Color
	jpegBg        ui.Color
	jpegText      ui.Color
	glassTint     ui.Color
	glassAccent   ui.Color
	glassText     ui.Color
	scrim         ui.Color
	shimmerBase   ui.Color
	shimmerHi     ui.Color
	scrollEdgeBg  ui.Color
}

var prismStops = []ui.GradientStop{
	{Color: ui.Hex("#FF385C"), At: 0.00},
	{Color: ui.Hex("#FF7A26"), At: 0.18},
	{Color: ui.Hex("#FFCA18"), At: 0.36},
	{Color: ui.Hex("#20C95A"), At: 0.54},
	{Color: ui.Hex("#06B6D4"), At: 0.72},
	{Color: ui.Hex("#3B82F6"), At: 0.86},
	{Color: ui.Hex("#8B5CF6"), At: 1.00},
}

func (a *browser) effectiveDark(systemDark bool) bool {
	switch a.theme {
	case themeLight:
		return false
	case themeDark:
		return true
	default:
		return systemDark
	}
}

func (a *browser) setThemeMode(mode themeMode) {
	a.theme = mode
	if a.window == nil {
		return
	}
	switch mode {
	case themeLight:
		mygo.Theme.SetSource(mygo.ThemeLight)
	case themeDark:
		mygo.Theme.SetSource(mygo.ThemeDark)
	default:
		mygo.Theme.SetSource(mygo.ThemeSystem)
	}
}

func (a *browser) toggleTheme(currentDark bool) {
	if currentDark {
		a.setThemeMode(themeLight)
	} else {
		a.setThemeMode(themeDark)
	}
}

func (a *browser) applyTheme(c *ui.Context) (*ui.Theme, palette) {
	dark := a.effectiveDark(c.Theme().Dark)
	prefs := c.Preferences()

	var base *ui.Theme
	var p palette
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

		p = palette{
			dark:           true,
			canvas:         ui.Hex("#1A1A1C"),
			sidebarBg:      ui.Hex("#222224"),
			sidebarBorder:  ui.RGBA(255, 255, 255, 0.08),
			sidebarCardBg:  ui.RGBA(255, 255, 255, 0.06),
			sidebarCardBdr: ui.RGBA(255, 255, 255, 0.11),
			sidebarBtnBg:   ui.RGBA(255, 255, 255, 0.08),
			sidebarBtnHov:  ui.RGBA(255, 255, 255, 0.15),
			cardBg:         ui.Hex("#232326"),
			cardHoverBg:    ui.Hex("#2B2B2F"),
			cardSelected:   ui.RGBA(10, 132, 255, 0.18),
			cardBorder:     ui.RGBA(255, 255, 255, 0.08),
			cardHoverBdr:   ui.RGBA(255, 255, 255, 0.18),
			cardShadow:     ui.RGBA(0, 0, 0, 0.28),
			cardHoverShd:   ui.RGBA(0, 0, 0, 0.46),
			cardInsetHi:    ui.RGBA(255, 255, 255, 0.06),
			thumbBg:        ui.Hex("#121214"),
			pillBg:         ui.RGBA(255, 255, 255, 0.08),
			pillText:       ui.Hex("#C7C7CC"),
			rawBg:          ui.RGBA(255, 159, 10, 0.22),
			rawText:        ui.Hex("#FFB340"),
			jpegBg:         ui.RGBA(10, 132, 255, 0.22),
			jpegText:       ui.Hex("#64B5FF"),
			glassTint:      ui.RGBA(38, 38, 40, 0.32),
			glassAccent:    ui.RGBA(10, 132, 255, 0.68),
			glassText:      ui.Hex("#FFFFFF"),
			scrim:          ui.RGBA(0, 0, 0, 0.72),
			shimmerBase:    ui.Hex("#1C1C1F"),
			shimmerHi:      ui.Hex("#303034"),
			scrollEdgeBg:   ui.Hex("#1A1A1C"),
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

		p = palette{
			dark:           false,
			canvas:         ui.Hex("#F7F7F8"),
			sidebarBg:      ui.Hex("#EFEFF1"),
			sidebarBorder:  ui.RGBA(0, 0, 0, 0.08),
			sidebarCardBg:  ui.RGBA(255, 255, 255, 0.62),
			sidebarCardBdr: ui.RGBA(0, 0, 0, 0.08),
			sidebarBtnBg:   ui.RGBA(255, 255, 255, 0.80),
			sidebarBtnHov:  ui.RGBA(255, 255, 255, 0.98),
			cardBg:         ui.Hex("#FFFFFF"),
			cardHoverBg:    ui.Hex("#FFFFFF"),
			cardSelected:   ui.RGBA(0, 122, 255, 0.09),
			cardBorder:     ui.RGBA(0, 0, 0, 0.07),
			cardHoverBdr:   ui.RGBA(0, 0, 0, 0.15),
			cardShadow:     ui.RGBA(0, 0, 0, 0.05),
			cardHoverShd:   ui.RGBA(0, 0, 0, 0.12),
			cardInsetHi:    ui.RGBA(255, 255, 255, 0.85),
			thumbBg:        ui.Hex("#161618"),
			pillBg:         ui.RGBA(0, 0, 0, 0.055),
			pillText:       ui.Hex("#525257"),
			rawBg:          ui.RGBA(245, 158, 11, 0.16),
			rawText:        ui.Hex("#B45309"),
			jpegBg:         ui.RGBA(0, 122, 255, 0.12),
			jpegText:       ui.Hex("#0369A1"),
			glassTint:      ui.RGBA(255, 255, 255, 0.26),
			glassAccent:    ui.RGBA(0, 122, 255, 0.78),
			glassText:      ui.Hex("#FFFFFF"),
			scrim:          ui.RGBA(0, 0, 0, 0.56),
			shimmerBase:    ui.Hex("#EFEFF2"),
			shimmerHi:      ui.Hex("#FFFFFF"),
			scrollEdgeBg:   ui.Hex("#F7F7F8"),
		}
	}

	base.Radius = 9
	base.Spacing = 4
	base.ScrollbarWidth = 6
	t := base.WithPreferences(prefs)
	// Align glass accent with desktop accent when the user configured a custom macOS accent color.
	if prefs.Accent.A > 0 {
		if dark {
			p.glassAccent = t.Accent.Alpha(0.72)
			p.cardSelected = t.Accent.Alpha(0.18)
		} else {
			p.glassAccent = t.Accent.Alpha(0.82)
			p.cardSelected = t.Accent.Alpha(0.10)
		}
	}
	c.SetTheme(t)
	return t, p
}
