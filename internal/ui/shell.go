package ui

import (
	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/ui"
	"lightdesk/internal/ui/state"
	"lightdesk/internal/ui/theme"
	"lightdesk/internal/ui/views/gallery"
	"lightdesk/internal/ui/views/preview"
	"lightdesk/internal/ui/views/results"
	"lightdesk/internal/ui/views/sidebar"
	"lightdesk/internal/ui/views/statusbar"
	"lightdesk/internal/ui/views/toolbar"
)

// rootView binds the top-level application layout shell to app state.
func rootView(a *state.Browser) func(*ui.Context) {
	return func(c *ui.Context) {
		if a.Gallery.Drag == nil && len(a.ScanWaiting) > 0 {
			photos := a.ScanWaiting
			a.ScanWaiting = nil
			a.AppendScanPhotos(photos)
		}
		a.FlushSearchResults()
		t, p := theme.Apply(c, a.Theme)
		vibrant := c.Vibrancy()
		if vibrant {
			c.Root().Background(ui.Transparent)
		} else {
			c.Root().Background(p.Canvas)
		}

		ui.Row(c).Fill().AlignItems(ui.Stretch).Children(func() {
			sidebar.View(a, c, t, p, vibrant)
			ui.Box(c).Width(1).FillHeight().Background(p.SidebarBorder)
			mainStage(a, c, t, p)
		})

		if !a.Preview.Open && !a.ResultsOpen && !a.Search.DetailsOpen {
			c.OnWindowShortcut(ui.Cmd, ui.KeyF, func() { a.Search.Field.SelectAll(c) })
		}
		if !a.Preview.Open && !a.ResultsOpen && !a.Search.DetailsOpen && !c.FocusTakesText() {
			for _, mods := range []ui.Modifiers{ui.Super, ui.Ctrl} {
				c.OnWindowShortcut(mods, ui.KeyA, a.SelectAll)
				c.OnWindowShortcut(mods, ui.KeyC, a.CopySelected)
				c.OnWindowShortcut(mods|ui.Shift, ui.KeyD, func() { a.ToggleTheme(p.Dark) })
			}
			c.OnWindowShortcut(0, ui.KeySpace, a.OpenSelection)
			c.OnWindowShortcut(0, ui.KeyEscape, a.ClearSelection)
		}
		preview.Dialog(a, c, t, p)
		results.Dialog(a, c, t, p)
		results.SearchDialog(a, c, t, p)
	}
}

func mainStage(a *state.Browser, c *ui.Context, t *ui.Theme, p theme.Palette) {
	topInset := a.GalleryTopInset()
	ui.Box(c).Grow(1).MinWidth(0).FillHeight().Background(p.Canvas).Clip().Children(func() {
		// Layer 1: Full-bleed gallery or empty state (scrolls right under the Liquid Glass bars)
		if a.GalleryCount() > 0 {
			gallery.View(a, c, t, p, topInset)
		} else {
			gallery.Empty(a, c, t, p, topInset)
		}

		// Layer 2: macOS 26 Liquid Glass scroll edge effects
		ui.Box(c).Absolute().Top(0).Left(0).Right(0).Height(topInset - 6).PassThrough().
			Material(glass.ScrollEdge{Hard: true, Background: p.ScrollEdgeBg})
		ui.Box(c).Absolute().Bottom(0).Left(0).Right(0).Height(state.GalleryBottomInset + 12).PassThrough().
			Material(glass.ScrollEdge{Bottom: true, Background: p.ScrollEdgeBg})

		// Layer 3: Floating top Liquid Glass header & toolbar
		toolbar.View(a, c, t, p)

		// Layer 4: Floating bottom Liquid Glass status dock
		statusbar.View(a, c, t, p)
	})
}
