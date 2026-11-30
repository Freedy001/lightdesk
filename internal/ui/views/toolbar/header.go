package toolbar

import (
	"fmt"
	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/ui"
	"lightdesk/internal/ui/format"
	"lightdesk/internal/ui/icons"
	"lightdesk/internal/ui/state"
	"lightdesk/internal/ui/theme"
	"path/filepath"
	"strings"
)

func header(a *state.Browser, c *ui.Context, t *ui.Theme, p theme.Palette) {
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(10).DragWindow().Children(func() {
		ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
			title := "照片资料库"
			folder := a.ActiveFolder()
			if folder != "" {
				title = filepath.Base(folder)
			} else if a.SidebarTab == state.DatesTab {
				switch len(a.SelectedDates) {
				case 0:
				case 1:
					for date := range a.SelectedDates {
						title = strings.ReplaceAll(date, "-", " / ")
					}
				default:
					title = fmt.Sprintf("已选 %d 个日期", len(a.SelectedDates))
				}
			}
			ui.Text(c, title).FontSize(22).Bold().SingleLine().TruncateMiddle().
				ContentTransition(ui.ContentTransition{Morph: true})
			if a.ScanTotal > len(a.Photos) {
				ui.Text(c, fmt.Sprintf("正在读取 %d / %d 张照片", len(a.Photos), a.ScanTotal)).
					FontSize(11.5).TextColor(t.TextMuted).SingleLine().
					ContentTransition(ui.ContentTransition{Numeric: true})
			} else if folder != "" {
				relative, _ := filepath.Rel(a.Root, folder)
				path := filepath.Join(filepath.Base(a.Root), relative)
				ui.Text(c, fmt.Sprintf("%d 张照片 · %s", a.Folders.Counts[folder], path)).
					FontSize(11.5).TextColor(t.TextMuted).SingleLine().TruncateMiddle().Tooltip(folder)
			} else if a.Root != "" {
				ui.Text(c, fmt.Sprintf("%d 张照片 · %d 个拍摄日 · %s",
					len(a.Photos), len(a.Dates), format.Bytes(a.TotalBytes))).
					FontSize(11.5).TextColor(t.TextMuted).SingleLine().
					ContentTransition(ui.ContentTransition{Numeric: true})
			}
		})

		ui.Segmented(c, &a.Search.Mode, "按文件名", "按内容").
			Label("照片搜索方式").Shrink(0).OnChange(a.ChangeSearchMode)

		// Liquid Glass Light / Dark appearance switcher
		themeSwitcher(a, c, t, p)

		// macOS Switch for date subfolder creation, positioned directly left of the Copy CTA
		switchDisabled := a.Task != "" || a.Picking
		ui.Row(c).Padding(5, 10).Gap(7).Radius(999).AlignItems(ui.Center).
			Material(glass.Glass{Tint: p.GlassTint}).
			Tooltip("按拍摄日期创建子文件夹").Children(func() {
			lblCol := t.TextMuted
			if a.ByDate {
				lblCol = t.Text
			}
			lbl := ui.Text(c, "创建文件夹").FontSize(12).FontWeight(500).TextColor(lblCol).SingleLine()
			if !switchDisabled {
				lbl.Cursor(ui.CursorPointer).OnClick(func() { a.ByDate = !a.ByDate })
			}
			ui.Switch(c, &a.ByDate).Label("创建文件夹").Disabled(switchDisabled)
		})

		// Interactive tinted Liquid Glass primary action button
		label := "复制所选"
		if a.CopyQueue != nil {
			label = "追加复制"
		}
		disabled := len(a.Selected) == 0 || !a.CanQueueCopy()
		tint := p.GlassAccent
		txtColor := p.GlassText
		if disabled {
			tint = p.GlassTint
			txtColor = t.TextMuted
		}
		cta := ui.ButtonBase(c).Padding(8, 14).Radius(999).AlignItems(ui.Center).Gap(6).
			Cursor(ui.CursorPointer).Disabled(disabled).Label(label).
			Material(glass.Glass{Tint: tint, Interactive: !disabled}).
			OnClick(a.CopySelected)
		if !disabled {
			cta.Shadow(0, 4, 14, 0, t.Accent.Alpha(0.32))
		}
		cta.Children(func() {
			ui.Icon(c, icons.Copy).FontSize(13).TextColor(txtColor)
			ui.Text(c, label).FontSize(12.5).FontWeight(600).TextColor(txtColor).SingleLine()
			if n := len(a.Selected); n > 0 {
				ui.Box(c).Padding(1, 6).Radius(999).Background(ui.RGBA(255, 255, 255, 0.22)).Children(func() {
					ui.Text(c, fmt.Sprint(n)).FontSize(10.5).Bold().TextColor(txtColor).
						ContentTransition(ui.ContentTransition{Numeric: true})
				})
			}
		})
	})
}

func themeSwitcher(a *state.Browser, c *ui.Context, t *ui.Theme, p theme.Palette) {
	ui.Row(c).Padding(3).Gap(2).Radius(999).AlignItems(ui.Center).
		Material(glass.Glass{Tint: p.GlassTint}).Children(func() {
		themeToggleItem(a, c, t, p, icons.Sun, "浅色模式", "切换到白天模式 (⌘⇧D)", !p.Dark, func() {
			a.SetThemeMode(theme.Light)
		})
		themeToggleItem(a, c, t, p, icons.Moon, "夜间模式", "切换到夜间模式 (⌘⇧D)", p.Dark, func() {
			a.SetThemeMode(theme.Dark)
		})
	})
}

func themeToggleItem(a *state.Browser, c *ui.Context, t *ui.Theme, p theme.Palette, ic *ui.SVG, label, tip string, active bool, onClick func()) {
	btn := ui.ButtonBase(c).Size(28, 26).Radius(999).Center().Cursor(ui.CursorPointer).
		Label(label).Tooltip(tip).AccessSelected(active).OnClick(onClick)
	bg := ui.Transparent
	icCol := t.TextMuted
	if active {
		if p.Dark {
			bg = ui.RGBA(255, 255, 255, 0.16)
			icCol = ui.Hex("#93C5FD")
		} else {
			bg = ui.Hex("#FFFFFF")
			icCol = ui.Hex("#F59E0B")
		}
		btn.Shadow(0, 1, 4, 0, ui.RGBA(0, 0, 0, 0.12))
	} else if btn.Hovered() {
		bg = p.PillBg
		icCol = t.Text
	}
	btn.Background(bg).Transition(theme.ColorEase).Children(func() {
		ui.Icon(c, ic).FontSize(13.5).TextColor(icCol)
	})
}
