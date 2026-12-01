package preview

import (
	"fmt"
	"math"

	_ "github.com/egoist/mygo/native" // Registers the host for ui.NativeView.
	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/ui"
	"lightdesk/internal/server"
	"lightdesk/internal/ui/format"
	"lightdesk/internal/ui/icons"
	"lightdesk/internal/ui/state"
	"lightdesk/internal/ui/theme"
)

const (
	previewTopSafeInset    float32 = 76
	previewBottomSafeInset float32 = 76
)

func Dialog(a *state.Browser, c *ui.Context, t *ui.Theme, p theme.Palette) {
	if !a.Preview.Open {
		return
	}
	w, h := c.Size()
	a.Preview.TopInset = previewTopSafeInset
	a.Preview.BottomInset = previewBottomSafeInset

	dialog := ui.DialogBase(c, &a.Preview.Open, func(back, panel ui.Element) {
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

		ui.Box(c).Fill().Children(func() {
			// Layer 1: Full-window photo stage (fits cleanly between the bars at 1x,
			// and glides underneath both Liquid Glass bars when zoomed in).
			if photo.IsVideo() {
				videoStage(a, c, t, p)
			} else {
				photoStage(a, c, t, p, photo, w, h)
			}

			// Layer 2: macOS 26 Liquid Glass scroll edge effects for zoomed photo refraction.
			ui.Box(c).Absolute().Top(0).Left(0).Right(0).Height(previewTopSafeInset + 4).PassThrough().
				Material(glass.ScrollEdge{Background: p.PreviewBg})
			ui.Box(c).Absolute().Bottom(0).Left(0).Right(0).Height(previewBottomSafeInset + 4).PassThrough().
				Material(glass.ScrollEdge{Bottom: true, Background: p.PreviewBg})

			// Layer 3: Floating Liquid Glass top bar & bottom control dock.
			headerBar(a, c, t, p, photo)
			footerBar(a, c, t, p, photo.IsVideo())
		})

		c.OnWindowShortcut(0, ui.KeyLeft, func() { a.StepPreview(-1) })
		c.OnWindowShortcut(0, ui.KeyRight, func() { a.StepPreview(1) })
		if photo.IsVideo() {
			c.OnWindowShortcut(0, ui.KeySpace, a.ToggleVideoPlayback)
		} else {
			c.OnWindowShortcut(0, ui.KeyEqual, func() { a.StepPreviewZoom(1.25) })
			c.OnWindowShortcut(0, ui.KeyMinus, func() { a.StepPreviewZoom(1 / 1.25) })
			c.OnWindowShortcut(0, ui.Key0, a.ResetPreviewView)
			c.OnWindowShortcut(0, ui.KeySpace, a.ClosePreview)
		}
		if !a.SystemPhotos.Active {
			for _, mods := range []ui.Modifiers{ui.Super, ui.Ctrl} {
				c.OnWindowShortcut(mods, ui.KeyC, func() { a.CopySelectionToClipboard(c) })
			}
		}
	})
	if dialog.Dismissed() {
		a.ClosePreview()
	}
}

func headerBar(a *state.Browser, c *ui.Context, t *ui.Theme, p theme.Palette, photo server.Photo) {
	bar := c.TitleBar()
	leftInset := max(bar.Left+10, 16)
	rightInset := max(bar.Right+10, 16)

	ui.Row(c).Absolute().Top(10).Left(leftInset).Right(rightInset).
		Padding(8, 14).Radius(18).Gap(12).
		AlignItems(ui.Center).DragWindow().
		Material(glass.Glass{Tint: p.GlassTint}).Children(func() {
		ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
				ui.Text(c, photo.Name).Shrink(1).MinWidth(0).FontSize(14.5).FontWeight(600).
					TextColor(t.Text).SingleLine().TruncateMiddle().
					ContentTransition(ui.ContentTransition{Morph: true})
				formatBadge(c, p, photo.Kind)
			})
			detail := photo.Taken
			if photo.IsVideo() {
				detail += " · " + format.Duration(photo.Duration)
			}
			if photo.AssetID == "" {
				detail += " · " + format.Bytes(photo.Size)
			}
			ui.Text(c, detail).SingleLine().TruncateMiddle().FontSize(11.5).TextColor(t.TextMuted)
		})

		closeTip := "关闭预览 (Esc / 空格)"
		if photo.IsVideo() {
			closeTip = "关闭预览 (Esc)"
		}
		closeBtn := ui.ButtonBase(c).Padding(6, 12).Radius(999).AlignItems(ui.Center).Gap(5).
			Cursor(ui.CursorPointer).Label("关闭预览").Tooltip(closeTip).
			OnClick(a.ClosePreview)
		closeBg := p.PillBg
		if closeBtn.Hovered() {
			closeBg = t.SurfaceHover
		}
		closeBtn.Background(closeBg).Transition(theme.ColorEase).Children(func() {
			ui.Icon(c, icons.Close).FontSize(12).TextColor(t.Text)
			ui.Text(c, "关闭预览").FontSize(12).FontWeight(500).TextColor(t.Text).SingleLine()
		})
	})
}

func formatBadge(c *ui.Context, p theme.Palette, kind string) {
	bg, fg := p.PillBg, p.PillText
	switch kind {
	case "RAW":
		bg, fg = p.RawBg, p.RawText
	case "JPEG":
		bg, fg = p.JpegBg, p.JpegText
	}
	ui.Box(c).Shrink(0).Padding(1.5, 6).Radius(5).Background(bg).Children(func() {
		ui.Text(c, kind).FontSize(9.5).Bold().TextColor(fg).SingleLine()
	})
}

func photoStage(a *state.Browser, c *ui.Context, t *ui.Theme, p theme.Palette, photo server.Photo, stageW, stageH float32) {
	bmp := a.PreviewBitmap()
	cursor := ui.CursorDefault
	if a.Preview.Panning {
		cursor = ui.CursorGrabbing
	} else if a.Preview.Zoom > state.PreviewMinZoom+0.001 {
		cursor = ui.CursorGrab
	}

	stage := ui.Box(c.Key("preview-stage")).Absolute().Fill().Clip().
		Background(p.PreviewBg).Cursor(cursor).Label(photo.Name)

	stageSize := func() (float32, float32) {
		if a.Preview.StageW > 0 && a.Preview.StageH > 0 {
			return a.Preview.StageW, a.Preview.StageH
		}
		return stageW, stageH
	}

	stage.HandleInput(func(ev ui.InputEvent) bool {
		sw, sh := stageSize()
		switch ev.Kind {
		case ui.InputScroll:
			if ev.Momentum || ev.DY == 0 {
				return true
			}
			factor := float32(math.Exp(-float64(ev.DY) * 0.0045))
			factor = max(float32(0.5), min(float32(2.0), factor))
			a.ZoomPreviewAt(factor, ev.X, ev.Y, sw, sh)
			return true
		case ui.InputZoom:
			if ev.Scale > 0 {
				a.ZoomPreviewAt(ev.Scale, ev.X, ev.Y, sw, sh)
			}
			return true
		case ui.InputPointerDown:
			if ev.Button != 0 {
				return false
			}
			if ev.Clicks >= 2 {
				a.EndPreviewPan(false)
				a.TogglePreviewZoom(ev.X, ev.Y, sw, sh)
				return true
			}
			a.StartPreviewPan(ev.X, ev.Y)
			return true
		case ui.InputPointerMove:
			if a.Preview.Panning {
				a.MovePreviewPan(ev.X, ev.Y, sw, sh)
				return true
			}
			return false
		case ui.InputPointerUp:
			if a.Preview.Panning {
				a.EndPreviewPan(ev.Canceled)
				return true
			}
			return ev.Button == 0
		default:
			return false
		}
	})

	stage.Draw(func(painter *ui.Painter, r ui.Rect) {
		a.Preview.StageW, a.Preview.StageH = r.W, r.H
		if scale := painter.Scale(); scale > 0 {
			a.Preview.DisplayScale = scale
		}
		cur := a.PreviewBitmap()
		if cur == nil {
			return
		}
		a.ClampPreviewPan(r.W, r.H)
		local := a.PreviewImageRect(r.W, r.H, cur)
		dst := ui.Rect{
			X: r.X + local.X,
			Y: r.Y + local.Y,
			W: local.W,
			H: local.H,
		}
		painter.Clip(r, 0, func() {
			if a.Preview.Zoom <= state.PreviewMinZoom+0.05 {
				painter.Shadow(dst, 2, 0, 8, 24, 0, p.PreviewPhotoShd)
			}
			painter.Image(cur, dst, ui.Contain)
		})
	})

	stage.Children(func() {
		switch {
		case a.Preview.Failed:
			previewError(a, c, t, p, "无法生成预览")
		case bmp == nil || a.Preview.Image == nil || a.Preview.HiResLoading:
			label := "正在加载预览"
			if bmp != nil {
				label = "加载高清…"
			}
			previewLoading(a, c, t, p, label, bmp != nil)
		}
	})
}

func videoStage(a *state.Browser, c *ui.Context, t *ui.Theme, p theme.Palette) {
	if a.Preview.VideoReady && a.Preview.VideoView != nil {
		ui.NativeView(c.Key("video"), a.Preview.VideoView).Absolute().Top(previewTopSafeInset).
			Bottom(previewBottomSafeInset).Left(16).Right(16).Label("视频播放器")
		return
	}
	ui.Box(c.Key("video-placeholder")).Absolute().Fill().Children(func() {
		if cover := a.Preview.Placeholder; cover != nil {
			ui.Image(c, cover).Absolute().Top(previewTopSafeInset).Bottom(previewBottomSafeInset).
				Left(16).Right(16).Fit(ui.Contain).Opacity(0.65).PassThrough()
		}
		if a.Preview.Failed {
			previewError(a, c, t, p, "无法播放视频")
		} else {
			previewLoading(a, c, t, p, "正在准备视频…", false)
		}
	})
}

func previewError(a *state.Browser, c *ui.Context, t *ui.Theme, p theme.Palette, title string) {
	ui.Box(c).Fill().Center().Children(func() {
		ui.Column(c).MaxWidth(460).Padding(15, 20).Radius(14).Center().Gap(8).
			Material(glass.Glass{Tint: p.GlassTint}).Background(p.PreviewBg).Children(func() {
			ui.Text(c, title).FontSize(15).FontWeight(600)
			if a.Preview.Error != "" {
				ui.Text(c, a.Preview.Error).FontSize(12).TextColor(t.TextMuted).TextAlign(ui.Center)
			}
			ui.Button(c, "重试").OnClick(a.RetryPreview)
		})
	})
}

func previewLoading(a *state.Browser, c *ui.Context, t *ui.Theme, p theme.Palette, label string, corner bool) {
	indicator := func() {
		ui.Row(c).Padding(5, 10).Gap(8).Radius(999).AlignItems(ui.Center).PassThrough().
			Material(glass.Glass{Tint: p.GlassTint}).Children(func() {
			if progress := a.Preview.CloudProgress; progress >= 0 {
				ui.Progress(c, progress).Width(75).Label("iCloud 加载进度")
				label = fmt.Sprintf("iCloud · %d%%", int(math.Round(progress*100)))
			} else {
				ui.Spinner(c).Size(13, 13).Label(label)
			}
			ui.Text(c, label).FontSize(11.5).TextColor(t.TextMuted).SingleLine()
		})
	}
	if corner {
		ui.Box(c).Absolute().Top(previewTopSafeInset).Right(16).PassThrough().Children(indicator)
	} else {
		ui.Box(c).Fill().Center().PassThrough().Children(indicator)
	}
}

func footerBar(a *state.Browser, c *ui.Context, t *ui.Theme, p theme.Palette, video bool) {
	ui.Row(c).Absolute().Bottom(12).Left(16).Right(16).
		Padding(7, 14).Radius(18).Gap(12).
		AlignItems(ui.Center).
		Material(glass.Glass{Tint: p.GlassTint}).Children(func() {
		// Left: Navigation controls
		ui.Row(c).Grow(1).MinWidth(0).Justify(ui.Start).AlignItems(ui.Center).Children(func() {
			ui.Row(c).Padding(2).Gap(2).Radius(999).AlignItems(ui.Center).
				Background(p.PillBg).Children(func() {
				prevDis := a.Preview.At <= 0
				capsuleBtn(c, t, p, "‹ 上一张", "上一张 (←)", prevDis, func() { a.StepPreview(-1) }, func(col ui.Color) {
					ui.Icon(c, icons.ChevronLeft).FontSize(12).TextColor(col)
					ui.Text(c, "上一张").FontSize(12).FontWeight(500).TextColor(col).SingleLine()
				})

				if a.Preview.At >= 0 {
					ui.Box(c).Padding(4, 10).Center().Children(func() {
						ui.Text(c, fmt.Sprintf("%d / %d", a.Preview.At+1, len(a.Filtered))).
							FontSize(12).FontWeight(600).TextColor(t.Text).SingleLine().
							ContentTransition(ui.ContentTransition{Numeric: true})
					})
				}

				nextDis := a.Preview.At < 0 || a.Preview.At+1 >= len(a.Filtered)
				capsuleBtn(c, t, p, "下一张 ›", "下一张 (→)", nextDis, func() { a.StepPreview(1) }, func(col ui.Color) {
					ui.Text(c, "下一张").FontSize(12).FontWeight(500).TextColor(col).SingleLine()
					ui.Icon(c, icons.ChevronRight).FontSize(12).TextColor(col)
				})
			})
		})

		if !video {
			zoomControls(a, c, t, p)
		}

		// Right: Selection toggle CTA matching main toolbar style
		ui.Row(c).Grow(1).MinWidth(0).Justify(ui.End).AlignItems(ui.Center).Children(func() {
			selected := a.IsSelected(a.Preview.Photo)
			selLabel := "选择当前项目"
			if selected {
				selLabel = "取消选择当前项目"
			}
			selBtn := ui.ButtonBase(c).Padding(7, 15).Radius(999).AlignItems(ui.Center).Gap(6).
				Cursor(ui.CursorPointer).Label(selLabel).
				OnClick(func() { a.SetSelected(a.Preview.Photo, !a.IsSelected(a.Preview.Photo)) })
			if selected {
				selBtn.Material(glass.Glass{Tint: p.GlassAccent, Interactive: true}).
					Shadow(0, 4, 14, 0, t.Accent.Alpha(0.28)).
					Children(func() {
						ui.Icon(c, icons.Check).FontSize(13).TextColor(p.GlassText)
						ui.Text(c, selLabel).FontSize(12.5).FontWeight(600).TextColor(p.GlassText).SingleLine()
					})
			} else {
				bg := p.PillBg
				if selBtn.Hovered() {
					bg = t.SurfaceHover
				}
				selBtn.Background(bg).Transition(theme.ColorEase).
					Children(func() {
						ui.Icon(c, icons.Check).FontSize(13).TextColor(t.Text)
						ui.Text(c, selLabel).FontSize(12.5).FontWeight(600).TextColor(t.Text).SingleLine()
					})
			}
		})
	})
}

func zoomControls(a *state.Browser, c *ui.Context, t *ui.Theme, p theme.Palette) {
	zoom := max(state.PreviewMinZoom, a.Preview.Zoom)
	zoomed := zoom > state.PreviewMinZoom+0.001
	hasImage := a.PreviewBitmap() != nil
	ui.Row(c).Shrink(0).Padding(2).Gap(2).Radius(999).AlignItems(ui.Center).
		Background(p.PillBg).Children(func() {
		capsuleIconBtn(c, t, p, icons.Minus, "缩小", "缩小 (-)", !hasImage || !zoomed, func() {
			a.StepPreviewZoom(1 / 1.25)
		})

		pct := int(math.Round(float64(zoom * 100)))
		resetBtn := ui.ButtonBase(c).Padding(4, 10).Radius(999).Center().
			Cursor(ui.CursorPointer).Disabled(!hasImage || !zoomed).
			Label("重置缩放").Tooltip("点击或双击图片还原 · 滚轮缩放 · 拖动平移").
			OnClick(a.ResetPreviewView)
		resetBg := ui.Transparent
		resetCol := t.TextMuted
		if zoomed {
			resetCol = t.Text
			if resetBtn.Hovered() {
				resetBg = p.CardBg
			}
		}
		resetBtn.Background(resetBg).Transition(theme.ColorEase).Children(func() {
			ui.Text(c, fmt.Sprintf("%d%%", pct)).FontSize(12).FontWeight(600).TextColor(resetCol).SingleLine().
				ContentTransition(ui.ContentTransition{Numeric: true})
		})

		capsuleIconBtn(c, t, p, icons.Plus, "放大", "放大 (+)", !hasImage || zoom >= state.PreviewMaxZoom-0.01, func() {
			a.StepPreviewZoom(1.25)
		})
	})
}

func capsuleBtn(c *ui.Context, t *ui.Theme, p theme.Palette, label, tip string, disabled bool, onClick func(), content func(ui.Color)) {
	btn := ui.ButtonBase(c).Padding(5, 10).Radius(999).AlignItems(ui.Center).Gap(4).
		Cursor(ui.CursorPointer).Disabled(disabled).Label(label).Tooltip(tip).
		OnClick(onClick)
	bg := ui.Transparent
	col := t.Text
	if disabled {
		col = t.TextMuted.Alpha(0.55)
	} else if btn.Hovered() {
		bg = p.CardBg
	}
	btn.Background(bg).Transition(theme.ColorEase).Children(func() {
		content(col)
	})
}

func capsuleIconBtn(c *ui.Context, t *ui.Theme, p theme.Palette, ic *ui.SVG, label, tip string, disabled bool, onClick func()) {
	btn := ui.ButtonBase(c).Size(26, 26).Radius(999).Center().
		Cursor(ui.CursorPointer).Disabled(disabled).Label(label).Tooltip(tip).
		OnClick(onClick)
	bg := ui.Transparent
	col := t.Text
	if disabled {
		col = t.TextMuted.Alpha(0.55)
	} else if btn.Hovered() {
		bg = p.CardBg
	}
	btn.Background(bg).Transition(theme.ColorEase).Children(func() {
		ui.Icon(c, ic).FontSize(12.5).TextColor(col)
	})
}
