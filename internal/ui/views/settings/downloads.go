package settings

import (
	"github.com/egoist/mygo/ui"
	"lightdesk/internal/search"
	"lightdesk/internal/ui/components"
	"lightdesk/internal/ui/icons"
	"lightdesk/internal/ui/state"
	"lightdesk/internal/ui/theme"
)

type settingsMirrorPillMatch struct{}

type settingsTargetPillMatch struct{}

func slotDisplayName(slot string) string {
	if slot == search.SlotRerank {
		return "精排模型"
	}
	return "召回模型"
}

func unifiedDownloadPanel(a *state.Browser, c *ui.Context, st components.SheetStyle) {
	s := &a.Search
	ui.Column(c.Key("dl-panel")).FillWidth().Radius(12).Background(st.SurfaceMuted).Border(1, st.Divider).Children(func() {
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
				chev := ui.Icon(c.Key("dl-chevron"), icons.ChevronRight).FontSize(13).TextColor(st.TextMuted)
				chev.Rotate(chev.AnimateTo("rot", rotTarget, theme.SwitchSpring))
				ui.Text(c, "在线下载模型").FontSize(13).FontWeight(650).TextColor(st.TextPrimary).SingleLine()
			})

			if s.DownloadPanelOpen {
				ui.Row(c.Key("dl-target-wrap")).AlignItems(ui.Center).Gap(6).
					Transition(ui.ElementTransition{
						Animation: &theme.SwitchSpring,
						Enter:     &ui.Motion{X: -6},
						Exit:      &ui.Motion{X: -6},
					}).Children(func() {
					ui.Text(c, "下载到").FontSize(11.5).TextColor(st.TextMuted).SingleLine()
					ui.Row(c).Padding(2).Gap(2).Radius(7).Background(st.Canvas).Border(1, st.Divider).Children(func() {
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
			components.TextActionButton(c, collapseLabel, collapseLabel+"下载面板", st.TextMuted, false, func() {
				s.DownloadPanelOpen = !s.DownloadPanelOpen
			})
		})

		if !s.DownloadPanelOpen {
			return
		}

		ui.Column(c.Key("dl-panel-body")).FillWidth().Transition(theme.CollapseMotion).Children(func() {
			ui.Box(c).FillWidth().Height(1).Background(st.Divider)

			// Panel Body: Causal order -> 1. Mirror (+ HF Token / Custom URL) -> 2. Model Input + CTA
			ui.Column(c).FillWidth().Padding(12, 14, 14, 14).Gap(12).Children(func() {
				// Step 1: Mirror selector (4 equal segments with sliding active pill)
				ui.Column(c).FillWidth().Gap(6).Children(func() {
					ui.Text(c, "下载镜像").FontSize(12).FontWeight(550).TextColor(st.TextSecondary).SingleLine()
					ui.Row(c.Key("mirror-seg")).FillWidth().Padding(2.5).Gap(2.5).Radius(9).
						Background(st.Canvas).Border(1, st.Divider).Children(func() {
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
								bg = st.HoverBg
							}
							btn.Background(bg).Transition(theme.ColorEase).Children(func() {
								if active {
									ui.Box(c.Key("mirror-active")).Absolute().Fill().Radius(7).
										Background(st.Surface).
										Shadow(0, 1, 2.5, 0, ui.RGBA(0, 0, 0, 0.08)).
										ZIndex(-1).PassThrough().
										Transition(ui.ElementTransition{
											Match:     settingsMirrorPillMatch{},
											Animation: &theme.SwitchSpring,
										})
								}
								col, w := st.TextMuted, 450
								if active {
									col, w = st.TextPrimary, 600
								}
								txt := ui.Text(c, m.label).FontSize(12).FontWeight(w).SingleLine()
								txt.TextColor(txt.AnimateColor("col", col, theme.TextColorEase))
							})
						}
					})
				})

				// Step 1b: Conditional Hugging Face Token (required when HF mirror is selected)
				if s.DraftConfig.Mirror == search.MirrorHuggingFace {
					ui.Row(c.Key("hf-token-card")).FillWidth().Radius(9).Background(st.Surface).Clip().
						Transition(theme.CollapseMotion).Children(func() {
						ui.Box(c).Width(3).FillHeight().Background(st.Cobalt)
						ui.Column(c).Grow(1).MinWidth(0).Padding(10, 12).Gap(7).Children(func() {
							ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
								ui.Text(c, "Hugging Face Token").FontSize(12).FontWeight(600).TextColor(st.TextPrimary).SingleLine()
								ui.Text(c, "必填").FontSize(11).FontWeight(650).TextColor(st.Cobalt).SingleLine()
								ui.Box(c).Grow(1)
								ui.Text(c, "仅保存在本机私有配置").FontSize(10.5).TextColor(st.TextMuted).SingleLine()
							})
							ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
								tokenInput := ui.TextInput(c.Key("hf-token"), &s.DraftConfig.HFToken).
									Grow(1).MinWidth(0).Height(32).Padding(0, 10).Radius(8).
									Background(st.Canvas).Border(1, st.BorderStrong).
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
								components.SubtleButton(c, st, toggleLbl, false, func() { s.HFTokenVisible = !s.HFTokenVisible })
							})
							if s.HFTokenErr != "" {
								ui.Text(c.Key("hf-token-err"), s.HFTokenErr).FontSize(11.5).FontWeight(550).TextColor(st.Danger).
									Transition(theme.PillMotion)
							}
						})
					})
				}

				// Step 1c: Conditional Custom Mirror URL
				if s.DraftConfig.Mirror == search.MirrorCustom {
					ui.Column(c.Key("custom-mirror-card")).FillWidth().Gap(5).
						Transition(theme.CollapseMotion).Children(func() {
						ui.Text(c, "镜像根地址").FontSize(12).FontWeight(550).TextColor(st.TextSecondary).SingleLine()
						ui.TextInput(c.Key("custom-mirror"), &s.DraftConfig.CustomMirror).
							FillWidth().Height(32).Padding(0, 10).Radius(8).
							Background(st.Surface).Border(1, st.BorderStrong).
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
						ui.Text(c, targetName+"名称或仓库地址").FontSize(12).FontWeight(550).TextColor(st.TextSecondary).Grow(1).SingleLine()
						components.TextActionButton(c, "填入示例模型", "填入示例模型", st.Cobalt, false, a.FillSampleModelRepo)
					})
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
						ui.TextInput(c.Key("dl-repo"), &s.DownloadInput).
							Grow(1).MinWidth(0).Height(34).Padding(0, 10).Radius(8).
							Background(st.Surface).Border(1, st.BorderStrong).
							Placeholder(placeholder).Label("模型名称或仓库地址").
							OnChange(func() { s.ModelErr = "" }).
							OnSubmit(a.StartCustomDownload)

						downloading := s.Downloads[s.DownloadTarget].Active || s.Uploads[s.DownloadTarget]
						ctaLabel := "开始下载"
						if downloading {
							ctaLabel = "下载中…"
						}
						components.PrimarySquareButton(c, st, ctaLabel, downloading || s.LoadingModel, a.StartCustomDownload)
					})
				})
			})
		})
	})
}

func downloadTargetPill(a *state.Browser, c *ui.Context, st components.SheetStyle, slot, label string) {
	s := &a.Search
	active := s.DownloadTarget == slot
	btn := ui.ButtonBase(c.Key(slot)).Padding(3, 9).Radius(5).Cursor(ui.CursorPointer).
		Label("下载到" + label).AccessSelected(active).
		OnClick(func() {
			a.SetDownloadTarget(slot)
		})
	bg := ui.Transparent
	if !active && btn.Hovered() {
		bg = st.HoverBg
	}
	btn.Background(bg).Transition(theme.ColorEase).Children(func() {
		if active {
			ui.Box(c.Key("target-active")).Absolute().Fill().Radius(5).
				Background(st.Surface).
				Shadow(0, 1, 2, 0, ui.RGBA(0, 0, 0, 0.08)).
				ZIndex(-1).PassThrough().
				Transition(ui.ElementTransition{
					Match:     settingsTargetPillMatch{},
					Animation: &theme.SwitchSpring,
				})
		}
		col, w := st.TextMuted, 450
		if active {
			col, w = st.TextPrimary, 600
		}
		txt := ui.Text(c, label).FontSize(11.5).FontWeight(w).SingleLine()
		txt.TextColor(txt.AnimateColor("col", col, theme.TextColorEase))
	})
}
