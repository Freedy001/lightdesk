package sidebar

import (
	"fmt"
	"math"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/ui"
	"lightdesk/internal/search"
	"lightdesk/internal/server/platform"
	ldsync "lightdesk/internal/sync"
	"lightdesk/internal/ui/icons"
	"lightdesk/internal/ui/state"
	"lightdesk/internal/ui/theme"
)

type ringGlyph int

const (
	ringGlyphNone ringGlyph = iota
	ringGlyphPause
	ringGlyphAlert
)

type ringSpec struct {
	frac          float64
	indeterminate bool
	pulse         bool
	glyph         ringGlyph
	color         ui.Color
}

func View(a *state.Browser, c *ui.Context, t *ui.Theme, p theme.Palette, vibrant bool) {
	bar := c.TitleBar()
	topPad := max(bar.Bottom+8, 16)

	side := ui.Column(c).Width(state.SidebarWidth).Shrink(0).FillHeight().
		Padding(topPad, 0, 0, 0)
	if !vibrant {
		side.Background(p.SidebarBg)
	}
	side.Children(func() {
		// Brand header + draggable window title region
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(9).Padding(2, 14, 10, 14).DragWindow().Children(func() {
			icons.Logo(c, 24)
			ui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
				ui.Text(c, state.AppName).FontSize(13).FontWeight(650).SingleLine()
				ui.Text(c, "光桌照片库").FontSize(10.5).TextColor(t.TextMuted).SingleLine()
			})
		})

		// Quiet source selector + quick action pair
		name, path := "选择相机或文件夹", "打开本地文件夹或相机磁盘"
		if a.Root != "" {
			name, path = filepath.Base(a.Root), a.Root
		}
		if a.SystemPhotos.Active {
			name, path = state.SystemPhotosName, "Apple「照片」"
		}
		ui.Column(c).FillWidth().Padding(0, 11, 11, 11).Gap(7).Children(func() {
			pickBtn := ui.ButtonBase(c).FillWidth().Padding(6.5, 9).Radius(8).
				AlignItems(ui.Center).Gap(6).Cursor(ui.CursorPointer).Label("选择照片来源").
				Disabled(a.Task != "" || a.Picking).Tooltip(path)
			pickBg := p.SidebarCardBg
			if pickBtn.Hovered() && a.Task == "" && !a.Picking {
				pickBg = p.CardHoverBg
			}
			pickBtn.Background(pickBg).Border(1, p.Hairline).
				Transition(theme.ColorEase).Children(func() {
				ui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
					ui.Text(c, name).FontSize(12.5).FontWeight(600).SingleLine().TruncateMiddle()
					ui.Text(c, path).FontSize(10).TextColor(t.TextMuted).SingleLine().TruncateMiddle()
				})
				ui.Icon(c, icons.ChevronUpDown).FontSize(12.5).TextColor(t.TextMuted)
			})
			pickBtn.PopoverMenuButton(func(m *ui.Menu) {
				m.MaxWidth(520)
				if m.Item("选择新目录…").Chosen() {
					a.PickFolder(true, nil)
				}
				if platform.SupportsNativeMedia && m.Item(state.SystemPhotosName).Checked(a.SystemPhotos.Active).Chosen() {
					a.OpenSystemPhotos()
				}
				if len(a.History.Paths) > 0 {
					m.Separator()
				}
				for _, recent := range a.History.Paths {
					if m.Item(recent).Checked(recent == a.Root).Chosen() {
						a.Scan(recent)
					}
				}
			})

			chipButton(c, p, icons.Camera, "连接 A7C", state.DefaultSource, false, a.Task != "" || a.Picking, func() {
				a.Scan(state.DefaultSource)
			}).FillWidth()
		})

		ui.Box(c).FillWidth().Height(1).Background(p.Hairline)

		// Library navigation
		ui.Column(c).FillWidth().Padding(9, 10, 5, 10).Gap(7).Children(func() {
			if a.SystemPhotos.Active {
				systemAlbums(a, c, t, p)
				dateButton(a, c, t, p, "", "所有日期", len(a.Photos))
				return
			}
			dateButton(a, c, t, p, "", "全部照片", max(a.ScanTotal, len(a.Photos)))
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(4).Padding(0, 2).Children(func() {
				Tabs(a, c, t)
				if a.SidebarTab == state.DatesTab {
					label := fmt.Sprintf("%d 天", len(a.Dates))
					if n := len(a.SelectedDates); n > 1 {
						label = fmt.Sprintf("已选 %d 天", n)
					}
					ui.Text(c, label).Grow(1).MinWidth(0).SingleLine().TextAlign(ui.End).
						FontSize(10.5).TextColor(p.InkFaint).
						ContentTransition(ui.ContentTransition{Numeric: true})
				}
			})
		})

		ui.Column(c).Grow(1).MinHeight(0).FillWidth().Padding(0, 10, 8, 10).Children(func() {
			if a.SidebarTab == state.FoldersTab {
				folderTree(a, c, t, p)
			} else {
				dateList(a, c, t, p)
			}
		})

		// Bottom-left Settings Bar & Concentric Activity Rings (Scan / Vector Index / Model Download)
		bottomSettingsBar(a, c, t, p)
	})
}

func bottomSettingsBar(a *state.Browser, c *ui.Context, t *ui.Theme, p theme.Palette) {
	s := &a.Search
	ui.Box(c).FillWidth().Height(1).Background(p.Hairline)
	bar := ui.Row(c).FillWidth().Padding(8, 10).Gap(6).AlignItems(ui.Center)

	const completionDuration = 3 * time.Second
	lastDoneSeq := ui.Local(bar, "last-index-completion", func() uint64 { return 0 })
	completedUntil := ui.Local(bar, "index-completed-until", func() time.Time { return time.Time{} })
	modelPhase := a.ModelIndexPhase()
	if modelPhase != state.ModelIndexComplete {
		*completedUntil = time.Time{}
	} else if s.IndexCompletedSeq != *lastDoneSeq {
		*completedUntil = c.Now().Add(completionDuration)
	}
	*lastDoneSeq = s.IndexCompletedSeq
	showIndexCheck := modelPhase == state.ModelIndexComplete && c.Now().Before(*completedUntil)
	if showIndexCheck {
		c.After(completedUntil.Sub(c.Now()))
	} else if modelPhase == state.ModelIndexComplete {
		modelPhase = state.ModelIndexNone
	}

	lastSyncSeq := ui.Local(bar, "last-sync-completion", func() uint64 { return 0 })
	syncCompletedUntil := ui.Local(bar, "sync-completed-until", func() time.Time { return time.Time{} })
	if a.Sync.Snapshot.Phase != ldsync.PhaseIdle {
		*syncCompletedUntil = time.Time{}
	} else if a.Sync.Snapshot.CompletedSeq != *lastSyncSeq && a.Sync.Snapshot.CompletedSeq > 0 {
		*syncCompletedUntil = c.Now().Add(completionDuration)
	}
	*lastSyncSeq = a.Sync.Snapshot.CompletedSeq
	showSyncCheck := a.Sync.Snapshot.Phase == ldsync.PhaseIdle && c.Now().Before(*syncCompletedUntil)
	if showSyncCheck {
		c.After(syncCompletedUntil.Sub(c.Now()))
	}

	showCheck := showIndexCheck || showSyncCheck
	showIndicator := showCheck || a.IndexIndicatorVisible()
	background := s.BackgroundIndexes()
	if !showIndicator {
		s.IndexPopoverOpen = false
	}

	bar.Children(func() {
		// Settings button
		settingsBtn := ui.ButtonBase(c).Grow(1).MinWidth(0).Padding(7, 9).Radius(9).
			AlignItems(ui.Center).Gap(8).Cursor(ui.CursorPointer).
			Label("设置").Tooltip("打开模型、选片、云盘同步与环境设置").
			OnClick(func() {
				s.IndexPopoverOpen = false
				a.OpenSearchSettings()
			})
		bg := ui.Transparent
		if settingsBtn.Pressed() {
			bg = p.PillBg
		} else if settingsBtn.Hovered() {
			bg = p.SurfaceHover
		}
		settingsBtn.Background(bg).Transition(theme.ColorEase).Children(func() {
			ui.Icon(c, icons.Settings).FontSize(15).TextColor(p.InkSecondary)
			ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
				ui.Text(c, "设置").FontSize(12.5).FontWeight(550).TextColor(t.Text).SingleLine()
				ui.Text(c, a.SidebarBottomCaption()).FontSize(10.5).TextColor(t.TextMuted).SingleLine().TruncateMiddle()
			})
			dotCol := p.Amber
			switch {
			case a.SyncConflictCount() > 0:
				dotCol = p.Amber
			case a.Sync.Snapshot.Phase == ldsync.PhaseError:
				dotCol = t.Danger
			case a.Sync.Snapshot.Phase == ldsync.PhaseSyncing:
				dotCol = p.Cobalt
			case s.DownloadingAny():
				dotCol = p.Violet
			case s.LoadingModel:
				dotCol = p.Cobalt
			case s.SidebarModelReady() || a.SyncConnected():
				dotCol = p.Emerald
			}
			ui.Box(c).Size(6.5, 6.5).Radius(999).Shrink(0).Background(dotCol)
		})

		if showIndicator {
			reduceMotion := c.Preferences().ReduceMotion
			ringBtn := ui.ButtonBase(c.Key("index-ring-btn")).Size(38, 38).Radius(9).Center().Shrink(0).
				Cursor(ui.CursorPointer).Label("查看索引详情").Tooltip(indexIndicatorTooltip(a, modelPhase, len(background))).
				OnClick(func() { s.IndexPopoverOpen = !s.IndexPopoverOpen })
			ringBg := ui.Transparent
			if s.IndexPopoverOpen || ringBtn.Pressed() {
				ringBg = p.PillBg
			} else if ringBtn.Hovered() {
				ringBg = p.SurfaceHover
			}

			rings := activeRingSpecs(a, t, p, modelPhase, background)
			ringBtn.Background(ringBg).Transition(theme.ColorEase)

			switch {
			case len(rings) > 0:
				ringBtn.Draw(func(painter *ui.Painter, r ui.Rect) {
					drawConcentricRings(painter, r, p.RingTrack, rings, reduceMotion)
				})
			case showCheck:
				ringBtn.Draw(func(painter *ui.Painter, r ui.Rect) {
					cx, cy := r.X+r.W/2, r.Y+r.H/2
					const radius = float32(11.8)
					painter.Fill(ui.Rect{X: cx - radius, Y: cy - radius, W: 2 * radius, H: 2 * radius}, p.Emerald.Alpha(0.12), radius)
					circle := new(ui.Path).Circle(cx, cy, radius)
					painter.StrokePath(circle, 2.4, p.Emerald)
				})
			case modelPhase == state.ModelIndexUnindexed:
				targetRing := p.RingTrack
				targetIcon := p.InkFaint
				if ringBtn.Hovered() || s.IndexPopoverOpen {
					targetRing = p.Cobalt.Alpha(0.55)
					targetIcon = p.Cobalt
				}
				animRing := ringBtn.AnimateColor("unindexed-ring", targetRing, theme.TextColorEase)
				animIcon := ringBtn.AnimateColor("unindexed-icon", targetIcon, theme.TextColorEase)
				ringBtn.Draw(func(painter *ui.Painter, r ui.Rect) {
					cx, cy := r.X+r.W/2, r.Y+r.H/2
					const radius = float32(11.8)
					circle := new(ui.Path).Circle(cx, cy, radius)
					painter.StrokePath(circle, 1.5, animRing)
				}).Children(func() {
					ui.Icon(c, icons.Sparkles).FontSize(12).TextColor(animIcon)
				})
			case a.SyncIndicatorVisible():
				targetRing := p.RingTrack
				targetIcon := p.InkFaint
				if ringBtn.Hovered() || s.IndexPopoverOpen {
					targetRing = p.Cobalt.Alpha(0.55)
					targetIcon = p.Cobalt
				}
				animRing := ringBtn.AnimateColor("sync-idle-ring", targetRing, theme.TextColorEase)
				animIcon := ringBtn.AnimateColor("sync-idle-icon", targetIcon, theme.TextColorEase)
				ringBtn.Draw(func(painter *ui.Painter, r ui.Rect) {
					cx, cy := r.X+r.W/2, r.Y+r.H/2
					const radius = float32(11.8)
					circle := new(ui.Path).Circle(cx, cy, radius)
					painter.StrokePath(circle, 1.5, animRing)
				}).Children(func() {
					ui.Icon(c, icons.Cloud).FontSize(12.5).TextColor(animIcon)
				})
			}
			if showCheck && len(rings) == 0 {
				ringBtn.Children(func() {
					ui.Icon(c, icons.Check).FontSize(12.5).TextColor(p.Emerald)
				})
			}

			indexDetailsPopover(a, c, t, p, ringBtn, modelPhase, background, len(rings), reduceMotion)
		}
	})
}

func activeRingSpecs(a *state.Browser, t *ui.Theme, p theme.Palette, modelPhase state.ModelIndexPhase, background []state.BackgroundIndex) []ringSpec {
	s := &a.Search
	var rings []ringSpec
	if a.ScanActive() {
		rings = append(rings, ringSpec{
			frac:          a.ScanFraction(),
			indeterminate: a.Progress.Total <= 0,
			color:         p.Cobalt,
		})
	}
	if spec, ok := modelIndexRingSpec(s, t, p, modelPhase); ok {
		rings = append(rings, spec)
	} else if len(background) > 0 {
		var done, total int
		var running, indeterminate bool
		for _, job := range background {
			done += job.Status.Ready + job.Status.Failed
			total += job.Status.Total
			running = running || !job.Paused
			indeterminate = indeterminate || (!job.Paused && job.Status.Total == 0)
		}
		spec := ringSpec{color: p.Emerald, indeterminate: indeterminate}
		if total > 0 {
			spec.frac = float64(done) / float64(total)
		}
		if !running {
			spec.color, spec.glyph = p.Amber, ringGlyphPause
		}
		rings = append(rings, spec)
	}
	if s.DownloadingAny() {
		rings = append(rings, ringSpec{
			frac:          s.DownloadRingFraction(),
			indeterminate: s.DownloadRingIndeterminate(),
			color:         p.Violet,
		})
	}
	if spec, ok := syncRingSpec(a, t, p); ok {
		rings = append(rings, spec)
	}
	return rings
}

func syncRingSpec(a *state.Browser, t *ui.Theme, p theme.Palette) (ringSpec, bool) {
	snap := a.Sync.Snapshot
	switch snap.Phase {
	case ldsync.PhaseSyncing:
		return ringSpec{
			frac:          snap.Fraction(),
			indeterminate: snap.TotalFiles == 0 && snap.BytesTotal == 0,
			color:         p.Cobalt,
		}, true
	case ldsync.PhasePaused:
		frac := snap.Fraction()
		if frac <= 0 {
			frac = 1
		}
		return ringSpec{
			frac:  frac,
			glyph: ringGlyphPause,
			color: p.Amber,
		}, true
	case ldsync.PhaseConflict:
		return ringSpec{
			frac:  1,
			pulse: true,
			glyph: ringGlyphAlert,
			color: p.Amber,
		}, true
	case ldsync.PhaseError:
		return ringSpec{
			frac:  1,
			glyph: ringGlyphAlert,
			color: t.Danger,
		}, true
	default:
		return ringSpec{}, false
	}
}

func modelIndexRingSpec(s *state.PhotoSearch, t *ui.Theme, p theme.Palette, phase state.ModelIndexPhase) (ringSpec, bool) {
	switch phase {
	case state.ModelIndexRunning:
		return ringSpec{
			frac:          s.ModelIndexFraction(),
			indeterminate: s.Index.Total <= 0,
			color:         p.Emerald,
		}, true
	case state.ModelIndexPausedMemory:
		return ringSpec{
			frac:  s.ModelIndexFraction(),
			pulse: true,
			glyph: ringGlyphPause,
			color: p.Amber,
		}, true
	case state.ModelIndexPausedUser:
		return ringSpec{
			frac:  s.ModelIndexFraction(),
			glyph: ringGlyphPause,
			color: p.Amber,
		}, true
	case state.ModelIndexOffline:
		return ringSpec{
			frac:  s.ModelIndexFraction(),
			glyph: ringGlyphAlert,
			color: p.Amber,
		}, true
	case state.ModelIndexError:
		frac := s.ModelIndexFraction()
		if s.Index.Total <= 0 {
			frac = 1
		}
		return ringSpec{
			frac:  frac,
			glyph: ringGlyphAlert,
			color: t.Danger,
		}, true
	case state.ModelIndexCompleteWithFailed:
		return ringSpec{
			frac:  1,
			glyph: ringGlyphAlert,
			color: p.Amber,
		}, true
	default:
		return ringSpec{}, false
	}
}

func indexIndicatorTooltip(a *state.Browser, phase state.ModelIndexPhase, backgroundCount int) string {
	s := &a.Search
	var parts []string
	if a.ScanActive() {
		parts = append(parts, a.ScanProgressText())
	}
	switch phase {
	case state.ModelIndexRunning:
		parts = append(parts, "内容建库中 · "+s.ModelIndexProgressText())
	case state.ModelIndexPausedMemory:
		parts = append(parts, fmt.Sprintf("系统内存紧张，建库已自动暂停（%d / %d），内存恢复后自动继续", s.Index.Ready, s.Index.Total))
	case state.ModelIndexPausedUser:
		parts = append(parts, fmt.Sprintf("建库已暂停（%d / %d），点击查看或继续", s.Index.Ready, s.Index.Total))
	case state.ModelIndexOffline:
		parts = append(parts, "照片来源已断开，建库已暂停")
	case state.ModelIndexError:
		if s.IndexErr != "" {
			parts = append(parts, "内容建库中断："+s.IndexErr)
		} else {
			parts = append(parts, "内容建库中断，点击查看详情")
		}
	case state.ModelIndexCompleteWithFailed:
		parts = append(parts, fmt.Sprintf("内容索引已处理完成 · %d 张就绪，%d 张失败（点击重试）", s.Index.Ready, s.Index.Failed))
	case state.ModelIndexComplete:
		parts = append(parts, fmt.Sprintf("内容索引已完成 · 共 %d 张照片可按画面搜索（点击查看详情）", s.Index.Ready))
	case state.ModelIndexUnindexed:
		parts = append(parts, fmt.Sprintf("%d 张照片尚未建立内容索引（点击查看详情）", s.Index.Total))
	}
	if backgroundCount > 0 {
		parts = append(parts, fmt.Sprintf("%d 个来源有后台索引任务", backgroundCount))
	}
	if s.DownloadingAny() {
		parts = append(parts, s.DownloadSummary())
	}
	if syncTip := syncIndicatorTooltip(a); syncTip != "" {
		parts = append(parts, syncTip)
	}
	if len(parts) == 0 {
		return "查看扫描、建库与云盘同步进度"
	}
	return strings.Join(parts, " · ")
}

func syncIndicatorTooltip(a *state.Browser) string {
	snap := a.Sync.Snapshot
	switch snap.Phase {
	case ldsync.PhaseSyncing:
		if snap.CurrentFile != "" {
			return fmt.Sprintf("Google Drive 同步中 %d%% · %s", int(snap.Fraction()*100), snap.CurrentFile)
		}
		return fmt.Sprintf("Google Drive 同步中 %d%%", int(snap.Fraction()*100))
	case ldsync.PhasePaused:
		return "Google Drive 同步已暂停，点击查看或继续"
	case ldsync.PhaseConflict:
		return fmt.Sprintf("Google Drive 存在 %d 项同步冲突，点击前往处理", len(snap.Conflicts))
	case ldsync.PhaseError:
		if snap.LastError != "" {
			return "Google Drive 同步异常：" + snap.LastError
		}
		return "Google Drive 同步异常，点击查看详情"
	default:
		if a.SyncConnected() && a.SyncEnabledPairCount() > 0 {
			return fmt.Sprintf("Google Drive 已就绪 · %d 对目录已绑定", a.SyncEnabledPairCount())
		}
		return ""
	}
}

func drawConcentricRings(painter *ui.Painter, r ui.Rect, trackCol ui.Color, rings []ringSpec, reduceMotion bool) {
	if len(rings) == 0 {
		return
	}
	cx := r.X + r.W/2
	cy := r.Y + r.H/2

	var radii []float32
	var strokeW float32
	switch len(rings) {
	case 1:
		radii = []float32{12.6}
		strokeW = 2.7
	case 2:
		radii = []float32{13.6, 9.0}
		strokeW = 2.5
	default:
		radii = []float32{14.4, 10.3, 6.2}
		strokeW = 2.3
	}

	nowMs := painter.Now().UnixMilli()
	nowPhase := float32(nowMs%1800) / 1800.0
	for i, ring := range rings {
		if i >= len(radii) {
			break
		}
		if (ring.indeterminate || ring.pulse) && !reduceMotion {
			painter.AnimationFrame()
		}
		fg := ring.color
		if ring.pulse && !reduceMotion {
			fg = pulseColor(fg, nowMs)
		}
		drawSingleRing(painter, cx, cy, radii[i], strokeW, trackCol, fg, ring.frac, ring.indeterminate, nowPhase)
	}
	if len(rings) == 1 && rings[0].glyph != ringGlyphNone {
		fg := rings[0].color
		if rings[0].pulse && !reduceMotion {
			fg = pulseColor(fg, nowMs)
		}
		drawRingGlyph(painter, cx, cy, radii[0], rings[0].glyph, fg)
	}
}

func pulseColor(col ui.Color, nowMs int64) ui.Color {
	phase := float64(nowMs%2200) / 2200.0
	factor := float32(0.72 + 0.28*math.Cos(phase*2*math.Pi))
	return col.Alpha((float32(col.A) / 255.0) * factor)
}

func drawRingGlyph(painter *ui.Painter, cx, cy, radius float32, glyph ringGlyph, col ui.Color) {
	scale := radius / 12.6
	switch glyph {
	case ringGlyphPause:
		barW := 2.1 * scale
		barH := 7.4 * scale
		gap := 2.5 * scale
		painter.Fill(ui.Rect{X: cx - gap/2 - barW, Y: cy - barH/2, W: barW, H: barH}, col, barW/2)
		painter.Fill(ui.Rect{X: cx + gap/2, Y: cy - barH/2, W: barW, H: barH}, col, barW/2)
	case ringGlyphAlert:
		stemW := 2.0 * scale
		stemH := 5.2 * scale
		dotR := 1.15 * scale
		painter.Fill(ui.Rect{X: cx - stemW/2, Y: cy - 4.2*scale, W: stemW, H: stemH}, col, stemW/2)
		painter.Fill(ui.Rect{X: cx - dotR, Y: cy + 2.3*scale, W: 2 * dotR, H: 2 * dotR}, col, dotR)
	}
}

func drawSingleRing(painter *ui.Painter, cx, cy, radius, strokeW float32, trackCol, fgCol ui.Color, frac float64, indeterminate bool, phase float32) {
	track := new(ui.Path).Circle(cx, cy, radius)
	painter.StrokePath(track, strokeW, trackCol)

	if indeterminate {
		start := phase
		end := start + 0.30
		painter.Transform(ui.Rotation(-90), cx, cy, func() {
			if end <= 1 {
				arc := new(ui.Path).Circle(cx, cy, radius).Trim(start, end).Cap(ui.RoundCap)
				painter.StrokePath(arc, strokeW, fgCol)
			} else {
				arc1 := new(ui.Path).Circle(cx, cy, radius).Trim(start, 1).Cap(ui.RoundCap)
				arc2 := new(ui.Path).Circle(cx, cy, radius).Trim(0, end-1).Cap(ui.RoundCap)
				painter.StrokePath(arc1, strokeW, fgCol)
				painter.StrokePath(arc2, strokeW, fgCol)
			}
		})
		return
	}
	sweep := float32(min(1, max(0.05, frac)))
	painter.Transform(ui.Rotation(-90), cx, cy, func() {
		arc := new(ui.Path).Circle(cx, cy, radius).Trim(0, sweep).Cap(ui.RoundCap)
		painter.StrokePath(arc, strokeW, fgCol)
	})
}

func indexDetailsPopover(a *state.Browser, c *ui.Context, t *ui.Theme, p theme.Palette, anchor ui.Element, modelPhase state.ModelIndexPhase, background []state.BackgroundIndex, activeRingCount int, reduceMotion bool) {
	s := &a.Search
	sheetTint := ui.RGBA(252, 252, 251, 0.92)
	if p.Dark {
		sheetTint = ui.RGBA(30, 30, 34, 0.92)
	}
	ui.PopoverBase(c, anchor, &s.IndexPopoverOpen, func(panel ui.Element) {
		panel.AttachTo(anchor, ui.AnchorTopLeft, ui.AnchorBottomLeft).Margin(0, 0, 8, 0).
			Width(322).Padding(14).Radius(14).
			Material(glass.Glass{Tint: sheetTint, Clarity: 0.08}).
			Border(1, p.GlassBorder).
			Shadow(0, 14, 36, 0, p.PreviewShadow).
			Label("索引进度")

		ui.Column(c).FillWidth().Gap(11).Children(func() {
			// Header
			popTitle := "索引进度"
			if a.SyncIndicatorVisible() {
				popTitle = "后台任务进度"
			}
			ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
				ui.Text(c, popTitle).FontSize(13).FontWeight(650).TextColor(t.Text).Grow(1).SingleLine()
				closeBtn := ui.ButtonBase(c).Size(24, 24).Radius(999).Center().Cursor(ui.CursorPointer).
					Label("关闭索引详情").OnClick(func() { s.IndexPopoverOpen = false })
				if closeBtn.Hovered() {
					closeBtn.Background(p.SurfaceHover)
				}
				closeBtn.Children(func() {
					ui.Icon(c, icons.Close).FontSize(12).TextColor(t.TextMuted)
				})
			})

			scanActive := a.ScanActive()
			dlKeys := s.ActiveDownloadKeys()
			multiRings := activeRingCount >= 2
			shown := 0

			if scanActive {
				shown++
				pctText := "进行中"
				if a.Progress.Total > 0 {
					pctText = fmt.Sprintf("%d%%", int(a.ScanFraction()*100))
				}
				tag := ""
				if multiRings {
					tag = "外圈"
				}
				ringDetailRow(c, t, p, ringSpec{
					frac:          a.ScanFraction(),
					indeterminate: a.Progress.Total <= 0,
					color:         p.Cobalt,
				}, reduceMotion, "扫描照片", tag, pctText, a.ScanProgressText(), func() {
					popLinkButton(c, "取消扫描", t.TextMuted, a.Stopping, a.CancelTask)
				})
			}

			if modelPhase != state.ModelIndexNone {
				if shown > 0 {
					ui.Box(c).FillWidth().Height(1).Background(p.Hairline)
				}
				shown++
				modelIndexPopoverSection(a, c, t, p, modelPhase, scanActive, len(dlKeys) > 0, multiRings, reduceMotion)
			}

			for _, job := range background {
				if shown > 0 {
					ui.Box(c).FillWidth().Height(1).Background(p.Hairline)
				}
				shown++
				spec := ringSpec{frac: job.Fraction(), indeterminate: job.Status.Total == 0, color: p.Emerald}
				label := "后台建库"
				if job.Paused {
					spec.indeterminate = false
					spec.color, spec.glyph = p.Amber, ringGlyphPause
					label = "内存紧张，已暂停"
				}
				if job.Status.Total > 0 {
					label = fmt.Sprintf("%s · %d / %d", label, job.Status.Ready+job.Status.Failed, job.Status.Total)
				}
				ringDetailRow(c, t, p, spec, reduceMotion, filepath.Base(job.Source), "", label, job.Source, nil)
			}

			for _, key := range dlKeys {
				if shown > 0 {
					ui.Box(c).FillWidth().Height(1).Background(p.Hairline)
				}
				shown++
				dl := s.Downloads[key]
				indet := dl.BytesTotal <= 0 || dl.Stage == "verifying" || dl.Stage == "extracting"
				pctText := fmt.Sprintf("%d%%", int(dl.Fraction()*100))
				meta := s.DownloadItemLabel(key)
				switch dl.Stage {
				case "verifying":
					pctText = "校验中"
					meta += " · 校验权重"
				case "extracting":
					pctText = "解压中"
					meta += " · 解压运行时"
				default:
					if dl.BytesTotal <= 0 {
						pctText = "准备中"
					}
					if dl.SpeedBPS > 0 {
						meta += fmt.Sprintf(" · %.1f MB/s", dl.SpeedBPS/(1<<20))
					}
				}
				tag := ""
				if multiRings {
					tag = "内圈"
				}
				cancelKey := key
				ringDetailRow(c, t, p, ringSpec{
					frac:          dl.Fraction(),
					indeterminate: indet,
					color:         p.Violet,
				}, reduceMotion, "模型下载", tag, pctText, meta, func() {
					popLinkButton(c, "取消", t.TextMuted, false, func() {
						a.CancelSlotDownload(cancelKey)
					})
				})
			}

			if a.SyncIndicatorVisible() {
				if shown > 0 {
					ui.Box(c).FillWidth().Height(1).Background(p.Hairline)
				}
				shown++
				driveSyncPopoverSection(a, c, t, p, multiRings, reduceMotion)
			}

			ui.Box(c).FillWidth().Height(1).Background(p.Hairline)
			footerNote := "建库在后台进行，照片原件始终只读"
			switch {
			case a.SyncConflictCount() > 0:
				footerNote = "冲突原图已安全保留，不会静默覆盖"
			case a.SyncIndicatorVisible() && modelPhase == state.ModelIndexNone:
				footerNote = "云盘同步在后台静默进行，不打断浏览"
			case modelPhase == state.ModelIndexPausedMemory:
				footerNote = "内存恢复后将自动继续建库"
			case modelPhase == state.ModelIndexComplete && !scanActive && len(dlKeys) == 0:
				footerNote = "新增照片后将自动增量更新索引"
			}
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
				ui.Text(c, footerNote).FontSize(11).TextColor(t.TextMuted).Grow(1).MinWidth(0).SingleLine().TruncateMiddle()
				if a.SyncIndicatorVisible() {
					popLinkButton(c, "云盘设置", p.Cobalt, false, a.OpenSyncSettings)
				} else {
					popLinkButton(c, "打开模型设置", p.Cobalt, false, func() {
						s.IndexPopoverOpen = false
						a.OpenSearchSettings()
					})
				}
			})
		})
	})
}

func driveSyncPopoverSection(a *state.Browser, c *ui.Context, t *ui.Theme, p theme.Palette, multiRings, reduceMotion bool) {
	snap := a.Sync.Snapshot
	ringTag := ""
	if multiRings && a.SyncRingActive() {
		ringTag = "云盘环"
	}
	ui.Column(c).FillWidth().Gap(8).Children(func() {
		switch snap.Phase {
		case ldsync.PhaseSyncing:
			pct := int(snap.Fraction() * 100)
			pctText := fmt.Sprintf("%d%%", pct)
			if snap.TotalFiles == 0 && snap.BytesTotal == 0 {
				pctText = "检查变更"
			}
			dirLabel := "上传中"
			switch {
			case snap.ActiveUploads > 0 && snap.ActiveDownloads > 0:
				dirLabel = "同步中"
			case snap.ActiveDownloads > 0 || (snap.ActiveUploads == 0 && snap.CurrentDirection == ldsync.DirectionDownload):
				dirLabel = "下载中"
			}
			meta := fmt.Sprintf("%s · %d / %d 项", dirLabel, snap.DoneFiles, max(snap.TotalFiles, snap.DoneFiles))
			switch {
			case snap.SpeedBPS >= 1_000_000:
				meta += fmt.Sprintf(" · %.1f MB/s", snap.SpeedBPS/1_000_000)
			case snap.SpeedBPS >= 1_000:
				meta += fmt.Sprintf(" · %.1f KB/s", snap.SpeedBPS/1_000)
			case snap.SpeedBPS > 0:
				meta += fmt.Sprintf(" · %.1f B/s", snap.SpeedBPS)
			}
			spec, _ := syncRingSpec(a, t, p)
			ringDetailRow(c, t, p, spec, reduceMotion, "Google Drive 同步", ringTag, pctText, meta, func() {
				popLinkButton(c, "暂停", p.InkSecondary, false, a.PauseCloudSync)
			})

		case ldsync.PhasePaused:
			spec, _ := syncRingSpec(a, t, p)
			ringDetailRow(c, t, p, spec, reduceMotion, "Google Drive 同步", ringTag, "已暂停",
				fmt.Sprintf("%d 对目录已绑定", a.SyncEnabledPairCount()), func() {
					popLinkButton(c, "继续", p.Emerald, false, a.ResumeCloudSync)
				})

		case ldsync.PhaseConflict:
			spec, _ := syncRingSpec(a, t, p)
			n := len(snap.Conflicts)
			ringDetailRow(c, t, p, spec, reduceMotion, "Google Drive 冲突", ringTag,
				fmt.Sprintf("%d 项待处理", n), "双端均有修改，原图已安全保护", func() {
					popLinkButton(c, "前往处理冲突", p.Amber, false, a.OpenSyncConflictDialog)
				})

		case ldsync.PhaseError:
			spec, _ := syncRingSpec(a, t, p)
			meta := snap.LastError
			if meta == "" {
				meta = "请检查网络或代理设置后重试"
			}
			ringDetailRow(c, t, p, spec, reduceMotion, "Google Drive 同步", ringTag, "同步异常", meta, func() {
				popLinkButton(c, "重试", p.Cobalt, false, a.TriggerSyncNow)
			})

		default:
			meta := fmt.Sprintf("%d 对目录已绑定", a.SyncEnabledPairCount())
			if !snap.LastSyncAt.IsZero() {
				meta += " · 上次 " + snap.LastSyncAt.Format("15:04")
			}
			badgeDetailRow(c, t, p, p.Emerald, p.Emerald.Alpha(0.14), icons.Cloud,
				"Google Drive 同步", "", "已同步", meta, func() {
					popLinkButton(c, "立即同步", p.Cobalt, false, a.TriggerSyncNow)
				})
		}

		// If syncing/paused/error ALSO has pending conflicts, still expose quick jump to Conflict dialog!
		if snap.Phase != ldsync.PhaseConflict && len(snap.Conflicts) > 0 {
			ui.Row(c).FillWidth().Padding(7, 9).Radius(8).Gap(6).AlignItems(ui.Center).
				Background(p.AmberSoft).Children(func() {
				ui.Icon(c, icons.Alert).FontSize(12).TextColor(p.Amber).Shrink(0)
				ui.Text(c, fmt.Sprintf("存在 %d 项待处理同步冲突", len(snap.Conflicts))).
					FontSize(11).TextColor(p.Amber).Grow(1).MinWidth(0).SingleLine()
				popLinkButton(c, "前往处理冲突", p.Amber, false, a.OpenSyncConflictDialog)
			})
		}
	})
}

func modelIndexPopoverSection(a *state.Browser, c *ui.Context, t *ui.Theme, p theme.Palette, phase state.ModelIndexPhase, scanActive, hasDownloads, multiRings, reduceMotion bool) {
	s := &a.Search
	pct := int(s.ModelIndexFraction() * 100)
	ringTag := ""
	if multiRings && s.ModelIndexActive() {
		if scanActive && hasDownloads {
			ringTag = "中圈"
		} else if scanActive {
			ringTag = "内圈"
		} else if hasDownloads {
			ringTag = "外圈"
		}
	}

	ui.Column(c).FillWidth().Gap(8).Children(func() {
		switch phase {
		case state.ModelIndexComplete:
			badgeDetailRow(c, t, p, p.Emerald, p.Emerald.Alpha(0.14), icons.Check,
				"模型向量建库", "", "已完成 100%", s.ModelIndexProgressText(), nil)
		case state.ModelIndexUnindexed:
			startLabel := "开始建库"
			if s.CanForceResumeIndex() {
				startLabel = "强制建库"
			}
			badgeDetailRow(c, t, p, p.Cobalt, p.CobaltSoft, icons.Sparkles,
				"模型向量建库", "", "未建库", s.ModelIndexProgressText(), func() {
					popLinkButton(c, startLabel, p.Cobalt, s.Offline, a.StartSearchIndex)
				})
			if a.SystemPhotos.Active {
				note := "索引覆盖整个图库，iCloud 照片会按需加载。"
				if s.Config.Mode == search.ModeRemote {
					note += "照片预览会发送到已配置的远程服务。"
				}
				ui.Text(c, note).FontSize(11).TextColor(t.TextMuted)
			}
		default:
			spec, _ := modelIndexRingSpec(s, t, p, phase)
			pctText := fmt.Sprintf("%d%%", pct)
			metaText := s.ModelIndexProgressText()
			var actions func()
			switch phase {
			case state.ModelIndexRunning:
				if s.Index.Total <= 0 {
					pctText = "准备中"
				}
				actions = func() {
					popLinkButton(c, "暂停", p.InkSecondary, false, a.PauseSearchIndex)
				}
			case state.ModelIndexPausedMemory:
				if s.Index.Failed > 0 {
					metaText = fmt.Sprintf("已索引 %d / %d · %d 张失败", s.Index.Ready, s.Index.Total, s.Index.Failed)
				} else {
					metaText = fmt.Sprintf("已索引 %d / %d", s.Index.Ready, s.Index.Total)
				}
				if s.Pressure == platform.MemoryCritical {
					if s.Index.Total > 0 {
						pctText = fmt.Sprintf("内存严重不足 %d%%", pct)
					} else {
						pctText = "内存严重不足"
					}
				} else {
					if s.Index.Total > 0 {
						pctText = fmt.Sprintf("内存紧张暂停 %d%%", pct)
					} else {
						pctText = "内存紧张暂停"
					}
				}
				actions = func() {
					popLinkButton(c, "强制继续", p.Cobalt, s.Offline, a.StartSearchIndex)
				}
			case state.ModelIndexPausedUser:
				pctText = fmt.Sprintf("已暂停 %d%%", pct)
				resumeLabel, resumeCol := "继续", p.Emerald
				if s.CanForceResumeIndex() {
					resumeLabel, resumeCol = "强制继续", p.Cobalt
				}
				actions = func() {
					if s.Index.Failed > 0 {
						popLinkButton(c, "重试失败", p.Amber, s.Offline, a.RetrySearchIndex)
					}
					popLinkButton(c, resumeLabel, resumeCol, s.Offline, a.StartSearchIndex)
				}
			case state.ModelIndexOffline:
				pctText = "来源已断开"
			case state.ModelIndexError:
				pctText = "建库中断"
				actions = func() {
					popLinkButton(c, "重试", p.Cobalt, s.Offline, a.StartSearchIndex)
				}
			case state.ModelIndexCompleteWithFailed:
				pctText = "已完成（有失败）"
				actions = func() {
					popLinkButton(c, "重试失败", p.Amber, s.Offline, a.RetrySearchIndex)
				}
			}
			ringDetailRow(c, t, p, spec, reduceMotion, "模型向量建库", ringTag, pctText, metaText, actions)
		}

		if note := s.ModelIndexDetailNote(); note != "" {
			bg, fg := p.AmberSoft, p.Amber
			if phase == state.ModelIndexError {
				bg, fg = p.DangerSoft, t.Danger
			}
			ui.Row(c).FillWidth().Padding(7, 9).Radius(8).Gap(6).AlignItems(ui.Start).
				Background(bg).Children(func() {
				ui.Icon(c, icons.Alert).FontSize(12).TextColor(fg).Padding(1.5, 0, 0, 0).Shrink(0)
				ui.Text(c, note).FontSize(11).TextColor(fg).Grow(1).MinWidth(0)
			})
		}
	})
}

func badgeDetailRow(c *ui.Context, t *ui.Theme, p theme.Palette, accent, bg ui.Color, ic *ui.SVG,
	title, ringTag, pctText, metaText string, actions func()) {
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(10).Children(func() {
		ui.Box(c).Size(26, 26).Radius(999).Center().Shrink(0).
			Background(bg).Border(1.5, accent.Alpha(0.45)).Children(func() {
			ui.Icon(c, ic).FontSize(12).TextColor(accent)
		})
		detailRowText(c, t, p, accent, title, ringTag, pctText, metaText, actions)
	})
}

func ringDetailRow(c *ui.Context, t *ui.Theme, p theme.Palette, spec ringSpec, reduceMotion bool,
	title, ringTag, pctText, metaText string, actions func()) {
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(10).Children(func() {
		// Mini circular ring per active task
		ui.Box(c).Size(26, 26).Shrink(0).Draw(func(painter *ui.Painter, r ui.Rect) {
			nowMs := painter.Now().UnixMilli()
			nowPhase := float32(nowMs%1800) / 1800.0
			if (spec.indeterminate || spec.pulse) && !reduceMotion {
				painter.AnimationFrame()
			}
			fg := spec.color
			if spec.pulse && !reduceMotion {
				fg = pulseColor(fg, nowMs)
			}
			cx, cy := r.X+r.W/2, r.Y+r.H/2
			drawSingleRing(painter, cx, cy, 10.5, 2.5, p.RingTrack, fg, spec.frac, spec.indeterminate, nowPhase)
			if spec.glyph != ringGlyphNone {
				drawRingGlyph(painter, cx, cy, 10.5, spec.glyph, fg)
			}
		})
		detailRowText(c, t, p, spec.color, title, ringTag, pctText, metaText, actions)
	})
}

func detailRowText(c *ui.Context, t *ui.Theme, p theme.Palette, accent ui.Color,
	title, ringTag, pctText, metaText string, actions func()) {
	ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(5).Children(func() {
			ui.Text(c, title).FontSize(12).FontWeight(550).TextColor(t.Text).SingleLine()
			if ringTag != "" {
				ui.Text(c, ringTag).FontSize(10.5).TextColor(p.InkFaint).SingleLine()
			}
			ui.Box(c).Grow(1)
			ui.Text(c, pctText).FontSize(11.5).FontWeight(650).TextColor(accent).SingleLine()
		})
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Text(c, metaText).FontSize(11).TextColor(t.TextMuted).Grow(1).MinWidth(0).SingleLine().TruncateMiddle()
			if actions != nil {
				actions()
			}
		})
	})
}

func popLinkButton(c *ui.Context, label string, col ui.Color, disabled bool, onClick func()) {
	btn := ui.ButtonBase(c).Padding(2, 4).Radius(5).Cursor(ui.CursorPointer).Shrink(0).
		Disabled(disabled).Label(label).OnClick(onClick)
	fg := col
	if disabled {
		fg = col.Alpha(0.45)
	}
	btn.Children(func() {
		ui.Text(c, label).FontSize(11).FontWeight(550).TextColor(fg).SingleLine()
	})
}

func dateList(a *state.Browser, c *ui.Context, t *ui.Theme, p theme.Palette) {
	ui.Scroll(c.Key("dates")).Grow(1).MinHeight(0).FillWidth().Gap(2).TrackScroll(&a.Gallery.Dates).Children(func() {
		month := ""
		for _, group := range a.Dates {
			if len(group.Date) != len("2006-01-02") {
				dateButton(a, c, t, p, group.Date, group.Date, group.Count)
				continue
			}
			if m := group.Date[:7]; m != month {
				month = m
				ui.Text(c.Key(month), strings.Replace(month, "-", " 年 ", 1)+" 月").
					FontSize(10.5).FontWeight(550).TextColor(p.InkFaint).Padding(8, 8, 3, 8)
			}
			dateButton(a, c, t, p, group.Date, group.Date[5:], group.Count)
		}
	})
}

func chipButton(c *ui.Context, p theme.Palette, ic *ui.SVG, label, tip string, spin, disabled bool, onClick func()) ui.Element {
	btn := ui.ButtonBase(c).Padding(5.5, 6).Radius(7).AlignItems(ui.Center).Justify(ui.Center).Gap(5).
		Cursor(ui.CursorPointer).Disabled(disabled).Tooltip(tip).Label(label).
		OnClick(onClick)
	bg := ui.Transparent
	if btn.Hovered() && !disabled {
		bg = p.SurfaceHover
	}
	btn.Background(bg).Border(1, p.Hairline).Transition(theme.ColorEase)
	pose := ui.Pose{}
	if btn.Pressed() && !disabled {
		pose = ui.Pose{Scale: 0.97}
	}
	btn.AnimatePose(pose, ui.Snappy)
	btn.Children(func() {
		iconEl := ui.Icon(c, ic).FontSize(11.5).TextColor(p.InkSecondary)
		if spin {
			iconEl.Rotate(iconEl.Loop("spin", 900*time.Millisecond, ui.Linear) * 360)
		}
		ui.Text(c, label).FontSize(11.5).FontWeight(500).TextColor(p.InkSecondary).SingleLine()
	})
	return btn
}

func dateButton(a *state.Browser, c *ui.Context, t *ui.Theme, p theme.Palette, date, label string, count int) {
	chosen := a.SelectedDates[date] || date == "" && !a.HasSidebarFilter()
	row := ui.Row(c.Key(date)).FillWidth().AlignItems(ui.Center).Gap(7).
		Padding(6, 9).Radius(8).Cursor(ui.CursorPointer).
		Role(ui.RoleButton).Label(label).AccessSelected(chosen).Focusable()
	row.OnClick(func() {
		if date == "" && a.SidebarTab == state.FoldersTab {
			a.ClearFolderFilter()
		} else {
			a.SelectDate(date, row.ClickModifiers())
		}
	})
	if date != "" {
		row.ContextMenu(func(m *ui.Menu) {
			if a.SelectedDates[date] && len(a.SelectedDates) > 1 {
				if m.Item(fmt.Sprintf("导出所选 %d 个日期", len(a.SelectedDates))).Disabled(!a.CanQueueCopy()).Chosen() {
					a.ExportDates(a.SelectedDates)
				}
			}
			if m.Item("导出 " + date).Disabled(!a.CanQueueCopy()).Chosen() {
				a.ExportDates(map[string]bool{date: true})
			}
		})
	}
	bg := ui.Transparent
	textCol := p.InkSecondary
	if date == "" {
		textCol = t.Text
	}
	countText := p.InkFaint
	if chosen {
		bg = p.CobaltSoft
		textCol = p.Cobalt
		countText = p.Cobalt
	} else if row.Hovered() {
		bg = p.SurfaceHover
	}
	row.Background(bg).Transition(theme.ColorEase)

	row.Children(func() {
		if date == "" {
			icCol := t.TextMuted
			if chosen {
				icCol = p.Cobalt
			}
			ui.Icon(c, icons.Grid).FontSize(13).TextColor(icCol)
		}
		weight := 450
		if chosen || date == "" {
			weight = 600
		}
		ui.Text(c, label).Grow(1).FontSize(12.5).FontWeight(weight).TextColor(textCol).SingleLine()
		ui.Text(c, fmt.Sprint(count)).FontSize(11).FontWeight(500).TextColor(countText).
			ContentTransition(ui.ContentTransition{Numeric: true})
	})
}

func systemAlbums(a *state.Browser, c *ui.Context, t *ui.Theme, p theme.Palette) {
	btn := ui.ButtonBase(c).FillWidth().AlignItems(ui.Center).Gap(7).Padding(6, 9).Radius(8).
		Label("浏览相簿和收藏").Cursor(ui.CursorPointer).Disabled(a.SystemPhotos.Error != "").
		Background(p.SidebarCardBg).Border(1, p.Hairline)
	btn.Children(func() {
		ui.Icon(c, icons.Folder).FontSize(13).TextColor(t.TextMuted)
		label := "相簿 · " + a.SystemAlbumTitle()
		if a.SystemPhotos.Album == "" {
			label = "相簿与收藏"
		}
		ui.Text(c, label).Grow(1).MinWidth(0).SingleLine().TruncateMiddle().FontSize(12).FontWeight(550)
		ui.Icon(c, icons.ChevronUpDown).FontSize(12).TextColor(t.TextMuted)
	})
	btn.PopoverMenuButton(func(m *ui.Menu) {
		if m.Item("图库全部项目").Checked(a.SystemPhotos.Album == "").Chosen() {
			a.OpenSystemAlbum("")
		}
		for index, album := range a.SystemPhotos.Albums {
			if album.Favorite || index == 0 || a.SystemPhotos.Albums[index-1].Favorite {
				m.Separator()
			}
			if m.Item(album.Title).Checked(album.ID == a.SystemPhotos.Album).Chosen() {
				a.OpenSystemAlbum(album.ID)
			}
		}
	})
}
