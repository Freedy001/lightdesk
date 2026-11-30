package gallery

import (
	"github.com/egoist/mygo/ui"
	"lightdesk/internal/ui/state"
	"lightdesk/internal/ui/theme"
	"time"
)

func View(a *state.Browser, c *ui.Context, t *ui.Theme, p theme.Palette, topInset float32) {
	// 视口样式示意，顶部工具栏和底部状态栏由 mainStage 叠在滚动区上。
	//   [顶部工具栏]                         topInset
	//   [照片卡片]  [照片卡片]  [扫光占位]   │ 滚动条
	//   [照片卡片]  [扫光占位]  [扫光占位]   │
	//   [底部状态栏]                         state.GalleryBottomInset
	g := &a.Gallery
	w, h := g.Width, g.Height
	// 首次绘制还没量到视口，先用窗口宽度减去侧栏和分隔线来估算。
	if w == 0 {
		winW, winH := c.Size()
		w, h = max(winW-state.SidebarWidth-1, 1), winH
	}
	layout := a.GridLayout(w, topInset)
	// 框选拖到边缘时先自动滚动，再用更新后的偏移计算本帧的卡片范围。
	scrollMarquee(a, c, layout)
	y := min(g.Scroll.Y, max(0, layout.Content-h))
	if y > g.LastScrollY+1 {
		g.ScrollDir = 1
		g.LastScrollY = y
	} else if y < g.LastScrollY-1 {
		g.ScrollDir = -1
		g.LastScrollY = y
	}
	count := a.GalleryCount()
	// 把视口上下边换算成行号，再乘以列数得到索引区间 [start, end)。
	// end 计入视口底边所在的整行，ready 则是已有照片数据的上界。
	stride := layout.H + state.GalleryGap
	start := min(count, max(0, int((y-topInset)/stride))*layout.Cols)
	end := min(count, max(0, int((y+h-topInset)/stride)+1)*layout.Cols)
	ready := min(len(a.Filtered), end)

	// 在构建卡片前提交已完成的解码结果并派发视口与预取任务，让本帧立刻显示就绪缩略图。
	if start < ready {
		a.RequestGalleryThumbnails(start, ready, layout)
	}

	// 滚动区铺满主区域，滚动条的上下端给悬浮栏留出空间。
	view := ui.Scroll(c.Key("gallery")).Absolute().Fill().
		ScrollbarInsets(topInset, 2, state.GalleryBottomInset, 0).
		TrackScroll(&g.Scroll).Focusable().FocusRingOffset(-2).
		Role(ui.RoleList).Label("照片网格").Multiselectable(true)
	view.HandleInput(func(ev ui.InputEvent) bool { return pointer(a, layout, ev) })
	view.DrawOver(func(painter *ui.Painter, r ui.Rect) {
		if scale := painter.Scale(); scale > 0 {
			g.DisplayScale = scale
		}
		// 用布局后的实际宽高校准视口。尺寸或滚动偏移有变化时重新计算可见范围。
		if g.Width != r.W || g.Height != r.H || g.Scroll.Y != y {
			g.Width, g.Height = r.W, r.H
			c.Invalidate()
		}
		if d := g.Drag; d != nil && d.Moved {
			// 框选矩形记录在内容坐标中，减去滚动偏移后裁到视口内。
			b := d.Box(g.Scroll.Y)
			x0, y0 := max(b.X, 0), max(b.Y-g.Scroll.Y, 0)
			bw, bh := min(b.X+b.W, r.W)-x0, min(b.Y+b.H-g.Scroll.Y, r.H)-y0
			if bw > 0 && bh > 0 {
				rect := ui.Rect{X: r.X + x0, Y: r.Y + y0, W: bw, H: bh}
				// 卡片上方的框选效果是淡主题色填充，外沿用更醒目的圆角描边。
				painter.Fill(rect, t.Accent.Alpha(0.18), 8)
				painter.Stroke(rect, t.Accent.Alpha(0.85), 8, 1.5)
			}
		}
	})
	keys(a, view, layout, h)
	view.Children(func() {
		// 用完整内容高度保留滚动范围，只创建本帧视口涉及的卡片。
		// 照片卡片从上到下是 [缩略图＋右上角勾选框] → [文件名＋格式] → [拍摄时间＋大小]。
		// 扫描占位从上到下是 [扫光色块] → [扫光长条] → [静态短条]。
		ui.Box(c).FillWidth().Height(layout.Content).Shrink(0).Children(func() {
			for pos := start; pos < ready; pos++ {
				photoCard(a, c, t, p, pos, layout.Rect(pos), view.Focused())
			}
			for pos := max(start, ready); pos < end; pos++ {
				placeholderCard(c.Key(pos), p, layout.Rect(pos))
			}
		})
	})
}

func pointer(a *state.Browser, layout state.Layout, ev ui.InputEvent) bool {
	g := &a.Gallery
	switch ev.Kind {
	case ui.InputPointerDown:
		if ev.Button != 0 || ev.Pointer == ui.PointerTouch {
			return false
		}
		g.Drag = &state.Marquee{
			Start:   ui.Point{X: ev.X, Y: ev.Y + g.Scroll.Y},
			Pointer: ui.Point{X: ev.X, Y: ev.Y},
			Mods:    ev.Mods,
			At:      layout.ItemAt(ev.X, ev.Y+g.Scroll.Y, len(a.Filtered)),
		}
		return true
	case ui.InputPointerMove, ui.InputPointerUp:
		d := g.Drag
		if d == nil || ev.Button != 0 {
			return false
		}
		d.Pointer = ui.Point{X: ev.X, Y: ev.Y}
		if ev.Canceled {
			if d.Moved {
				a.RestoreSelection(d.Base)
			}
		} else {
			a.SelectMarquee(layout)
		}
		if ev.Kind == ui.InputPointerUp {
			if !d.Moved && !ev.Canceled {
				at := layout.ItemAt(ev.X, ev.Y+g.Scroll.Y, len(a.Filtered))
				if at >= 0 && at == d.At {
					a.SelectPhoto(at, d.Mods)
					if ev.Clicks == 2 {
						a.Preview.Dir = 0
						a.OpenPreview(a.Filtered[at], at)
					}
				} else if d.At < 0 && d.Mods&(ui.Cmd|ui.Ctrl|ui.Shift) == 0 {
					a.ClearSelection()
				}
			}
			g.Drag = nil
		}
		return true
	default:
		return false
	}
}

func scrollMarquee(a *state.Browser, c *ui.Context, layout state.Layout) {
	g, d := &a.Gallery, a.Gallery.Drag
	if d == nil || !d.Moved || g.Height < 56 {
		return
	}
	var step float32
	switch {
	case d.Pointer.Y < layout.Top+24:
		step = -14
	case d.Pointer.Y > g.Height-28:
		step = 14
	default:
		return
	}
	const interval = 20 * time.Millisecond
	if wait := interval - c.Now().Sub(d.LastScroll); wait > 0 {
		c.After(wait)
		return
	}
	y := max(0, min(g.Scroll.MaxY, g.Scroll.Y+step))
	if y != g.Scroll.Y {
		g.Scroll.Y, d.LastScroll = y, c.Now()
		a.SelectMarquee(layout)
		c.After(interval)
	}
}

func keys(a *state.Browser, view ui.Element, layout state.Layout, height float32) {
	// Scope navigation to the grid so it leaves search fields and other controls alone.
	if len(a.Filtered) == 0 {
		return
	}
	for _, nav := range []struct {
		key    ui.Key
		offset int
	}{{ui.KeyLeft, -1}, {ui.KeyRight, 1}, {ui.KeyUp, -layout.Cols}, {ui.KeyDown, layout.Cols}} {
		for _, mods := range []ui.Modifiers{0, ui.Shift} {
			view.OnShortcut(mods, nav.key, func() {
				pos := max(0, min(len(a.Filtered)-1, a.Cursor+nav.offset))
				if a.Cursor < 0 {
					pos = 0
				}
				chooseByKey(a, pos, mods, layout, height)
			})
		}
	}
	view.OnShortcut(0, ui.KeyHome, func() { chooseByKey(a, 0, 0, layout, height) })
	view.OnShortcut(0, ui.KeyEnd, func() { chooseByKey(a, len(a.Filtered)-1, 0, layout, height) })
	view.OnShortcut(0, ui.KeyEnter, func() {
		if a.Cursor >= 0 {
			a.Preview.Dir = 0
			a.OpenPreview(a.Filtered[a.Cursor], a.Cursor)
		}
	})
}

func chooseByKey(a *state.Browser, pos int, mods ui.Modifiers, layout state.Layout, height float32) {
	a.SelectPhoto(pos, mods)
	r := layout.Rect(pos)
	a.Gallery.Scroll.Y = min(a.Gallery.Scroll.Y, max(0, r.Y-layout.Top))
	a.Gallery.Scroll.Y = max(a.Gallery.Scroll.Y, r.Y+r.H-(height-state.GalleryBottomInset))
}
