package settings

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"lightdesk/internal/search"
	"lightdesk/internal/ui/components"
	"lightdesk/internal/ui/format"
	"lightdesk/internal/ui/icons"
	"lightdesk/internal/ui/state"
	"lightdesk/internal/ui/theme"
)

func localModelTab(a *state.Browser, c *ui.Context, st components.SheetStyle) {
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

func embedModelColumn(a *state.Browser, c *ui.Context, st components.SheetStyle) {
	s := &a.Search
	dl := s.Downloads[search.SlotEmbed]
	uploading := s.Uploads[search.SlotEmbed]
	status := s.EmbedStatus

	stateLabel, stateCol := "待上传", st.TextMuted
	switch {
	case uploading:
		stateLabel, stateCol = "导入中…", st.Cobalt
	case dl.Active:
		stateLabel, stateCol = fmt.Sprintf("下载中 %d%%", int(dl.Fraction()*100)), st.Violet
	case status.MissingProjector():
		stateLabel, stateCol = "缺少投影", st.Amber
	case status.Ready:
		stateLabel, stateCol = "已就绪", st.Emerald
	}

	ui.Column(c).Grow(1).MinWidth(0).Gap(8).Children(func() {
		ui.Row(c).FillWidth().Height(24).AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, "召回模型").FontSize(13.5).FontWeight(650).TextColor(st.TextPrimary).SingleLine()
			ui.Text(c, "必选").FontSize(11).TextColor(st.TextMuted).SingleLine()
			ui.Box(c).Grow(1)
			if s.Config.Mode == search.ModeRemote && status.Ready && !uploading && !dl.Active {
				components.TextActionButton(c, "切换使用本地", "切换使用本地模型", st.Cobalt, s.LoadingModel, a.ApplyLocalSettings)
			} else {
				ui.Text(c, stateLabel).FontSize(11.5).FontWeight(550).TextColor(stateCol).SingleLine()
			}
		})
		modelDropPlate(a, c, st, search.SlotEmbed, true, status, dl, uploading,
			"拖入或点击上传召回模型", "支持 .gguf 权重文件")
	})
}

func rerankModelColumn(a *state.Browser, c *ui.Context, st components.SheetStyle) {
	s := &a.Search
	dl := s.Downloads[search.SlotRerank]
	uploading := s.Uploads[search.SlotRerank]
	status := s.RerankStatus
	enabled := s.DraftConfig.RerankEnabled

	ui.Column(c).Grow(1).MinWidth(0).Gap(8).Children(func() {
		ui.Row(c).FillWidth().Height(24).AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, "二次精排").FontSize(13.5).FontWeight(650).TextColor(st.TextPrimary).SingleLine()
			ui.Text(c, "可选").FontSize(11).TextColor(st.TextMuted).SingleLine()
			ui.Box(c).Grow(1)
			swLabel := "已关闭"
			if enabled {
				swLabel = "已启用"
			}
			ui.Text(c, swLabel).FontSize(11.5).TextColor(st.TextMuted).SingleLine()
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
	st components.SheetStyle,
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
		plate.Background(st.PlateReady).Border(1, st.BorderStrong)
	} else {
		bg := st.PlateBg
		bdrCol := st.BorderStrong
		if dragOver || (enabled && plate.Hovered()) {
			bg = st.PlateHover
			bdrCol = st.Cobalt
		}
		plate.Background(bg).Draw(func(painter *ui.Painter, r ui.Rect) {
			painter.StrokeDashed(r, bdrCol, 12, 1.5)
			tickCol := st.TextFaint.Alpha(0.65)
			if dragOver {
				tickCol = st.Cobalt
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
			ringCol := st.Violet
			stageText := "正在从 " + s.MirrorLabel() + " 下载"
			indet := dl.BytesTotal <= 0 || dl.Stage == "verifying" || dl.Stage == "extracting"
			ringLabel := fmt.Sprintf("%d%%", int(dl.Fraction()*100))
			if uploading {
				ringCol = st.Cobalt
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
					components.ProgressRing(c, st.RingTrack, ringCol, dl.Fraction(), indet, ringLabel)

					ui.Column(c).Grow(1).MinWidth(0).Gap(4).Children(func() {
						ui.Text(c, stageText).FontSize(11.5).FontWeight(550).TextColor(ringCol).SingleLine().TruncateMiddle()
						ui.Text(c, targetName).FontSize(12.5).FontWeight(600).TextColor(st.TextPrimary).SingleLine().TruncateMiddle().Tooltip(targetName)
						ui.Text(c, footMsg).FontSize(11).TextColor(st.TextMuted).SingleLine().TruncateMiddle()
					})
				})

				ui.Column(c).FillWidth().Gap(8).Children(func() {
					ui.Box(c).FillWidth().Height(1).Background(st.Divider)
					ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
						ui.Text(c, "下载可在后台继续，关闭弹窗不中断").FontSize(11).TextColor(st.TextMuted).Grow(1).MinWidth(0).SingleLine().TruncateMiddle()
						if dl.Active {
							components.TextActionButton(c, "取消", "取消下载"+slotDisplayName(slot), st.TextMuted, false, func() {
								a.CancelSlotDownload(slot)
							})
						}
					})
				})
			})

		case status.Ready:
			badgeCol := st.Emerald
			badgeText := "已校验可用"
			switch {
			case status.IncompatibleReranker():
				badgeCol = st.Amber
				badgeText = "缺少精排模板"
			case status.MissingProjector():
				badgeCol = st.Amber
				badgeText = "缺少视觉投影"
			}
			ui.Column(c).Fill().Justify(ui.SpaceBetween).Children(func() {
				ui.Column(c).FillWidth().Gap(5).Children(func() {
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
						ui.Box(c).Size(6.5, 6.5).Radius(999).Background(badgeCol).Shrink(0)
						ui.Text(c, badgeText).FontSize(11.5).FontWeight(550).TextColor(badgeCol).SingleLine()
						ui.Box(c).Grow(1)
						if status.SizeBytes > 0 {
							ui.Text(c, format.Bytes(status.SizeBytes)).FontSize(11.5).TextColor(st.TextMuted).SingleLine()
						}
					})
					ui.Text(c, status.Filename).FontSize(12.5).FontWeight(650).TextColor(st.TextPrimary).
						SingleLine().TruncateMiddle().Tooltip(status.Filename)
					switch {
					case status.IncompatibleReranker():
						tip := "该 GGUF 缺少 llama.cpp 多模态精排所需的 tokenizer.chat_template.rerank 元数据，请换用兼容仓库（如 gorse-io/Qwen3-VL-Reranker-2B-GGUF）。"
						ui.Text(c, "GGUF 缺少精排模板，请换用兼容仓库").FontSize(10.5).TextColor(st.Amber).
							SingleLine().TruncateMiddle().Tooltip(tip)
					case status.Projector != "":
						ui.Text(c, "视觉投影："+status.Projector).FontSize(10.5).TextColor(st.TextMuted).
							SingleLine().TruncateMiddle().Tooltip(status.Projector)
					default:
						tip := "未找到配套的 mmproj 视觉投影文件，图片检索或精排会报错。请重新下载含 mmproj 的仓库，或将主权重与 mmproj .gguf 一并导入。"
						ui.Text(c, "未配对 mmproj，多模态看图/精排将不可用").FontSize(10.5).TextColor(st.Amber).
							SingleLine().TruncateMiddle().Tooltip(tip)
					}
				})

				if slot == search.SlotEmbed && s.Config.Mode == search.ModeLocal &&
					status.Filename == s.Config.Embed.Filename && status.Projector == s.Config.Embed.Projector {
					localIndexSummary(a, c, st)
				}

				ui.Column(c).FillWidth().Gap(8).Children(func() {
					ui.Box(c).FillWidth().Height(1).Background(st.Divider)
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(10).Children(func() {
						components.TextActionButton(c, "更换文件", "更换"+slotDisplayName(slot), st.Cobalt, !enabled || a.Picking, func() {
							a.PickModelFile(slot)
						})
						components.TextActionButton(c, "在线下载", "在线下载"+slotDisplayName(slot), st.TextSecondary, !enabled, func() {
							a.OpenDownloadFor(slot)
						})
						ui.Box(c).Grow(1)
						components.TextActionButton(c, "移除", "移除"+slotDisplayName(slot), st.TextMuted, !enabled || s.LoadingModel, func() {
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
							ui.Text(c, emptyTitle).FontSize(12.5).FontWeight(550).TextColor(st.TextPrimary).SingleLine()
							ui.Text(c, emptySub).FontSize(11).TextColor(st.TextMuted).SingleLine()
						})
					})
				})

				components.TextActionButton(c, "从镜像在线下载", "从镜像下载"+slotDisplayName(slot), st.Cobalt, !enabled, func() {
					a.OpenDownloadFor(slot)
				})
			})
		}
	})
}

func localIndexSummary(a *state.Browser, c *ui.Context, st components.SheetStyle) {
	s := &a.Search
	phase := a.ModelIndexPhase()
	if phase == state.ModelIndexNone {
		return
	}

	progress := s.ModelIndexProgressText()
	status, accent := "", st.TextMuted
	switch phase {
	case state.ModelIndexRunning:
		status, accent = "建库中", st.Cobalt
		if s.Index.Total > 0 {
			status = fmt.Sprintf("建库中 %d%%", int(s.ModelIndexFraction()*100))
		}
	case state.ModelIndexComplete:
		status, accent = "已完成 100%", st.Emerald
	case state.ModelIndexPausedMemory, state.ModelIndexPausedUser, state.ModelIndexOffline, state.ModelIndexCompleteWithFailed:
		accent = st.Amber
	case state.ModelIndexError:
		accent = st.Danger
	}
	tip := progress
	if note := s.ModelIndexDetailNote(); note != "" {
		tip += "\n" + note
	}

	ui.Column(c).FillWidth().Gap(2).Label("照片索引详情").Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, "照片索引").FontSize(11.5).FontWeight(550).TextColor(st.TextSecondary).Grow(1).SingleLine()
			if status != "" {
				ui.Text(c, status).FontSize(10.5).FontWeight(550).TextColor(accent).SingleLine()
			}
		})
		progressColor := st.TextMuted
		if status == "" {
			progressColor = accent
		}
		ui.Text(c, progress).FontSize(10.5).TextColor(progressColor).SingleLine().TruncateMiddle().Tooltip(tip)
	})
}

func runtimeAndCacheStrip(a *state.Browser, c *ui.Context, st components.SheetStyle) {
	s := &a.Search
	accelLabel := s.AccelLabel()
	cacheMsg := "暂无多余的历史模型向量缓存"
	if s.OldCache.Versions > 0 {
		cacheMsg = fmt.Sprintf("保留 %d 个历史模型缓存（%d 张 · %s）",
			s.OldCache.Versions, s.OldCache.Rows, format.Bytes(s.OldCache.Bytes))
	}
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(12).Padding(2, 0, 0, 0).Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(8).Shrink(0).Children(func() {
			ui.Text(c, "硬件加速").FontSize(12).TextColor(st.TextSecondary).SingleLine()
			ui.Select(c, &accelLabel, state.AccelOptions()).Width(104).
				Border(1, st.BorderStrong).Label("硬件加速").OnChange(func() {
				a.SetLocalAccel(accelLabel)
			})
		})
		ui.Box(c).Grow(1)
		ui.Row(c).AlignItems(ui.Center).Gap(8).Shrink(1).MinWidth(0).Children(func() {
			ui.Text(c, cacheMsg).FontSize(11.5).TextColor(st.TextMuted).SingleLine().TruncateMiddle()
			components.SubtleButton(c, st, "清理旧缓存", s.OldCache.Versions == 0, a.ClearOldVectorCache)
		})
	})
}
