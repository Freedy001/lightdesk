package ui

import (
	"fmt"
	"math"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/ui"
)

const (
	sidebarWidth       = 236
	galleryTopBase     = 140
	galleryTopWithWarn = 180
	galleryBottomInset = 72
)

var (
	colorEase = ui.ElementTransition{
		Colors:    true,
		Shadows:   true,
		Animation: &ui.Animation{Duration: 150 * time.Millisecond, Ease: ui.EaseOut, Oklab: true},
	}
	pillMotion = ui.ElementTransition{
		Animation: &ui.Snappy,
		Enter:     &ui.Motion{Y: 6, Scale: 0.96, Blur: 3},
		Exit:      &ui.Motion{Y: -4, Scale: 0.96, Blur: 3},
	}
)

func (a *browser) galleryTopInset() float32 {
	if len(a.warnings) > 0 {
		return galleryTopWithWarn
	}
	return galleryTopBase
}

func (a *browser) view(c *ui.Context) {
	if a.gallery.drag == nil && len(a.scanWaiting) > 0 {
		photos := a.scanWaiting
		a.scanWaiting = nil
		a.appendScanPhotos(photos)
	}
	t, p := a.applyTheme(c)
	vibrant := c.Vibrancy()
	if vibrant {
		c.Root().Background(ui.Transparent)
	} else {
		c.Root().Background(p.canvas)
	}

	ui.Row(c).Fill().AlignItems(ui.Stretch).Children(func() {
		a.sidebar(c, t, p, vibrant)
		ui.Box(c).Width(1).FillHeight().Background(p.sidebarBorder)
		a.mainStage(c, t, p)
	})

	if !a.previewOpen && !a.resultsOpen && !c.FocusTakesText() {
		for _, mods := range []ui.Modifiers{ui.Super, ui.Ctrl} {
			c.OnWindowShortcut(mods, ui.KeyA, a.selectAll)
			c.OnWindowShortcut(mods, ui.KeyC, a.copySelected)
			c.OnWindowShortcut(mods|ui.Shift, ui.KeyD, func() { a.toggleTheme(p.dark) })
		}
		c.OnWindowShortcut(0, ui.KeySpace, a.openSelection)
		c.OnWindowShortcut(0, ui.KeyEscape, a.clearSelection)
	}
	a.previewDialog(c, t, p)
	a.resultsDialog(c, t, p)
}

func (a *browser) sidebar(c *ui.Context, t *ui.Theme, p palette, vibrant bool) {
	bar := c.TitleBar()
	topPad := max(bar.Bottom+10, 18)

	side := ui.Column(c).Width(sidebarWidth).Shrink(0).FillHeight().
		Padding(topPad, 12, 12, 12).Gap(10)
	if !vibrant {
		side.Background(p.sidebarBg)
	}
	side.Children(func() {
		// Brand header + draggable window title region
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(9).Padding(2, 4, 4, 4).DragWindow().Children(func() {
			ui.Box(c).Size(24, 24).Radius(7).Center().
				LinearGradient(ui.LinearGradient{Angle: 135, Oklab: true, Stops: prismStops}).
				Shadow(0, 2, 8, 0, ui.RGBA(59, 130, 246, 0.28)).
				Children(func() {
					ui.Icon(c, iconCamera).FontSize(13).TextColor(ui.Hex("#FFFFFF"))
				})
			ui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
				ui.Text(c, "A7C Browser").FontSize(13).Bold().SingleLine()
				ui.Text(c, "RAW & Photo Library").FontSize(10).TextColor(t.TextMuted).SingleLine()
			})
		})

		// Translucent frosted source card tuned for macOS native VibrancySidebar
		name, path := "选择相机或文件夹", "可读取挂载的相机磁盘"
		if a.root != "" {
			name, path = filepath.Base(a.root), a.root
		}
		sourceCard := ui.Column(c).FillWidth().Padding(10).Gap(8).Radius(14).
			Background(p.sidebarCardBg).
			Border(1, p.sidebarCardBdr).
			InsetShadow(0, 1, 0, 0, p.cardInsetHi).
			Shadow(0, 2, 10, 0, p.cardShadow)
		sourceCard.Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
				ui.Icon(c, iconFolder).FontSize(12).TextColor(t.Accent)
				ui.Text(c, "照片来源").FontSize(11).FontWeight(600).TextColor(t.TextMuted)
			})
			ui.Column(c).FillWidth().Gap(3).Children(func() {
				pickBtn := ui.ButtonBase(c).FillWidth().Padding(7, 10).Radius(9).
					AlignItems(ui.Center).Gap(6).Cursor(ui.CursorPointer).
					Disabled(a.task != "" || a.picking).Tooltip(path).
					OnClick(func() { a.pickFolder(true, nil) })
				pickBg := p.sidebarBtnBg
				if pickBtn.Hovered() {
					pickBg = p.sidebarBtnHov
				}
				pickBtn.Background(pickBg).Border(1, p.sidebarCardBdr).
					InsetShadow(0, 1, 0, 0, p.cardInsetHi).
					Transition(colorEase).Children(func() {
					ui.Text(c, name).Grow(1).MinWidth(0).FontSize(12.5).FontWeight(600).SingleLine().TruncateMiddle()
				})
				ui.Text(c, path).SingleLine().TruncateMiddle().FontSize(10.5).TextColor(t.TextMuted).Padding(0, 2)
			})

			// Quick camera connect & rescan frosted pair
			ui.Row(c).FillWidth().Gap(6).Children(func() {
				a.sidebarChipButton(c, t, p, iconCamera, "连接 A7C", defaultSource, false, a.task != "" || a.picking, func() {
					a.scan(defaultSource)
				}).Grow(1)
				a.sidebarChipButton(c, t, p, iconRefresh, "重新扫描", "重新扫描当前照片来源", a.task == "扫描照片", a.task != "" || a.picking, func() {
					a.scan(a.root)
				}).Grow(1)
			})
		})

		// Library & shooting date list
		a.dateButton(c, t, p, "", "全部照片", max(a.scanTotal, len(a.photos)))
		ui.Row(c).FillWidth().AlignItems(ui.Center).Padding(4, 6, 0, 6).Children(func() {
			ui.Text(c, "拍摄日期").Grow(1).FontSize(11).FontWeight(600).TextColor(t.TextMuted)
			label := fmt.Sprintf("%d 天", len(a.dates))
			if n := len(a.selectedDates); n > 1 {
				label = fmt.Sprintf("已选 %d 天", n)
			}
			ui.Text(c, label).FontSize(10.5).TextColor(t.TextMuted).
				ContentTransition(ui.ContentTransition{Numeric: true})
		})

		ui.Scroll(c).Grow(1).MinHeight(0).FillWidth().Gap(2).TrackScroll(&a.gallery.dates).Children(func() {
			month := ""
			for _, group := range a.dates {
				if m := group.date[:7]; m != month {
					month = m
					ui.Text(c.Key(month), strings.Replace(month, "-", " 年 ", 1)+" 月").
						FontSize(10.5).FontWeight(600).TextColor(t.TextMuted).Padding(8, 8, 3, 8)
				}
				a.dateButton(c, t, p, group.date, group.date[5:], group.count)
			}
		})

		// Minimalist status footer
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(7).Padding(7, 10).Radius(10).
			Background(p.pillBg).Children(func() {
			dotColor := t.Success
			exif := "ExifTool 可用"
			if !a.exiftool {
				dotColor = t.Warning
				exif = "未找到 ExifTool"
			}
			ui.Box(c).Size(7, 7).Radius(4).Background(dotColor).
				Shadow(0, 0, 6, 0, dotColor.Alpha(0.6))
			ui.Text(c, exif).FontSize(11).TextColor(t.TextMuted).SingleLine()
		})
	})
}

func (a *browser) sidebarChipButton(c *ui.Context, t *ui.Theme, p palette, ic *ui.SVG, label, tip string, spin, disabled bool, onClick func()) ui.Element {
	btn := ui.ButtonBase(c).Padding(6, 8).Radius(9).AlignItems(ui.Center).Justify(ui.Center).Gap(5).
		Cursor(ui.CursorPointer).Disabled(disabled).Tooltip(tip).Label(label).
		OnClick(onClick)
	bg := p.sidebarBtnBg
	if btn.Hovered() && !disabled {
		bg = p.sidebarBtnHov
	}
	btn.Background(bg).Border(1, p.sidebarCardBdr).
		InsetShadow(0, 1, 0, 0, p.cardInsetHi).
		Transition(colorEase)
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

func (a *browser) dateButton(c *ui.Context, t *ui.Theme, p palette, date, label string, count int) {
	chosen := a.selectedDates[date] || date == "" && len(a.selectedDates) == 0
	row := ui.Row(c.Key(date)).FillWidth().AlignItems(ui.Center).Gap(7).
		Padding(6, 9).Radius(10).Cursor(ui.CursorPointer).
		Role(ui.RoleButton).Label(label).AccessSelected(chosen).Focusable()
	row.OnClick(func() { a.selectDate(date, row.ClickModifiers()) })
	if date != "" {
		row.ContextMenu(func(m *ui.Menu) {
			if a.selectedDates[date] && len(a.selectedDates) > 1 {
				if m.Item(fmt.Sprintf("导出所选 %d 个日期", len(a.selectedDates))).Disabled(!a.canQueueCopy()).Chosen() {
					a.exportDates(a.selectedDates)
				}
			}
			if m.Item("导出 " + date).Disabled(!a.canQueueCopy()).Chosen() {
				a.exportDates(map[string]bool{date: true})
			}
		})
	}
	bg := ui.Transparent
	textCol := t.Text
	countBg := p.pillBg
	countText := t.TextMuted
	if chosen {
		bg = t.Accent.Alpha(0.16)
		if p.dark {
			bg = t.Accent.Alpha(0.24)
		}
		textCol = t.Accent
		countBg = t.Accent.Alpha(0.18)
		countText = t.Accent
	} else if row.Hovered() {
		bg = p.pillBg
	}
	row.Background(bg).Transition(colorEase)
	if row.Hovered() && !chosen {
		row.AnimatePose(ui.Pose{X: 2}, ui.Snappy)
	} else {
		row.AnimatePose(ui.Pose{}, ui.Snappy)
	}

	row.Children(func() {
		ic := iconCalendar
		if date == "" {
			ic = iconGrid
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

func (a *browser) mainStage(c *ui.Context, t *ui.Theme, p palette) {
	topInset := a.galleryTopInset()
	ui.Box(c).Grow(1).MinWidth(0).FillHeight().Background(p.canvas).Clip().Children(func() {
		// Layer 1: Full-bleed gallery or empty state (scrolls right under the Liquid Glass bars!)
		if a.galleryCount() > 0 {
			a.galleryView(c, t, p, topInset)
		} else {
			a.emptyView(c, t, p, topInset)
		}

		// Layer 2: macOS 26 Liquid Glass scroll edge effects (frosted hard top edge for crisp readability, soft bottom edge)
		ui.Box(c).Absolute().Top(0).Left(0).Right(0).Height(topInset - 6).PassThrough().
			Material(glass.ScrollEdge{Hard: true, Background: p.scrollEdgeBg})
		ui.Box(c).Absolute().Bottom(0).Left(0).Right(0).Height(galleryBottomInset + 12).PassThrough().
			Material(glass.ScrollEdge{Bottom: true, Background: p.scrollEdgeBg})

		// Layer 3: Floating top Liquid Glass header & toolbar
		ui.Column(c).Absolute().Top(0).Left(0).Right(0).
			Padding(12, 20, 0, 20).Gap(8).PassThrough().Children(func() {
			a.libraryHeader(c, t, p)
			a.filterBar(c, t, p)
			a.selectionBar(c, t, p)
			if len(a.warnings) > 0 {
				ui.Row(c.Key("warning")).FillWidth().AlignItems(ui.Center).Gap(8).
					Padding(7, 12).Radius(12).
					Material(glass.Glass{Tint: t.Warning.Alpha(0.24)}).
					Border(1, t.Warning.Alpha(0.35)).
					Transition(pillMotion).
					Tooltip(strings.Join(a.warnings, "\n")).Children(func() {
					ui.Icon(c, iconAlert).FontSize(13).TextColor(t.Warning)
					ui.Text(c, a.warnings[0]).Grow(1).MinWidth(0).SingleLine().FontSize(12).TextColor(t.Text)
				})
			}
		})

		// Layer 4: Floating bottom Liquid Glass status dock
		a.statusBar(c, t, p)
	})
}

func (a *browser) libraryHeader(c *ui.Context, t *ui.Theme, p palette) {
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(10).DragWindow().Children(func() {
		ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
			title := "照片资料库"
			switch len(a.selectedDates) {
			case 0:
			case 1:
				for date := range a.selectedDates {
					title = strings.ReplaceAll(date, "-", " / ")
				}
			default:
				title = fmt.Sprintf("已选 %d 个日期", len(a.selectedDates))
			}
			ui.Text(c, title).FontSize(22).Bold().SingleLine().
				ContentTransition(ui.ContentTransition{Morph: true})
			if a.scanTotal > len(a.photos) {
				ui.Text(c, fmt.Sprintf("正在读取 %d / %d 张照片", len(a.photos), a.scanTotal)).
					FontSize(11.5).TextColor(t.TextMuted).SingleLine().
					ContentTransition(ui.ContentTransition{Numeric: true})
			} else if a.root != "" {
				ui.Text(c, fmt.Sprintf("%d 张照片 · %d 个拍摄日 · %s",
					len(a.photos), len(a.dates), formatBytes(a.totalBytes))).
					FontSize(11.5).TextColor(t.TextMuted).SingleLine().
					ContentTransition(ui.ContentTransition{Numeric: true})
			}
		})

		// Liquid Glass Light / Dark appearance switcher
		a.themeSwitcher(c, t, p)

		// macOS Switch for date subfolder creation, positioned directly left of the Copy CTA
		switchDisabled := a.task != "" || a.picking
		ui.Row(c).Padding(5, 10).Gap(7).Radius(999).AlignItems(ui.Center).
			Material(glass.Glass{Tint: p.glassTint}).
			Tooltip("按拍摄日期创建子文件夹").Children(func() {
			lblCol := t.TextMuted
			if a.byDate {
				lblCol = t.Text
			}
			lbl := ui.Text(c, "创建文件夹").FontSize(12).FontWeight(500).TextColor(lblCol).SingleLine()
			if !switchDisabled {
				lbl.Cursor(ui.CursorPointer).OnClick(func() { a.byDate = !a.byDate })
			}
			ui.Switch(c, &a.byDate).Label("创建文件夹").Disabled(switchDisabled)
		})

		// Interactive tinted Liquid Glass primary action button
		label := "复制所选"
		if a.copyQueue != nil {
			label = "追加复制"
		}
		disabled := len(a.selected) == 0 || !a.canQueueCopy()
		tint := p.glassAccent
		txtColor := p.glassText
		if disabled {
			tint = p.glassTint
			txtColor = t.TextMuted
		}
		cta := ui.ButtonBase(c).Padding(8, 14).Radius(999).AlignItems(ui.Center).Gap(6).
			Cursor(ui.CursorPointer).Disabled(disabled).Label(label).
			Material(glass.Glass{Tint: tint, Interactive: !disabled}).
			OnClick(a.copySelected)
		if !disabled {
			cta.Shadow(0, 4, 14, 0, t.Accent.Alpha(0.32))
		}
		cta.Children(func() {
			ui.Icon(c, iconCopy).FontSize(13).TextColor(txtColor)
			ui.Text(c, label).FontSize(12.5).FontWeight(600).TextColor(txtColor).SingleLine()
			if n := len(a.selected); n > 0 {
				ui.Box(c).Padding(1, 6).Radius(999).Background(ui.RGBA(255, 255, 255, 0.22)).Children(func() {
					ui.Text(c, fmt.Sprint(n)).FontSize(10.5).Bold().TextColor(txtColor).
						ContentTransition(ui.ContentTransition{Numeric: true})
				})
			}
		})
	})
}

func (a *browser) themeSwitcher(c *ui.Context, t *ui.Theme, p palette) {
	ui.Row(c).Padding(3).Gap(2).Radius(999).AlignItems(ui.Center).
		Material(glass.Glass{Tint: p.glassTint}).Children(func() {
		a.themeToggleItem(c, t, p, iconSun, "浅色模式", "切换到白天模式 (⌘⇧D)", !p.dark, func() {
			a.setThemeMode(themeLight)
		})
		a.themeToggleItem(c, t, p, iconMoon, "夜间模式", "切换到夜间模式 (⌘⇧D)", p.dark, func() {
			a.setThemeMode(themeDark)
		})
	})
}

func (a *browser) themeToggleItem(c *ui.Context, t *ui.Theme, p palette, ic *ui.SVG, label, tip string, active bool, onClick func()) {
	btn := ui.ButtonBase(c).Size(28, 26).Radius(999).Center().Cursor(ui.CursorPointer).
		Label(label).Tooltip(tip).AccessSelected(active).OnClick(onClick)
	bg := ui.Transparent
	icCol := t.TextMuted
	if active {
		if p.dark {
			bg = ui.RGBA(255, 255, 255, 0.16)
			icCol = ui.Hex("#93C5FD")
		} else {
			bg = ui.Hex("#FFFFFF")
			icCol = ui.Hex("#F59E0B")
		}
		btn.Shadow(0, 1, 4, 0, ui.RGBA(0, 0, 0, 0.12))
	} else if btn.Hovered() {
		bg = p.pillBg
		icCol = t.Text
	}
	btn.Background(bg).Transition(colorEase).Children(func() {
		ui.Icon(c, ic).FontSize(13.5).TextColor(icCol)
	})
}

func (a *browser) filterBar(c *ui.Context, t *ui.Theme, p palette) {
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Padding(6, 10).Radius(16).
		Material(glass.Glass{Tint: p.glassTint}).Children(func() {
		ui.Segmented(c, &a.kind, "全部", "RAW", "JPEG", "其他").OnChange(a.applyFilters)
		ui.SearchField(c, &a.query).Placeholder("搜索文件名…").Label("搜索文件名").
			MinWidth(100).Grow(1).OnChange(a.applyFilters)
		ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Icon(c, iconImageSize).FontSize(13).TextColor(t.TextMuted).Tooltip("缩略图大小")
			ui.Slider(c, &a.tileWidth, 130, 280).Width(60).Label("缩略图大小").
				OnChange(func() {
					if a.gallery.drag != nil {
						if a.gallery.drag.moved {
							a.restoreSelection(a.gallery.drag.base)
						}
						a.gallery.drag = nil
					}
				})
		})
		ui.Select(c, &a.order, []string{"最新优先", "最早优先"}).Label("拍摄日期排序").
			OnChange(a.applyFilters)
	})
}

func (a *browser) selectionBar(c *ui.Context, t *ui.Theme, p palette) {
	ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Padding(0, 4).PassThrough().Children(func() {
		label := fmt.Sprintf("%d 张照片", len(a.filtered))
		if total := a.galleryCount(); total > len(a.filtered) {
			label = fmt.Sprintf("%d / %d 张照片", len(a.filtered), total)
		}
		ui.Box(c).Padding(3, 9).Radius(999).Material(glass.Glass{Tint: p.glassTint}).Children(func() {
			ui.Text(c, label).FontSize(11.5).FontWeight(600).SingleLine().
				ContentTransition(ui.ContentTransition{Numeric: true})
		})
		if width, _ := c.Size(); width >= 1120 {
			ui.Text(c, "拖动框选 · ⌘/Ctrl 多选 · 空格预览 · ⌘⇧D 切换外观").
				FontSize(11).TextColor(t.TextMuted).SingleLine()
		}
		ui.Box(c).Grow(1).PassThrough()
		a.miniGlassAction(c, t, p, "全选", len(a.filtered) == 0, a.selectAll)
		a.miniGlassAction(c, t, p, "取消选择", len(a.selected) == 0, a.clearSelection)
	})
}

func (a *browser) miniGlassAction(c *ui.Context, t *ui.Theme, p palette, label string, disabled bool, onClick func()) {
	btn := ui.ButtonBase(c).Padding(4, 10).Radius(999).AlignItems(ui.Center).Cursor(ui.CursorPointer).
		Disabled(disabled).Label(label).
		Material(glass.Glass{Tint: p.glassTint, Interactive: !disabled}).
		OnClick(onClick)
	btn.Children(func() {
		col := t.Text
		if disabled {
			col = t.TextMuted
		}
		ui.Text(c, label).FontSize(11.5).FontWeight(500).TextColor(col).SingleLine()
	})
}

func (a *browser) emptyView(c *ui.Context, t *ui.Theme, p palette, topInset float32) {
	ui.Column(c).Absolute().Fill().Padding(topInset, 24, galleryBottomInset, 24).Center().Children(func() {
		card := ui.Column(c).Width(420).Padding(28, 32).Center().Gap(14).Radius(24).
			Material(glass.Glass{Tint: p.glassTint, Clarity: 0.25}).
			Border(1, p.cardBorder).
			Shadow(0, 12, 36, 0, p.cardShadow)
		card.Children(func() {
			// Subtle luminous prism emblem echoing the A7C rainbow snow-mountain logo
			ui.Box(c).Size(56, 56).Radius(16).Center().
				LinearGradient(ui.LinearGradient{Angle: 135, Oklab: true, Stops: prismStops}).
				Shadow(0, 8, 22, 0, ui.RGBA(59, 130, 246, 0.28)).
				Children(func() {
					ui.Box(c).Size(48, 48).Radius(13).Center().Background(p.cardBg).Children(func() {
						ic := iconMountain
						if a.task == "扫描照片" {
							ic = iconSparkles
						}
						ui.Icon(c, ic).FontSize(24).TextColor(t.Accent)
					})
				})
			switch {
			case a.task == "扫描照片":
				ui.Text(c, "正在读取照片…").FontSize(17).FontWeight(600)
				ui.Spinner(c).Size(18, 18)
			case a.root == "":
				ui.Text(c, "打开相机或照片文件夹").FontSize(19).FontWeight(600)
				ui.Text(c, "连接 A7C 时，请将 USB 连接模式设为「海量存储器」。").
					FontSize(12.5).TextColor(t.TextMuted).TextAlign(ui.Center)
				cta := ui.ButtonBase(c).Padding(9, 18).Radius(999).AlignItems(ui.Center).Gap(7).
					Cursor(ui.CursorPointer).Disabled(a.picking).Label("打开照片文件夹").
					Material(glass.Glass{Tint: p.glassAccent, Interactive: !a.picking}).
					Shadow(0, 6, 18, 0, t.Accent.Alpha(0.32)).
					OnClick(func() { a.pickFolder(true, nil) })
				cta.Children(func() {
					ui.Icon(c, iconFolder).FontSize(14).TextColor(p.glassText)
					ui.Text(c, "打开照片文件夹").FontSize(13).FontWeight(600).TextColor(p.glassText).SingleLine()
				})
			case len(a.photos) == 0:
				ui.Text(c, "这个文件夹中没有照片").FontSize(18).FontWeight(600)
				ui.Text(c, "支持 ARW、DNG、JPEG、HEIC 和 PNG。").FontSize(12.5).TextColor(t.TextMuted)
			default:
				ui.Text(c, "没有符合条件的照片").FontSize(18).FontWeight(600)
				ui.Text(c, "试试其他日期、文件类型或搜索词。").FontSize(12.5).TextColor(t.TextMuted)
			}
		})
	})
}

func (a *browser) statusBar(c *ui.Context, t *ui.Theme, p palette) {
	width, _ := c.Size()
	compact := width < 1040
	dockPadV, dockPadH, gap := float32(7), float32(14), float32(8)
	sideInset := float32(16)
	if compact {
		dockPadV, dockPadH, gap, sideInset = 6, 10, 6, 10
	}
	ui.Row(c).Absolute().Bottom(12).Left(sideInset).Right(sideInset).
		Padding(dockPadV, dockPadH).Radius(18).AlignItems(ui.Center).Gap(gap).
		Material(glass.Glass{Tint: p.glassTint}).Children(func() {
		// Left side: subtle clickable destination path once chosen, or flexible spacer so status sits flush right
		if a.destination != "" {
			destRow := ui.Row(c).Grow(1).MinWidth(0).AlignItems(ui.Center).Gap(6).
				Tooltip("复制目标（点击更改）：" + a.destination)
			if a.task == "" && !a.picking {
				destRow.Cursor(ui.CursorPointer).OnClick(func() { a.pickFolder(false, nil) })
			}
			destRow.Children(func() {
				ui.Icon(c, iconFolder).FontSize(12).TextColor(t.TextMuted)
				ui.Text(c, a.destination).Grow(1).MinWidth(0).SingleLine().TruncateMiddle().
					FontSize(11.5).TextColor(t.TextMuted)
			})
		} else {
			ui.Box(c).Grow(1)
		}

		// Right side: aligned flush to the right edge of the floating dock
		if a.copyQueue != nil {
			a.copyProgressView(c, compact)
			return
		}
		status := "准备就绪"
		if n := len(a.selected); n > 0 {
			status = fmt.Sprintf("已选择 %d 张 · %s", n, formatBytes(a.selectedBytes))
		}
		ui.Text(c, status).FontSize(11.5).TextColor(t.TextMuted).SingleLine().Shrink(0).
			ContentTransition(ui.ContentTransition{Numeric: true})
		if a.task != "" {
			a.progressView(c)
			ui.Button(c, "取消任务").Padding(4, 9).Radius(10).Shrink(0).Disabled(a.stopping).OnClick(a.cancelTask)
		} else {
			if a.status != "" {
				ui.Text(c, "·").FontSize(11.5).TextColor(t.TextMuted).Shrink(0)
				ui.Text(c, a.status).Shrink(1).MinWidth(0).SingleLine().TruncateMiddle().FontSize(11.5).
					Role(ui.RoleStatus).Tooltip(a.status)
			}
			if a.copyResult != "" {
				ui.Button(c, "查看复制结果").Padding(4, 9).Radius(10).Shrink(0).
					OnClick(func() { a.resultsOpen = true })
			}
		}
	})
}

func (a *browser) copyProgressView(c *ui.Context, compact bool) {
	q := a.copyQueue
	done := q.settled + q.progress.Done
	fraction := float64(done) / float64(q.total)
	if q.totalBytes > 0 {
		fraction = float64(q.settledBytes+q.progress.BytesDone) / float64(q.totalBytes)
	}
	label := fmt.Sprintf("复制 · %d / %d 张", done, q.total)
	barWidth := float32(92)
	if compact {
		label = fmt.Sprintf("%d/%d 张", done, q.total)
		barWidth = 42
	}
	if a.stopping {
		label = "正在取消复制…"
	}
	ui.Text(c, label).FontSize(11.5).Role(ui.RoleStatus).SingleLine().Shrink(0).Tooltip(q.progress.Name)
	ui.Progress(c, min(1, fraction)).Width(barWidth).Shrink(0)
	if !a.stopping {
		now := c.Now()
		ui.Text(c, q.transferSpeed(now)).FontSize(11.5).SingleLine().Shrink(0).
			Tooltip("最近两秒的有效传输速度")
		ui.Text(c, q.remainingTime(now)).FontSize(11.5).SingleLine().Shrink(0)
		c.After(500 * time.Millisecond)
	}
	ui.Button(c, "取消复制").Padding(4, 8).Radius(10).Disabled(a.stopping).OnClick(a.cancelTask)
}

func (a *browser) progressView(c *ui.Context) {
	p := a.progress
	if p.Total > 0 {
		ui.Progress(c, math.Min(1, float64(p.Done)/float64(p.Total))).Width(80)
	} else {
		ui.Spinner(c).Size(14, 14)
	}
	label := p.Phase + "…"
	if a.stopping {
		label = "正在取消…"
	} else if p.Total > 0 {
		label = fmt.Sprintf("%s · %d / %d", p.Phase, p.Done, p.Total)
	} else if p.Done > 0 {
		label = fmt.Sprintf("%s · %d", p.Phase, p.Done)
	}
	ui.Text(c, label).FontSize(11.5).SingleLine().Tooltip(p.Name).Role(ui.RoleStatus)
}

func (a *browser) previewDialog(c *ui.Context, t *ui.Theme, p palette) {
	if !a.previewOpen {
		return
	}
	w, h := c.Size()
	dialog := ui.DialogBase(c, &a.previewOpen, func(back, panel ui.Element) {
		photo := a.photos[a.previewPhoto]
		back.Material(glass.Blur{Radius: 16}).Background(p.scrim)

		// Spring scale & fade entrance for the cinema lightbox
		entered := ui.Local(panel, "preview-entered", func() bool { return false })
		pose := ui.Pose{}
		if !*entered {
			pose, *entered = ui.Pose{Scale: 0.96, Fade: 1}, true
			c.Invalidate()
		}
		panel.Size(w-56, h-52).Radius(20).Clip().
			Background(ui.Hex("#141416")).
			Border(1, ui.RGBA(255, 255, 255, 0.14)).
			Shadow(0, 24, 60, 0, ui.RGBA(0, 0, 0, 0.65)).
			AnimatePose(pose, ui.Snappy).
			Label("照片预览")

		// Full-bleed cinema stage inside modal with floating Liquid Glass top & bottom HUDs
		ui.Box(c).Fill().Children(func() {
			// Photo viewer stage extends gently behind the Clear Liquid Glass HUDs for real optical refraction
			ui.Box(c).Absolute().Fill().Padding(28, 22, 32, 22).Center().Children(func() {
				switch {
				case a.previewImage != nil:
					img := ui.Image(c.Key(photo.ID), a.previewImage).Fill().Fit(ui.Contain).Label(photo.Name).
						ContentTransition(ui.ContentTransition{})
					shown := ui.Local(img, "img-shown", func() bool { return false })
					imgPose := ui.Pose{}
					if !*shown {
						dx := float32(0)
						if a.previewDir > 0 {
							dx = 18
						} else if a.previewDir < 0 {
							dx = -18
						}
						imgPose, *shown = ui.Pose{X: dx, Scale: 0.985, Fade: 0.6}, true
						c.Invalidate()
					}
					img.AnimatePose(imgPose, ui.Snappy)
				case a.previewFailed:
					ui.Text(c, "无法生成预览").TextColor(ui.Hex("#CBD5E1"))
				default:
					ui.Spinner(c).Label("正在加载预览")
				}
			})

			// Floating top Liquid Glass HUD
			ui.Row(c).Absolute().Top(14).Left(16).Right(16).Padding(8, 14).Radius(18).
				AlignItems(ui.Center).Gap(10).
				Material(glass.Glass{Style: glass.Clear, Tint: ui.RGBA(28, 28, 30, 0.48)}).
				Children(func() {
					ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
						ui.Text(c, photo.Name).FontSize(15).FontWeight(600).TextColor(ui.Hex("#F8FAFC")).SingleLine().
							ContentTransition(ui.ContentTransition{Morph: true})
						ui.Text(c, fmt.Sprintf("%s · %s · %s · %s", photo.Taken, photo.DateSource, photo.Kind, formatBytes(photo.Size))).
							SingleLine().FontSize(11.5).TextColor(ui.RGBA(226, 232, 240, 0.78))
					})
					closeBtn := ui.ButtonBase(c).Padding(6, 12).Radius(999).AlignItems(ui.Center).Gap(5).
						Cursor(ui.CursorPointer).Label("关闭预览").
						Material(glass.Glass{Style: glass.Clear, Tint: ui.RGBA(255, 255, 255, 0.12), Interactive: true}).
						OnClick(a.closePreview)
					closeBtn.Children(func() {
						ui.Icon(c, iconClose).FontSize(12).TextColor(ui.Hex("#F8FAFC"))
						ui.Text(c, "关闭预览").FontSize(12).FontWeight(500).TextColor(ui.Hex("#F8FAFC")).SingleLine()
					})
				})

			// Floating bottom Liquid Glass HUD (merged glass navigation + selection pill)
			ui.Row(c).Absolute().Bottom(14).Left(16).Right(16).AlignItems(ui.Center).PassThrough().Children(func() {
				// Merged glass navigation group
				nav := glass.NewGroup(c)
				nav.Style = glass.Clear
				nav.Tint = ui.RGBA(28, 28, 30, 0.48)
				nav.Radius = 18
				nav.Gap(6).AlignItems(ui.Center).Children(func() {
					prevDis := a.previewAt <= 0
					prev := ui.ButtonBase(c).Padding(7, 13).Radius(18).AlignItems(ui.Center).Gap(4).
						Cursor(ui.CursorPointer).Disabled(prevDis).Label("‹ 上一张").
						OnClick(func() { a.stepPreview(-1) })
					prev.Children(func() {
						ui.Text(c, "‹ 上一张").FontSize(12.5).FontWeight(500).TextColor(ui.Hex("#F8FAFC")).SingleLine()
					})
					nav.Pane(prev)

					if a.previewAt >= 0 {
						counter := ui.Box(c).Padding(7, 12).Radius(18).Center().Children(func() {
							ui.Text(c, fmt.Sprintf("%d / %d", a.previewAt+1, len(a.filtered))).
								FontSize(12).FontWeight(600).TextColor(ui.RGBA(241, 245, 249, 0.90)).
								ContentTransition(ui.ContentTransition{Numeric: true})
						})
						nav.Pane(counter)
					}

					nextDis := a.previewAt < 0 || a.previewAt+1 >= len(a.filtered)
					next := ui.ButtonBase(c).Padding(7, 13).Radius(18).AlignItems(ui.Center).Gap(4).
						Cursor(ui.CursorPointer).Disabled(nextDis).Label("下一张 ›").
						OnClick(func() { a.stepPreview(1) })
					next.Children(func() {
						ui.Text(c, "下一张 ›").FontSize(12.5).FontWeight(500).TextColor(ui.Hex("#F8FAFC")).SingleLine()
					})
					nav.Pane(next)
				})

				ui.Box(c).Grow(1).PassThrough()

				// Interactive selection toggle pill
				selected := a.isSelected(a.previewPhoto)
				selLabel := "选择这张照片"
				selTint := ui.RGBA(255, 255, 255, 0.14)
				if selected {
					selLabel = "取消选择这张"
					selTint = p.glassAccent
				}
				selBtn := ui.ButtonBase(c).Padding(8, 16).Radius(999).AlignItems(ui.Center).Gap(6).
					Cursor(ui.CursorPointer).Label(selLabel).
					Material(glass.Glass{Style: glass.Clear, Tint: selTint, Interactive: true}).
					OnClick(func() { a.setSelected(a.previewPhoto, !a.isSelected(a.previewPhoto)) })
				selBtn.Children(func() {
					ui.Icon(c, iconCheck).FontSize(13).TextColor(ui.Hex("#FFFFFF"))
					ui.Text(c, selLabel).FontSize(12.5).FontWeight(600).TextColor(ui.Hex("#FFFFFF")).SingleLine()
				})
			})
		})

		c.OnWindowShortcut(0, ui.KeyLeft, func() { a.stepPreview(-1) })
		c.OnWindowShortcut(0, ui.KeyRight, func() { a.stepPreview(1) })
	})
	if dialog.Dismissed() {
		a.closePreview()
	}
}

func (a *browser) resultsDialog(c *ui.Context, t *ui.Theme, p palette) {
	ui.Modal(c, &a.resultsOpen, func() {
		ui.Column(c).Width(490).Gap(14).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(9).Children(func() {
				ui.Box(c).Size(30, 30).Radius(9).Center().Background(t.Accent.Alpha(0.15)).Children(func() {
					ui.Icon(c, iconCheck).FontSize(15).TextColor(t.Accent)
				})
				ui.Text(c, "复制结果").FontSize(19).Bold()
			})
			a.resultText(c, t, p)
			ui.Row(c).Justify(ui.End).Children(func() {
				closeBtn := ui.ButtonBase(c).Padding(7, 18).Radius(999).Cursor(ui.CursorPointer).Label("关闭").
					Material(glass.Glass{Tint: p.glassAccent, Interactive: true}).
					OnClick(func() { a.resultsOpen = false })
				closeBtn.Children(func() {
					ui.Text(c, "关闭").FontSize(12.5).FontWeight(600).TextColor(p.glassText)
				})
			})
		})
	})
}

func (a *browser) resultText(c *ui.Context, t *ui.Theme, p palette) {
	ui.Scroll(c).FillWidth().MaxHeight(180).Shrink(1).Padding(12).Radius(12).
		Background(p.cardBg).Border(1, p.cardBorder).Children(func() {
		ui.Text(c, a.copyResult).FontSize(13).Selectable()
	})
}
