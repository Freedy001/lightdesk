package sidebar

import (
	"fmt"
	"time"

	"github.com/egoist/mygo/ui"
	"lightdesk/internal/platform"
	ldsync "lightdesk/internal/sync"
	"lightdesk/internal/ui/icons"
	"lightdesk/internal/ui/state"
	"lightdesk/internal/ui/theme"
)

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
		source := a.SourceDisplay()
		ui.Column(c).FillWidth().Padding(0, 11, 11, 11).Gap(7).Children(func() {
			pickBtn := ui.ButtonBase(c).FillWidth().Padding(6.5, 9).Radius(8).
				AlignItems(ui.Center).Gap(6).Cursor(ui.CursorPointer).Label("选择照片来源").
				Disabled(a.Task != "" || a.Picking).Tooltip(source.Path)
			pickBg := p.SidebarCardBg
			if pickBtn.Hovered() && a.Task == "" && !a.Picking {
				pickBg = p.CardHoverBg
			}
			pickBtn.Background(pickBg).Border(1, p.Hairline).
				Transition(theme.ColorEase).Children(func() {
				ui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
					ui.Text(c, source.Name).FontSize(12.5).FontWeight(600).SingleLine().TruncateMiddle()
					ui.Text(c, source.Path).FontSize(10).TextColor(t.TextMuted).SingleLine().TruncateMiddle()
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
				a.OpenSettings()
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
