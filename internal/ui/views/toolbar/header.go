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
		// Give search and the toolbar buttons room before expanding the title.
		reserve := float32(1110)
		if compact {
			reserve = 960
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
		if !a.SystemPhotos.Active {
			createFolderPill(a, c, t, p, compact)
			copyActionButton(a, c, t, p, compact)
		}
	})
}

func galleryLayoutToggle(a *state.Browser, c *ui.Context, t *ui.Theme, p theme.Palette, compact bool) {
	sz := float32(36)
	if compact {
		sz = 32
	}
	square := a.Gallery.CompactSquares
	tip, tint, border, ink := "切换到紧凑正方形", p.GlassTint, p.GlassBorder, t.Text
	if square {
		tip, tint, border, ink = "切换到真实比例", p.CobaltSoft, p.CobaltRing, p.Cobalt
	}
	ui.ToggleBase(c.Key("gallery-layout"), &square).Size(sz, sz).Radius(999).Shrink(0).
		Cursor(ui.CursorPointer).Label("紧凑正方形").Tooltip(tip).
		Material(glass.Glass{Tint: tint, Interactive: true}).Border(1, border).
		OnChange(func() { a.SetGalleryCompactSquares(square) }).Children(func() {
		ui.Icon(c, icons.GalleryLayout).FontSize(17).TextColor(ink)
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

func createFolderPill(a *state.Browser, c *ui.Context, t *ui.Theme, p theme.Palette, compact bool) {
	switchDisabled := a.Task != "" || a.Picking
	h := float32(36)
	padH := float32(11)
	gap := float32(7)
	if compact {
		h, padH, gap = 32, 8, 5
	}
	ui.Row(c).Height(h).Padding(0, padH).Gap(gap).Radius(999).AlignItems(ui.Center).Shrink(0).
		Material(glass.Glass{Tint: p.GlassTint}).
		Border(1, p.GlassBorder).
		Tooltip("复制时按拍摄日期创建子文件夹").Children(func() {
		if !compact {
			lblCol := p.InkSecondary
			if a.ByDate {
				lblCol = t.Text
			}
			lbl := ui.Text(c, "创建文件夹").FontSize(12).FontWeight(500).TextColor(lblCol).SingleLine()
			if !switchDisabled {
				lbl.Cursor(ui.CursorPointer).OnClick(func() { a.ByDate = !a.ByDate })
			}
		}
		ui.Switch(c, &a.ByDate).Label("创建文件夹").Disabled(switchDisabled).IgnoreInput(switchDisabled)
	})
}

func copyActionButton(a *state.Browser, c *ui.Context, t *ui.Theme, p theme.Palette, compact bool) {
	label := "复制所选"
	if a.CopyQueue != nil {
		label = "追加复制"
	}
	disabled := len(a.Selected) == 0 || !a.CanQueueCopy()
	h := float32(36)
	padH := float32(14)
	if compact {
		h, padH = 32, 11
	}

	tint := p.GlassAccent
	txtColor := p.GlassText
	bdr := ui.RGBA(255, 255, 255, 0.22)
	if disabled {
		tint = p.GlassTint
		txtColor = t.TextMuted
		bdr = p.GlassBorder
	}
	cta := ui.ButtonBase(c).Height(h).Padding(0, padH).Radius(999).AlignItems(ui.Center).Gap(6).Shrink(0).
		Cursor(ui.CursorPointer).Disabled(disabled).IgnoreInput(disabled).Label(label).
		Material(glass.Glass{Tint: tint, Interactive: !disabled}).
		Border(1, bdr).
		OnClick(a.CopySelected)
	if !disabled {
		cta.Shadow(0, 4, 14, 0, p.CobaltRing)
	}
	cta.Children(func() {
		ui.Text(c, label).FontSize(12.5).FontWeight(600).TextColor(txtColor).SingleLine()
		if n := len(a.Selected); n > 0 {
			ui.Box(c).Padding(1.5, 6).Radius(999).Background(ui.RGBA(255, 255, 255, 0.22)).Children(func() {
				ui.Text(c, fmt.Sprint(n)).FontSize(10.5).FontWeight(650).TextColor(txtColor).SingleLine().
					ContentTransition(ui.ContentTransition{Numeric: true})
			})
		}
	})
}
