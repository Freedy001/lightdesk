package sidebar

import (
	"fmt"
	"github.com/egoist/mygo/ui"
	"lightdesk/internal/ui/icons"
	"lightdesk/internal/ui/state"
	"lightdesk/internal/ui/theme"
	"path/filepath"
	"strings"
	"time"
)

func View(a *state.Browser, c *ui.Context, t *ui.Theme, p theme.Palette, vibrant bool) {
	bar := c.TitleBar()
	topPad := max(bar.Bottom+10, 18)

	side := ui.Column(c).Width(state.SidebarWidth).Shrink(0).FillHeight().
		Padding(topPad, 12, 12, 12).Gap(10)
	if !vibrant {
		side.Background(p.SidebarBg)
	}
	side.Children(func() {
		// Brand header + draggable window title region
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(9).Padding(2, 4, 4, 4).DragWindow().Children(func() {
			ui.Box(c).Size(24, 24).Radius(7).Center().
				LinearGradient(ui.LinearGradient{Angle: 135, Oklab: true, Stops: theme.PrismStops}).
				Shadow(0, 2, 8, 0, ui.RGBA(59, 130, 246, 0.28)).
				Children(func() {
					ui.Icon(c, icons.Camera).FontSize(13).TextColor(ui.Hex("#FFFFFF"))
				})
			ui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
				ui.Text(c, state.AppTitle).FontSize(13).Bold().SingleLine()
				ui.Text(c, "本地照片与 RAW").FontSize(10).TextColor(t.TextMuted).SingleLine()
			})
		})

		// Translucent frosted source card tuned for macOS native VibrancySidebar
		name, path := "选择相机或文件夹", "可打开本地文件夹或相机磁盘"
		if a.Root != "" {
			name, path = filepath.Base(a.Root), a.Root
		}
		sourceCard := ui.Column(c).FillWidth().Padding(10).Gap(8).Radius(14).
			Background(p.SidebarCardBg).
			Border(1, p.SidebarCardBdr).
			InsetShadow(0, 1, 0, 0, p.CardInsetHi).
			Shadow(0, 2, 10, 0, p.CardShadow)
		sourceCard.Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
				ui.Icon(c, icons.Folder).FontSize(12).TextColor(t.Accent)
				ui.Text(c, "照片来源").FontSize(11).FontWeight(600).TextColor(t.TextMuted)
			})
			ui.Column(c).FillWidth().Gap(3).Children(func() {
				pickBtn := ui.ButtonBase(c).FillWidth().Padding(7, 10).Radius(9).
					AlignItems(ui.Center).Gap(6).Cursor(ui.CursorPointer).Label("选择相机或文件夹").
					Disabled(a.Task != "" || a.Picking).Tooltip(path)
				pickBg := p.SidebarBtnBg
				if pickBtn.Hovered() {
					pickBg = p.SidebarBtnHov
				}
				pickBtn.Background(pickBg).Border(1, p.SidebarCardBdr).
					InsetShadow(0, 1, 0, 0, p.CardInsetHi).
					Transition(theme.ColorEase).Children(func() {
					ui.Text(c, name).Grow(1).MinWidth(0).FontSize(12.5).FontWeight(600).SingleLine().TruncateMiddle()
					ui.Icon(c, icons.ChevronRight).Rotate(90).FontSize(12).TextColor(t.TextMuted)
				})
				pickBtn.PopoverMenuButton(func(m *ui.Menu) {
					m.MaxWidth(520)
					if m.Item("选择新目录…").Chosen() {
						a.PickFolder(true, nil)
					}
					if len(a.History.Paths) > 0 {
						m.Separator()
					}
					for _, recent := range a.History.Paths {
						if m.Item(recent).Checked(recent == a.Root).Chosen() {
							a.Scan(recent)
						}
					}
				})
				ui.Text(c, path).SingleLine().TruncateMiddle().FontSize(10.5).TextColor(t.TextMuted).Padding(0, 2)
			})

			// Quick camera connect & rescan frosted pair
			ui.Row(c).FillWidth().Gap(6).Children(func() {
				chipButton(a, c, t, p, icons.Camera, "连接 A7C", state.DefaultSource, false, a.Task != "" || a.Picking, func() {
					a.Scan(state.DefaultSource)
				}).Grow(1)
				chipButton(a, c, t, p, icons.Refresh, "重新扫描", "重新扫描当前照片来源", a.Task == "扫描照片", a.Task != "" || a.Picking, func() {
					a.Scan(a.Root)
				}).Grow(1)
			})
		})

		// Library navigation
		dateButton(a, c, t, p, "", "全部照片", max(a.ScanTotal, len(a.Photos)))
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(4).Children(func() {
			Tabs(a, c, t)
			if a.SidebarTab == state.DatesTab {
				label := fmt.Sprintf("%d 天", len(a.Dates))
				if n := len(a.SelectedDates); n > 1 {
					label = fmt.Sprintf("已选 %d 天", n)
				}
				ui.Text(c, label).Grow(1).MinWidth(0).SingleLine().TextAlign(ui.End).
					FontSize(10.5).TextColor(t.TextMuted).
					ContentTransition(ui.ContentTransition{Numeric: true})
			}
		})

		if a.SidebarTab == state.FoldersTab {
			folderTree(a, c, t, p)
		} else {
			dateList(a, c, t, p)
		}

		// Minimalist status footer
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(7).Padding(7, 10).Radius(10).
			Background(p.PillBg).Children(func() {
			dotColor := t.Success
			exif := "ExifTool 可用"
			if !a.Exiftool {
				dotColor = t.Warning
				exif = "未找到 ExifTool"
			}
			ui.Box(c).Size(7, 7).Radius(4).Background(dotColor).
				Shadow(0, 0, 6, 0, dotColor.Alpha(0.6))
			ui.Text(c, exif).FontSize(11).TextColor(t.TextMuted).SingleLine()
		})
	})
}

func dateList(a *state.Browser, c *ui.Context, t *ui.Theme, p theme.Palette) {
	ui.Scroll(c.Key("dates")).Grow(1).MinHeight(0).FillWidth().Gap(2).TrackScroll(&a.Gallery.Dates).Children(func() {
		month := ""
		for _, group := range a.Dates {
			if m := group.Date[:7]; m != month {
				month = m
				ui.Text(c.Key(month), strings.Replace(month, "-", " 年 ", 1)+" 月").
					FontSize(10.5).FontWeight(600).TextColor(t.TextMuted).Padding(8, 8, 3, 8)
			}
			dateButton(a, c, t, p, group.Date, group.Date[5:], group.Count)
		}
	})
}

func chipButton(a *state.Browser, c *ui.Context, t *ui.Theme, p theme.Palette, ic *ui.SVG, label, tip string, spin, disabled bool, onClick func()) ui.Element {
	btn := ui.ButtonBase(c).Padding(6, 8).Radius(9).AlignItems(ui.Center).Justify(ui.Center).Gap(5).
		Cursor(ui.CursorPointer).Disabled(disabled).Tooltip(tip).Label(label).
		OnClick(onClick)
	bg := p.SidebarBtnBg
	if btn.Hovered() && !disabled {
		bg = p.SidebarBtnHov
	}
	btn.Background(bg).Border(1, p.SidebarCardBdr).
		InsetShadow(0, 1, 0, 0, p.CardInsetHi).
		Transition(theme.ColorEase)
	pose := ui.Pose{}
	if btn.Pressed() && !disabled {
		pose = ui.Pose{Scale: 0.97}
	}
	btn.AnimatePose(pose, ui.Snappy)
	btn.Children(func() {
		iconEl := ui.Icon(c, ic).FontSize(12).TextColor(t.Text)
		if spin {
			iconEl.Rotate(iconEl.Loop("spin", 900*time.Millisecond, ui.Linear) * 360)
		}
		ui.Text(c, label).FontSize(11.5).FontWeight(500).SingleLine()
	})
	return btn
}

func dateButton(a *state.Browser, c *ui.Context, t *ui.Theme, p theme.Palette, date, label string, count int) {
	chosen := a.SelectedDates[date] || date == "" && !a.HasSidebarFilter()
	row := ui.Row(c.Key(date)).FillWidth().AlignItems(ui.Center).Gap(7).
		Padding(6, 9).Radius(10).Cursor(ui.CursorPointer).
		Role(ui.RoleButton).Label(label).AccessSelected(chosen).Focusable()
	row.OnClick(func() {
		if date == "" && a.SidebarTab == state.FoldersTab {
			a.ClearFolderFilter()
		} else {
			a.SelectDate(date, row.ClickModifiers())
		}
	})
	if date != "" {
		row.ContextMenu(func(m *ui.Menu) {
			if a.SelectedDates[date] && len(a.SelectedDates) > 1 {
				if m.Item(fmt.Sprintf("导出所选 %d 个日期", len(a.SelectedDates))).Disabled(!a.CanQueueCopy()).Chosen() {
					a.ExportDates(a.SelectedDates)
				}
			}
			if m.Item("导出 " + date).Disabled(!a.CanQueueCopy()).Chosen() {
				a.ExportDates(map[string]bool{date: true})
			}
		})
	}
	bg := ui.Transparent
	textCol := t.Text
	countBg := p.PillBg
	countText := t.TextMuted
	if chosen {
		bg = t.Accent.Alpha(0.16)
		if p.Dark {
			bg = t.Accent.Alpha(0.24)
		}
		textCol = t.Accent
		countBg = t.Accent.Alpha(0.18)
		countText = t.Accent
	} else if row.Hovered() {
		bg = p.PillBg
	}
	row.Background(bg).Transition(theme.ColorEase)
	if row.Hovered() && !chosen {
		row.AnimatePose(ui.Pose{X: 2}, ui.Snappy)
	} else {
		row.AnimatePose(ui.Pose{}, ui.Snappy)
	}

	row.Children(func() {
		ic := icons.Calendar
		if date == "" {
			ic = icons.Grid
		}
		icCol := t.TextMuted
		if chosen {
			icCol = t.Accent
		}
		ui.Icon(c, ic).FontSize(13).TextColor(icCol)
		weight := 450
		if chosen {
			weight = 600
		}
		ui.Text(c, label).Grow(1).FontSize(12.5).FontWeight(weight).TextColor(textCol).SingleLine()
		ui.Box(c).Padding(1.5, 6).Radius(999).Background(countBg).Children(func() {
			ui.Text(c, fmt.Sprint(count)).FontSize(10.5).FontWeight(500).TextColor(countText).
				ContentTransition(ui.ContentTransition{Numeric: true})
		})
	})
}
