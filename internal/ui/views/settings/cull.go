package settings

import (
	"fmt"

	"github.com/egoist/mygo/ui"
	"lightdesk/internal/cull"
	"lightdesk/internal/ui/components"
	"lightdesk/internal/ui/state"
	"lightdesk/internal/ui/theme"
)

func cullSettingsTab(a *state.Browser, c *ui.Context, st components.SheetStyle) {
	cfg := a.Cull.Config
	cfg.Normalize()
	hamming := cfg.MaxHammingDistance()

	ui.Column(c).FillWidth().Gap(14).Children(func() {
		// Grouping presets + custom Hamming distance slider (no time-window cutoff)
		ui.Column(c).FillWidth().Padding(14, 16).Radius(12).Gap(12).
			Background(st.SurfaceMuted).Border(1, st.Divider).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(10).Children(func() {
				ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
					ui.Text(c, "相似画面分组规则").FontSize(13.5).FontWeight(600).TextColor(st.TextPrimary).SingleLine()
					ui.Text(c, fmt.Sprintf("按顺序比较相邻照片，汉明码距离 ≤ %d / 64 即自动叠放成组（不限拍摄时间间隔）", hamming)).
						FontSize(12).TextColor(st.TextMuted).SingleLine().TruncateMiddle()
				})
				if cfg.Sensitivity == cull.SensitivityCustom {
					ui.Box(c).Padding(2.5, 8).Radius(999).Background(st.Cobalt.Alpha(0.14)).Shrink(0).Children(func() {
						ui.Text(c, "自定义").FontSize(11).FontWeight(600).TextColor(st.Cobalt).SingleLine()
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
					bg := st.Surface
					bdr := st.Divider
					titleCol := st.TextPrimary
					if active {
						bg = st.Cobalt.Alpha(0.14)
						bdr = st.Cobalt.Alpha(0.55)
						titleCol = st.Cobalt
					} else if btn.Hovered() {
						bg = st.HoverBg
						bdr = st.BorderStrong
					}
					btn.Background(bg).Border(1, bdr).Transition(theme.ColorEase).Children(func() {
						ui.Column(c).Center().Gap(2).Children(func() {
							ui.Text(c, lv.label).FontSize(12.5).FontWeight(600).TextColor(titleCol).SingleLine()
							ui.Text(c, lv.hint).FontSize(10.5).TextColor(st.TextMuted).SingleLine()
						})
					})
				}
			})
		})

		// Toggle options list
		ui.Column(c).FillWidth().Padding(4, 16).Radius(12).
			Background(st.SurfaceMuted).Border(1, st.Divider).Children(func() {
			autoRec := cfg.AutoRecommend
			cullSwitchRow(c, st, "自动分析并推荐最佳帧", "后台评估主体锐度与曝光均衡，在叠组封面和胶片条中标出推荐帧", &autoRec, func() {
				next := a.Cull.Config
				next.AutoRecommend = autoRec
				a.SetCullConfig(next)
			})
			ui.Box(c).FillWidth().Height(1).Background(st.Divider)

			defaultCompare := cfg.DefaultCompareMode
			cullSwitchRow(c, st, "打开分组默认进入双图对比", "双击叠组时直接并排对比基准帧与候选帧（预览中可按 C 随时切换）", &defaultCompare, func() {
				next := a.Cull.Config
				next.DefaultCompareMode = defaultCompare
				a.SetCullConfig(next)
			})
			ui.Box(c).FillWidth().Height(1).Background(st.Divider)

			skipVideos := cfg.SkipVideos
			cullSwitchRow(c, st, "选片分组跳过视频", "视频文件保持单独展示，不并入相似叠组", &skipVideos, func() {
				next := a.Cull.Config
				next.SkipVideos = skipVideos
				a.SetCullConfig(next)
			})
		})

		ui.Text(c, "提示：点击右上角「连拍选片」按钮开启/关闭叠组，汉明码距离可在顶部选片条中实时滑动微调；预览中可按 C 切双图、Z 放大、B 设为基准、S 选中、[/] 切上下组。").
			FontSize(11.5).TextColor(st.TextMuted)
	})
}

func cullSwitchRow(c *ui.Context, st components.SheetStyle, title, sub string, value *bool, onChange func()) {
	ui.Row(c).FillWidth().Padding(11, 0).AlignItems(ui.Center).Gap(12).Children(func() {
		ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
			ui.Text(c, title).FontSize(13).FontWeight(550).TextColor(st.TextPrimary).SingleLine()
			ui.Text(c, sub).FontSize(11.5).TextColor(st.TextMuted)
		})
		ui.Switch(c, value).Label(title).OnChange(onChange)
	})
}
