package preview

import (
	"fmt"
	"math"

	_ "github.com/egoist/mygo/native" // Registers the host for ui.NativeView.
	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/ui"
	"lightdesk/internal/library"
	"lightdesk/internal/ui/icons"
	"lightdesk/internal/ui/state"
	"lightdesk/internal/ui/theme"
)

func photoStage(a *state.Browser, c *ui.Context, t *ui.Theme, p theme.Palette, s loupeStyle, photo library.Photo, stageW, stageH float32) {
	bmp := a.PreviewBitmap()
	cursor := ui.CursorDefault
	if a.Preview.Panning {
		cursor = ui.CursorGrabbing
	} else if a.Preview.Zoom > state.PreviewMinZoom+0.001 {
		cursor = ui.CursorGrab
	}

	stage := ui.Box(c.Key("preview-stage")).Absolute().Fill().Clip().
		Background(p.PreviewBg).Cursor(cursor).Label(photo.Name)

	animBottom := stage.AnimateTo("stage-inset-bottom", a.Preview.BottomInset, ui.Snappy)
	animSide := stage.AnimateTo("stage-inset-side", a.Preview.SideInset, ui.Snappy)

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
		var local ui.Rect
		if a.Preview.Zoom > state.PreviewMinZoom+0.001 {
			local = a.PreviewImageRect(r.W, r.H, cur)
		} else {
			local = animatedFitRect(r.W, r.H, cur, a.Preview.TopInset, animBottom, animSide)
		}
		dst := ui.Rect{
			X: r.X + local.X,
			Y: r.Y + local.Y,
			W: local.W,
			H: local.H,
		}
		painter.Clip(r, 0, func() {
			if a.Preview.Zoom <= state.PreviewMinZoom+0.05 {
				painter.Shadow(dst, 2, 0, 12, 32, 0, p.PreviewPhotoShd)
			}
			painter.Image(cur, dst, ui.Contain)
		})
	})

	stage.Children(func() {
		switch {
		case a.Preview.Failed:
			previewError(a, c, t, p, s, "无法生成预览")
		case bmp == nil || a.Preview.Image == nil || a.Preview.HiResLoading:
			label := "正在加载预览"
			if bmp != nil {
				label = "加载高清…"
			}
			previewLoading(a, c, t, s, label, bmp != nil)
		}
	})
}

func compareStage(a *state.Browser, c *ui.Context, t *ui.Theme, p theme.Palette, s loupeStyle, stageW, stageH float32) {
	r := &a.Cull.Review
	if !r.Active || len(r.PhotoIndices) < 2 {
		return
	}
	baseIdx := r.PhotoIndices[max(0, min(len(r.PhotoIndices)-1, r.BaseFrame))]
	candIdx := r.PhotoIndices[max(0, min(len(r.PhotoIndices)-1, r.ActiveFrame))]
	basePhoto := a.Photos[baseIdx]
	candPhoto := a.Photos[candIdx]

	topPad := float32(52)
	bottomPad := float32(114)
	if !a.Preview.FilmstripOpen {
		bottomPad = 60
	}
	if a.Preview.Pure {
		topPad, bottomPad = 12, 12
	}

	ui.Row(c.Key("compare-stage")).Absolute().Top(topPad).Left(16).Right(16).Bottom(bottomPad).
		Gap(12).AlignItems(ui.Stretch).Children(func() {
		comparePane(a, c, t, p, s, "compare-left", baseIdx, basePhoto, a.ReviewBaseBitmap(), true, r.FocusLeft, stageW/2, stageH-topPad-bottomPad)
		comparePane(a, c, t, p, s, "compare-right", candIdx, candPhoto, a.PreviewBitmap(), false, !r.FocusLeft, stageW/2, stageH-topPad-bottomPad)
	})
}

func comparePane(a *state.Browser, c *ui.Context, t *ui.Theme, p theme.Palette, s loupeStyle, key string, photoIdx int, photo library.Photo, bmp *ui.Bitmap, isBase, focused bool, paneW, paneH float32) {
	picked := a.IsSelected(photoIdx)
	borderCol := s.glassBorder
	if focused {
		borderCol = p.Cobalt
	}
	pane := ui.Column(c.Key(key)).Grow(1).MinWidth(0).FillHeight().Radius(12).Clip().
		Background(p.PhotoBg).Border(2, borderCol)

	pane.Children(func() {
		cursor := ui.CursorDefault
		if a.Preview.Panning {
			cursor = ui.CursorGrabbing
		} else if a.Preview.Zoom > state.PreviewMinZoom+0.001 {
			cursor = ui.CursorGrab
		}
		vp := ui.Box(c.Key(key+"-vp")).FillWidth().Grow(1).MinHeight(0).Clip().Cursor(cursor)
		vp.HandleInput(func(ev ui.InputEvent) bool {
			sw, sh := max(paneW, 1), max(paneH-36, 1)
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
				a.SetBurstCompareFocus(isBase)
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
		vp.Draw(func(painter *ui.Painter, rect ui.Rect) {
			a.Preview.StageW, a.Preview.StageH = rect.W, rect.H
			if bmp == nil {
				return
			}
			a.ClampPreviewPan(rect.W, rect.H)
			local := a.PreviewImageRect(rect.W, rect.H, bmp)
			dst := ui.Rect{
				X: rect.X + local.X,
				Y: rect.Y + local.Y,
				W: local.W,
				H: local.H,
			}
			painter.Clip(rect, 0, func() {
				painter.Image(bmp, dst, ui.Contain)
			})
		})
		vp.Children(func() {
			if bmp == nil {
				previewLoading(a, c, t, s, "正在加载…", false)
			}
			roleText := "候选"
			roleFg := ui.Hex("#FFFFFF")
			roleBdr := ui.RGBA(255, 255, 255, 0.22)
			if isBase {
				roleText = "基准"
				roleFg = ui.Hex("#FFE3A8")
				roleBdr = p.Amber.Alpha(0.55)
			}
			ui.Row(c).Absolute().Top(8).Left(8).Padding(3, 9).Radius(999).PassThrough().
				Background(ui.RGBA(16, 16, 20, 0.76)).Border(1, roleBdr).Children(func() {
				ui.Text(c, roleText).FontSize(11).FontWeight(650).TextColor(roleFg).SingleLine()
			})
			if picked {
				ui.Row(c).Absolute().Top(8).Right(8).Padding(3, 9).Radius(999).PassThrough().
					Background(p.Cobalt.Alpha(0.92)).Children(func() {
					ui.Text(c, "✓ 已选").FontSize(11).FontWeight(650).TextColor(ui.Hex("#FFFFFF")).SingleLine()
				})
			}
		})

		// Caption strip under each compare pane
		reason := a.FrameReason(a.Cull.Review.GroupID, photo.ID)
		ui.Row(c.Key(key+"-cap")).FillWidth().Height(36).Padding(0, 10).AlignItems(ui.Center).Gap(8).
			Background(t.Surface).Border(1, p.Hairline).Children(func() {
			ui.Text(c, photo.Name).FontSize(11.5).FontWeight(600).TextColor(t.Text).
				SingleLine().Shrink(1).MinWidth(0).TruncateMiddle()
			if reason != "" {
				ui.Box(c).Padding(2, 7).Radius(6).Background(p.AmberSoft).Shrink(0).Children(func() {
					ui.Text(c, reason).FontSize(10.5).FontWeight(550).TextColor(p.Amber).SingleLine()
				})
			}
			ui.Box(c).Grow(1)
			if !isBase && a.Cull.Review.ActiveFrame != a.Cull.Review.BaseFrame {
				prom := ui.ButtonBase(c.Key(key+"-promote")).Height(24).Padding(0, 8).Radius(6).
					AlignItems(ui.Center).Shrink(0).Cursor(ui.CursorPointer).Label("设为基准").
					Tooltip("将候选帧设为新基准 (B)").
					OnClick(func() { a.PromoteCandidateToBase(c.Now()) })
				prom.Background(p.SurfaceHover).Border(1, p.HairlineStrong).Children(func() {
					ui.Text(c, "设为基准 (B)").FontSize(10.5).FontWeight(550).TextColor(t.Text).SingleLine()
				})
			}
			pickLabel := "选中"
			pickBg := p.SurfaceHover
			pickFg := t.Text
			if picked {
				pickLabel = "✓ 已选"
				pickBg = p.Cobalt
				pickFg = ui.Hex("#FFFFFF")
			}
			pickBtn := ui.ButtonBase(c.Key(key+"-pick")).Height(24).Padding(0, 9).Radius(6).
				AlignItems(ui.Center).Shrink(0).Cursor(ui.CursorPointer).Label(pickLabel).
				OnClick(func() {
					a.SetBurstCompareFocus(isBase)
					a.ToggleReviewSelection(c.Now())
				})
			pickBtn.Background(pickBg).Children(func() {
				ui.Text(c, pickLabel).FontSize(10.5).FontWeight(600).TextColor(pickFg).SingleLine()
			})
		})
	})
}

func animatedFitRect(stageW, stageH float32, bmp *ui.Bitmap, top, bottom, side float32) ui.Rect {
	if bmp == nil || stageW <= 0 || stageH <= 0 {
		return ui.Rect{}
	}
	bw, bh := bmp.Size()
	if bw <= 0 || bh <= 0 {
		return ui.Rect{}
	}
	availW := max(float32(1), stageW-2*max(float32(0), side))
	availH := max(float32(1), stageH-max(float32(0), top)-max(float32(0), bottom))
	fit := min(availW/float32(bw), availH/float32(bh))
	drawW := float32(bw) * fit
	drawH := float32(bh) * fit
	centerX := stageW / 2
	centerY := max(float32(0), top) + availH/2
	return ui.Rect{
		X: centerX - drawW/2,
		Y: centerY - drawH/2,
		W: drawW,
		H: drawH,
	}
}

func videoStage(a *state.Browser, c *ui.Context, t *ui.Theme, p theme.Palette, s loupeStyle) {
	wrap := ui.Box(c.Key("video-stage")).Absolute().Fill().Background(p.PreviewBg)
	top := a.Preview.TopInset
	bottom := wrap.AnimateTo("video-inset-bottom", a.Preview.BottomInset, ui.Snappy)
	side := wrap.AnimateTo("video-inset-side", a.Preview.SideInset, ui.Snappy)

	wasPopoverOpen := ui.Local(wrap, "video-prev-popover", func() bool { return false })
	popoverNow := a.Preview.MetaOpen || a.Preview.FilmstripOpen
	canPlayUI := a.VideoControlsEnabled()

	wrap.Children(func() {
		if a.Preview.VideoPrepared && a.Preview.VideoView != nil {
			native := ui.NativeView(c.Key("video"), a.Preview.VideoView).Absolute().
				Top(top).Bottom(bottom).Left(side).Right(side).
				IgnoreInput(!canPlayUI).AccessHidden(!a.Preview.VideoReady).Label("视频播放器")
			if a.Preview.VideoReady {
				native.DrawOver(func(_ *ui.Painter, _ ui.Rect) { a.VideoFrameDrawn() })
			}
		}
		if !a.Preview.VideoReady {
			// NativeView punches through the canvas. Paint the cover and an
			// opaque background over that hole while AVKit prepares the frame.
			ui.Box(c.Key("video-cover")).Absolute().Fill().Background(p.PreviewBg).Children(func() {
				if cover := a.Preview.Placeholder; cover != nil {
					op := float32(0.65)
					if canPlayUI {
						op = 1.0
					}
					ui.Image(c, cover).Absolute().Top(top).Bottom(bottom).Left(side).Right(side).
						Fit(ui.Contain).Opacity(op).PassThrough()
				}
				if a.Preview.Failed {
					previewError(a, c, t, p, s, "无法播放视频")
				} else if !canPlayUI {
					previewLoading(a, c, t, s, "正在准备视频…", false)
				}
			})
		}

		// Transparent stage click surface so clicking the video toggles playback and
		// pointer movement still wakes edge chevrons & Pure mode chrome cleanly.
		if canPlayUI {
			overlay := ui.Box(c.Key("video-click-surface")).Absolute().
				Top(top).Bottom(bottom).Left(side).Right(side).Cursor(ui.CursorPointer)
			overlay.HandleInput(func(ev ui.InputEvent) bool {
				if ev.Kind == ui.InputPointerDown && ev.Button == 0 {
					if !*wasPopoverOpen && !a.Preview.MetaOpen && !a.Preview.FilmstripOpen {
						a.ToggleVideoPlayback()
					}
					return true
				}
				return false
			})

			// Subtle translucent circular Play overlay while paused.
			if !a.Preview.VideoPlaying {
				ui.Box(c.Key("video-center-play-wrap")).Absolute().
					Top(top).Bottom(bottom).Left(side).Right(side).Center().PassThrough().Children(func() {
					playBtn := ui.ButtonBase(c.Key("video-center-play")).Size(56, 56).Radius(999).Center().
						Cursor(ui.CursorPointer).Label("播放视频").Tooltip("播放 / 暂停 (空格)").
						OnClick(a.ToggleVideoPlayback)
					tint := s.videoPlayBg
					pose := ui.Pose{}
					if playBtn.Hovered() {
						tint = s.videoPlayHover
						pose = ui.Pose{Scale: 1.05}
					}
					playBtn.Material(glass.Glass{Tint: tint, Interactive: true}).
						Border(1, s.videoPlayBdr).
						InsetShadow(0, 1, 0, 0, ui.RGBA(255, 255, 255, 0.28)).
						Shadow(0, 12, 32, 0, ui.RGBA(0, 0, 0, 0.42)).
						AnimatePose(pose, ui.Snappy).
						Transition(theme.PillMotion).
						Children(func() {
							ui.Icon(c, icons.Play).FontSize(22).TextColor(ui.Hex("#FFFFFF")).Margin(0, 0, 0, 2)
						})
				})
			}
		}
	})
	*wasPopoverOpen = popoverNow
}

func previewError(a *state.Browser, c *ui.Context, t *ui.Theme, p theme.Palette, s loupeStyle, title string) {
	ui.Box(c).Fill().Center().Children(func() {
		ui.Column(c).MaxWidth(460).Padding(16, 22).Radius(14).Center().Gap(8).
			Material(glass.Glass{Tint: s.popoverTint}).
			Border(1, s.glassBorder).
			Shadow(0, 12, 32, 0, s.glassShadow).
			Background(p.PreviewBg).Children(func() {
			icons.Logo(c, 38)
			ui.Text(c, title).FontSize(15).FontWeight(600).TextColor(t.Text)
			if a.Preview.Error != "" {
				ui.Text(c, a.Preview.Error).FontSize(12).TextColor(t.TextMuted).TextAlign(ui.Center)
			}
			ui.Button(c, "重试").OnClick(a.RetryPreview)
		})
	})
}

func previewLoading(a *state.Browser, c *ui.Context, t *ui.Theme, s loupeStyle, label string, corner bool) {
	indicator := func() {
		ui.Row(c).Height(26).Padding(0, 11).Gap(7).Radius(999).AlignItems(ui.Center).PassThrough().
			Material(glass.Glass{Tint: s.popoverTint}).
			Border(1, s.glassBorder).
			InsetShadow(0, 1, 0, 0, s.glassSpecular).
			Shadow(0, 8, 24, 0, s.glassShadow).
			Role(ui.RoleStatus).Children(func() {
			if progress := a.Preview.CloudProgress; progress >= 0 {
				icons.Logo(c, 17)
				ui.Progress(c, progress).Width(75).Label("iCloud 加载进度")
				label = fmt.Sprintf("iCloud · %d%%", int(math.Round(progress*100)))
			} else {
				icons.LoadingLogo(c, 17, "")
			}
			ui.Text(c, label).FontSize(11).FontWeight(500).TextColor(t.Text).SingleLine()
		})
	}
	if corner {
		ui.Box(c.Key("hires-pill")).Absolute().Top(46).Right(14).PassThrough().Children(indicator)
	} else {
		ui.Box(c.Key("loading-pill")).Fill().Center().PassThrough().Children(indicator)
	}
}
