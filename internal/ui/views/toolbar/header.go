package toolbar

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/ui"
	"lightdesk/internal/ui/icons"
	"lightdesk/internal/ui/state"
	"lightdesk/internal/ui/theme"
)

func stageTitle(a *state.Browser, c *ui.Context, t *ui.Theme, p theme.Palette, compact bool) {
	title := "照片资料库"
	if a.SystemPhotos.Active {
		title = a.SystemAlbumTitle()
	}
	folder := a.ActiveFolder()
	if folder != "" {
		title = filepath.Base(folder)
	} else if a.SidebarTab == state.DatesTab {
		switch len(a.SelectedDates) {
		case 0:
		case 1:
			for date := range a.SelectedDates {
				title = strings.ReplaceAll(date, "-", "/")
			}
		default:
			title = fmt.Sprintf("已选 %d 天", len(a.SelectedDates))
		}
	}

	countVal := len(a.Filtered)
	countStr := fmt.Sprint(countVal)
	tip := title
	if a.ScanTotal > len(a.Photos) {
		countVal = len(a.Photos)
		countStr = fmt.Sprintf("%d/%d", len(a.Photos), a.ScanTotal)
		tip = fmt.Sprintf("正在读取 %d / %d 张照片", len(a.Photos), a.ScanTotal)
	} else if folder != "" {
		tip = folder
	}

	titleSize := float32(16.5)
	slotW := float32(154)
	if compact {
		titleSize = 14.5
		slotW = 114
	}
	if !a.SystemPhotos.Active {
		winW, _ := c.Size()
		// Leave room for the format filters, search, and view controls.
		reserve := float32(980)
		if compact {
			reserve = 820
		}
		slotW = min(slotW, max(42, winW-reserve))
	}
	row := ui.Row(c.Key("stage-title")).Width(slotW).AlignItems(ui.Baseline).Gap(6).Shrink(0).Tooltip(tip)
	prevCount := ui.Local(row, "prev-count", func() int { return countVal })
	countDown := ui.Local(row, "count-down", func() bool { return false })
	if *prevCount != countVal {
		*countDown = countVal < *prevCount
		*prevCount = countVal
	}
	row.Children(func() {
		if slotW > 42 {
			ui.Text(c, title).FontSize(titleSize).FontWeight(650).TextColor(t.Text).
				SingleLine().Shrink(1).MinWidth(0).TruncateMiddle().
				ContentTransition(ui.ContentTransition{Morph: true})
		}
		ui.Text(c, countStr).FontSize(12).FontWeight(500).TextColor(t.TextMuted).
			SingleLine().Shrink(0).
			ContentTransition(ui.ContentTransition{Numeric: true, Down: *countDown})
	})
}

func rightUtilityCluster(a *state.Browser, c *ui.Context, t *ui.Theme, p theme.Palette, compact bool) {
	gap := float32(8)
	if compact {
		gap = 5
	}
	ui.Row(c).AlignItems(ui.Center).Gap(gap).Shrink(0).Children(func() {
		themeToggleButton(a, c, t, p, compact)
		galleryLayoutToggle(a, c, t, p, compact)
		burstCullToggle(a, c, t, p, compact)
	})
}

func galleryLayoutToggle(a *state.Browser, c *ui.Context, t *ui.Theme, p theme.Palette, compact bool) {
	sz := float32(36)
	if compact {
		sz = 32
	}
	square := a.Gallery.CompactSquares
	tip, ic := "切换到紧凑正方形", icons.GalleryAspect
	if square {
		tip, ic = "切换到真实比例", icons.GallerySquare
	}
	ui.ToggleBase(c.Key("gallery-layout"), &square).Size(sz, sz).Radius(999).Shrink(0).
		Cursor(ui.CursorPointer).Label("紧凑正方形").Tooltip(tip).
		Material(glass.Glass{Tint: p.GlassTint, Interactive: true}).Border(1, p.GlassBorder).
		OnChange(func() { a.SetGalleryCompactSquares(square) }).Children(func() {
		ui.Icon(c, ic).FontSize(17).TextColor(t.Text)
	})
}

func burstCullToggle(a *state.Browser, c *ui.Context, t *ui.Theme, p theme.Palette, compact bool) {
	sz := float32(36)
	if compact {
		sz = 32
	}
	enabled := a.Cull.Enabled
	tip, ic := "开启连拍分组选片（配置见左下角设置）", icons.BurstOff
	if enabled {
		tip, ic = "关闭连拍分组选片", icons.BurstOn
	}
	ui.ToggleBase(c.Key("burst-cull"), &enabled).Size(sz, sz).Radius(999).Shrink(0).
		Cursor(ui.CursorPointer).Label("连拍选片").Tooltip(tip).
		Material(glass.Glass{Tint: p.GlassTint, Interactive: true}).Border(1, p.GlassBorder).
		OnChange(func() { a.SetBurstCullingEnabled(enabled) }).Children(func() {
		ui.Icon(c, ic).FontSize(17).TextColor(t.Text)
	})
}

func themeToggleButton(a *state.Browser, c *ui.Context, t *ui.Theme, p theme.Palette, compact bool) {
	sz := float32(36)
	if compact {
		sz = 32
	}
	ic := icons.Sun
	label := "切换外观"
	tip := "切换到暗房夜间模式 (⌘⇧D)"
	if p.Dark {
		ic = icons.Moon
		tip = "切换到光桌浅色模式 (⌘⇧D)"
	}
	btn := ui.ButtonBase(c).Size(sz, sz).Radius(999).Center().Shrink(0).
		Cursor(ui.CursorPointer).Label(label).Tooltip(tip).
		AccessSelected(p.Dark).
		Material(glass.Glass{Tint: p.GlassTint, Interactive: true}).
		Border(1, p.GlassBorder).
		OnClick(func() { a.ToggleTheme(p.Dark) })
	btn.Children(func() {
		ui.Icon(c, ic).FontSize(15).TextColor(p.InkSecondary).ContentTransition(ui.ContentTransition{})
	})
}
