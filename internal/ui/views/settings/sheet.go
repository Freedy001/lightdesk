package settings

import (
	"time"

	"github.com/egoist/mygo/ui"
	"lightdesk/internal/ui/components"
	"lightdesk/internal/ui/icons"
	"lightdesk/internal/ui/state"
	"lightdesk/internal/ui/theme"
)

type settingsTabPillMatch struct{}

type settingsTabItem struct {
	id         int
	label      string
	subtitle   string
	icon       *ui.SVG
	badgeColor ui.Color
}

func settingsTabItems(st components.SheetStyle) []settingsTabItem {
	return []settingsTabItem{
		{
			id:         state.SettingsTabLocal,
			label:      "本地模型",
			subtitle:   "配置本地多模态召回与精排模型、在线下载及硬件加速",
			icon:       icons.Sparkles,
			badgeColor: st.Cobalt,
		},
		{
			id:         state.SettingsTabRemote,
			label:      "外部服务",
			subtitle:   "连接本机 Ollama 或兼容 OpenAI / Rerank 的外部推理服务",
			icon:       icons.Globe,
			badgeColor: st.Violet,
		},
		{
			id:         state.SettingsTabCull,
			label:      "选片",
			subtitle:   "调整连拍相似画面分组灵敏度与默认对比偏好",
			icon:       icons.BurstOn,
			badgeColor: st.Amber,
		},
		{
			id:         state.SettingsTabSync,
			label:      "云盘同步",
			subtitle:   "绑定 Google Drive 账号与本机相册目录的双向同步",
			icon:       icons.Cloud,
			badgeColor: ui.Hex("#0EA5E9"),
		},
		{
			id:         state.SettingsTabEnv,
			label:      "环境",
			subtitle:   "查看 ExifTool 元数据引擎与本地推理运行时状态",
			icon:       icons.Settings,
			badgeColor: ui.Hex("#6E6E73"),
		},
	}
}

// Dialog renders the five-tab settings sheet.
func Dialog(a *state.Browser, c *ui.Context, t *ui.Theme, p theme.Palette) {
	s := &a.Search
	settings := &a.Settings
	st := components.NewSheetStyle(t, p)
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

	components.GlassDialogPadded(c, &settings.Open, dlgW, 0, 0, 0, 0, "设置", p, a.DismissSettings, func() {
		sheet := ui.Row(c.Key("settings-sheet")).FillWidth().Height(dlgH)
		lastTab := ui.Local(sheet, "last-tab", func() int { return settings.Tab })
		tabDir := ui.Local(sheet, "tab-dir", func() float32 { return 1 })
		scrollState := ui.Local(sheet, "scroll-state", func() ui.ScrollState { return ui.ScrollState{} })
		if *lastTab != settings.Tab {
			if settings.Tab > *lastTab {
				*tabDir = 1
			} else {
				*tabDir = -1
			}
			*lastTab = settings.Tab
			scrollState.Y = 0
		}
		dir := *tabDir

		activeItem := items[0]
		for _, item := range items {
			if item.id == settings.Tab {
				activeItem = item
				break
			}
		}

		sheet.Children(func() {
			// Left macOS-style Settings Sidebar
			ui.Column(c.Key("settings-sidebar")).Width(sideW).Shrink(0).FillHeight().
				Background(st.SidebarBg).Children(func() {
				ui.Column(c).FillWidth().Padding(20, 16, 14, 16).Children(func() {
					ui.Text(c, "设置").FontSize(16.5).FontWeight(650).TextColor(st.TextPrimary).SingleLine()
				})

				ui.Column(c).FillWidth().Grow(1).MinHeight(0).Padding(0, 10, 16, 10).Children(func() {
					settingsSidebarTabs(a, c, st, items)
				})
			})

			// Vertical Hairline Divider
			ui.Box(c).Width(1).FillHeight().Shrink(0).Background(st.Divider)

			// Right Detail Pane: Active Section Header + Scrollable Content
			ui.Column(c.Key("settings-detail")).Grow(1).MinWidth(0).FillHeight().Children(func() {
				ui.Column(c).FillWidth().Padding(18, contentPadLeft, 13, contentPadLeft).Gap(2).Children(func() {
					ui.Text(c, activeItem.label).FontSize(16).FontWeight(650).TextColor(st.TextPrimary).SingleLine()
					ui.Text(c, activeItem.subtitle).FontSize(12).TextColor(st.TextMuted).SingleLine().TruncateMiddle()
				})

				ui.Box(c).FillWidth().Height(1).Background(st.Divider)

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
							Thumb:      st.ScrollThumb,
							Hover:      st.ScrollThumbHover,
							Active:     st.ScrollThumbActive,
						}).
						Children(func() {
							ui.Box(c.Key("settings-tab-stage")).FillWidth().ClipY().
								ChildExit(ui.Motion{Y: -exitDist * dir}).
								Children(func() {
									ui.Column(c.Key(settings.Tab)).FillWidth().Gap(16).
										Padding(16, gutter, 18, contentPadLeft).
										Transition(tabPageMotion).
										Children(func() {
											switch settings.Tab {
											case state.SettingsTabRemote:
												remoteServiceTab(a, c, st)
											case state.SettingsTabCull:
												cullSettingsTab(a, c, st)
											case state.SettingsTabSync:
												syncSettingsTab(a, c, st)
											case state.SettingsTabEnv:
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
						Padding(8, 12).Radius(9).Background(st.DangerSoft).
						Transition(theme.PillMotion).Children(func() {
						ui.Text(c, s.ModelErr).FontSize(11.5).FontWeight(550).TextColor(st.Danger)
					})
				}
			})
		})
	})
}

func settingsSidebarTabs(a *state.Browser, c *ui.Context, st components.SheetStyle, items []settingsTabItem) {
	s := &a.Search
	settings := &a.Settings
	tabs := ui.TabsBase(c, &settings.Tab, len(items))
	tabs.List.Column().FillWidth().FocusGroup(ui.Vertical).Gap(3).Label("设置分类").
		OnChange(func() {
			if s.RemoteDirty() {
				a.ApplyRemoteSettings()
			}
			s.ModelErr = ""
			a.RefreshSearchAssetStatus()
			if settings.Tab == state.SettingsTabSync {
				a.RefreshSyncDevices()
			}
		}).Children(func() {
		for i, item := range items {
			active := settings.Tab == item.id
			tab := tabs.Tab(i).FillWidth().Padding(6.5, 9).Radius(8).
				AlignItems(ui.Center).Gap(9).
				Cursor(ui.CursorPointer).Label(item.label).FocusRing(false)
			bg := ui.Transparent
			if !active && tab.Hovered() {
				bg = st.HoverBg
			}
			tab.Background(bg).Transition(theme.ColorEase)

			textCol := st.TextSecondary
			weight := 500
			badgeBg := item.badgeColor
			if active {
				textCol = ui.Hex("#FFFFFF")
				weight = 600
				badgeBg = ui.RGBA(255, 255, 255, 0.22)
			} else if tab.Hovered() {
				textCol = st.TextPrimary
			}
			tab.Children(func() {
				if active {
					ui.Box(c.Key("tab-active-pill")).Absolute().Fill().Radius(8).
						Background(st.Cobalt).ZIndex(-1).PassThrough().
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
