package toolbar

import (
	"fmt"

	"github.com/egoist/mygo/ui"
	"lightdesk/internal/server/platform"
	"lightdesk/internal/ui/state"
	"lightdesk/internal/ui/theme"
)

func contentIndexBar(a *state.Browser, c *ui.Context, t *ui.Theme, p theme.Palette) {
	s := &a.Search
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(7).Padding(0, 4).PassThrough().Children(func() {
		ui.Text(c, s.IndexLabel()).FontSize(11.5).SingleLine().Role(ui.RoleStatus).Tooltip(s.IndexErr)
		if s.Index.Enabled && s.Index.Ready > 0 && s.Index.Ready < s.Index.Total && !s.Offline {
			ui.Text(c, "仅搜索已建库照片").FontSize(11).TextColor(t.TextMuted).SingleLine()
		}
		ui.Box(c).Grow(1).MinWidth(0).PassThrough()
		switch {
		case s.Offline:
			miniGlassAction(a, c, t, p, "重新连接", a.Task != "" || a.Picking, a.ReconnectSearchSource)
		case !s.HasModel() && !s.LoadingModel:
			miniGlassAction(a, c, t, p, "导入模型包", a.Picking, a.PickSearchModel)
		case s.HasModel() && !s.Index.Enabled:
			miniGlassAction(a, c, t, p, "建立索引", a.Task == "扫描照片" || s.LoadingModel, a.StartSearchIndex)
		case s.Indexing && s.Index.Ready+s.Index.Failed < s.Index.Total:
			miniGlassAction(a, c, t, p, "暂停建库", false, a.PauseSearchIndex)
		case s.Index.Enabled && (s.Paused || s.IndexErr != "") && s.Index.Ready+s.Index.Failed < s.Index.Total:
			miniGlassAction(a, c, t, p, "继续建库", s.Pressure != platform.MemoryNormal, a.StartSearchIndex)
		}
		miniGlassAction(a, c, t, p, "索引详情", false, func() { s.DetailsOpen = true })
	})
}

func searchResultLabel(a *state.Browser) string {
	s := &a.Search
	if s.Mode != state.ContentSearch {
		return ""
	}
	if s.Offline {
		return "照片来源已断开"
	}
	if s.Pressure == platform.MemoryCritical {
		return "系统内存不足 · 搜索已暂停"
	}
	switch s.Phase {
	case state.SearchRecalling:
		return "正在查找照片…"
	case state.SearchReranking:
		return fmt.Sprintf("初步结果 %d 张 · 正在精排 %d / %d", len(a.Filtered), s.Done, s.Total)
	case state.SearchComplete:
		return fmt.Sprintf("%d 张候选 · 按相关性排序", len(a.Filtered))
	case state.SearchIncomplete:
		return "精排未完成 · 显示初步结果"
	case state.SearchEmpty:
		return "当前筛选下没有已建库照片"
	case state.SearchError:
		return "内容搜索未完成"
	default:
		return ""
	}
}

func searchResultAction(a *state.Browser, c *ui.Context, t *ui.Theme, p theme.Palette) {
	s := &a.Search
	if s.Offline {
		return
	}
	switch s.Phase {
	case state.SearchRecalling:
		miniGlassAction(a, c, t, p, "取消搜索", false, a.CancelContentSearch)
	case state.SearchReranking:
		miniGlassAction(a, c, t, p, "停止精排", false, a.CancelContentSearch)
	case state.SearchIncomplete:
		miniGlassAction(a, c, t, p, "重试精排", !s.CanSearch(), a.RetryContentSearch)
	case state.SearchEmpty:
		miniGlassAction(a, c, t, p, "清除筛选", !a.HasSidebarFilter() && a.Kind == state.AllPhotos, a.ClearSearchFilters)
	case state.SearchError:
		miniGlassAction(a, c, t, p, "重试搜索", !s.CanSearch(), a.RetryContentSearch)
	}
	if s.QueryErr != "" {
		ui.Text(c, s.QueryErr).FontSize(11).TextColor(t.Danger).MinWidth(0).Shrink(1).SingleLine().
			TruncateMiddle().Tooltip(s.QueryErr)
	}
}
