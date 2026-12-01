package toolbar

import (
	"fmt"

	"github.com/egoist/mygo/ui"
	"lightdesk/internal/server/platform"
	"lightdesk/internal/ui/state"
	"lightdesk/internal/ui/theme"
)

func inlineSearchChip(a *state.Browser, c *ui.Context, t *ui.Theme, p theme.Palette) {
	s := &a.Search
	if s.Submitted == "" && s.QueryErr == "" {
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
	case s.Phase == state.SearchComplete:
		label = fmt.Sprintf("%d 张", len(a.Filtered))
	case s.Phase == state.SearchIncomplete:
		label = fmt.Sprintf("初步 %d 张", len(a.Filtered))
		bg, fg = p.AmberSoft, p.Amber
	case s.Phase == state.SearchEmpty:
		label = "0 张"
		bg, fg = p.PillBg, t.TextMuted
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
