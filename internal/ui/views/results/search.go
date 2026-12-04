package results

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"lightdesk/internal/cull"
	"lightdesk/internal/search"
	"lightdesk/internal/ui/format"
	"lightdesk/internal/ui/icons"
	"lightdesk/internal/ui/state"
	"lightdesk/internal/ui/theme"
)

type (
	settingsTabPillMatch    struct{}
	settingsMirrorPillMatch struct{}
	settingsTargetPillMatch struct{}
)

type sheetStyle struct {
	textPrimary   ui.Color
	textSecondary ui.Color
	textMuted     ui.Color
	textFaint     ui.Color
	divider       ui.Color
	borderStrong  ui.Color

	surface      ui.Color
	surfaceMuted ui.Color
	sidebarBg    ui.Color
	canvas       ui.Color
	hoverBg      ui.Color

	cobalt      ui.Color
	cobaltHover ui.Color
	emerald     ui.Color
	violet      ui.Color
	amber       ui.Color
	danger      ui.Color
	dangerSoft  ui.Color

	plateBg    ui.Color
	plateHover ui.Color
	plateReady ui.Color
	ringTrack  ui.Color

	scrollThumb       ui.Color
	scrollThumbHover  ui.Color
	scrollThumbActive ui.Color
}

func newSheetStyle(t *ui.Theme, p theme.Palette) sheetStyle {
	scrollThumb := ui.RGBA(24, 24, 27, 0.22)
	scrollHover := ui.RGBA(24, 24, 27, 0.38)
	scrollActive := ui.RGBA(24, 24, 27, 0.54)
	sidebarBg := ui.RGBA(15, 23, 42, 0.038)
	if p.Dark {
		scrollThumb = ui.RGBA(255, 255, 255, 0.24)
		scrollHover = ui.RGBA(255, 255, 255, 0.40)
		scrollActive = ui.RGBA(255, 255, 255, 0.56)
		sidebarBg = ui.RGBA(0, 0, 0, 0.22)
	}
	return sheetStyle{
		textPrimary:       t.Text,
		textSecondary:     p.InkSecondary,
		textMuted:         t.TextMuted,
		textFaint:         p.InkFaint,
		divider:           p.Hairline,
		borderStrong:      p.HairlineStrong,
		surface:           t.Surface,
		surfaceMuted:      p.SurfaceMuted,
		sidebarBg:         sidebarBg,
		canvas:            p.Canvas,
		hoverBg:           p.SurfaceHover,
		cobalt:            p.Cobalt,
		cobaltHover:       p.CobaltHover,
		emerald:           p.Emerald,
		violet:            p.Violet,
		amber:             p.Amber,
		danger:            t.Danger,
		dangerSoft:        p.DangerSoft,
		plateBg:           p.PlateBg,
		plateHover:        p.PlateHover,
		plateReady:        p.PlateReady,
		ringTrack:         p.RingTrack,
		scrollThumb:       scrollThumb,
		scrollThumbHover:  scrollHover,
		scrollThumbActive: scrollActive,
	}
}

type settingsTabItem struct {
	id         int
	label      string
	subtitle   string
	icon       *ui.SVG
	badgeColor ui.Color
}

func settingsTabItems(st sheetStyle) []settingsTabItem {
	return []settingsTabItem{
		{
			id:         state.SearchTabLocal,
			label:      "本地模型",
			subtitle:   "配置本地多模态召回与精排模型、在线下载及硬件加速",
			icon:       icons.Sparkles,
			badgeColor: st.cobalt,
		},
		{
			id:         state.SearchTabRemote,
			label:      "外部服务",
			subtitle:   "连接本机 Ollama 或兼容 OpenAI / Rerank 的外部推理服务",
			icon:       icons.Globe,
			badgeColor: st.violet,
		},
		{
			id:         state.SearchTabCull,
			label:      "选片",
			subtitle:   "调整连拍相似画面分组灵敏度与默认对比偏好",
			icon:       icons.BurstOn,
			badgeColor: st.amber,
		},
		{
			id:         state.SearchTabSync,
			label:      "云盘同步",
			subtitle:   "绑定 Google Drive 账号与本机相册目录的双向同步",
			icon:       icons.Cloud,
			badgeColor: ui.Hex("#0EA5E9"),
		},
		{
			id:         state.SearchTabEnv,
			label:      "环境",
			subtitle:   "查看 ExifTool 元数据引擎与本地推理运行时状态",
			icon:       icons.Settings,
			badgeColor: ui.Hex("#6E6E73"),
		},
	}
}

func SearchDialog(a *state.Browser, c *ui.Context, t *ui.Theme, p theme.Palette) {
	s := &a.Search
	st := newSheetStyle(t, p)
	items := settingsTabItems(st)

	winW, winH := c.Size()
	dlgW := float32(840)
	if winW > 0 && winW-48 < dlgW {
		dlgW = max(600, winW-48)
	}
	sideW := float32(192)
	if dlgW < 760 {
		sideW = 168
	}
	dlgH := float32(680)
	if winH > 0 {
		dlgH = max(360, min(680, winH-48))
	}

	const scrollRightMargin = float32(8)
	const gutter = float32(14)
	const contentPadLeft = float32(22)

	glassDialogPadded(c, &s.DetailsOpen, dlgW, 0, 0, 0, 0, "设置", p, a.DismissSearchSettings, func() {
		sheet := ui.Row(c.Key("settings-sheet")).FillWidth().Height(dlgH)
		lastTab := ui.Local(sheet, "last-tab", func() int { return s.DialogTab })
		tabDir := ui.Local(sheet, "tab-dir", func() float32 { return 1 })
		scrollState := ui.Local(sheet, "scroll-state", func() ui.ScrollState { return ui.ScrollState{} })
		if *lastTab != s.DialogTab {
			if s.DialogTab > *lastTab {
				*tabDir = 1
			} else {
				*tabDir = -1
			}
			*lastTab = s.DialogTab
			scrollState.Y = 0
		}
		dir := *tabDir

		activeItem := items[0]
		for _, item := range items {
			if item.id == s.DialogTab {
				activeItem = item
				break
			}
		}

		sheet.Children(func() {
			// Left macOS-style Settings Sidebar
			ui.Column(c.Key("settings-sidebar")).Width(sideW).Shrink(0).FillHeight().
				Background(st.sidebarBg).Children(func() {
				ui.Column(c).FillWidth().Padding(20, 16, 14, 16).Children(func() {
					ui.Text(c, "设置").FontSize(16.5).FontWeight(650).TextColor(st.textPrimary).SingleLine()
				})

				ui.Column(c).FillWidth().Grow(1).MinHeight(0).Padding(0, 10, 16, 10).Children(func() {
					settingsSidebarTabs(a, c, st, items)
				})
			})

			// Vertical Hairline Divider
			ui.Box(c).Width(1).FillHeight().Shrink(0).Background(st.divider)

			// Right Detail Pane: Active Section Header + Scrollable Content
			ui.Column(c.Key("settings-detail")).Grow(1).MinWidth(0).FillHeight().Children(func() {
				ui.Column(c).FillWidth().Padding(18, contentPadLeft, 13, contentPadLeft).Gap(2).Children(func() {
					ui.Text(c, activeItem.label).FontSize(16).FontWeight(650).TextColor(st.textPrimary).SingleLine()
					ui.Text(c, activeItem.subtitle).FontSize(12).TextColor(st.textMuted).SingleLine().TruncateMiddle()
				})

				ui.Box(c).FillWidth().Height(1).Background(st.divider)

				// Scrollable Body: tab panes glide vertically in sync with the left sidebar.
				const enterDist = float32(18)
				const exitDist = float32(12)
				tabPageMotion := ui.ElementTransition{
					Animation:    &theme.TabSpring,
					ExitDuration: 120 * time.Millisecond,
					ExitEase:     ui.EaseOut,
					Enter:        &ui.Motion{Y: enterDist * dir},
					Exit:         &ui.Motion{Y: -exitDist * dir},
				}
				ui.Box(c).FillWidth().Grow(1).MinHeight(0).Padding(0, scrollRightMargin, 0, 0).Children(func() {
					ui.Scroll(c.Key("settings-scroll")).Fill().
						TrackScroll(scrollState).
						ScrollbarInsets(4, 0, 4, 0).
						ScrollbarStyle(ui.ScrollbarStyle{
							TrackWidth: 10,
							ThumbWidth: 5,
							MinLength:  28,
							Thumb:      st.scrollThumb,
							Hover:      st.scrollThumbHover,
							Active:     st.scrollThumbActive,
						}).
						Children(func() {
							ui.Box(c.Key("settings-tab-stage")).FillWidth().ClipY().
								ChildExit(ui.Motion{Y: -exitDist * dir}).
								Children(func() {
									ui.Column(c.Key(s.DialogTab)).FillWidth().Gap(16).
										Padding(16, gutter, 18, contentPadLeft).
										Transition(tabPageMotion).
										Children(func() {
											switch s.DialogTab {
											case state.SearchTabRemote:
												remoteServiceTab(a, c, st)
											case state.SearchTabCull:
												cullSettingsTab(a, c, st)
											case state.SearchTabSync:
												syncSettingsTab(a, c, st)
											case state.SearchTabEnv:
												environmentTab(a, c, st)
											default:
												localModelTab(a, c, st)
											}
										})
								})
						})
				})

				if s.ModelErr != "" {
					ui.Row(c.Key("model-err")).FillWidth().Margin(0, contentPadLeft, 16, contentPadLeft).
						Padding(8, 12).Radius(9).Background(st.dangerSoft).
						Transition(theme.PillMotion).Children(func() {
						ui.Text(c, s.ModelErr).FontSize(11.5).FontWeight(550).TextColor(st.danger)
					})
				}
			})
		})
	})
}

func settingsSidebarTabs(a *state.Browser, c *ui.Context, st sheetStyle, items []settingsTabItem) {
	s := &a.Search
	tabs := ui.TabsBase(c, &s.DialogTab, len(items))
	tabs.List.Column().FillWidth().FocusGroup(ui.Vertical).Gap(3).Label("设置分类").
		OnChange(func() {
			if s.RemoteDirty() {
				a.ApplyRemoteSettings()
			}
			s.ModelErr = ""
			a.RefreshSearchAssetStatus()
			if s.DialogTab == state.SearchTabSync {
				a.RefreshSyncDevices()
			}
		}).Children(func() {
		for i, item := range items {
			active := s.DialogTab == item.id
			tab := tabs.Tab(i).FillWidth().Padding(6.5, 9).Radius(8).
				AlignItems(ui.Center).Gap(9).
				Cursor(ui.CursorPointer).Label(item.label).FocusRing(false)
			bg := ui.Transparent
			if !active && tab.Hovered() {
				bg = st.hoverBg
			}
			tab.Background(bg).Transition(theme.ColorEase)

			textCol := st.textSecondary
			weight := 500
			badgeBg := item.badgeColor
			if active {
				textCol = ui.Hex("#FFFFFF")
				weight = 600
				badgeBg = ui.RGBA(255, 255, 255, 0.22)
			} else if tab.Hovered() {
				textCol = st.textPrimary
			}
			tab.Children(func() {
				if active {
					ui.Box(c.Key("tab-active-pill")).Absolute().Fill().Radius(8).
						Background(st.cobalt).ZIndex(-1).PassThrough().
						Transition(ui.ElementTransition{
							Match:     settingsTabPillMatch{},
							Animation: &theme.TabSpring,
						})
				}
				badge := ui.Box(c).Size(22, 22).Radius(6).Center().Shrink(0)
				badge.Background(badge.AnimateColor("badge", badgeBg, theme.TextColorEase)).Children(func() {
					ui.Icon(c, item.icon).FontSize(12.5).TextColor(ui.Hex("#FFFFFF"))
				})
				txt := ui.Text(c, item.label).FontSize(13).FontWeight(weight).Grow(1).MinWidth(0).SingleLine()
				txt.TextColor(txt.AnimateColor("col", textCol, theme.TextColorEase))
			})
		}
	})
}

func localModelTab(a *state.Browser, c *ui.Context, st sheetStyle) {
	// UPPER ZONE: Twin Symmetrical Rectangular Model Upload Plates (Left = 召回模型, Right = 二次精排)
	ui.Row(c).FillWidth().Gap(14).AlignItems(ui.Stretch).Children(func() {
		embedModelColumn(a, c, st)
		rerankModelColumn(a, c, st)
	})

	// MIDDLE ZONE: Unified Top-to-Bottom Online Download Flow (Mirror + HF Token -> Model Input -> Download)
	unifiedDownloadPanel(a, c, st)

	// BOTTOM ZONE: Quiet Runtime Accel & Old Cache Strip (NO storage path shown or editable!)
	runtimeAndCacheStrip(a, c, st)
}

func embedModelColumn(a *state.Browser, c *ui.Context, st sheetStyle) {
	s := &a.Search
	dl := s.Downloads[search.SlotEmbed]
	uploading := s.Uploads[search.SlotEmbed]
	status := s.EmbedStatus

	stateLabel, stateCol := "待上传", st.textMuted
	switch {
	case uploading:
		stateLabel, stateCol = "导入中…", st.cobalt
	case dl.Active:
		stateLabel, stateCol = fmt.Sprintf("下载中 %d%%", int(dl.Fraction()*100)), st.violet
	case status.MissingProjector():
		stateLabel, stateCol = "缺少投影", st.amber
	case status.Ready:
		stateLabel, stateCol = "已就绪", st.emerald
	}

	ui.Column(c).Grow(1).MinWidth(0).Gap(8).Children(func() {
		ui.Row(c).FillWidth().Height(24).AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, "召回模型").FontSize(13.5).FontWeight(650).TextColor(st.textPrimary).SingleLine()
			ui.Text(c, "必选").FontSize(11).TextColor(st.textMuted).SingleLine()
			ui.Box(c).Grow(1)
			if s.Config.Mode == search.ModeRemote && status.Ready && !uploading && !dl.Active {
				textActionBtn(c, "切换使用本地", "切换使用本地模型", st.cobalt, s.LoadingModel, a.ApplyLocalSettings)
			} else {
				ui.Text(c, stateLabel).FontSize(11.5).FontWeight(550).TextColor(stateCol).SingleLine()
			}
		})
		modelDropPlate(a, c, st, search.SlotEmbed, true, status, dl, uploading,
			"拖入或点击上传召回模型", "支持 .gguf 权重文件")
	})
}

func rerankModelColumn(a *state.Browser, c *ui.Context, st sheetStyle) {
	s := &a.Search
	dl := s.Downloads[search.SlotRerank]
	uploading := s.Uploads[search.SlotRerank]
	status := s.RerankStatus
	enabled := s.DraftConfig.RerankEnabled

	ui.Column(c).Grow(1).MinWidth(0).Gap(8).Children(func() {
		ui.Row(c).FillWidth().Height(24).AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, "二次精排").FontSize(13.5).FontWeight(650).TextColor(st.textPrimary).SingleLine()
			ui.Text(c, "可选").FontSize(11).TextColor(st.textMuted).SingleLine()
			ui.Box(c).Grow(1)
			swLabel := "已关闭"
			if enabled {
				swLabel = "已启用"
			}
			ui.Text(c, swLabel).FontSize(11.5).TextColor(st.textMuted).SingleLine()
			ui.Switch(c, &s.DraftConfig.RerankEnabled).Label("启用二次精排").OnChange(func() {
				a.SetLocalRerankEnabled(s.DraftConfig.RerankEnabled)
			})
		})

		targetOp := float32(1)
		if !enabled {
			targetOp = 0.42
		}
		wrap := ui.Box(c.Key("rerank-plate-wrap")).FillWidth()
		wrap.Opacity(wrap.AnimateTo("op", targetOp, ui.Animation{
			Duration:  180 * time.Millisecond,
			Ease:      ui.EaseOut,
			NonMotion: true,
		}))
		wrap.Children(func() {
			modelDropPlate(a, c, st, search.SlotRerank, enabled, status, dl, uploading,
				"拖入或点击上传精排模型", "开关无需重建索引")
		})
	})
}

func modelDropPlate(
	a *state.Browser,
	c *ui.Context,
	st sheetStyle,
	slot string,
	enabled bool,
	status search.LocalModelStatus,
	dl state.DownloadState,
	uploading bool,
	emptyTitle, emptySub string,
) {
	s := &a.Search
	isTransferring := dl.Active || uploading
	isSolid := status.Ready || isTransferring

	plateLabel := "召回模型上传区"
	if slot == search.SlotRerank {
		plateLabel = "精排模型上传区"
	}

	plate := ui.Box(c.Key("plate-" + slot)).FillWidth().Height(152).Radius(12).Padding(14).
		Label(plateLabel).Transition(theme.ColorEase)

	if enabled && !isTransferring {
		if dropped := plate.DroppedFiles(); len(dropped) > 0 {
			a.UploadModelFiles(slot, dropped)
		}
	}
	dragOver := enabled && plate.FileDragOver()

	if isSolid {
		plate.Background(st.plateReady).Border(1, st.borderStrong)
	} else {
		bg := st.plateBg
		bdrCol := st.borderStrong
		if dragOver || (enabled && plate.Hovered()) {
			bg = st.plateHover
			bdrCol = st.cobalt
		}
		plate.Background(bg).Draw(func(painter *ui.Painter, r ui.Rect) {
			painter.StrokeDashed(r, bdrCol, 12, 1.5)
			tickCol := st.textFaint.Alpha(0.65)
			if dragOver {
				tickCol = st.cobalt
			}
			const inset = float32(9)
			const arm = float32(7)
			x0, y0 := r.X+inset, r.Y+inset
			x1, y1 := r.X+r.W-inset, r.Y+r.H-inset
			painter.Line(x0, y0, x0+arm, y0, 1, tickCol)
			painter.Line(x0, y0, x0, y0+arm, 1, tickCol)
			painter.Line(x1-arm, y0, x1, y0, 1, tickCol)
			painter.Line(x1, y0, x1, y0+arm, 1, tickCol)
			painter.Line(x0, y1, x0+arm, y1, 1, tickCol)
			painter.Line(x0, y1-arm, x0, y1, 1, tickCol)
			painter.Line(x1-arm, y1, x1, y1, 1, tickCol)
			painter.Line(x1, y1-arm, x1, y1, 1, tickCol)
		})
	}

	plate.Children(func() {
		switch {
		case isTransferring:
			ringCol := st.violet
			stageText := "正在从 " + s.MirrorLabel() + " 下载"
			indet := dl.BytesTotal <= 0 || dl.Stage == "verifying" || dl.Stage == "extracting"
			ringLabel := fmt.Sprintf("%d%%", int(dl.Fraction()*100))
			if uploading {
				ringCol = st.cobalt
				stageText = "正在导入并校验本地模型"
				indet = true
				ringLabel = "导入"
			} else if dl.Stage == "verifying" {
				stageText = "正在校验模型权重"
				ringLabel = "校验"
			} else if dl.BytesTotal <= 0 {
				ringLabel = "…"
			}

			targetName := strings.TrimSpace(s.DownloadInput)
			if targetName == "" {
				targetName = slotDisplayName(slot)
			}
			footMsg := "完成后自动校验写入"
			if dl.SpeedBPS > 0 {
				footMsg = fmt.Sprintf("%.1f MB/s · 完成后自动校验", dl.SpeedBPS/(1<<20))
			}

			ui.Column(c).Fill().Justify(ui.SpaceBetween).Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(12).Children(func() {
					// Circular progress ring inside the model plate
					drawPlateProgressRing(c, st.ringTrack, ringCol, dl.Fraction(), indet, ringLabel)

					ui.Column(c).Grow(1).MinWidth(0).Gap(4).Children(func() {
						ui.Text(c, stageText).FontSize(11.5).FontWeight(550).TextColor(ringCol).SingleLine().TruncateMiddle()
						ui.Text(c, targetName).FontSize(12.5).FontWeight(600).TextColor(st.textPrimary).SingleLine().TruncateMiddle().Tooltip(targetName)
						ui.Text(c, footMsg).FontSize(11).TextColor(st.textMuted).SingleLine().TruncateMiddle()
					})
				})

				ui.Column(c).FillWidth().Gap(8).Children(func() {
					ui.Box(c).FillWidth().Height(1).Background(st.divider)
					ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
						ui.Text(c, "下载可在后台继续，关闭弹窗不中断").FontSize(11).TextColor(st.textMuted).Grow(1).MinWidth(0).SingleLine().TruncateMiddle()
						if dl.Active {
							textActionBtn(c, "取消", "取消下载"+slotDisplayName(slot), st.textMuted, false, func() {
								a.CancelSlotDownload(slot)
							})
						}
					})
				})
			})

		case status.Ready:
			badgeCol := st.emerald
			badgeText := "已校验可用"
			switch {
			case status.IncompatibleReranker():
				badgeCol = st.amber
				badgeText = "缺少精排模板"
			case status.MissingProjector():
				badgeCol = st.amber
				badgeText = "缺少视觉投影"
			}
			ui.Column(c).Fill().Justify(ui.SpaceBetween).Children(func() {
				ui.Column(c).FillWidth().Gap(5).Children(func() {
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
						ui.Box(c).Size(6.5, 6.5).Radius(999).Background(badgeCol).Shrink(0)
						ui.Text(c, badgeText).FontSize(11.5).FontWeight(550).TextColor(badgeCol).SingleLine()
						ui.Box(c).Grow(1)
						if status.SizeBytes > 0 {
							ui.Text(c, format.Bytes(status.SizeBytes)).FontSize(11.5).TextColor(st.textMuted).SingleLine()
						}
					})
					ui.Text(c, status.Filename).FontSize(12.5).FontWeight(650).TextColor(st.textPrimary).
						SingleLine().TruncateMiddle().Tooltip(status.Filename)
					switch {
					case status.IncompatibleReranker():
						tip := "该 GGUF 缺少 llama.cpp 多模态精排所需的 tokenizer.chat_template.rerank 元数据，请换用兼容仓库（如 gorse-io/Qwen3-VL-Reranker-2B-GGUF）。"
						ui.Text(c, "GGUF 缺少精排模板，请换用兼容仓库").FontSize(10.5).TextColor(st.amber).
							SingleLine().TruncateMiddle().Tooltip(tip)
					case status.Projector != "":
						ui.Text(c, "视觉投影："+status.Projector).FontSize(10.5).TextColor(st.textMuted).
							SingleLine().TruncateMiddle().Tooltip(status.Projector)
					default:
						tip := "未找到配套的 mmproj 视觉投影文件，图片检索或精排会报错。请重新下载含 mmproj 的仓库，或将主权重与 mmproj .gguf 一并导入。"
						ui.Text(c, "未配对 mmproj，多模态看图/精排将不可用").FontSize(10.5).TextColor(st.amber).
							SingleLine().TruncateMiddle().Tooltip(tip)
					}
				})

				if slot == search.SlotEmbed && s.Config.Mode == search.ModeLocal &&
					status.Filename == s.Config.Embed.Filename && status.Projector == s.Config.Embed.Projector {
					localIndexSummary(a, c, st)
				}

				ui.Column(c).FillWidth().Gap(8).Children(func() {
					ui.Box(c).FillWidth().Height(1).Background(st.divider)
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(10).Children(func() {
						textActionBtn(c, "更换文件", "更换"+slotDisplayName(slot), st.cobalt, !enabled || a.Picking, func() {
							a.PickModelFile(slot)
						})
						textActionBtn(c, "在线下载", "在线下载"+slotDisplayName(slot), st.textSecondary, !enabled, func() {
							a.OpenDownloadFor(slot)
						})
						ui.Box(c).Grow(1)
						textActionBtn(c, "移除", "移除"+slotDisplayName(slot), st.textMuted, !enabled || s.LoadingModel, func() {
							a.RemoveModelSlot(slot)
						})
					})
				})
			})

		default:
			ui.Column(c).Fill().AlignItems(ui.Center).Justify(ui.Center).Gap(8).Children(func() {
				uploadZone := ui.ButtonBase(c).FillWidth().Padding(4, 4).Radius(8).
					Center().Cursor(ui.CursorPointer).Disabled(!enabled || a.Picking).
					Label("上传" + slotDisplayName(slot)).
					OnClick(func() { a.PickModelFile(slot) })
				uploadZone.Children(func() {
					ui.Column(c).AlignItems(ui.Center).Gap(6).Children(func() {
						icons.Logo(c, 28)
						ui.Column(c).AlignItems(ui.Center).Gap(2).Children(func() {
							ui.Text(c, emptyTitle).FontSize(12.5).FontWeight(550).TextColor(st.textPrimary).SingleLine()
							ui.Text(c, emptySub).FontSize(11).TextColor(st.textMuted).SingleLine()
						})
					})
				})

				textActionBtn(c, "从镜像在线下载", "从镜像下载"+slotDisplayName(slot), st.cobalt, !enabled, func() {
					a.OpenDownloadFor(slot)
				})
			})
		}
	})
}

func localIndexSummary(a *state.Browser, c *ui.Context, st sheetStyle) {
	s := &a.Search
	phase := a.ModelIndexPhase()
	if phase == state.ModelIndexNone {
		return
	}

	progress := s.ModelIndexProgressText()
	status, accent := "", st.textMuted
	switch phase {
	case state.ModelIndexRunning:
		status, accent = "建库中", st.cobalt
		if s.Index.Total > 0 {
			status = fmt.Sprintf("建库中 %d%%", int(s.ModelIndexFraction()*100))
		}
	case state.ModelIndexComplete:
		status, accent = "已完成 100%", st.emerald
	case state.ModelIndexPausedMemory, state.ModelIndexPausedUser, state.ModelIndexOffline, state.ModelIndexCompleteWithFailed:
		accent = st.amber
	case state.ModelIndexError:
		accent = st.danger
	}
	tip := progress
	if note := s.ModelIndexDetailNote(); note != "" {
		tip += "\n" + note
	}

	ui.Column(c).FillWidth().Gap(2).Label("照片索引详情").Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, "照片索引").FontSize(11.5).FontWeight(550).TextColor(st.textSecondary).Grow(1).SingleLine()
			if status != "" {
				ui.Text(c, status).FontSize(10.5).FontWeight(550).TextColor(accent).SingleLine()
			}
		})
		progressColor := st.textMuted
		if status == "" {
			progressColor = accent
		}
		ui.Text(c, progress).FontSize(10.5).TextColor(progressColor).SingleLine().TruncateMiddle().Tooltip(tip)
	})
}

func drawPlateProgressRing(c *ui.Context, trackCol, fgCol ui.Color, frac float64, indet bool, centerLabel string) {
	ui.Box(c).Size(52, 52).Center().Shrink(0).Draw(func(painter *ui.Painter, r ui.Rect) {
		cx := r.X + r.W/2
		cy := r.Y + r.H/2
		const radius = float32(21)
		const strokeW = float32(3.4)

		track := new(ui.Path).Circle(cx, cy, radius)
		painter.StrokePath(track, strokeW, trackCol)

		if indet {
			painter.AnimationFrame()
			start := float32(painter.Now().UnixMilli()%1800) / 1800.0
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
		sweep := float32(min(1, max(0.04, frac)))
		painter.Transform(ui.Rotation(-90), cx, cy, func() {
			arc := new(ui.Path).Circle(cx, cy, radius).Trim(0, sweep).Cap(ui.RoundCap)
			painter.StrokePath(arc, strokeW, fgCol)
		})
	}).Children(func() {
		ui.Text(c, centerLabel).FontSize(11).FontWeight(650).TextColor(fgCol).SingleLine()
	})
}

func slotDisplayName(slot string) string {
	if slot == search.SlotRerank {
		return "精排模型"
	}
	return "召回模型"
}

func unifiedDownloadPanel(a *state.Browser, c *ui.Context, st sheetStyle) {
	s := &a.Search
	ui.Column(c.Key("dl-panel")).FillWidth().Radius(12).Background(st.surfaceMuted).Border(1, st.divider).Children(func() {
		// Panel Header
		ui.Row(c).FillWidth().Padding(10, 14).AlignItems(ui.Center).Gap(10).Children(func() {
			toggleBtn := ui.ButtonBase(c).AlignItems(ui.Center).Gap(6).Cursor(ui.CursorPointer).
				Label("展开或收起在线下载模型").
				OnClick(func() { s.DownloadPanelOpen = !s.DownloadPanelOpen })
			toggleBtn.Children(func() {
				rotTarget := float32(0)
				if s.DownloadPanelOpen {
					rotTarget = 90
				}
				chev := ui.Icon(c.Key("dl-chevron"), icons.ChevronRight).FontSize(13).TextColor(st.textMuted)
				chev.Rotate(chev.AnimateTo("rot", rotTarget, theme.SwitchSpring))
				ui.Text(c, "在线下载模型").FontSize(13).FontWeight(650).TextColor(st.textPrimary).SingleLine()
			})

			if s.DownloadPanelOpen {
				ui.Row(c.Key("dl-target-wrap")).AlignItems(ui.Center).Gap(6).
					Transition(ui.ElementTransition{
						Animation: &theme.SwitchSpring,
						Enter:     &ui.Motion{X: -6},
						Exit:      &ui.Motion{X: -6},
					}).Children(func() {
					ui.Text(c, "下载到").FontSize(11.5).TextColor(st.textMuted).SingleLine()
					ui.Row(c).Padding(2).Gap(2).Radius(7).Background(st.canvas).Border(1, st.divider).Children(func() {
						downloadTargetPill(a, c, st, search.SlotEmbed, "召回模型")
						downloadTargetPill(a, c, st, search.SlotRerank, "二次精排")
					})
				})
			}

			ui.Box(c).Grow(1)
			collapseLabel := "展开"
			if s.DownloadPanelOpen {
				collapseLabel = "收起"
			}
			textActionBtn(c, collapseLabel, collapseLabel+"下载面板", st.textMuted, false, func() {
				s.DownloadPanelOpen = !s.DownloadPanelOpen
			})
		})

		if !s.DownloadPanelOpen {
			return
		}

		ui.Column(c.Key("dl-panel-body")).FillWidth().Transition(theme.CollapseMotion).Children(func() {
			ui.Box(c).FillWidth().Height(1).Background(st.divider)

			// Panel Body: Causal order -> 1. Mirror (+ HF Token / Custom URL) -> 2. Model Input + CTA
			ui.Column(c).FillWidth().Padding(12, 14, 14, 14).Gap(12).Children(func() {
				// Step 1: Mirror selector (4 equal segments with sliding active pill)
				ui.Column(c).FillWidth().Gap(6).Children(func() {
					ui.Text(c, "下载镜像").FontSize(12).FontWeight(550).TextColor(st.textSecondary).SingleLine()
					ui.Row(c.Key("mirror-seg")).FillWidth().Padding(2.5).Gap(2.5).Radius(9).
						Background(st.canvas).Border(1, st.divider).Children(func() {
						mirrors := []struct {
							mode  search.MirrorMode
							label string
						}{
							{search.MirrorModelScope, "ModelScope"},
							{search.MirrorHuggingFace, "Hugging Face"},
							{search.MirrorHFMirror, "HF-Mirror"},
							{search.MirrorCustom, "自定义镜像"},
						}
						for _, m := range mirrors {
							active := s.DraftConfig.Mirror == m.mode
							btn := ui.ButtonBase(c.Key(m.mode)).Grow(1).MinWidth(0).Height(28).Radius(7).Center().
								Cursor(ui.CursorPointer).Label(m.label).AccessSelected(active).
								OnClick(func() { a.SetMirror(m.mode) })
							bg := ui.Transparent
							if !active && btn.Hovered() {
								bg = st.hoverBg
							}
							btn.Background(bg).Transition(theme.ColorEase).Children(func() {
								if active {
									ui.Box(c.Key("mirror-active")).Absolute().Fill().Radius(7).
										Background(st.surface).
										Shadow(0, 1, 2.5, 0, ui.RGBA(0, 0, 0, 0.08)).
										ZIndex(-1).PassThrough().
										Transition(ui.ElementTransition{
											Match:     settingsMirrorPillMatch{},
											Animation: &theme.SwitchSpring,
										})
								}
								col, w := st.textMuted, 450
								if active {
									col, w = st.textPrimary, 600
								}
								txt := ui.Text(c, m.label).FontSize(12).FontWeight(w).SingleLine()
								txt.TextColor(txt.AnimateColor("col", col, theme.TextColorEase))
							})
						}
					})
				})

				// Step 1b: Conditional Hugging Face Token (required when HF mirror is selected)
				if s.DraftConfig.Mirror == search.MirrorHuggingFace {
					ui.Row(c.Key("hf-token-card")).FillWidth().Radius(9).Background(st.surface).Clip().
						Transition(theme.CollapseMotion).Children(func() {
						ui.Box(c).Width(3).FillHeight().Background(st.cobalt)
						ui.Column(c).Grow(1).MinWidth(0).Padding(10, 12).Gap(7).Children(func() {
							ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
								ui.Text(c, "Hugging Face Token").FontSize(12).FontWeight(600).TextColor(st.textPrimary).SingleLine()
								ui.Text(c, "必填").FontSize(11).FontWeight(650).TextColor(st.cobalt).SingleLine()
								ui.Box(c).Grow(1)
								ui.Text(c, "仅保存在本机私有配置").FontSize(10.5).TextColor(st.textMuted).SingleLine()
							})
							ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
								tokenInput := ui.TextInput(c.Key("hf-token"), &s.DraftConfig.HFToken).
									Grow(1).MinWidth(0).Height(32).Padding(0, 10).Radius(8).
									Background(st.canvas).Border(1, st.borderStrong).
									Placeholder("输入以 hf_ 开头的 Access Token").Label("Hugging Face Token").
									OnChange(func() {
										s.HFTokenErr = ""
										a.PersistSearchPreferences()
									}).
									OnSubmit(a.PersistSearchPreferences)
								if !s.HFTokenVisible {
									tokenInput.Password()
								}
								toggleLbl := "显示"
								if s.HFTokenVisible {
									toggleLbl = "隐藏"
								}
								subtleBtn(c, st, toggleLbl, false, func() { s.HFTokenVisible = !s.HFTokenVisible })
							})
							if s.HFTokenErr != "" {
								ui.Text(c.Key("hf-token-err"), s.HFTokenErr).FontSize(11.5).FontWeight(550).TextColor(st.danger).
									Transition(theme.PillMotion)
							}
						})
					})
				}

				// Step 1c: Conditional Custom Mirror URL
				if s.DraftConfig.Mirror == search.MirrorCustom {
					ui.Column(c.Key("custom-mirror-card")).FillWidth().Gap(5).
						Transition(theme.CollapseMotion).Children(func() {
						ui.Text(c, "镜像根地址").FontSize(12).FontWeight(550).TextColor(st.textSecondary).SingleLine()
						ui.TextInput(c.Key("custom-mirror"), &s.DraftConfig.CustomMirror).
							FillWidth().Height(32).Padding(0, 10).Radius(8).
							Background(st.surface).Border(1, st.borderStrong).
							Placeholder("https://mirror.example.com/models").Label("镜像根地址").
							OnChange(a.PersistSearchPreferences).
							OnSubmit(a.PersistSearchPreferences)
					})
				}

				// Step 2: Full-width Model Name / Repo / URL Input + Download CTA
				ui.Column(c).FillWidth().Gap(6).Children(func() {
					targetName := slotDisplayName(s.DownloadTarget)
					sample := "gorse-io/Qwen3-VL-Embedding-2B-GGUF"
					if s.DownloadTarget == search.SlotRerank {
						sample = "gorse-io/Qwen3-VL-Reranker-2B-GGUF"
					}
					placeholder := "例如 " + sample
					if s.DraftConfig.Mirror == search.MirrorHuggingFace {
						placeholder += " 或完整 .gguf 链接"
					}
					ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
						ui.Text(c, targetName+"名称或仓库地址").FontSize(12).FontWeight(550).TextColor(st.textSecondary).Grow(1).SingleLine()
						textActionBtn(c, "填入示例模型", "填入示例模型", st.cobalt, false, a.FillSampleModelRepo)
					})
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
						ui.TextInput(c.Key("dl-repo"), &s.DownloadInput).
							Grow(1).MinWidth(0).Height(34).Padding(0, 10).Radius(8).
							Background(st.surface).Border(1, st.borderStrong).
							Placeholder(placeholder).Label("模型名称或仓库地址").
							OnChange(func() { s.ModelErr = "" }).
							OnSubmit(a.StartCustomDownload)

						downloading := s.Downloads[s.DownloadTarget].Active || s.Uploads[s.DownloadTarget]
						ctaLabel := "开始下载"
						if downloading {
							ctaLabel = "下载中…"
						}
						primarySquareBtn(c, st, ctaLabel, downloading || s.LoadingModel, a.StartCustomDownload)
					})
				})
			})
		})
	})
}

func downloadTargetPill(a *state.Browser, c *ui.Context, st sheetStyle, slot, label string) {
	s := &a.Search
	active := s.DownloadTarget == slot
	btn := ui.ButtonBase(c.Key(slot)).Padding(3, 9).Radius(5).Cursor(ui.CursorPointer).
		Label("下载到" + label).AccessSelected(active).
		OnClick(func() {
			a.SetDownloadTarget(slot)
		})
	bg := ui.Transparent
	if !active && btn.Hovered() {
		bg = st.hoverBg
	}
	btn.Background(bg).Transition(theme.ColorEase).Children(func() {
		if active {
			ui.Box(c.Key("target-active")).Absolute().Fill().Radius(5).
				Background(st.surface).
				Shadow(0, 1, 2, 0, ui.RGBA(0, 0, 0, 0.08)).
				ZIndex(-1).PassThrough().
				Transition(ui.ElementTransition{
					Match:     settingsTargetPillMatch{},
					Animation: &theme.SwitchSpring,
				})
		}
		col, w := st.textMuted, 450
		if active {
			col, w = st.textPrimary, 600
		}
		txt := ui.Text(c, label).FontSize(11.5).FontWeight(w).SingleLine()
		txt.TextColor(txt.AnimateColor("col", col, theme.TextColorEase))
	})
}

func runtimeAndCacheStrip(a *state.Browser, c *ui.Context, st sheetStyle) {
	s := &a.Search
	accelLabel := s.AccelLabel()
	cacheMsg := "暂无多余的历史模型向量缓存"
	if s.OldCache.Versions > 0 {
		cacheMsg = fmt.Sprintf("保留 %d 个历史模型缓存（%d 张 · %s）",
			s.OldCache.Versions, s.OldCache.Rows, format.Bytes(s.OldCache.Bytes))
	}
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(12).Padding(2, 0, 0, 0).Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(8).Shrink(0).Children(func() {
			ui.Text(c, "硬件加速").FontSize(12).TextColor(st.textSecondary).SingleLine()
			ui.Select(c, &accelLabel, state.AccelOptions()).Width(104).
				Border(1, st.borderStrong).Label("硬件加速").OnChange(func() {
				a.SetLocalAccel(accelLabel)
			})
		})
		ui.Box(c).Grow(1)
		ui.Row(c).AlignItems(ui.Center).Gap(8).Shrink(1).MinWidth(0).Children(func() {
			ui.Text(c, cacheMsg).FontSize(11.5).TextColor(st.textMuted).SingleLine().TruncateMiddle()
			subtleBtn(c, st, "清理旧缓存", s.OldCache.Versions == 0, a.ClearOldVectorCache)
		})
	})
}

func remoteServiceTab(a *state.Browser, c *ui.Context, st sheetStyle) {
	s := &a.Search
	r := &s.DraftConfig.Remote

	// Base URL & Model / API Key
	ui.Column(c).FillWidth().Gap(12).Padding(14).Radius(12).
		Background(st.surfaceMuted).Border(1, st.divider).Children(func() {
		ui.Column(c).FillWidth().Gap(5).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
				ui.Text(c, "服务地址（OpenAI / Ollama 兼容接口）").FontSize(12).FontWeight(550).TextColor(st.textSecondary).Grow(1).SingleLine()
				if s.RemoteDims > 0 {
					ui.Text(c, fmt.Sprintf("%d 维", s.RemoteDims)).FontSize(11).FontWeight(600).TextColor(st.emerald).SingleLine()
				}
			})
			urlInput := ui.TextInput(c.Key("remote-url"), &r.BaseURL).FillWidth().Height(34).Padding(0, 10).Radius(8).
				Background(st.surface).Border(1, st.borderStrong).
				Placeholder("http://127.0.0.1:11434/v1").Label("外部服务地址").
				OnChange(a.MarkRemoteDirty).
				OnSubmit(a.ApplyRemoteSettings)
			if urlInput.FocusLeft() && s.RemoteDirty() {
				a.ApplyRemoteSettings()
			}
		})

		ui.Row(c).FillWidth().Gap(10).Children(func() {
			ui.Column(c).Grow(1).MinWidth(0).Gap(5).Children(func() {
				ui.Text(c, "召回模型名").FontSize(12).FontWeight(550).TextColor(st.textSecondary).SingleLine()
				embedInput := ui.TextInput(c.Key("remote-embed"), &r.EmbedModel).FillWidth().Height(34).Padding(0, 10).Radius(8).
					Background(st.surface).Border(1, st.borderStrong).
					Placeholder("qwen3-vl-embedding:2b").Label("召回模型名").
					OnChange(a.MarkRemoteDirty).
					OnSubmit(a.ApplyRemoteSettings)
				if embedInput.FocusLeft() && s.RemoteDirty() {
					a.ApplyRemoteSettings()
				}
			})
			ui.Column(c).Grow(1).MinWidth(0).Gap(5).Children(func() {
				ui.Text(c, "API Key（本机可留空）").FontSize(12).FontWeight(550).TextColor(st.textSecondary).SingleLine()
				keyInput := ui.TextInput(c.Key("remote-key"), &r.APIKey).FillWidth().Height(34).Padding(0, 10).Radius(8).Password().
					Background(st.surface).Border(1, st.borderStrong).
					Placeholder("sk-…").Label("外部服务 API Key").
					OnChange(a.MarkRemoteDirty).
					OnSubmit(a.ApplyRemoteSettings)
				if keyInput.FocusLeft() && s.RemoteDirty() {
					a.ApplyRemoteSettings()
				}
			})
		})

		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			msg := s.RemoteTestMsg
			col := st.textMuted
			if msg == "" {
				msg = "点击「测试连接」验证接口并自动探测向量维度"
			} else if s.RemoteTestOK {
				col = st.emerald
			} else if !s.RemoteTesting {
				col = st.danger
			}
			ui.Text(c, msg).FontSize(11.5).TextColor(col).Grow(1).MinWidth(0).SingleLine().TruncateMiddle().Tooltip(msg)
			btnLbl := "测试连接"
			if s.RemoteTesting {
				btnLbl = "检测中…"
			}
			subtleBtn(c, st, btnLbl, s.RemoteTesting || strings.TrimSpace(r.BaseURL) == "", a.TestRemoteConnection)
		})
	})

	// Optional External Rerank
	ui.Column(c).FillWidth().Gap(10).Padding(14).Radius(12).
		Background(st.surfaceMuted).Border(1, st.divider).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
				ui.Text(c, "启用外部精排接口（可选）").FontSize(12.5).FontWeight(600).TextColor(st.textPrimary).SingleLine()
				ui.Text(c, "兼容 /v1/rerank 格式；关闭则直接按向量相似度排序").FontSize(11.5).TextColor(st.textMuted).SingleLine().TruncateMiddle()
			})
			ui.Switch(c, &r.RerankEnabled).Label("启用外部精排接口").OnChange(a.ApplyRemoteSettings)
		})
		if r.RerankEnabled {
			ui.Row(c.Key("remote-rerank-fields")).FillWidth().Gap(10).Transition(theme.CollapseMotion).Children(func() {
				ui.Column(c).Grow(1).MinWidth(0).Gap(5).Children(func() {
					ui.Text(c, "精排地址（留空复用上方地址）").FontSize(12).FontWeight(550).TextColor(st.textSecondary).SingleLine()
					rrURLInput := ui.TextInput(c.Key("remote-rr-url"), &r.RerankURL).FillWidth().Height(34).Padding(0, 10).Radius(8).
						Background(st.surface).Border(1, st.borderStrong).
						Placeholder("http://192.168.1.50:8081/v1/rerank").Label("外部精排地址").
						OnChange(a.MarkRemoteDirty).
						OnSubmit(a.ApplyRemoteSettings)
					if rrURLInput.FocusLeft() && s.RemoteDirty() {
						a.ApplyRemoteSettings()
					}
				})
				ui.Column(c).Grow(1).MinWidth(0).Gap(5).Children(func() {
					ui.Text(c, "精排模型名").FontSize(12).FontWeight(550).TextColor(st.textSecondary).SingleLine()
					rrModelInput := ui.TextInput(c.Key("remote-rr-model"), &r.RerankModel).FillWidth().Height(34).Padding(0, 10).Radius(8).
						Background(st.surface).Border(1, st.borderStrong).
						Placeholder("qwen3-vl-reranker:2b").Label("外部精排模型名").
						OnChange(a.MarkRemoteDirty).
						OnSubmit(a.ApplyRemoteSettings)
					if rrModelInput.FocusLeft() && s.RemoteDirty() {
						a.ApplyRemoteSettings()
					}
				})
			})
		}
	})

	note := "本机或局域网地址仅发送最长边 512px 的预览图用于计算向量，原件始终保留在本地且只读。"
	if !search.IsLocalNetworkURL(r.BaseURL) {
		note = "公网服务地址：建库与搜索会将最长边 512px 的压缩图与查询描述发往该服务商，请确认隐私策略。"
	}
	ui.Text(c, note).FontSize(11.5).TextColor(st.textMuted)
}

func cullSettingsTab(a *state.Browser, c *ui.Context, st sheetStyle) {
	cfg := a.Cull.Config
	cfg.Normalize()
	hamming := cfg.MaxHammingDistance()

	ui.Column(c).FillWidth().Gap(14).Children(func() {
		// Grouping presets + custom Hamming distance slider (no time-window cutoff)
		ui.Column(c).FillWidth().Padding(14, 16).Radius(12).Gap(12).
			Background(st.surfaceMuted).Border(1, st.divider).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(10).Children(func() {
				ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
					ui.Text(c, "相似画面分组规则").FontSize(13.5).FontWeight(600).TextColor(st.textPrimary).SingleLine()
					ui.Text(c, fmt.Sprintf("按顺序比较相邻照片，汉明码距离 ≤ %d / 64 即自动叠放成组（不限拍摄时间间隔）", hamming)).
						FontSize(12).TextColor(st.textMuted).SingleLine().TruncateMiddle()
				})
				if cfg.Sensitivity == cull.SensitivityCustom {
					ui.Box(c).Padding(2.5, 8).Radius(999).Background(st.cobalt.Alpha(0.14)).Shrink(0).Children(func() {
						ui.Text(c, "自定义").FontSize(11).FontWeight(600).TextColor(st.cobalt).SingleLine()
					})
				}
			})

			levels := []struct {
				val   cull.Sensitivity
				label string
				hint  string
			}{
				{cull.SensitivityStrict, "严格", "距离 ≤ 10"},
				{cull.SensitivityStandard, "标准", "距离 ≤ 16"},
				{cull.SensitivityLoose, "宽松", "距离 ≤ 22"},
			}
			ui.Row(c).FillWidth().Gap(8).Children(func() {
				for _, lv := range levels {
					active := cfg.Sensitivity == lv.val
					val := lv.val
					btn := ui.ButtonBase(c.Key("cull-sens-"+string(lv.val))).Grow(1).Padding(8, 10).Radius(10).
						AlignItems(ui.Center).Justify(ui.Center).Cursor(ui.CursorPointer).
						Label(lv.label).AccessSelected(active).
						OnClick(func() {
							next := a.Cull.Config
							next.ApplySensitivity(val)
							a.SetCullConfig(next)
						})
					bg := st.surface
					bdr := st.divider
					titleCol := st.textPrimary
					if active {
						bg = st.cobalt.Alpha(0.14)
						bdr = st.cobalt.Alpha(0.55)
						titleCol = st.cobalt
					} else if btn.Hovered() {
						bg = st.hoverBg
						bdr = st.borderStrong
					}
					btn.Background(bg).Border(1, bdr).Transition(theme.ColorEase).Children(func() {
						ui.Column(c).Center().Gap(2).Children(func() {
							ui.Text(c, lv.label).FontSize(12.5).FontWeight(600).TextColor(titleCol).SingleLine()
							ui.Text(c, lv.hint).FontSize(10.5).TextColor(st.textMuted).SingleLine()
						})
					})
				}
			})
		})

		// Toggle options list
		ui.Column(c).FillWidth().Padding(4, 16).Radius(12).
			Background(st.surfaceMuted).Border(1, st.divider).Children(func() {
			autoRec := cfg.AutoRecommend
			cullSwitchRow(c, st, "自动分析并推荐最佳帧", "后台评估主体锐度与曝光均衡，在叠组封面和胶片条中标出推荐帧", &autoRec, func() {
				next := a.Cull.Config
				next.AutoRecommend = autoRec
				a.SetCullConfig(next)
			})
			ui.Box(c).FillWidth().Height(1).Background(st.divider)

			defaultCompare := cfg.DefaultCompareMode
			cullSwitchRow(c, st, "打开分组默认进入双图对比", "双击叠组时直接并排对比基准帧与候选帧（预览中可按 C 随时切换）", &defaultCompare, func() {
				next := a.Cull.Config
				next.DefaultCompareMode = defaultCompare
				a.SetCullConfig(next)
			})
			ui.Box(c).FillWidth().Height(1).Background(st.divider)

			skipVideos := cfg.SkipVideos
			cullSwitchRow(c, st, "选片分组跳过视频", "视频文件保持单独展示，不并入相似叠组", &skipVideos, func() {
				next := a.Cull.Config
				next.SkipVideos = skipVideos
				a.SetCullConfig(next)
			})
		})

		ui.Text(c, "提示：点击右上角「连拍选片」按钮开启/关闭叠组，汉明码距离可在顶部选片条中实时滑动微调；预览中可按 C 切双图、Z 放大、B 设为基准、S 选中、[/] 切上下组。").
			FontSize(11.5).TextColor(st.textMuted)
	})
}

func cullSwitchRow(c *ui.Context, st sheetStyle, title, sub string, value *bool, onChange func()) {
	ui.Row(c).FillWidth().Padding(11, 0).AlignItems(ui.Center).Gap(12).Children(func() {
		ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
			ui.Text(c, title).FontSize(13).FontWeight(550).TextColor(st.textPrimary).SingleLine()
			ui.Text(c, sub).FontSize(11.5).TextColor(st.textMuted)
		})
		ui.Switch(c, value).Label(title).OnChange(onChange)
	})
}

func environmentTab(a *state.Browser, c *ui.Context, st sheetStyle) {
	s := &a.Search
	ui.Column(c).FillWidth().Children(func() {
		exifStatus, exifCol := "可用", st.emerald
		if !a.Exiftool {
			exifStatus, exifCol = "未找到", st.amber
		}
		envRow(c, st, "ExifTool 元数据引擎", "解析 RAW 与 JPEG 拍摄时间及相机参数", exifStatus, exifCol)

		ui.Box(c).FillWidth().Height(1).Background(st.divider)

		rtStatus, rtCol := "已就绪", st.emerald
		if !s.RuntimeReady {
			rtStatus, rtCol = "首次启用自动下载", st.textMuted
		}
		envRow(c, st, "本地推理运行时", "由应用自动维护与本机芯片匹配的 llama-server", rtStatus, rtCol)
	})
}

func envRow(c *ui.Context, st sheetStyle, title, sub, status string, statusCol ui.Color) {
	ui.Row(c).FillWidth().Padding(14, 2).AlignItems(ui.Center).Gap(12).Children(func() {
		ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
			ui.Text(c, title).FontSize(13).FontWeight(550).TextColor(st.textPrimary).SingleLine()
			ui.Text(c, sub).FontSize(12).TextColor(st.textMuted).SingleLine().TruncateMiddle()
		})
		ui.Row(c).AlignItems(ui.Center).Gap(6).Shrink(0).Children(func() {
			ui.Box(c).Size(6.5, 6.5).Radius(999).Background(statusCol)
			ui.Text(c, status).FontSize(12).FontWeight(550).TextColor(statusCol).SingleLine()
		})
	})
}

func textActionBtn(c *ui.Context, text, label string, col ui.Color, disabled bool, onClick func()) {
	btn := ui.ButtonBase(c).Padding(2, 3).Radius(5).Cursor(ui.CursorPointer).Shrink(0).
		Disabled(disabled).Label(label).OnClick(onClick)
	fg := col
	if disabled {
		fg = col.Alpha(0.45)
	}
	btn.Children(func() {
		ui.Text(c, text).FontSize(11.5).FontWeight(550).TextColor(fg).SingleLine()
	})
}

func subtleBtn(c *ui.Context, st sheetStyle, label string, disabled bool, onClick func()) {
	btn := ui.ButtonBase(c).Height(30).Padding(0, 12).Radius(8).Center().Shrink(0).
		Cursor(ui.CursorPointer).Disabled(disabled).Label(label).OnClick(onClick)
	bg := st.surface
	fg := st.textSecondary
	bdr := st.borderStrong
	if disabled {
		bg = st.surfaceMuted
		fg = st.textFaint
		bdr = st.divider
	} else if btn.Hovered() {
		bg = st.hoverBg
		fg = st.textPrimary
	}
	btn.Background(bg).Border(1, bdr).Transition(theme.ColorEase).Children(func() {
		ui.Text(c, label).FontSize(12).FontWeight(500).TextColor(fg).SingleLine()
	})
}

func primarySquareBtn(c *ui.Context, st sheetStyle, label string, disabled bool, onClick func()) {
	btn := ui.ButtonBase(c).Height(34).Padding(0, 16).Radius(8).Center().Shrink(0).
		Cursor(ui.CursorPointer).Disabled(disabled).Label(label).OnClick(onClick)
	bg := st.cobalt
	fg := ui.Hex("#FFFFFF")
	if disabled {
		bg = st.surfaceMuted
		fg = st.textFaint
	} else if btn.Hovered() {
		bg = st.cobaltHover
	}
	btn.Background(bg).Transition(theme.ColorEase).Children(func() {
		ui.Text(c, label).FontSize(12.5).FontWeight(600).TextColor(fg).SingleLine()
	})
}
