package preview

import (
	"fmt"
	"math"
	"path/filepath"

	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/ui"
	"lightdesk/internal/library"
	"lightdesk/internal/ui/format"
	"lightdesk/internal/ui/icons"
	"lightdesk/internal/ui/state"
	"lightdesk/internal/ui/theme"
)

func shortPhotoTime(photo library.Photo) string {
	if len(photo.Taken) >= 16 {
		return photo.Taken[:16]
	}
	if photo.Taken != "" {
		return photo.Taken
	}
	return photo.Name
}

func topChrome(a *state.Browser, c *ui.Context, t *ui.Theme, p theme.Palette, s loupeStyle, photo library.Photo, winW float32, showTop bool) {
	bar := c.TitleBar()
	leftSafe := max(bar.Left+10, 88)
	rightSafe := max(bar.Right+10, 88)
	justify := ui.Center
	if winW > 0 && winW <= 600 {
		leftSafe = max(bar.Left+8, 12)
		rightSafe = max(bar.Right+10, 84)
		justify = ui.Start
	}

	topPose := ui.Pose{}
	if !showTop {
		topPose = ui.Pose{Y: -6, Fade: 1}
	}

	// Top centered 28px Time-Only Whisper Capsule floating directly over the photo.
	var capsule ui.Element
	wrap := ui.Row(c.Key("whisper-top-wrap")).Absolute().Top(11).Left(leftSafe).Right(rightSafe).
		Height(28).Justify(justify).AlignItems(ui.Center).PassThrough().
		AnimatePose(topPose, ui.Snappy)
	wrap.Children(func() {
		tip := "查看文件详情 (I)"
		if a.Preview.MetaOpen {
			tip = ""
		}
		capsule = ui.ButtonBase(c.Key("whisper-capsule")).Height(28).Padding(0, 9, 0, 12).Radius(999).
			AlignItems(ui.Center).Gap(5).Cursor(ui.CursorPointer).
			IgnoreInput(!showTop).
			Label("查看文件详情").Tooltip(tip).
			AccessSelected(a.Preview.MetaOpen).
			OnClick(func() { a.SetPreviewMetaOpen(!a.Preview.MetaOpen) })

		bdr := ui.Transparent
		if a.Preview.MetaOpen {
			bdr = p.HairlineStrong
		}

		capsule.Material(glass.Glass{Style: glass.Clear, Tint: s.chromeTint, Interactive: true}).
			Border(1, bdr).
			Shadow(0, 4, 16, 0, s.glassShadow).
			Transition(theme.ColorEase).
			Children(func() {
				ui.Text(c, shortPhotoTime(photo)).FontSize(12).FontWeight(560).
					TextColor(t.Text).SingleLine().
					ContentTransition(ui.ContentTransition{Morph: true})
				rotPose := ui.Pose{}
				if a.Preview.MetaOpen {
					rotPose = ui.Pose{Rotate: 180}
				}
				ui.Icon(c, icons.ChevronDown).FontSize(12.5).TextColor(t.Text).
					AnimatePose(rotPose, ui.Snappy)
			})
	})

	// Anchored downward EXIF / File Metadata Popover below the Time Capsule.
	metaPopover(a, c, t, p, s, photo, capsule, winW)

	// Top-left Burst Review controls (group stepper + Single/Compare toggle).
	if a.Cull.Review.Active {
		r := &a.Cull.Review
		ui.Row(c.Key("burst-review-top")).Absolute().Top(10).Left(max(bar.Left+10, 14)).
			Height(30).Padding(2, 6).Radius(999).AlignItems(ui.Center).Gap(4).
			IgnoreInput(!showTop).
			Material(glass.Glass{Style: glass.Clear, Tint: s.chromeTint}).
			Border(1, s.glassBorder).
			Shadow(0, 4, 16, 0, s.glassShadow).
			AnimatePose(topPose, ui.Snappy).Children(func() {
			prevBtn := ui.ButtonBase(c.Key("burst-prev-group")).Size(24, 24).Radius(999).Center().
				Cursor(ui.CursorPointer).Disabled(r.GroupIndex <= 0).Label("上一组").Tooltip("上一组连拍 ([)").
				OnClick(func() { a.StepBurstGroup(-1) })
			prevBtn.Children(func() {
				col := t.Text
				if r.GroupIndex <= 0 {
					col = s.inkDisabled
				}
				ui.Icon(c, icons.ChevronLeft).FontSize(12).TextColor(col)
			})
			ui.Text(c, fmt.Sprintf("第 %d/%d 组", r.GroupIndex+1, max(1, r.GroupCount))).
				FontSize(11.5).FontWeight(600).TextColor(t.Text).SingleLine()
			nextBtn := ui.ButtonBase(c.Key("burst-next-group")).Size(24, 24).Radius(999).Center().
				Cursor(ui.CursorPointer).Disabled(r.GroupIndex+1 >= r.GroupCount).Label("下一组").Tooltip("下一组连拍 (])").
				OnClick(func() { a.StepBurstGroup(1) })
			nextBtn.Children(func() {
				col := t.Text
				if r.GroupIndex+1 >= r.GroupCount {
					col = s.inkDisabled
				}
				ui.Icon(c, icons.ChevronRight).FontSize(12).TextColor(col)
			})

			ui.Box(c).Size(1, 14).Background(p.HairlineStrong)

			cmpLabel := "双图对比"
			cmpBg := ui.Transparent
			cmpFg := t.Text
			if r.CompareMode {
				cmpBg = s.cobaltSoft
				cmpFg = s.cobaltInk
			}
			cmpBtn := ui.ButtonBase(c.Key("burst-compare-toggle")).Height(24).Padding(0, 8).Radius(999).
				AlignItems(ui.Center).Cursor(ui.CursorPointer).
				Label(cmpLabel).Tooltip("切换单图 / 双图同步对比 (C)").
				AccessSelected(r.CompareMode).
				OnClick(a.ToggleBurstCompareMode)
			cmpBtn.Background(cmpBg).Children(func() {
				ui.Text(c, cmpLabel).FontSize(11).FontWeight(600).TextColor(cmpFg).SingleLine()
			})
		})
	}

	// Top-right minimal 30px Orb Pair: Pure Fullscreen + Close.
	orbs := ui.Row(c.Key("top-right-orbs")).Absolute().Top(10).Right(max(bar.Right+10, 14)).
		AlignItems(ui.Center).Gap(6).
		IgnoreInput(!showTop).
		AnimatePose(topPose, ui.Snappy)
	orbs.Children(func() {
		pureTip := "纯净全屏 (H)"
		if a.Preview.Pure {
			pureTip = "退出纯净全屏 (H / Esc)"
		}
		topOrbButton(c, t, s, "pure-orb", icons.Fullscreen, "纯净全屏", pureTip, a.Preview.Pure, !showTop, func() {
			a.SetPreviewPure(!a.Preview.Pure, c.Now())
		})

		closeTip := "关闭预览 (Esc / 空格)"
		if photo.IsVideo() {
			closeTip = "关闭预览 (Esc)"
		}
		topOrbButton(c, t, s, "close-orb", icons.Close, "关闭预览", closeTip, false, !showTop, a.ClosePreview)
	})
}

func topOrbButton(c *ui.Context, t *ui.Theme, s loupeStyle, key string, ic *ui.SVG, label, tip string, active, hidden bool, onClick func()) {
	btn := ui.ButtonBase(c.Key(key)).Size(30, 30).Radius(999).Center().
		Cursor(ui.CursorPointer).IgnoreInput(hidden).
		Label(label).Tooltip(tip).AccessSelected(active).
		OnClick(onClick)
	tint := s.overlayGlass
	bdr := s.glassBorder
	iconCol := t.Text
	if active {
		tint = s.cobaltSoft
		bdr = s.cobaltBorder
		iconCol = s.cobaltInk
	} else if btn.Hovered() {
		tint = s.glassElevated
	}
	pose := ui.Pose{}
	if btn.Pressed() {
		pose = ui.Pose{Scale: 0.94}
	}
	btn.Material(glass.Glass{Tint: tint, Interactive: true}).
		Border(1, bdr).
		InsetShadow(0, 1, 0, 0, s.glassSpecular).
		Shadow(0, 10, 28, 0, s.glassShadow).
		Transition(theme.ColorEase).
		AnimatePose(pose, ui.Snappy).
		Children(func() {
			ui.Icon(c, ic).FontSize(14).TextColor(iconCol)
		})
}

func metaPopover(a *state.Browser, c *ui.Context, t *ui.Theme, p theme.Palette, s loupeStyle, photo library.Photo, anchor ui.Element, winW float32) {
	popW := float32(318)
	if winW > 0 {
		popW = min(popW, max(float32(220), winW-24))
	}
	ui.PopoverBase(c, anchor, &a.Preview.MetaOpen, func(panel ui.Element) {
		entered := ui.Local(panel, "meta-pop-entered", func() bool { return false })
		pose := ui.Pose{}
		if !*entered {
			pose, *entered = ui.Pose{Y: -6, Scale: 0.97, Fade: 1}, true
			c.Invalidate()
		}
		panel.AttachTo(anchor, ui.AnchorBottom, ui.AnchorTop).Margin(7, 0, 0, 0).
			Width(popW).Padding(12, 15).Radius(14).
			Material(glass.Glass{Tint: s.popoverTint, Clarity: 0.08}).
			Border(1, s.glassBorder).
			InsetShadow(0, 1, 0, 0, s.glassSpecular).
			Shadow(0, 14, 34, 0, s.glassShadow).
			AnimatePose(pose, ui.Snappy).
			Label("文件详情")

		ui.Column(c).FillWidth().Gap(0).Children(func() {
			// Popover header: filename + format badge.
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Padding(0, 0, 9, 0).Children(func() {
				ui.Text(c, photo.Name).Grow(1).MinWidth(0).FontSize(12.5).FontWeight(600).
					TextColor(t.Text).SingleLine().TruncateMiddle()
				formatBadge(c, p, photo.Kind)
			})
			ui.Box(c).FillWidth().Height(1).Margin(0, 0, 9, 0).Background(p.Hairline)

			// Key-value metadata rows.
			ui.Column(c).FillWidth().Gap(7).Children(func() {
				taken := photo.Taken
				if taken == "" {
					taken = "—"
				}
				metaRow(c, t, p, "拍摄时间", taken)

				if dim := formatDimensions(a, photo); dim != "" {
					metaRow(c, t, p, "分辨率", dim)
				}

				if photo.IsVideo() {
					if photo.AssetID == "" {
						metaRow(c, t, p, "时长与大小", format.Duration(photo.Duration)+" · "+format.Bytes(photo.Size))
					} else {
						metaRow(c, t, p, "视频时长", format.Duration(photo.Duration))
					}
				} else if photo.AssetID == "" {
					metaRow(c, t, p, "文件大小", format.Bytes(photo.Size))
				}

				if details, ok := a.PreviewDetails(photo.ID); ok && details.Camera != "" {
					metaRow(c, t, p, "相机与镜头", details.Camera)
				}

				location := ""
				if photo.AssetID != "" {
					location = a.SystemAlbumTitle()
				} else if photo.Path != "" {
					location = filepath.Dir(photo.Path)
				}
				if location != "" {
					metaRow(c, t, p, "存储位置", location)
				}
			})
		})
	})
}

func formatDimensions(a *state.Browser, photo library.Photo) string {
	var w, h int
	var fps float64
	if d, ok := a.PreviewDetails(photo.ID); ok {
		w, h, fps = d.Width, d.Height, d.FrameRate
	}
	if w <= 0 || h <= 0 {
		w, h = photo.Width, photo.Height
	}
	if (w <= 0 || h <= 0) && !photo.IsVideo() {
		if bmp := a.Preview.Image; bmp != nil {
			w, h = bmp.Size()
		}
	}
	if w <= 0 || h <= 0 {
		if a.PreviewDetailsLoading(photo.ID) {
			return "读取中…"
		}
		return ""
	}
	dim := fmt.Sprintf("%d × %d", w, h)
	if photo.IsVideo() && fps > 0 {
		if math.Abs(fps-math.Round(fps)) < 0.05 {
			dim += fmt.Sprintf(" · %.0f fps", math.Round(fps))
		} else {
			dim += fmt.Sprintf(" · %.2f fps", fps)
		}
	}
	return dim
}

func metaRow(c *ui.Context, t *ui.Theme, p theme.Palette, key, value string) {
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(10).Children(func() {
		ui.Text(c, key).Width(64).Shrink(0).FontSize(11.5).FontWeight(450).TextColor(p.InkSecondary).SingleLine()
		ui.Text(c, value).Grow(1).MinWidth(0).FontSize(11.5).TextColor(t.Text).
			TextAlign(ui.End).SingleLine().TruncateMiddle().Tooltip(value)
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
	ui.Box(c).Shrink(0).Padding(2, 6).Radius(999).Background(bg).Children(func() {
		ui.Text(c, kind).FontSize(9.5).Bold().TextColor(fg).SingleLine()
	})
}

func edgeNavChevrons(a *state.Browser, c *ui.Context, t *ui.Theme, s loupeStyle, winH float32, nearLeft, nearRight bool) {
	topY := max(float32(56), (winH-36)/2)
	edgeMotion := ui.ElementTransition{
		Animation: &ui.Snappy,
		Enter:     &ui.Motion{Scale: 0.94, Opacity: 0},
		Exit:      &ui.Motion{Scale: 0.94, Opacity: 0},
	}

	if nearLeft && a.Preview.At > 0 {
		btn := ui.ButtonBase(c.Key("edge-nav-prev")).Absolute().Top(topY).Left(16).
			Size(36, 36).Radius(999).Center().Cursor(ui.CursorPointer).
			Label("快捷上一张").Tooltip("上一张 (←)").
			Transition(edgeMotion).
			OnClick(func() { a.StepPreview(-1) })
		styleEdgeNavBtn(c, t, s, btn, icons.ChevronLeft)
	}

	if nearRight && a.Preview.At >= 0 && a.Preview.At+1 < len(a.Filtered) {
		btn := ui.ButtonBase(c.Key("edge-nav-next")).Absolute().Top(topY).Right(16).
			Size(36, 36).Radius(999).Center().Cursor(ui.CursorPointer).
			Label("快捷下一张").Tooltip("下一张 (→)").
			Transition(edgeMotion).
			OnClick(func() { a.StepPreview(1) })
		styleEdgeNavBtn(c, t, s, btn, icons.ChevronRight)
	}
}

func styleEdgeNavBtn(c *ui.Context, t *ui.Theme, s loupeStyle, btn ui.Element, ic *ui.SVG) {
	tint := s.glassTint
	pose := ui.Pose{}
	if btn.Pressed() {
		tint = s.glassElevated
		pose = ui.Pose{Scale: 0.95}
	} else if btn.Hovered() {
		tint = s.glassElevated
		pose = ui.Pose{Scale: 1.06}
	}
	btn.Material(glass.Glass{Tint: tint, Interactive: true}).
		Border(1, s.glassBorder).
		InsetShadow(0, 1, 0, 0, s.glassSpecular).
		Shadow(0, 10, 28, 0, s.glassShadow).
		Opacity(0.92).
		AnimatePose(pose, ui.Snappy).
		Children(func() {
			ui.Icon(c, ic).FontSize(16).TextColor(t.Text)
		})
}
