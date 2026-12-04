package sidebar

import (
	"fmt"
	"path/filepath"

	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/ui"
	"lightdesk/internal/platform"
	"lightdesk/internal/search"
	ldsync "lightdesk/internal/sync"
	"lightdesk/internal/ui/icons"
	"lightdesk/internal/ui/state"
	"lightdesk/internal/ui/theme"
)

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
						a.OpenSettings()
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
			if a.Source() == state.SystemMedia {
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
