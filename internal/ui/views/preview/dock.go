package preview

import (
	"fmt"
	"math"

	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/ui"
	"lightdesk/internal/library"
	"lightdesk/internal/ui/icons"
	"lightdesk/internal/ui/state"
	"lightdesk/internal/ui/theme"
)

func loupeDock(a *state.Browser, c *ui.Context, t *ui.Theme, p theme.Palette, s loupeStyle, photo library.Photo, winW float32, showBottom bool) {
	dockPose := ui.Pose{}
	if !showBottom {
		dockPose = ui.Pose{Y: 8, Fade: 1}
	}

	var dock ui.Element
	wrap := ui.Row(c.Key("loupe-dock-wrap")).Absolute().Left(12).Right(12).Bottom(10).
		Justify(ui.Center).AlignItems(ui.Center).PassThrough().
		AnimatePose(dockPose, ui.Snappy)

	wrap.Children(func() {
		dock = ui.Row(c.Key("loupe-dock")).Height(36).Padding(3).Radius(999).
			AlignItems(ui.Center).Gap(2).Shrink(0).
			IgnoreInput(!showBottom).
			Material(glass.Glass{Style: glass.Clear, Tint: s.chromeTint}).
			Shadow(0, 4, 16, 0, s.glassShadow).
			Role(ui.RoleToolbar).Label("预览操作栏")

		dock.Children(func() {
			// Cluster 1: Stepper + Clickable Counter (opens Mini-Filmstrip)
			ui.Row(c).AlignItems(ui.Center).Gap(1).Children(func() {
				curAt, totalCount := a.Preview.At, len(a.Filtered)
				if a.Cull.Review.Active {
					curAt, totalCount = a.Cull.Review.ActiveFrame, len(a.Cull.Review.PhotoIndices)
				}
				prevDis := curAt <= 0
				dockIconBtn(c, t, s, "dock-prev", icons.ChevronLeft, "上一张", "上一张 (←)", prevDis, func() {
					a.StepPreview(-1)
				})

				if curAt >= 0 && totalCount > 0 {
					counterTip := "胶片条 (G)"
					if a.Preview.FilmstripOpen {
						counterTip = ""
					}
					counter := ui.ButtonBase(c.Key("dock-counter")).Height(30).Padding(0, 8).Radius(999).
						AlignItems(ui.Center).Gap(3).Cursor(ui.CursorPointer).
						Label("胶片条").Tooltip(counterTip).
						AccessSelected(a.Preview.FilmstripOpen).
						OnClick(func() { a.SetPreviewFilmstripOpen(!a.Preview.FilmstripOpen) })
					bg := ui.Transparent
					if counter.Pressed() {
						bg = s.glassActive
					} else if counter.Hovered() || a.Preview.FilmstripOpen {
						bg = s.glassHover
					}
					counter.Background(bg).Transition(theme.ColorEase).Children(func() {
						ui.Text(c, fmt.Sprint(curAt+1)).FontSize(12).FontWeight(600).
							TextColor(t.Text).SingleLine().
							ContentTransition(ui.ContentTransition{Numeric: true})
						ui.Text(c, "/").FontSize(12).FontWeight(400).TextColor(t.TextMuted).SingleLine()
						ui.Text(c, fmt.Sprint(totalCount)).FontSize(12).FontWeight(600).
							TextColor(t.Text).SingleLine().
							ContentTransition(ui.ContentTransition{Numeric: true})
					})
				}

				nextDis := curAt < 0 || curAt+1 >= totalCount
				dockIconBtn(c, t, s, "dock-next", icons.ChevronRight, "下一张", "下一张 (→)", nextDis, func() {
					a.StepPreview(1)
				})
			})

			dockSeparator(c, p)

			// Cluster 2A (Photo Mode): Optical Zoom Controls
			// Cluster 2B (Video Mode): Precision Inline Scrubber & Playback Controls
			if photo.IsVideo() {
				dockVideoGroup(a, c, t, p, s, photo, winW)
			} else {
				dockZoomGroup(a, c, t, s)
			}

			dockSeparator(c, p)

			// Cluster 3: Crisp Culling Selection Toggle + Batch Count Badge
			dockSelectButton(a, c, t, p, s)
		})
	})

	// On-demand Floating Mini-Filmstrip anchored above the Loupe Dock (0px at rest).
	if len(a.Filtered) > 0 {
		filmstripDrawer(a, c, t, p, s, dock, winW)
	}
}

func dockSeparator(c *ui.Context, p theme.Palette) {
	ui.Box(c).Size(1, 14).Margin(0, 4).Shrink(0).Background(p.HairlineStrong)
}

func dockIconBtn(c *ui.Context, t *ui.Theme, s loupeStyle, key string, ic *ui.SVG, label, tip string, disabled bool, onClick func()) {
	btn := ui.ButtonBase(c.Key(key)).Size(28, 30).Radius(999).Center().Shrink(0).
		Cursor(ui.CursorPointer).Disabled(disabled).
		Label(label).Tooltip(tip).
		OnClick(onClick)
	bg := ui.Transparent
	col := t.Text
	pose := ui.Pose{}
	if disabled {
		col = s.inkDisabled
	} else if btn.Pressed() {
		bg = s.glassActive
		pose = ui.Pose{Scale: 0.92}
	} else if btn.Hovered() {
		bg = s.glassHover
	}
	btn.Background(bg).Transition(theme.ColorEase).AnimatePose(pose, ui.Snappy).Children(func() {
		ui.Icon(c, ic).FontSize(13.5).TextColor(col)
	})
}

func dockZoomGroup(a *state.Browser, c *ui.Context, t *ui.Theme, s loupeStyle) {
	zoom := max(state.PreviewMinZoom, a.Preview.Zoom)
	zoomed := zoom > state.PreviewMinZoom+0.001
	hasImage := a.PreviewBitmap() != nil

	ui.Row(c.Key("dock-zoom-group")).AlignItems(ui.Center).Gap(1).Children(func() {
		dockIconBtn(c, t, s, "zoom-out", icons.Minus, "缩小", "缩小 (-)", !hasImage || !zoomed, func() {
			a.StepPreviewZoom(1 / 1.25)
		})

		pct := int(math.Round(float64(zoom * 100)))
		resetBtn := ui.ButtonBase(c.Key("zoom-reset")).MinWidth(46).Height(30).Padding(0, 7).Radius(999).
			Center().Cursor(ui.CursorPointer).Disabled(!hasImage || !zoomed).
			Label("重置缩放").Tooltip("还原适应窗口 (0)").
			OnClick(a.ResetPreviewView)
		resetBg := ui.Transparent
		resetCol := t.TextMuted
		if zoomed {
			resetCol = s.cobaltInk
			resetBg = s.cobaltSoft
			if resetBtn.Hovered() {
				resetBg = s.cobaltSoftHover
			}
		}
		resetBtn.Background(resetBg).Transition(theme.ColorEase).Children(func() {
			ui.Text(c, fmt.Sprintf("%d%%", pct)).FontSize(11.5).FontWeight(600).
				TextColor(resetCol).SingleLine().
				ContentTransition(ui.ContentTransition{Numeric: true})
		})

		dockIconBtn(c, t, s, "zoom-in", icons.Plus, "放大", "放大 (+)", !hasImage || zoom >= state.PreviewMaxZoom-0.01, func() {
			a.StepPreviewZoom(1.25)
		})
	})
}

func dockVideoGroup(a *state.Browser, c *ui.Context, t *ui.Theme, p theme.Palette, s loupeStyle, photo library.Photo, winW float32) {
	dur := a.Preview.VideoDuration
	if dur <= 0 {
		dur = photo.Duration
	}
	cur := max(0, a.Preview.VideoTime)
	if dur > 0 && cur > dur {
		cur = dur
	}
	frac := float32(0)
	if dur > 0 {
		frac = float32(max(0, min(1, cur/dur)))
	}
	disabled := !a.VideoControlsEnabled()

	scrubW := float32(92)
	if winW > 0 && winW <= 600 {
		scrubW = 64
	}

	ui.Row(c.Key("dock-video-group")).AlignItems(ui.Center).Gap(6).Padding(0, 4, 0, 1).Children(func() {
		playIcon := icons.Play
		if a.Preview.VideoPlaying {
			playIcon = icons.Pause
		}
		dockIconBtn(c, t, s, "video-play", playIcon, "播放或暂停", "播放 / 暂停 (空格)", disabled, a.ToggleVideoPlayback)

		// Interactive inline progress scrubber.
		scrub := ui.Row(c.Key("video-scrub")).Width(scrubW).Height(22).AlignItems(ui.Center).
			Cursor(ui.CursorPointer).Disabled(disabled || dur <= 0).
			Role(ui.RoleSlider).Label("视频进度").Range(0, max(1, dur), cur)
		scrubbing := ui.Local(scrub, "video-scrubbing", func() bool { return false })
		seekFromX := func(x float32) {
			if dur <= 0 || scrubW <= 0 {
				return
			}
			f := max(float32(0), min(float32(1), x/scrubW))
			a.SeekVideo(float64(f) * dur)
		}
		scrub.HandleInput(func(ev ui.InputEvent) bool {
			if disabled || dur <= 0 {
				return false
			}
			switch ev.Kind {
			case ui.InputPointerDown:
				if ev.Button != 0 {
					return false
				}
				*scrubbing = true
				seekFromX(ev.X)
				return true
			case ui.InputPointerMove:
				if *scrubbing {
					seekFromX(ev.X)
					return true
				}
				return false
			case ui.InputPointerUp:
				if *scrubbing {
					*scrubbing = false
					return true
				}
				return false
			default:
				return false
			}
		})
		scrub.Children(func() {
			ui.Box(c).FillWidth().Height(3.5).Radius(999).Clip().Background(p.HairlineStrong).Children(func() {
				ui.Box(c).WidthPercent(frac * 100).FillHeight().Radius(999).Background(p.Cobalt)
			})
		})

		durLabel := "--:--"
		if dur > 0 {
			durLabel = formatVideoClock(dur)
		}
		ui.Text(c, formatVideoClock(cur)+" / "+durLabel).
			FontSize(11).MinWidth(70).TextAlign(ui.Center).TextColor(p.InkSecondary).SingleLine()

		muteIcon := icons.Volume
		if a.Preview.VideoMuted {
			muteIcon = icons.VolumeMute
		}
		dockIconBtn(c, t, s, "video-mute", muteIcon, "静音切换", "音量开关", disabled, a.ToggleVideoMute)
	})
}

func dockSelectButton(a *state.Browser, c *ui.Context, t *ui.Theme, p theme.Palette, s loupeStyle) {
	targetIdx := a.Preview.Photo
	if a.Cull.Review.Active {
		targetIdx = a.FocusedReviewPhotoIdx()
	}
	selected := a.IsSelected(targetIdx)
	selCount := len(a.Selected)
	label := "选择"
	if selected {
		label = "已选"
	}

	btn := ui.ButtonBase(c.Key("dock-select")).Height(30).Padding(0, 11, 0, 9).Radius(999).
		AlignItems(ui.Center).Gap(5).Shrink(0).Cursor(ui.CursorPointer).
		Label(label).Tooltip("选择 / 取消选择 (S)").
		AccessSelected(selected).
		OnClick(func() {
			if a.Cull.Review.Active {
				a.ToggleReviewSelection(c.Now())
			} else {
				a.TogglePreviewSelection(c.Now())
			}
		})

	pose := ui.Pose{}
	if btn.Pressed() {
		pose = ui.Pose{Scale: 0.95}
	}

	if selected {
		btn.Material(glass.Glass{Tint: s.glassAccent, Interactive: true}).
			InsetShadow(0, 1, 0, 0, ui.RGBA(255, 255, 255, 0.28)).
			Shadow(0, 4, 16, 0, s.glassAccentShd).
			AnimatePose(pose, ui.Snappy).
			Children(func() {
				ui.Icon(c, icons.Check).FontSize(13).TextColor(p.GlassText)
				ui.Text(c, label).FontSize(12).FontWeight(600).TextColor(p.GlassText).SingleLine()
				if selCount > 0 {
					ui.Box(c).Padding(1, 5).Radius(999).Margin(0, 0, 0, 1).
						Background(ui.RGBA(255, 255, 255, 0.22)).Children(func() {
						ui.Text(c, fmt.Sprint(selCount)).FontSize(10.5).FontWeight(650).
							TextColor(p.GlassText).SingleLine().
							ContentTransition(ui.ContentTransition{Numeric: true})
					})
				}
			})
	} else {
		bg := ui.Transparent
		if btn.Pressed() {
			bg = s.glassActive
		} else if btn.Hovered() {
			bg = s.glassHover
		}
		btn.Background(bg).Transition(theme.ColorEase).AnimatePose(pose, ui.Snappy).
			Children(func() {
				ui.Icon(c, icons.Check).FontSize(13).TextColor(t.Text)
				ui.Text(c, label).FontSize(12).FontWeight(600).TextColor(t.Text).SingleLine()
				if selCount > 0 {
					ui.Box(c).Padding(1, 5).Radius(999).Margin(0, 0, 0, 1).
						Background(s.cobaltSoft).Children(func() {
						ui.Text(c, fmt.Sprint(selCount)).FontSize(10.5).FontWeight(650).
							TextColor(p.Cobalt).SingleLine().
							ContentTransition(ui.ContentTransition{Numeric: true})
					})
				}
			})
	}
}

func filmstripWindow(cur, total int, winW float32) (start, end int) {
	if total <= 0 {
		return 0, 0
	}
	availW := float32(760)
	if winW > 0 {
		availW = min(availW, max(float32(180), winW-48))
	}
	maxThumbs := max(3, min(13, int((availW-10)/57)))
	if total <= maxThumbs {
		return 0, total
	}
	if cur < 0 {
		cur = 0
	}
	start = cur - maxThumbs/2
	if start < 0 {
		start = 0
	}
	if start+maxThumbs > total {
		start = total - maxThumbs
	}
	return start, start + maxThumbs
}

func filmstripDrawer(a *state.Browser, c *ui.Context, t *ui.Theme, p theme.Palette, s loupeStyle, anchor ui.Element, winW float32) {
	if a.Cull.Review.Active {
		if !a.Preview.FilmstripOpen || a.Preview.Pure {
			return
		}
		ui.Row(c.Key("burst-filmstrip-wrap")).Absolute().Left(16).Right(16).Bottom(54).
			Justify(ui.Center).AlignItems(ui.Center).PassThrough().Children(func() {
			panel := ui.Box(c.Key("burst-filmstrip-panel")).Padding(5).Radius(14).
				Material(glass.Glass{Tint: s.glassTint}).
				Border(1, s.glassBorder).
				InsetShadow(0, 1, 0, 0, s.glassSpecular).
				Shadow(0, 12, 30, 0, s.glassShadow).
				Role(ui.RoleList).Label("快速切换照片")
			panel.HandleInput(func(ev ui.InputEvent) bool {
				if ev.Kind == ui.InputScroll && !ev.Momentum {
					delta := ev.DX
					if delta == 0 {
						delta = ev.DY
					}
					if delta > 8 {
						a.StepPreview(1)
						return true
					}
					if delta < -8 {
						a.StepPreview(-1)
						return true
					}
				}
				return false
			})
			panel.Children(func() {
				filmstripThumbRow(a, c, t, p, winW)
			})
		})
		return
	}
	ui.PopoverBase(c, anchor, &a.Preview.FilmstripOpen, func(panel ui.Element) {
		entered := ui.Local(panel, "filmstrip-entered", func() bool { return false })
		pose := ui.Pose{}
		if !*entered {
			pose, *entered = ui.Pose{Y: 6, Scale: 0.96, Fade: 1}, true
			c.Invalidate()
		}
		panel.AttachTo(anchor, ui.AnchorTop, ui.AnchorBottom).Margin(0, 0, 10, 0).
			Padding(5).Radius(14).
			Material(glass.Glass{Tint: s.glassTint}).
			Border(1, s.glassBorder).
			InsetShadow(0, 1, 0, 0, s.glassSpecular).
			Shadow(0, 12, 30, 0, s.glassShadow).
			AnimatePose(pose, ui.Snappy).
			Role(ui.RoleList).Label("快速切换照片")

		panel.HandleInput(func(ev ui.InputEvent) bool {
			if ev.Kind == ui.InputScroll && !ev.Momentum {
				delta := ev.DX
				if delta == 0 {
					delta = ev.DY
				}
				if delta > 8 {
					a.StepPreview(1)
					return true
				}
				if delta < -8 {
					a.StepPreview(-1)
					return true
				}
			}
			return false
		})

		filmstripThumbRow(a, c, t, p, winW)
	})
}

func filmstripThumbRow(a *state.Browser, c *ui.Context, t *ui.Theme, p theme.Palette, winW float32) {
	stripList := a.Filtered
		curIdx := a.Preview.At
		inBurst := a.Cull.Review.Active && len(a.Cull.Review.PhotoIndices) > 0
		var burstGroupID, recID string
		if inBurst {
			stripList = a.Cull.Review.PhotoIndices
			curIdx = a.Cull.Review.ActiveFrame
			burstGroupID = a.Cull.Review.GroupID
			if g := a.BurstGroupByID(burstGroupID); g != nil {
				recID = g.RecommendedID
			}
		}

		start, end := filmstripWindow(curIdx, len(stripList), winW)
		indices := make([]int, 0, end-start)
		for pos := start; pos < end; pos++ {
			indices = append(indices, stripList[pos])
		}
		a.RequestFilmstripThumbnails(indices)

		ui.Row(c).AlignItems(ui.Center).Gap(5).Children(func() {
			for pos := start; pos < end; pos++ {
				photoIdx := stripList[pos]
				itemPhoto := a.Photos[photoIdx]
				isCurrent := pos == curIdx
				isBase := inBurst && a.Cull.Review.CompareMode && pos == a.Cull.Review.BaseFrame
				isRec := inBurst && recID != "" && itemPhoto.ID == recID
				isSelected := a.IsSelected(photoIdx)
				targetPos := pos

				tip := itemPhoto.Name + " (" + itemPhoto.Kind + ")"
				if inBurst {
					if reason := a.FrameReason(burstGroupID, itemPhoto.ID); reason != "" {
						tip += " · " + reason
					}
				}
				thumb := ui.ButtonBase(c.Key(itemPhoto.ID)).Size(56, 38).Radius(8).Clip().Shrink(0).
					Cursor(ui.CursorPointer).Background(p.PhotoBg).
					Role(ui.RoleListItem).Label(itemPhoto.Name).
					Tooltip(tip).
					AccessSelected(isCurrent).
					OnClick(func() {
						if inBurst {
							a.JumpBurstFrame(targetPos)
						} else {
							a.JumpPreview(targetPos)
						}
					})

				bdr := ui.Transparent
				op := float32(0.68)
				thumbPose := ui.Pose{}
				if isCurrent {
					bdr = t.Text
					op = 1.0
				} else if isBase {
					bdr = p.Amber
					op = 0.94
				} else if thumb.Hovered() {
					op = 0.94
					thumbPose = ui.Pose{Y: -1}
				}
				thumb.Border(1.5, bdr).Opacity(op).Transition(theme.ColorEase).
					AnimatePose(thumbPose, ui.Snappy).
					Children(func() {
						if bmp := a.Thumbnails.Bitmap(itemPhoto.ID); bmp != nil {
							ui.Image(c, bmp).Fill().Fit(ui.Cover)
						} else {
							ui.Box(c).Fill().Center().Background(p.ShimmerBase).Children(func() {
								icons.Logo(c, 19)
							})
						}
						if isSelected {
							ui.Box(c).Absolute().Right(3).Top(3).Size(7, 7).Radius(999).PassThrough().
								Background(p.Cobalt).
								Border(1.5, ui.RGBA(255, 255, 255, 0.90))
						}
						if isRec {
							ui.Box(c).Absolute().Left(3).Top(3).Padding(0, 3).Radius(4).PassThrough().
								Background(ui.RGBA(18, 18, 22, 0.78)).Children(func() {
								ui.Text(c, "★").FontSize(8.5).TextColor(p.Amber).SingleLine()
							})
						}
						if inBurst {
							if sharp, ok := a.FrameSharpness(itemPhoto.ID); ok {
								barCol := p.Emerald
								if sharp < 55 {
									barCol = t.Danger
								} else if sharp < 78 {
									barCol = p.Amber
								}
								wFrac := max(float32(0.15), min(float32(1.0), float32(sharp/100)))
								ui.Box(c).Absolute().Left(0).Bottom(0).Height(2.5).Width(56*wFrac).PassThrough().
									Background(barCol)
							}
						}
						if itemPhoto.IsVideo() {
							ui.Box(c).Absolute().Left(3).Bottom(3).Size(13, 13).Radius(4).Center().PassThrough().
								Background(ui.RGBA(0, 0, 0, 0.64)).Children(func() {
								ui.Icon(c, icons.Play).FontSize(8).TextColor(ui.Hex("#FFFFFF"))
							})
						}
					})
			}
		})
}
