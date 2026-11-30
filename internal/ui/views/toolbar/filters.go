package toolbar

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/ui"
	"lightdesk/internal/ui/icons"
	"lightdesk/internal/ui/state"
	"lightdesk/internal/ui/theme"
)

func filterBar(a *state.Browser, c *ui.Context, t *ui.Theme, p theme.Palette) {
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Padding(6, 10).Radius(16).
		Material(glass.Glass{Tint: p.GlassTint}).Children(func() {
		FormatSegments(a, c, t)
		if a.Search.Mode == state.ContentSearch {
			ui.SearchField(c.Key("content"), &a.Search.Draft).Bind(&a.Search.Field).
				Placeholder("描述照片，如「穿红衣服、手拿咖啡杯的人」").Label("描述照片").
				MinWidth(120).Grow(1).OnChange(a.SearchDraftChanged).OnSubmit(a.SubmitContentSearch)
			miniGlassAction(a, c, t, p, "搜索", !a.Search.CanSearch() || strings.TrimSpace(a.Search.Draft) == "", a.SubmitContentSearch)
		} else {
			ui.SearchField(c.Key("filename"), &a.Query).Bind(&a.Search.Field).Placeholder("搜索文件名…").Label("搜索文件名").
				MinWidth(100).Grow(1).OnChange(a.ApplyFilters)
		}
		ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Icon(c, icons.ImageSize).FontSize(13).TextColor(t.TextMuted).Tooltip("缩略图大小")
			ui.Slider(c, &a.TileWidth, 130, 280).Width(60).Label("缩略图大小").
				OnChange(func() {
					if a.Gallery.Drag != nil {
						if a.Gallery.Drag.Moved {
							a.RestoreSelection(a.Gallery.Drag.Base)
						}
						a.Gallery.Drag = nil
					}
				})
		})
		if a.Search.Mode == state.FilenameSearch {
			ui.Select(c, &a.Order, []string{"最新优先", "最早优先"}).Label("拍摄日期排序").
				OnChange(a.ApplyFilters)
		}
	})
}

func FormatSegments(a *state.Browser, c *ui.Context, t *ui.Theme) {
	labels := [...]string{"全部", "RAW", "JPEG", "其他"}
	const width = 52
	const inset = 2
	parts := ui.SegmentedBase(c, &a.Kind, len(labels))
	parts.Track.Padding(inset).Radius(9).Background(t.Surface).Border(1, t.Border).
		Label("图片格式").OnChange(a.ApplyFilters).Children(func() {
		highlight := ui.Box(c.Key("highlight")).Absolute().Top(inset).Bottom(inset).Width(width).
			Radius(7).Background(t.SurfacePressed).ZIndex(-1).PassThrough().Transition(theme.SwitchMotion)
		for i, label := range labels {
			segment := parts.Segment(i).Width(width).Padding(4, 0).Center().Label(label)
			text := t.TextMuted
			if i == a.Kind || segment.Hovered() {
				text = t.Text
			}
			segment.Children(func() {
				ui.Text(c, label).FontSize(12.5).FontWeight(550).SingleLine().TextColor(text)
			})
		}
		highlight.Left(float32(a.Kind*width + inset))
	})
}

func selectionBar(a *state.Browser, c *ui.Context, t *ui.Theme, p theme.Palette) {
	ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Padding(0, 4).PassThrough().Children(func() {
		label := fmt.Sprintf("%d 张照片", len(a.Filtered))
		if total := a.GalleryCount(); total > len(a.Filtered) {
			label = fmt.Sprintf("%d / %d 张照片", len(a.Filtered), total)
		}
		if status := searchResultLabel(a); status != "" {
			label = status
		}
		ui.Box(c).Padding(3, 9).Radius(999).Material(glass.Glass{Tint: p.GlassTint}).Children(func() {
			ui.Text(c, label).FontSize(11.5).FontWeight(600).SingleLine().Role(ui.RoleStatus).
				ContentTransition(ui.ContentTransition{Numeric: true})
		})
		if a.Search.Mode == state.ContentSearch {
			searchResultAction(a, c, t, p)
		} else if width, _ := c.Size(); width >= 1120 {
			ui.Text(c, "拖动框选 · ⌘/Ctrl 多选 · 空格预览 · ⌘⇧D 切换外观").
				FontSize(11).TextColor(t.TextMuted).SingleLine()
		}
		ui.Box(c).Grow(1).PassThrough()
		miniGlassAction(a, c, t, p, "全选", len(a.Filtered) == 0, a.SelectAll)
		miniGlassAction(a, c, t, p, "取消选择", len(a.Selected) == 0, a.ClearSelection)
	})
}

func miniGlassAction(a *state.Browser, c *ui.Context, t *ui.Theme, p theme.Palette, label string, disabled bool, onClick func()) {
	btn := ui.ButtonBase(c).Padding(4, 10).Radius(999).AlignItems(ui.Center).Cursor(ui.CursorPointer).
		Disabled(disabled).Label(label).
		Material(glass.Glass{Tint: p.GlassTint, Interactive: !disabled}).
		OnClick(onClick)
	btn.Children(func() {
		col := t.Text
		if disabled {
			col = t.TextMuted
		}
		ui.Text(c, label).FontSize(11.5).FontWeight(500).TextColor(col).SingleLine()
	})
}
