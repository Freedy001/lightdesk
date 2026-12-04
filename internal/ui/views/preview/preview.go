package preview

import (
	"fmt"
	"math"

	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/ui"
	"lightdesk/internal/ui/state"
	"lightdesk/internal/ui/theme"
)

const (
	previewTopSafeInset    float32 = 0
	previewBottomSafeInset float32 = 54
	previewSideSafeInset   float32 = 16
)

type loupeStyle struct {
	chromeTint      ui.Color
	glassTint       ui.Color
	glassElevated   ui.Color
	overlayGlass    ui.Color
	popoverTint     ui.Color
	glassBorder     ui.Color
	glassSpecular   ui.Color
	glassHover      ui.Color
	glassActive     ui.Color
	glassShadow     ui.Color
	inkDisabled     ui.Color
	cobaltInk       ui.Color
	cobaltSoft      ui.Color
	cobaltSoftHover ui.Color
	cobaltBorder    ui.Color
	glassAccent     ui.Color
	glassAccentShd  ui.Color
	videoPlayBg     ui.Color
	videoPlayHover  ui.Color
	videoPlayBdr    ui.Color
}

func newLoupeStyle(p theme.Palette) loupeStyle {
	if p.Dark {
		cobaltInk := ui.Hex("#7BB8FF")
		if p.Cobalt != ui.Hex("#2E8BFF") {
			cobaltInk = p.CobaltHover
		}
		return loupeStyle{
			chromeTint:      ui.RGBA(8, 8, 10, 0.68),
			glassTint:       ui.RGBA(26, 26, 30, 0.72),
			glassElevated:   ui.RGBA(32, 32, 37, 0.86),
			overlayGlass:    ui.RGBA(22, 22, 26, 0.74),
			popoverTint:     ui.RGBA(22, 22, 26, 0.90),
			glassBorder:     ui.RGBA(255, 255, 255, 0.12),
			glassSpecular:   ui.RGBA(255, 255, 255, 0.16),
			glassHover:      ui.RGBA(255, 255, 255, 0.10),
			glassActive:     ui.RGBA(255, 255, 255, 0.15),
			glassShadow:     ui.RGBA(0, 0, 0, 0.44),
			inkDisabled:     ui.RGBA(142, 142, 150, 0.42),
			cobaltInk:       cobaltInk,
			cobaltSoft:      p.Cobalt.Alpha(0.20),
			cobaltSoftHover: p.Cobalt.Alpha(0.28),
			cobaltBorder:    p.Cobalt.Alpha(0.36),
			glassAccent:     p.Cobalt.Alpha(0.88),
			glassAccentShd:  p.Cobalt.Alpha(0.34),
			videoPlayBg:     ui.RGBA(20, 20, 24, 0.54),
			videoPlayHover:  ui.RGBA(28, 28, 34, 0.72),
			videoPlayBdr:    ui.RGBA(255, 255, 255, 0.22),
		}
	}
	return loupeStyle{
		chromeTint:      ui.RGBA(255, 255, 255, 0.52),
		glassTint:       ui.RGBA(255, 255, 255, 0.78),
		glassElevated:   ui.RGBA(255, 255, 255, 0.90),
		overlayGlass:    ui.RGBA(255, 255, 255, 0.82),
		popoverTint:     ui.RGBA(255, 255, 255, 0.93),
		glassBorder:     ui.RGBA(24, 24, 27, 0.095),
		glassSpecular:   ui.RGBA(255, 255, 255, 0.94),
		glassHover:      ui.RGBA(24, 24, 27, 0.065),
		glassActive:     ui.RGBA(24, 24, 27, 0.10),
		glassShadow:     ui.RGBA(24, 24, 27, 0.12),
		inkDisabled:     ui.RGBA(113, 113, 122, 0.42),
		cobaltInk:       p.Cobalt,
		cobaltSoft:      p.Cobalt.Alpha(0.11),
		cobaltSoftHover: p.Cobalt.Alpha(0.18),
		cobaltBorder:    p.Cobalt.Alpha(0.32),
		glassAccent:     p.Cobalt.Alpha(0.92),
		glassAccentShd:  p.Cobalt.Alpha(0.28),
		videoPlayBg:     ui.RGBA(20, 20, 24, 0.54),
		videoPlayHover:  ui.RGBA(28, 28, 34, 0.72),
		videoPlayBdr:    ui.RGBA(255, 255, 255, 0.24),
	}
}

func Dialog(a *state.Browser, c *ui.Context, t *ui.Theme, p theme.Palette) {
	if !a.Preview.Open || a.Preview.Photo < 0 || a.Preview.Photo >= len(a.Photos) {
		return
	}
	w, h := c.Size()
	if a.Preview.Pure {
		a.Preview.TopInset = 0
		a.Preview.BottomInset = 0
		a.Preview.SideInset = 0
	} else {
		a.Preview.TopInset = previewTopSafeInset
		a.Preview.BottomInset = previewBottomSafeInset
		a.Preview.SideInset = previewSideSafeInset
	}
	a.Preview.InsetsSet = true

	s := newLoupeStyle(p)
	dialogOpen := true
	dialog := ui.DialogBase(c, &dialogOpen, func(back, panel ui.Element) {
		photo := a.Photos[a.Preview.Photo]
		back.Background(p.PreviewBg)

		entered := ui.Local(panel, "preview-entered", func() bool { return false })
		pose := ui.Pose{}
		if !*entered {
			pose, *entered = ui.Pose{Scale: 0.99, Fade: 1}, true
			c.Invalidate()
		}
		panel.Size(w, h).Radius(0).Clip().
			Background(p.PreviewBg).
			AnimatePose(pose, ui.Snappy).
			Label("照片预览")

		root := ui.Box(c.Key("preview-root")).Fill()
		px, py, hasPtr := root.PointerPosition()
		zoomed := !photo.IsVideo() && a.Preview.Zoom > state.PreviewMinZoom+0.01
		nearLeft := hasPtr && !zoomed && w > 600 && px < 120 && py > 64 && py < h-84
		nearRight := hasPtr && !zoomed && w > 600 && px > w-120 && py > 64 && py < h-84
		wakeTop := hasPtr && py < 60
		wakeBottom := hasPtr && py > h-76

		showTopChrome := !a.Preview.Pure || wakeTop || a.Preview.MetaOpen
		showBottomChrome := !a.Preview.Pure || wakeBottom || a.Preview.FilmstripOpen

		root.Children(func() {
			if a.Cull.Review.Active && a.Cull.Review.CompareMode && len(a.Cull.Review.PhotoIndices) > 1 && !photo.IsVideo() {
				compareStage(a, c, t, p, s, w, h)
			} else if photo.IsVideo() {
				videoStage(a, c, t, p, s)
				if a.Preview.Pure && showBottomChrome {
					ui.Box(c.Key("video-scroll-edge-bottom")).Absolute().Bottom(0).Left(0).Right(0).Height(62).PassThrough().
						Material(glass.ScrollEdge{Bottom: true, Background: p.PreviewBg})
				}
			} else {
				photoStage(a, c, t, p, s, photo, w, h)
			}

			// Allow dragging the window from the top strip at 1x.
			if !zoomed && !a.Preview.Pure {
				bar := c.TitleBar()
				ui.Box(c.Key("preview-drag-strip")).Absolute().Top(0).
					Left(max(bar.Left, 12)).Right(max(bar.Right+10, 86)).Height(32).DragWindow()
			}

			topChrome(a, c, t, p, s, photo, w, showTopChrome)
			edgeNavChevrons(a, c, t, s, h, nearLeft, nearRight)
			loupeDock(a, c, t, p, s, photo, w, showBottomChrome)
			feedbackToast(a, c, t, s, showBottomChrome)
		})

		registerShortcuts(a, c, p, photo.IsVideo())
	})
	if dialog.Dismissed() {
		a.HandlePreviewEscape(c.Now())
	}
}

func registerShortcuts(a *state.Browser, c *ui.Context, p theme.Palette, isVideo bool) {
	c.OnWindowShortcut(0, ui.KeyLeft, func() { a.StepPreview(-1) })
	c.OnWindowShortcut(0, ui.KeyRight, func() { a.StepPreview(1) })
	toggleSel := func() {
		if a.Cull.Review.Active {
			a.ToggleReviewSelection(c.Now())
		} else {
			a.TogglePreviewSelection(c.Now())
		}
	}
	for _, mods := range []ui.Modifiers{0, ui.Shift} {
		c.OnWindowShortcut(mods, ui.KeyS, toggleSel)
		c.OnWindowShortcut(mods, ui.KeyH, func() { a.SetPreviewPure(!a.Preview.Pure, c.Now()) })
		c.OnWindowShortcut(mods, ui.KeyI, func() { a.SetPreviewMetaOpen(!a.Preview.MetaOpen) })
		c.OnWindowShortcut(mods, ui.KeyG, func() { a.SetPreviewFilmstripOpen(!a.Preview.FilmstripOpen) })
	}
	if a.Cull.Review.Active {
		for _, mods := range []ui.Modifiers{0, ui.Shift} {
			c.OnWindowShortcut(mods, ui.KeyX, toggleSel)
			c.OnWindowShortcut(mods, ui.KeyC, a.ToggleBurstCompareMode)
			c.OnWindowShortcut(mods, ui.KeyB, func() { a.PromoteCandidateToBase(c.Now()) })
		}
		c.OnWindowShortcut(0, ui.Key1, func() { a.SetBurstCompareFocus(true) })
		c.OnWindowShortcut(0, ui.Key2, func() { a.SetBurstCompareFocus(false) })
		c.OnWindowShortcut(0, ui.KeyBracketLeft, func() { a.StepBurstGroup(-1) })
		c.OnWindowShortcut(0, ui.KeyBracketRight, func() { a.StepBurstGroup(1) })
	}
	if isVideo {
		c.OnWindowShortcut(0, ui.KeySpace, a.ToggleVideoPlayback)
	} else {
		for _, mods := range []ui.Modifiers{0, ui.Shift} {
			c.OnWindowShortcut(mods, ui.KeyEqual, func() { a.StepPreviewZoom(1.25) })
			c.OnWindowShortcut(mods, ui.KeyZ, func() {
				sw, sh := a.Preview.StageW, a.Preview.StageH
				if sw <= 0 || sh <= 0 {
					sw, sh = c.Size()
				}
				a.TogglePreviewZoom(sw/2, sh/2, sw, sh)
			})
		}
		c.OnWindowShortcut(0, ui.KeyMinus, func() { a.StepPreviewZoom(1 / 1.25) })
		c.OnWindowShortcut(0, ui.Key0, a.ResetPreviewView)
		c.OnWindowShortcut(0, ui.KeySpace, a.ClosePreview)
	}
	for _, mods := range []ui.Modifiers{ui.Super, ui.Ctrl} {
		c.OnWindowShortcut(mods, ui.KeyC, func() { a.CopySelectionToClipboard(c) })
		c.OnWindowShortcut(mods|ui.Shift, ui.KeyD, func() { a.ToggleTheme(p.Dark) })
	}
}

func feedbackToast(a *state.Browser, c *ui.Context, t *ui.Theme, s loupeStyle, showBottomChrome bool) {
	if a.Preview.ToastText == "" || a.Preview.MetaOpen || a.Preview.FilmstripOpen {
		return
	}
	now := c.Now()
	if !a.Preview.ToastUntil.IsZero() {
		rem := a.Preview.ToastUntil.Sub(now)
		if rem <= 0 {
			a.ClearPreviewToast()
			return
		}
		c.After(rem)
	}

	bottom := float32(56)
	if !showBottomChrome {
		bottom = 18
	}
	ui.Row(c.Key("preview-toast-wrap")).Absolute().Left(16).Right(16).Bottom(bottom).
		Justify(ui.Center).AlignItems(ui.Center).PassThrough().Children(func() {
		ui.Row(c.Key("preview-toast")).Height(28).Padding(0, 13).Radius(999).
			AlignItems(ui.Center).Gap(6).PassThrough().
			Material(glass.Glass{Tint: s.popoverTint}).
			Border(1, s.glassBorder).
			InsetShadow(0, 1, 0, 0, s.glassSpecular).
			Shadow(0, 10, 28, 0, s.glassShadow).
			Transition(theme.PillMotion).
			Role(ui.RoleStatus).Label(a.Preview.ToastText).Children(func() {
			ui.Text(c, a.Preview.ToastText).FontSize(11.5).FontWeight(550).TextColor(t.Text).SingleLine()
		})
	})
}

func formatVideoClock(seconds float64) string {
	if seconds < 0 || math.IsNaN(seconds) || math.IsInf(seconds, 0) {
		seconds = 0
	}
	total := int64(seconds)
	if total >= 3600 {
		return fmt.Sprintf("%02d:%02d:%02d", total/3600, (total/60)%60, total%60)
	}
	return fmt.Sprintf("%02d:%02d", total/60, total%60)
}
