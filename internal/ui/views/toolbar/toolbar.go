package toolbar

import (
	"fmt"

	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/ui"
	"lightdesk/internal/cull"
	"lightdesk/internal/ui/icons"
	"lightdesk/internal/ui/state"
	"lightdesk/internal/ui/theme"
)

// View renders the unified single-row floating Liquid Glass command bar, burst bar, and optional warnings.
func View(a *state.Browser, c *ui.Context, t *ui.Theme, p theme.Palette) {
	winW, _ := c.Size()
	compact := winW > 0 && winW < 1160
	sidePad := float32(20)
	if compact {
		sidePad = 12
	}
	ui.Column(c).Absolute().Top(0).Left(0).Right(0).
		MinHeight(state.TopBarHeight).Padding(12, sidePad, 0, sidePad).Gap(8).DragWindow().Children(func() {
		commandRow(a, c, t, p, compact)
		if a.BurstModeActive() {
			burstStrip(a, c, t, p, compact)
		}
		if len(a.Warnings) > 0 {
			ui.Row(c.Key("warning")).FillWidth().AlignItems(ui.Center).Gap(8).
				Padding(6, 12).Radius(12).
				Material(glass.Glass{Tint: t.Warning.Alpha(0.22)}).
				Border(1, t.Warning.Alpha(0.35)).
				Transition(theme.PillMotion).
				Tooltip(a.Warnings[0]).Children(func() {
				ui.Icon(c, icons.Alert).FontSize(13).TextColor(t.Warning)
				ui.Text(c, a.Warnings[0]).Grow(1).MinWidth(0).SingleLine().FontSize(12).TextColor(t.Text)
			})
		}
	})
}

func burstStrip(a *state.Browser, c *ui.Context, t *ui.Theme, p theme.Palette, compact bool) {
	burstCount := a.BurstGroupCount()
	unpicked := a.UnpickedBurstGroupCount()
	summary := fmt.Sprintf("选片分组 · %d 组相似 · %d 组待选", burstCount, unpicked)
	if a.Cull.Analyzing && a.Cull.AnalyzeTotal > 0 {
		summary = fmt.Sprintf("正在分析画面 %d/%d · 已发现 %d 组相似", a.Cull.AnalyzeDone, a.Cull.AnalyzeTotal, burstCount)
	} else if a.Cull.ToastText != "" && (a.Cull.ToastUntil.IsZero() || c.Now().Before(a.Cull.ToastUntil)) {
		summary = a.Cull.ToastText
		if !a.Cull.ToastUntil.IsZero() {
			c.After(a.Cull.ToastUntil.Sub(c.Now()))
		}
	} else if a.Cull.ToastText != "" {
		a.Cull.ToastText = ""
	}

	ui.Row(c.Key("burst-strip")).FillWidth().Height(34).Padding(0, 10).Radius(12).
		AlignItems(ui.Center).Gap(8).
		Material(glass.Glass{Tint: p.GlassTint}).
		Border(1, p.GlassBorder).
		Shadow(0, 4, 16, 0, p.CardShadow).
		Transition(theme.PillMotion).Children(func() {
		ui.Icon(c, icons.BurstOn).FontSize(14).TextColor(p.Cobalt)
		ui.Text(c, summary).Grow(1).MinWidth(0).SingleLine().TruncateMiddle().
			FontSize(11.5).FontWeight(550).TextColor(t.Text)

		burstHammingControl(a, c, t, p, compact)
		ui.Box(c).Size(1, 14).Shrink(0).Background(p.HairlineStrong)

		if !compact {
			burstFilterChip(a, c, t, p, state.CullFilterAll, "全部")
			burstFilterChip(a, c, t, p, state.CullFilterBursts, "仅连拍")
			burstFilterChip(a, c, t, p, state.CullFilterUnpicked, "待选")
			ui.Box(c).Size(1, 14).Shrink(0).Background(p.HairlineStrong)
		}

		if a.Cull.LastPickSnap != nil {
			undoBtn := ui.ButtonBase(c.Key("burst-undo")).Height(24).Padding(0, 8).Radius(999).
				AlignItems(ui.Center).Shrink(0).Cursor(ui.CursorPointer).Label("撤销预选").
				OnClick(func() { a.UndoBurstAutoPick() })
			undoBg := p.SurfaceHover
			if undoBtn.Hovered() {
				undoBg = p.HairlineStrong
			}
			undoBtn.Background(undoBg).Children(func() {
				ui.Text(c, "撤销").FontSize(11).FontWeight(550).TextColor(t.Text).SingleLine()
			})
		}

		autoBtn := ui.ButtonBase(c.Key("burst-auto-pick")).Height(24).Padding(0, 9).Radius(999).
			AlignItems(ui.Center).Gap(4).Shrink(0).Cursor(ui.CursorPointer).
			Disabled(burstCount == 0).Label("一键预选推荐帧").
			Tooltip("为所有尚未选择的连拍组自动勾选推荐帧").
			OnClick(func() { a.AutoPickAllBurstRecommended(c.Now()) })
		autoBg := p.CobaltSoft
		if autoBtn.Hovered() && burstCount > 0 {
			autoBg = p.Cobalt.Alpha(0.26)
		}
		autoBtn.Background(autoBg).Border(1, p.CobaltRing).Children(func() {
			ui.Text(c, "一键预选推荐").FontSize(11).FontWeight(600).TextColor(p.Cobalt).SingleLine()
		})

		reviewBtn := ui.ButtonBase(c.Key("burst-review-start")).Height(24).Padding(0, 9).Radius(999).
			AlignItems(ui.Center).Gap(3).Shrink(0).Cursor(ui.CursorPointer).
			Disabled(burstCount == 0).Label("逐组选片").
			Tooltip("打开第一个待选连拍组进行对比选片").
			OnClick(a.OpenFirstUnpickedBurst)
		revBg := p.SurfaceHover
		if reviewBtn.Hovered() && burstCount > 0 {
			revBg = p.HairlineStrong
		}
		reviewBtn.Background(revBg).Border(1, p.Hairline).Children(func() {
			ui.Text(c, "逐组选片").FontSize(11).FontWeight(550).TextColor(t.Text).SingleLine()
		})
	})
}

func burstHammingControl(a *state.Browser, c *ui.Context, t *ui.Theme, p theme.Palette, compact bool) {
	hamming := a.Cull.Config.MaxHammingDistance()
	val := float64(hamming)
	sliderW := float32(84)
	label := "汉明距离"
	if compact {
		sliderW = 58
		label = "距离"
	}
	setHamming := func(dist int) {
		next := a.Cull.Config
		next.SetMaxHammingDistance(dist)
		a.SetCullConfig(next)
	}
	ui.Row(c.Key("burst-hamming-ctrl")).AlignItems(ui.Center).Gap(5).Shrink(0).
		Tooltip("调整相似分组的汉明码距离（越小越严格，越大越宽松）").Children(func() {
		ui.Text(c, label).FontSize(11).FontWeight(500).TextColor(t.TextMuted).SingleLine()

		decBtn := ui.ButtonBase(c.Key("burst-hamming-dec")).Size(20, 20).Radius(999).Center().Shrink(0).
			Cursor(ui.CursorPointer).Disabled(hamming <= cull.MinHamming).
			Label("减小汉明码距离阈值").OnClick(func() { setHamming(hamming - 1) })
		if decBtn.Hovered() && hamming > cull.MinHamming {
			decBtn.Background(p.SurfaceHover)
		}
		decBtn.Children(func() {
			ui.Icon(c, icons.Minus).FontSize(10).TextColor(t.TextMuted)
		})

		ui.Slider(c.Key("burst-hamming-slider"), &val, float64(cull.MinHamming), float64(cull.MaxHamming)).
			Width(sliderW).MinWidth(sliderW).Label("汉明码距离阈值").
			OnChange(func() { setHamming(int(val + 0.5)) })

		incBtn := ui.ButtonBase(c.Key("burst-hamming-inc")).Size(20, 20).Radius(999).Center().Shrink(0).
			Cursor(ui.CursorPointer).Disabled(hamming >= cull.MaxHamming).
			Label("增大汉明码距离阈值").OnClick(func() { setHamming(hamming + 1) })
		if incBtn.Hovered() && hamming < cull.MaxHamming {
			incBtn.Background(p.SurfaceHover)
		}
		incBtn.Children(func() {
			ui.Icon(c, icons.Plus).FontSize(10).TextColor(t.TextMuted)
		})

		ui.Box(c).MinWidth(22).Padding(1, 5).Radius(6).Center().Background(p.SurfaceHover).Shrink(0).Children(func() {
			ui.Text(c, fmt.Sprint(hamming)).FontSize(11).FontWeight(600).TextColor(t.Text).SingleLine().
				ContentTransition(ui.ContentTransition{Numeric: true})
		})
	})
}

func burstFilterChip(a *state.Browser, c *ui.Context, t *ui.Theme, p theme.Palette, mode int, label string) {
	active := a.Cull.FilterMode == mode
	btn := ui.ButtonBase(c.Key(label)).Height(22).Padding(0, 8).Radius(999).
		AlignItems(ui.Center).Shrink(0).Cursor(ui.CursorPointer).
		Label(label).AccessSelected(active).
		OnClick(func() { a.SetCullFilter(mode) })
	bg := ui.Transparent
	fg := t.TextMuted
	if active {
		bg = p.CobaltSoft
		fg = p.Cobalt
	} else if btn.Hovered() {
		bg = p.SurfaceHover
		fg = t.Text
	}
	btn.Background(bg).Children(func() {
		ui.Text(c, label).FontSize(11).FontWeight(550).TextColor(fg).SingleLine()
	})
}

func commandRow(a *state.Browser, c *ui.Context, t *ui.Theme, p theme.Palette, compact bool) {
	gap := float32(10)
	if compact {
		gap = 6
	}
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(gap).Children(func() {
		stageTitle(a, c, t, p, compact)
		unifiedGlassBar(a, c, t, p, compact)
		rightUtilityCluster(a, c, t, p, compact)
	})
}
