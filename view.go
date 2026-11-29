package main

import (
	"fmt"
	"math"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
)

func (a *browser) view(c *ui.Context) {
	if a.gallery.drag == nil && len(a.scanWaiting) > 0 {
		photos := a.scanWaiting
		a.scanWaiting = nil
		a.appendScanPhotos(photos)
	}
	t := c.Theme()
	ui.Row(c).Fill().Background(t.Background).Children(func() {
		a.sidebar(c)
		ui.Column(c).Grow(1).MinWidth(0).FillHeight().Padding(20, 22, 13).Gap(12).Children(func() {
			a.libraryHeader(c)
			a.filterBar(c)
			a.selectionBar(c)
			if len(a.warnings) > 0 {
				ui.Text(c, a.warnings[0]).SingleLine().FontSize(12).TextColor(t.Text).
					Padding(7, 10).Background(t.Warning.Alpha(0.14)).Radius(6).
					Tooltip(strings.Join(a.warnings, "\n"))
			}
			if a.galleryCount() > 0 {
				a.galleryView(c)
			} else {
				a.emptyView(c)
			}
			a.statusBar(c)
		})
	})
	if !a.previewOpen && !a.resultsOpen && !c.FocusTakesText() {
		for _, mods := range []ui.Modifiers{ui.Super, ui.Ctrl} {
			c.OnWindowShortcut(mods, ui.KeyA, a.selectAll)
			c.OnWindowShortcut(mods, ui.KeyC, a.copySelected)
		}
		c.OnWindowShortcut(0, ui.KeySpace, a.openSelection)
		c.OnWindowShortcut(0, ui.KeyEscape, a.clearSelection)
	}
	a.previewDialog(c)
	a.resultsDialog(c)
}

func (a *browser) sidebar(c *ui.Context) {
	t := c.Theme()
	ui.Column(c).Width(226).Shrink(0).FillHeight().Padding(16).Gap(12).
		Background(t.Surface).Children(func() {
		ui.Text(c, "照片来源").FontSize(13).FontWeight(600).TextColor(t.TextMuted)
		name, path := "选择相机或文件夹", "可读取挂载的相机磁盘"
		if a.root != "" {
			name, path = filepath.Base(a.root), a.root
		}
		ui.Column(c).FillWidth().Gap(4).Children(func() {
			ui.Button(c, name).FillWidth().Disabled(a.task != "" || a.picking).
				Tooltip(path).OnClick(func() { a.pickFolder(true, nil) })
			ui.Text(c, path).SingleLine().TruncateMiddle().FontSize(11).TextColor(t.TextMuted)
		})
		ui.Row(c).Gap(6).Children(func() {
			ui.Button(c, "连接 A7C").Grow(1).Disabled(a.task != "" || a.picking).
				Tooltip(defaultSource).OnClick(func() { a.scan(defaultSource) })
			ui.Button(c, "重新扫描").Grow(1).Disabled(a.task != "" || a.picking).
				OnClick(func() { a.scan(a.root) })
		})
		ui.Divider(c)
		a.dateButton(c, "", "全部照片", max(a.scanTotal, len(a.photos)))
		ui.Row(c).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "拍摄日期").Grow(1).FontSize(12).FontWeight(600).TextColor(t.TextMuted)
			label := fmt.Sprintf("%d 天", len(a.dates))
			if n := len(a.selectedDates); n > 1 {
				label = fmt.Sprintf("已选 %d 天", n)
			}
			ui.Text(c, label).FontSize(11).TextColor(t.TextMuted)
		})
		ui.Scroll(c).Grow(1).MinHeight(0).FillWidth().Gap(2).TrackScroll(&a.gallery.dates).Children(func() {
			month := ""
			for _, group := range a.dates {
				if m := group.date[:7]; m != month {
					month = m
					ui.Text(c.Key(month), strings.Replace(month, "-", " 年 ", 1)+" 月").
						FontSize(11).FontWeight(600).TextColor(t.TextMuted).Padding(8, 7, 2)
				}
				a.dateButton(c, group.date, group.date[5:], group.count)
			}
		})
		ui.Divider(c)
		exif := "ExifTool 可用"
		if !a.exiftool {
			exif = "未找到 ExifTool"
		}
		ui.Text(c, exif).FontSize(11).TextColor(t.TextMuted)
	})
}

func (a *browser) dateButton(c *ui.Context, date, label string, count int) {
	t := c.Theme()
	chosen := a.selectedDates[date] || date == "" && len(a.selectedDates) == 0
	row := ui.Row(c.Key(date)).FillWidth().AlignItems(ui.Center).Padding(6, 8).Radius(6).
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
	if chosen {
		row.Background(t.Accent.Alpha(0.15))
	} else if row.Hovered() {
		row.Background(t.SurfaceHover)
	}
	row.Children(func() {
		ui.Text(c, label).Grow(1).FontSize(13)
		ui.Text(c, fmt.Sprint(count)).FontSize(11).TextColor(t.TextMuted)
	})
}

func (a *browser) libraryHeader(c *ui.Context) {
	t := c.Theme()
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(14).Children(func() {
		ui.Column(c).Grow(1).MinWidth(0).Gap(4).Children(func() {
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
			ui.Text(c, title).FontSize(29).Bold()
			if a.scanTotal > len(a.photos) {
				ui.Text(c, fmt.Sprintf("正在读取 %d / %d 张照片", len(a.photos), a.scanTotal)).
					FontSize(12).TextColor(t.TextMuted)
			} else if a.root != "" {
				ui.Text(c, fmt.Sprintf("%d 张照片 · %d 个拍摄日 · %s",
					len(a.photos), len(a.dates), formatBytes(a.totalBytes))).FontSize(12).TextColor(t.TextMuted)
			}
		})
		label := "复制所选"
		if a.copyQueue != nil {
			label = "追加复制"
		}
		ui.PrimaryButton(c, label).Disabled(len(a.selected) == 0 || !a.canQueueCopy()).OnClick(a.copySelected)
	})
}

func (a *browser) filterBar(c *ui.Context) {
	t := c.Theme()
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(10).Children(func() {
		ui.Segmented(c, &a.kind, "全部", "RAW", "JPEG", "其他").OnChange(a.applyFilters)
		ui.SearchField(c, &a.query).Placeholder("搜索文件名…").Label("搜索文件名").
			MinWidth(115).Grow(1).OnChange(a.applyFilters)
		ui.Row(c).AlignItems(ui.Center).Gap(7).Children(func() {
			ui.Text(c, "缩略图").FontSize(11).TextColor(t.TextMuted)
			ui.Slider(c, &a.tileWidth, 130, 280).Width(64).Label("缩略图大小").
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

func (a *browser) selectionBar(c *ui.Context) {
	t := c.Theme()
	ui.Row(c).FillWidth().Gap(9).AlignItems(ui.Center).Children(func() {
		label := fmt.Sprintf("%d 张照片", len(a.filtered))
		if total := a.galleryCount(); total > len(a.filtered) {
			label = fmt.Sprintf("%d / %d 张照片", len(a.filtered), total)
		}
		ui.Text(c, label).FontSize(12).FontWeight(600)
		if width, _ := c.Size(); width >= 1100 {
			ui.Text(c, "拖动框选 · ⌘ / Ctrl 多选 · 空格预览").FontSize(11).TextColor(t.TextMuted)
		}
		ui.Box(c).Grow(1)
		ui.Button(c, "全选").Disabled(len(a.filtered) == 0).OnClick(a.selectAll)
		ui.Button(c, "取消选择").Disabled(len(a.selected) == 0).OnClick(a.clearSelection)
	})
}

func (a *browser) emptyView(c *ui.Context) {
	t := c.Theme()
	ui.Column(c).FillWidth().Grow(1).Center().Gap(12).
		Background(t.Surface.Alpha(0.5)).Radius(12).Children(func() {
		switch {
		case a.task == "扫描照片":
			ui.Text(c, "正在读取照片…").TextColor(t.TextMuted)
		case a.root == "":
			ui.Text(c, "打开相机或照片文件夹").FontSize(20).FontWeight(600)
			ui.Text(c, "连接 A7C 时，请将 USB 连接模式设为「海量存储器」。").
				FontSize(13).TextColor(t.TextMuted)
			ui.PrimaryButton(c, "打开照片文件夹").Disabled(a.picking).OnClick(func() { a.pickFolder(true, nil) })
		case len(a.photos) == 0:
			ui.Text(c, "这个文件夹中没有照片").FontSize(18).FontWeight(600)
			ui.Text(c, "支持 ARW、DNG、JPEG、HEIC 和 PNG。").TextColor(t.TextMuted)
		default:
			ui.Text(c, "没有符合条件的照片").FontSize(18).FontWeight(600)
			ui.Text(c, "试试其他日期、文件类型或搜索词。").TextColor(t.TextMuted)
		}
	})
}

func (a *browser) statusBar(c *ui.Context) {
	t := c.Theme()
	width, _ := c.Size()
	compact := width < 1040
	ui.Divider(c)
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
		dest := a.destination
		if dest == "" {
			dest = "尚未选择目标文件夹"
		}
		target, byDate := "复制目标…", "按拍摄日期创建子文件夹"
		if compact {
			target, byDate = "目标…", "按日期"
		}
		ui.Button(c, target).Label("复制目标").Disabled(a.task != "" || a.picking).
			OnClick(func() { a.pickFolder(false, nil) })
		ui.Text(c, dest).Grow(1).MinWidth(0).SingleLine().TruncateMiddle().
			FontSize(12).TextColor(t.TextMuted).Tooltip(dest)
		ui.Checkbox(c, &a.byDate, byDate).Label("按拍摄日期创建子文件夹").
			Tooltip("按拍摄日期创建子文件夹").Disabled(a.task != "" || a.picking)
		if a.copyQueue != nil {
			a.copyProgressView(c, compact)
			return
		}
		status := "准备就绪"
		if n := len(a.selected); n > 0 {
			status = fmt.Sprintf("已选择 %d 张 · %s", n, formatBytes(a.selectedBytes))
		}
		ui.Text(c, status).FontSize(12).TextColor(t.TextMuted).SingleLine()
		if a.task != "" {
			a.progressView(c)
			ui.Button(c, "取消任务").Disabled(a.stopping).OnClick(a.cancelTask)
		} else {
			if a.status != "" {
				ui.Text(c, a.status).Grow(1).MinWidth(0).SingleLine().FontSize(12).
					Role(ui.RoleStatus).Tooltip(a.status)
			}
			if a.copyResult != "" {
				ui.Button(c, "查看复制结果").OnClick(func() { a.resultsOpen = true })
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
	barWidth := float32(102)
	if compact {
		label = fmt.Sprintf("%d/%d 张", done, q.total)
		barWidth = 52
	}
	if a.stopping {
		label = "正在取消复制…"
	}
	ui.Text(c, label).FontSize(12).Role(ui.RoleStatus).SingleLine().Shrink(0).Tooltip(q.progress.Name)
	ui.Progress(c, min(1, fraction)).Width(barWidth).Shrink(0)
	if !a.stopping {
		now := c.Now()
		ui.Text(c, q.transferSpeed(now)).FontSize(12).SingleLine().Shrink(0).
			Tooltip("最近两秒的有效传输速度")
		ui.Text(c, q.remainingTime(now)).FontSize(12).SingleLine().Shrink(0)
		c.After(500 * time.Millisecond)
	}
	ui.Button(c, "取消复制").Disabled(a.stopping).OnClick(a.cancelTask)
}

func (a *browser) progressView(c *ui.Context) {
	p := a.progress
	if p.Total > 0 {
		ui.Progress(c, math.Min(1, float64(p.Done)/float64(p.Total))).Width(83)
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
	ui.Text(c, label).FontSize(12).SingleLine().Tooltip(p.Name).Role(ui.RoleStatus)
}

func (a *browser) previewDialog(c *ui.Context) {
	if !a.previewOpen {
		return
	}
	w, h := c.Size()
	t := c.Theme()
	dialog := ui.DialogBase(c, &a.previewOpen, func(back, panel ui.Element) {
		p := a.photos[a.previewPhoto]
		back.Background(ui.RGBA(0, 0, 0, 0.65))
		panel.Size(w-58, h-54).Padding(14).Gap(12).Radius(12).Background(t.Background).
			Border(1, t.Border).Label("照片预览")
		ui.Row(c).AlignItems(ui.Center).Gap(10).Children(func() {
			ui.Column(c).Grow(1).MinWidth(0).Gap(4).Children(func() {
				ui.Text(c, p.Name).FontSize(17).FontWeight(600).SingleLine()
				ui.Text(c, fmt.Sprintf("%s · %s · %s · %s", p.Taken, p.DateSource, p.Kind, formatBytes(p.Size))).
					SingleLine().FontSize(12).TextColor(t.TextMuted)
			})
			ui.Button(c, "关闭预览").OnClick(a.closePreview)
		})
		ui.Box(c).FillWidth().Grow(1).MinHeight(0).Center().Clip().Radius(8).
			Background(ui.Hex("#111317")).Children(func() {
			switch {
			case a.previewImage != nil:
				ui.Image(c, a.previewImage).Fill().Fit(ui.Contain).Label(p.Name)
			case a.previewFailed:
				ui.Text(c, "无法生成预览").TextColor(ui.Hex("#d0d3dc"))
			default:
				ui.Spinner(c).Label("正在加载预览")
			}
		})
		ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Button(c, "‹ 上一张").Disabled(a.previewAt <= 0).OnClick(func() { a.stepPreview(-1) })
			ui.Button(c, "下一张 ›").Disabled(a.previewAt < 0 || a.previewAt+1 >= len(a.filtered)).
				OnClick(func() { a.stepPreview(1) })
			if a.previewAt >= 0 {
				ui.Text(c, fmt.Sprintf("%d / %d", a.previewAt+1, len(a.filtered))).FontSize(12).TextColor(t.TextMuted)
			}
			ui.Box(c).Grow(1)
			label := "选择这张照片"
			if a.isSelected(a.previewPhoto) {
				label = "取消选择这张"
			}
			ui.Button(c, label).OnClick(func() { a.setSelected(a.previewPhoto, !a.isSelected(a.previewPhoto)) })
		})
		c.OnWindowShortcut(0, ui.KeyLeft, func() { a.stepPreview(-1) })
		c.OnWindowShortcut(0, ui.KeyRight, func() { a.stepPreview(1) })
	})
	if dialog.Dismissed() {
		a.closePreview()
	}
}

func (a *browser) resultsDialog(c *ui.Context) {
	ui.Modal(c, &a.resultsOpen, func() {
		ui.Column(c).Width(490).Gap(12).Children(func() {
			ui.Text(c, "复制结果").FontSize(21).Bold()
			a.resultText(c)
			ui.Row(c).Justify(ui.End).Children(func() {
				ui.Button(c, "关闭").OnClick(func() { a.resultsOpen = false })
			})
		})
	})
}

func (a *browser) resultText(c *ui.Context) {
	ui.Scroll(c).FillWidth().MaxHeight(175).Shrink(1).Padding(10).Radius(6).
		Background(c.Theme().Surface).Children(func() {
		ui.Text(c, a.copyResult).FontSize(13).Selectable()
	})
}
