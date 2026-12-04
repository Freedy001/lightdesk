package gallery

import (
	"maps"
	"path/filepath"
	"slices"
	"time"

	"github.com/egoist/mygo/ui"
	"lightdesk/internal/ui/state"
	"lightdesk/internal/ui/theme"
)

const dragHoldDelay = 220 * time.Millisecond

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
	// 按住已选照片片刻后聚合到鼠标下开始拖拽；普通框选拖到边缘时自动滚动。
	updateDragHold(a, c, layout)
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
	itemCount := a.GalleryItemCount()
	// 把视口上下边换算成行号，再乘以列数得到索引区间 [start, end)。
	// end 计入视口底边所在的整行，ready 则是已有照片数据的上界。
	stride := layout.RowStride()
	start := min(count, max(0, int((y-topInset)/stride))*layout.Cols)
	end := min(count, max(0, int((y+h-topInset)/stride)+1)*layout.Cols)
	ready := min(itemCount, end)

	// 在构建卡片前提交已完成的解码结果并派发视口与预取任务，让本帧立刻显示就绪缩略图。
	a.RequestGalleryThumbnails(start, ready, layout)

	// 滚动区铺满主区域，滚动条的上下端给悬浮栏留出空间。
	view := ui.Scroll(c.Key("gallery")).Absolute().Fill().
		ScrollbarInsets(topInset, state.GalleryScrollbarRightInset, state.GalleryBottomInset, 0).
		ScrollbarStyle(ui.ScrollbarStyle{TrackWidth: state.GalleryScrollbarTrackWidth}).
		TrackScroll(&g.Scroll).Focusable().FocusRingOffset(-2).
		Role(ui.RoleList).Label("照片网格").Multiselectable(true)
	if g.Drag != nil && g.Drag.Transferring {
		view.Cursor(ui.CursorGrabbing)
	}
	view.HandleInput(func(ev ui.InputEvent) bool { return pointer(a, layout, ev) })
	galleryContextMenu(a, c, view)
	view.DrawOver(func(painter *ui.Painter, r ui.Rect) {
		g.OriginX, g.OriginY = r.X, r.Y
		if scale := painter.Scale(); scale > 0 {
			g.DisplayScale = scale
		}
		// 用布局后的实际宽高校准视口。尺寸或滚动偏移有变化时重新计算可见范围。
		if g.Width != r.W || g.Height != r.H || g.Scroll.Y != y {
			g.Width, g.Height = r.W, r.H
			c.Invalidate()
		}
		if d := g.Drag; d != nil && d.Moved && !d.Transferring {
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
	ease, morphing := a.BurstMorphProgress(c.Now(), c.Preferences().ReduceMotion)
	if morphing {
		c.After(16 * time.Millisecond)
	}
	view.Children(func() {
		// 用完整内容高度保留滚动范围，只创建本帧视口涉及的卡片。
		ui.Box(c).FillWidth().Height(layout.Content).Shrink(0).Children(func() {
			if morphing && a.Cull.Morph != nil && len(a.Cull.Morph.Merges) > 0 {
				mergeFlightCards(a, c, p, a.Cull.Morph.Merges, ease)
			}
			for pos := start; pos < ready; pos++ {
				bounds := layout.Rect(pos)
				if morphing && a.Cull.Morph != nil {
					if it, ok := a.GalleryItemAt(pos); ok {
						if from, has := a.Cull.Morph.FromRects[a.Photos[it.PhotoIdx].ID]; has {
							bounds.X = from.X + (bounds.X-from.X)*ease
							bounds.Y = from.Y + (bounds.Y-from.Y)*ease
						}
					}
				}
				photoCard(a, c, t, p, pos, bounds)
			}
			for pos := max(start, ready); pos < end; pos++ {
				placeholderCard(c.Key(pos), p, layout.Rect(pos), g.CompactSquares)
			}
		})
	})
}

func mergeFlightCards(a *state.Browser, c *ui.Context, p theme.Palette, merges []state.MergeFlight, ease float32) {
	square := a.Gallery.CompactSquares
	fit := ui.Contain
	radius := float32(cardRadius)
	if square {
		fit = ui.Cover
		radius = squareTileRadius
	}
	scale := 1.0 - 0.14*ease
	alpha := float32(1.0)
	if ease > 0.55 {
		alpha = max(0, 1-(ease-0.55)/0.45)
	}
	for _, f := range merges {
		x := f.From.X + (f.To.X-f.From.X)*ease
		y := f.From.Y + (f.To.Y-f.From.Y)*ease
		w := f.From.W + (f.To.W-f.From.W)*ease
		h := f.From.H + (f.To.H-f.From.H)*ease
		box := ui.Box(c.Key("merge-flight-"+f.PhotoID)).Absolute().
			Left(x).Top(y).Size(w, h).Radius(radius).Clip().PassThrough().
			Background(p.CardBg).Border(1, p.CardHoverBdr).
			Shadow(0, 8, 22, 0, p.CardHoverShd).
			Opacity(alpha).
			Transform(ui.Scaling(scale, scale).Then(ui.Rotation(f.Angle * ease)))
		box.Children(func() {
			if bmp := a.Thumbnails.Bitmap(f.PhotoID); bmp != nil {
				ui.Image(c, bmp).Fill().Fit(fit)
			} else {
				ui.Box(c).Fill().Background(p.ShimmerBase)
			}
		})
	}
}

func pointer(a *state.Browser, layout state.Layout, ev ui.InputEvent) bool {
	g := &a.Gallery
	originX := g.OriginX
	if originX == 0 {
		originX = state.SidebarWidth + 1
	}
	switch ev.Kind {
	case ui.InputPointerDown:
		if ev.Button != 0 || ev.Pointer == ui.PointerTouch {
			return false
		}
		at := layout.ItemAt(ev.X, ev.Y+g.Scroll.Y, a.GalleryItemCount())
		startedOnSelected := false
		if it, ok := a.GalleryItemAt(at); ok {
			startedOnSelected = a.IsSelected(it.PhotoIdx)
		}
		g.Drag = &state.Marquee{
			Start:             ui.Point{X: ev.X, Y: ev.Y + g.Scroll.Y},
			Pointer:           ui.Point{X: ev.X, Y: ev.Y},
			WinPointer:        ui.Point{X: originX + ev.X, Y: g.OriginY + ev.Y},
			Base:              maps.Clone(a.Selected),
			Mods:              ev.Mods,
			At:                at,
			StartedOnSelected: startedOnSelected,
			DoubleClick:       ev.Clicks >= 2,
			PressTime:         ev.Time,
		}
		return true
	case ui.InputPointerMove, ui.InputPointerUp:
		d := g.Drag
		if d == nil || ev.Button != 0 {
			return false
		}
		d.Pointer = ui.Point{X: ev.X, Y: ev.Y}
		d.WinPointer = ui.Point{X: originX + ev.X, Y: g.OriginY + ev.Y}
		d.Mods = ev.Mods

		if ev.Canceled {
			if d.Moved {
				a.RestoreSelection(d.Base)
			}
			if a.Folders != nil {
				a.Folders.DropTarget = ""
			}
		} else if d.Transferring || (a.SourceCaps().SupportsDragOut && d.StartedOnSelected && a.Task == "" && !a.Picking && ev.X < 0) {
			if !d.Transferring {
				beginPhotoTransfer(a, d, layout, ev.Time)
			}
			updateTransferTarget(a, d, ev.X)
		} else {
			a.SelectMarquee(layout)
		}

		if ev.Kind == ui.InputPointerUp {
			if d.Transferring {
				var target string
				if a.Folders != nil {
					target = a.Folders.DropTarget
					a.Folders.DropTarget = ""
				}
				copyMode := ev.Mods&ui.Alt != 0
				g.Drag = nil
				if !ev.Canceled && target != "" {
					if copyMode {
						a.CopySelectedToFolder(target)
					} else {
						a.MoveSelectedToFolder(target)
					}
				}
				return true
			}
			if !d.Moved && !ev.Canceled {
				at := layout.ItemAt(ev.X, ev.Y+g.Scroll.Y, a.GalleryItemCount())
				if at >= 0 && at == d.At {
					a.SelectPhoto(at, d.Mods)
					if d.DoubleClick || ev.Clicks >= 2 {
						if it, ok := a.GalleryItemAt(at); ok {
							if it.Collapsed && it.Burst != nil && len(it.Burst.PhotoIndices) > 1 {
								a.OpenBurstReview(it.Burst.ID, -1)
							} else {
								a.Preview.Dir = 0
								pos := slices.Index(a.Filtered, it.PhotoIdx)
								if pos < 0 {
									pos = at
								}
								a.OpenPreview(it.PhotoIdx, pos)
							}
						}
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

func updateDragHold(a *state.Browser, c *ui.Context, layout state.Layout) {
	d := a.Gallery.Drag
	if !a.SourceCaps().SupportsDragOut || d == nil || !d.StartedOnSelected || d.Moved || d.Transferring || a.Task != "" || a.Picking {
		return
	}
	if d.PressTime.IsZero() {
		d.PressTime = c.Now()
	}
	elapsed := c.Now().Sub(d.PressTime)
	if elapsed >= dragHoldDelay {
		beginPhotoTransfer(a, d, layout, c.Now())
		updateTransferTarget(a, d, d.Pointer.X)
		c.Invalidate()
		return
	}
	c.After(dragHoldDelay - elapsed)
}

func updateTransferTarget(a *state.Browser, d *state.Marquee, localX float32) {
	if a.Folders == nil {
		return
	}
	// Spring-load Folders tab when dragging selected photos onto the tab or sidebar.
	if a.SidebarTab == state.DatesTab {
		tab := a.Folders.TabRect
		if (tab.W > 0 && d.WinPointer.X >= tab.X && d.WinPointer.X <= tab.X+tab.W &&
			d.WinPointer.Y >= tab.Y && d.WinPointer.Y <= tab.Y+tab.H) || localX < 0 {
			a.SidebarTab = state.FoldersTab
		}
	}
	if a.SidebarTab == state.FoldersTab {
		a.Folders.DropTarget = a.Folders.FolderAt(d.WinPointer.X, d.WinPointer.Y)
	} else {
		a.Folders.DropTarget = ""
	}
}

func beginPhotoTransfer(a *state.Browser, d *state.Marquee, layout state.Layout, now time.Time) {
	a.RestoreSelection(d.Base)
	d.Transferring = true
	d.Moved = true
	d.GatherAt = now

	g := &a.Gallery
	originX := g.OriginX
	if originX == 0 {
		originX = state.SidebarWidth + 1
	}

	// Build up to 5 stacked cards (back-to-front), keeping the grabbed photo on top.
	const maxStack = 5
	topPhotoIdx := -1
	if it, ok := a.GalleryItemAt(d.At); ok {
		topPhotoIdx = it.PhotoIdx
	}
	var others []int
	for _, idx := range a.Filtered {
		if a.IsSelected(idx) && idx != topPhotoIdx {
			others = append(others, idx)
		}
	}
	// Prefer selected cards closest to the grabbed position so they sweep in visibly.
	if d.At >= 0 && len(others) > maxStack-1 {
		slices.SortFunc(others, func(i, j int) int {
			pi, pj := slices.Index(a.Filtered, i), slices.Index(a.Filtered, j)
			di, dj := pi-d.At, pj-d.At
			if di < 0 {
				di = -di
			}
			if dj < 0 {
				dj = -dj
			}
			return di - dj
		})
		others = others[:maxStack-1]
	}

	// Order back-to-front: others first, grabbed card last (on top).
	ordered := make([]int, 0, min(maxStack, len(a.Selected)))
	for i := len(others) - 1; i >= 0; i-- {
		ordered = append(ordered, others[i])
	}
	if topPhotoIdx >= 0 && a.IsSelected(topPhotoIdx) {
		ordered = append(ordered, topPhotoIdx)
	}

	// Resting fan geometry (indexed from top = 0 outward to back = 4).
	fanPresets := [...]struct {
		dx, dy, angle, alpha float32
	}{
		{0, 0, 0, 1.0},
		{10, -2, 7.5, 0.90},
		{-10, 3, -8.5, 0.82},
		{15, 5, 13.0, 0.72},
		{-14, -5, -13.0, 0.64},
	}

	d.Stack = d.Stack[:0]
	total := len(ordered)
	for i, photoIdx := range ordered {
		depth := total - 1 - i // 0 = top card, 1..4 = layers behind
		preset := fanPresets[min(depth, len(fanPresets)-1)]

		var fromDX, fromDY float32
		if pos := slices.Index(a.Filtered, photoIdx); pos >= 0 {
			r := layout.Rect(pos)
			cx := originX + r.X + r.W/2
			cy := g.OriginY + r.Y - g.Scroll.Y + r.H/2
			fromDX = max(float32(-220), min(float32(220), cx-d.WinPointer.X))
			fromDY = max(float32(-220), min(float32(220), cy-d.WinPointer.Y))
		}
		d.Stack = append(d.Stack, state.DragStackCard{
			PhotoID:  a.Photos[photoIdx].ID,
			FromDX:   fromDX,
			FromDY:   fromDY,
			FanDX:    preset.dx,
			FanDY:    preset.dy,
			FanAngle: preset.angle,
			Alpha:    preset.alpha,
		})
	}
}

func scrollMarquee(a *state.Browser, c *ui.Context, layout state.Layout) {
	g, d := &a.Gallery, a.Gallery.Drag
	if d == nil || !d.Moved || d.Transferring || g.Height < 56 {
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
	itemCount := a.GalleryItemCount()
	if itemCount == 0 {
		return
	}
	for _, nav := range []struct {
		key    ui.Key
		offset int
	}{{ui.KeyLeft, -1}, {ui.KeyRight, 1}, {ui.KeyUp, -layout.Cols}, {ui.KeyDown, layout.Cols}} {
		for _, mods := range []ui.Modifiers{0, ui.Shift} {
			view.OnShortcut(mods, nav.key, func() {
				pos := max(0, min(itemCount-1, a.Cursor+nav.offset))
				if a.Cursor < 0 {
					pos = 0
				}
				chooseByKey(a, pos, mods, layout, height)
			})
		}
	}
	view.OnShortcut(0, ui.KeyHome, func() { chooseByKey(a, 0, 0, layout, height) })
	view.OnShortcut(0, ui.KeyEnd, func() { chooseByKey(a, itemCount-1, 0, layout, height) })
	view.OnShortcut(0, ui.KeyEnter, func() {
		if it, ok := a.GalleryItemAt(a.Cursor); ok {
			if it.Collapsed && it.Burst != nil && len(it.Burst.PhotoIndices) > 1 {
				a.OpenBurstReview(it.Burst.ID, -1)
				return
			}
			a.Preview.Dir = 0
			pos := slices.Index(a.Filtered, it.PhotoIdx)
			if pos < 0 {
				pos = a.Cursor
			}
			a.OpenPreview(it.PhotoIdx, pos)
		}
	})
}

func chooseByKey(a *state.Browser, pos int, mods ui.Modifiers, layout state.Layout, height float32) {
	a.SelectPhoto(pos, mods)
	r := layout.Rect(pos)
	a.Gallery.Scroll.Y = min(a.Gallery.Scroll.Y, max(0, r.Y-layout.Top))
	a.Gallery.Scroll.Y = max(a.Gallery.Scroll.Y, r.Y+r.H-(height-state.GalleryBottomInset))
}

func galleryContextMenu(a *state.Browser, c *ui.Context, el ui.Element) {
	el.ContextMenu(func(m *ui.Menu) {
		if !a.SourceCaps().MutableFiles {
			if m.Item("全选").Shortcut(ui.Cmd, ui.KeyA).Disabled(a.GalleryCount() == 0).Chosen() {
				a.SelectAll()
			}
			if m.Item("取消选择").Disabled(len(a.Selected) == 0).Chosen() {
				a.ClearSelection()
			}
			return
		}
		pasteLabel := "粘贴"
		if folder := a.ActiveFolder(); folder != "" {
			pasteLabel = "粘贴到 " + filepath.Base(folder)
		}
		if m.Item(pasteLabel).Shortcut(ui.Cmd, ui.KeyV).Disabled(!a.CanImportToFolder()).Chosen() {
			a.PasteFromClipboard(c)
		}
		if a.CanUndo() {
			if m.Item("撤销").Shortcut(ui.Cmd, ui.KeyZ).Chosen() {
				a.Undo()
			}
		}
		m.Separator()
		if m.Item("全选").Shortcut(ui.Cmd, ui.KeyA).Disabled(len(a.Filtered) == 0).Chosen() {
			a.SelectAll()
		}
		if m.Item("取消选择").Disabled(len(a.Selected) == 0).Chosen() {
			a.ClearSelection()
		}
		if m.Item("重新扫描").Shortcut(ui.Cmd, ui.KeyR).Disabled(a.Root == "" || a.Task != "" || a.Picking).Chosen() {
			a.Scan(a.Root)
		}
	})
}
