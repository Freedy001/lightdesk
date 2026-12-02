package toolbar

import (
	"fmt"

	"github.com/egoist/mygo/ui"
	"lightdesk/internal/server/platform"
	"lightdesk/internal/ui/state"
	"lightdesk/internal/ui/theme"
)

func inlineSearchChip(a *state.Browser, c *ui.Context, t *ui.Theme, p theme.Palette, compact bool) {
	s := &a.Search
	if s.Submitted == "" && s.QueryErr == "" {
		inlineIndexChip(a, c, t, p, compact)
		return
	}

	label := ""
	bg := p.CobaltSoft
	fg := p.Cobalt
	tip := s.QueryErr

	switch {
	case s.Offline && s.Submitted != "":
		label = "来源已断开"
		bg, fg = p.AmberSoft, p.Amber
	case s.Pressure == platform.MemoryCritical && s.Submitted != "":
		label = "内存不足"
		bg, fg = p.AmberSoft, p.Amber
	case s.Phase == state.SearchRecalling:
		label = "查找中…"
	case s.Phase == state.SearchReranking:
		label = fmt.Sprintf("精排 %d/%d", s.Done, s.Total)
		if compact {
			tip, label = label, "精排中"
		}
	case s.Phase == state.SearchComplete:
		label = fmt.Sprintf("%d 张", len(a.Filtered))
	case s.Phase == state.SearchIncomplete:
		label = fmt.Sprintf("初步 %d 张", len(a.Filtered))
		bg, fg = p.AmberSoft, p.Amber
	case s.Phase == state.SearchEmpty:
		label = "0 张"
		bg, fg = p.PillBg, t.TextMuted
	case s.Phase == state.SearchIdle && s.QueryErr != "":
		label = "暂不可搜"
		if s.Pressure == platform.MemoryCritical {
			label = "内存不足"
		}
		bg, fg = p.AmberSoft, p.Amber
	case s.Phase == state.SearchError || s.QueryErr != "":
		label = "搜索失败"
		bg, fg = p.DangerSoft, t.Danger
	}
	if label == "" {
		return
	}

	ui.Row(c).Padding(2.5, 7).Radius(999).AlignItems(ui.Center).Gap(4).Shrink(0).
		Background(bg).Tooltip(tip).Children(func() {
		ui.Text(c, label).FontSize(11).FontWeight(550).TextColor(fg).SingleLine().Role(ui.RoleStatus)
		if s.Phase == state.SearchRecalling || s.Phase == state.SearchReranking {
			btn := ui.ButtonBase(c).Padding(0, 2).Radius(999).Cursor(ui.CursorPointer).
				Label("取消搜索").OnClick(a.CancelContentSearch)
			btn.Children(func() {
				ui.Text(c, "×").FontSize(12).FontWeight(650).TextColor(fg).SingleLine()
			})
		} else if s.Submitted != "" || s.QueryErr != "" {
			btn := ui.ButtonBase(c).Padding(0, 2).Radius(999).Cursor(ui.CursorPointer).
				Label("退出搜索").OnClick(a.ClearContentSearch)
			btn.Children(func() {
				ui.Text(c, "×").FontSize(12).FontWeight(650).TextColor(fg).SingleLine()
			})
		}
	})
}

func inlineIndexChip(a *state.Browser, c *ui.Context, t *ui.Theme, p theme.Palette, compact bool) {
	s := &a.Search
	phase := a.ModelIndexPhase()
	if phase == state.ModelIndexNone || phase == state.ModelIndexComplete {
		return
	}

	label := ""
	accessLabel := "查看内容索引状态"
	tip := ""
	bg := p.Emerald.Alpha(0.14)
	fg := p.Emerald
	showDot := true
	onClick := func() { s.IndexPopoverOpen = !s.IndexPopoverOpen }

	switch phase {
	case state.ModelIndexRunning:
		if s.Index.Total <= 0 {
			label = "建库中…"
			if compact {
				label = "建库中"
			}
		} else if compact {
			label = fmt.Sprintf("索引 %d%%", int(s.ModelIndexFraction()*100))
		} else {
			label = fmt.Sprintf("索引 %d/%d", s.Index.Ready, s.Index.Total)
		}
		if s.Index.Ready > 0 {
			tip = fmt.Sprintf("正在后台建立内容索引（%d / %d），已索引照片现在即可搜索（点击查看详情）", s.Index.Ready, s.Index.Total)
		} else {
			tip = "正在后台建立内容索引，首批照片完成后即可搜索（点击查看详情）"
		}
	case state.ModelIndexPausedMemory:
		bg, fg = p.AmberSoft, p.Amber
		if compact || s.Index.Total <= 0 {
			label = "内存暂停"
		} else {
			label = fmt.Sprintf("内存暂停 %d/%d", s.Index.Ready, s.Index.Total)
		}
		tip = s.ModelIndexDetailNote() + "（点击查看详情）"
	case state.ModelIndexPausedUser:
		bg, fg = p.AmberSoft, p.Amber
		if compact || s.Index.Total <= 0 {
			label = "建库暂停"
		} else {
			label = fmt.Sprintf("已暂停 %d/%d", s.Index.Ready, s.Index.Total)
		}
		tip = fmt.Sprintf("内容索引已暂停（%d / %d），点击查看或继续", s.Index.Ready, s.Index.Total)
	case state.ModelIndexOffline:
		bg, fg = p.AmberSoft, p.Amber
		label = "来源已断开"
		tip = "照片来源已断开，建库已暂停（点击查看详情）"
	case state.ModelIndexError:
		bg, fg = p.DangerSoft, t.Danger
		label = "建库中断"
		tip = "内容索引中断：" + s.IndexErr + "（点击查看并重试）"
	case state.ModelIndexCompleteWithFailed:
		bg, fg = p.AmberSoft, p.Amber
		if compact {
			label = fmt.Sprintf("%d 失败", s.Index.Failed)
		} else {
			label = fmt.Sprintf("%d 张失败", s.Index.Failed)
		}
		tip = fmt.Sprintf("已索引 %d / %d 张，另有 %d 张失败（点击查看并重试）", s.Index.Ready, s.Index.Total, s.Index.Failed)
	case state.ModelIndexUnindexed:
		showDot = false
		switch s.Pressure {
		case platform.MemoryCritical:
			bg, fg = p.AmberSoft, p.Amber
			label = "内存不足"
			tip = "系统内存严重不足，恢复后可开始为当前目录建立内容索引"
		case platform.MemoryWarning:
			bg, fg = p.AmberSoft, p.Amber
			label = "强制建库"
			accessLabel = "强制建库"
			tip = fmt.Sprintf("系统内存紧张，点击可强制为当前目录 %d 张照片开始后台建库", s.Index.Total)
			onClick = a.StartSearchIndex
		default:
			bg, fg = p.CobaltSoft, p.Cobalt
			label = "开始建库"
			accessLabel = "开始建库"
			tip = fmt.Sprintf("当前目录 %d 张照片尚未建立内容索引，点击开始后台建库", s.Index.Total)
			onClick = a.StartSearchIndex
		}
	}
	if label == "" {
		return
	}

	btn := ui.ButtonBase(c.Key("inline-index-chip")).Padding(2.5, 7.5).Radius(999).
		AlignItems(ui.Center).Gap(4.5).Shrink(0).Cursor(ui.CursorPointer).
		Label(accessLabel).Tooltip(tip)
	prevPopoverOpen := ui.Local(btn, "prev-popover-open", func() bool { return s.IndexPopoverOpen })
	wasPressed := ui.Local(btn, "was-pressed", func() bool { return false })
	suppressToggle := ui.Local(btn, "suppress-toggle", func() bool { return false })
	pressed := btn.Pressed()
	if pressed && !*wasPressed {
		*suppressToggle = *prevPopoverOpen
	}
	*wasPressed = pressed
	*prevPopoverOpen = s.IndexPopoverOpen
	btn.OnClick(func() {
		if phase == state.ModelIndexUnindexed && s.Pressure != platform.MemoryCritical {
			onClick()
			return
		}
		if *suppressToggle {
			*suppressToggle = false
			return
		}
		onClick()
	})
	if btn.Hovered() || pressed {
		bg = fg.Alpha(0.22)
	}
	btn.Background(bg).Transition(theme.ColorEase).Children(func() {
		if showDot {
			ui.Box(c).Size(5.5, 5.5).Radius(999).Shrink(0).Background(fg)
		}
		ui.Text(c, label).FontSize(11).FontWeight(550).TextColor(fg).SingleLine()
	})
}
