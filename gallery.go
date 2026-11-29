package main

import (
	"maps"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
)

const galleryGap = 12

type galleryState struct {
	scroll, dates ui.ScrollState
	width, height float32
	drag          *marquee
}

type galleryLayout struct {
	cols    int
	w, h    float32
	content float32
}

type marquee struct {
	start, pointer ui.Point
	base           map[int]uint64
	mods           ui.Modifiers
	at             int
	moved          bool
	lastScroll     time.Time
}

func (a *browser) galleryCount() int {
	if len(a.selectedDates) == 0 && a.kind == allPhotos && strings.TrimSpace(a.query) == "" {
		return max(a.scanTotal, len(a.filtered))
	}
	return len(a.filtered)
}

func (a *browser) gridLayout(width float32) galleryLayout {
	width = max(width, 1)
	cols := max(1, int((float64(width)+galleryGap)/(a.tileWidth+galleryGap)))
	w := (width - galleryGap*float32(cols-1)) / float32(cols)
	h := float32(a.tileWidth*0.67 + 53)
	rows := (a.galleryCount() + cols - 1) / cols
	return galleryLayout{cols: cols, w: w, h: h, content: float32(rows) * (h + galleryGap)}
}

func (l galleryLayout) rect(i int) ui.Rect {
	return ui.Rect{X: float32(i%l.cols) * (l.w + galleryGap),
		Y: float32(i/l.cols) * (l.h + galleryGap), W: l.w, H: l.h}
}

func (l galleryLayout) itemAt(x, y float32, count int) int {
	if x < 0 || y < 0 {
		return -1
	}
	col, row := int(x/(l.w+galleryGap)), int(y/(l.h+galleryGap))
	i := row*l.cols + col
	if col < l.cols && i < count && l.rect(i).Contains(x, y) {
		return i
	}
	return -1
}

func (a *browser) galleryView(c *ui.Context) {
	g := &a.gallery
	w, h := g.width, g.height
	if w == 0 {
		w, h = c.Size()
	}
	layout := a.gridLayout(w)
	a.scrollMarquee(c, layout)
	y := min(g.scroll.Y, max(0, layout.content-h))
	count := a.galleryCount()
	start := min(count, max(0, int(y/(layout.h+galleryGap)))*layout.cols)
	end := min(count, (int((y+h)/(layout.h+galleryGap))+1)*layout.cols)
	ready := min(len(a.filtered), end)
	t := c.Theme()
	view := ui.Scroll(c.Key("gallery")).FillWidth().Grow(1).MinHeight(0).
		TrackScroll(&g.scroll).Focusable().FocusRingOffset(-2).
		Role(ui.RoleList).Label("照片网格").Multiselectable(true)
	view.HandleInput(func(ev ui.InputEvent) bool { return a.galleryPointer(layout, ev) })
	view.DrawOver(func(p *ui.Painter, r ui.Rect) {
		if g.width != r.W || g.height != r.H || g.scroll.Y != y {
			g.width, g.height = r.W, r.H
			c.Invalidate()
		}
		if d := g.drag; d != nil && d.moved {
			b := d.box(g.scroll.Y)
			x, y := max(b.X, 0), max(b.Y-g.scroll.Y, 0)
			w, h := min(b.X+b.W, r.W)-x, min(b.Y+b.H-g.scroll.Y, r.H)-y
			if w > 0 && h > 0 {
				rect := ui.Rect{X: r.X + x, Y: r.Y + y, W: w, H: h}
				p.Fill(rect, t.Accent.Alpha(0.20), 2)
				p.Stroke(rect, t.Accent, 2, 1)
			}
		}
	})
	a.galleryKeys(view, layout, h)
	view.Children(func() {
		ui.Box(c).FillWidth().Height(layout.content).Shrink(0).Children(func() {
			for pos := start; pos < ready; pos++ {
				a.photoCard(c, pos, layout.rect(pos), view.Focused())
			}
			for pos := max(start, ready); pos < end; pos++ {
				placeholderCard(c.Key(pos), layout.rect(pos))
			}
		})
	})
	if start < ready {
		a.requestThumbnails(a.filtered[start:ready])
	}
}

func placeholderCard(c *ui.Context, bounds ui.Rect) {
	t := c.Theme()
	ui.Column(c).Absolute().Left(bounds.X).Top(bounds.Y).Size(bounds.W, bounds.H).
		Padding(7).Gap(6).Radius(10).Background(t.Surface).Border(1, t.Border).
		AccessHidden(true).Children(func() {
		ui.Box(c).FillWidth().Grow(1).Radius(6).Background(t.Background)
		ui.Box(c).WidthPercent(52).Height(10).Radius(3).Background(t.Border)
		ui.Box(c).WidthPercent(37).Height(8).Radius(3).Background(t.Border)
	})
}

func (a *browser) photoCard(c *ui.Context, pos int, bounds ui.Rect, focused bool) {
	i := a.filtered[pos]
	photo := a.photos[i]
	t := c.Theme()
	background, border := t.Surface, t.Border
	if a.isSelected(i) {
		background, border = t.Accent.Alpha(0.15), t.Accent
	} else if focused && pos == a.cursor {
		border = t.Accent
	}
	card := ui.Column(c.Key(photo.ID)).Absolute().Left(bounds.X).Top(bounds.Y).
		Size(bounds.W, bounds.H).Padding(7).Gap(4).Radius(10).Clip().
		Background(background).Border(1, border).
		Role(ui.RoleListItem).Label(photo.Name).PositionInSet(pos+1, len(a.filtered)).
		AccessSelected(a.isSelected(i)).Tooltip(photo.Path + "\n" + photo.DateSource).
		OnClick(func() { a.selectPhoto(pos, 0) })
	card.Children(func() {
		ui.Box(c).FillWidth().Grow(1).MinHeight(0).Center().Clip().Radius(6).
			Background(ui.Hex("#17191d")).Children(func() {
			item, ready := a.thumbnails.items[photo.ID]
			if item.bitmap != nil {
				ui.Image(c, item.bitmap).Fill().Fit(ui.Contain)
			} else if ready {
				ui.Text(c, "无可用预览").FontSize(12).TextColor(ui.Hex("#b4b9c4"))
			}
			checked := a.isSelected(i)
			ui.Checkbox(c, &checked, "").Absolute().Top(5).Left(5).Padding(3).Radius(5).
				Background(t.Background).Label("选择 " + photo.Name).
				// Leave the checkbox's pointer interaction to the native control.
				HandleInput(func(ui.InputEvent) bool { return false }).
				OnChange(func() { a.setSelected(i, checked) })
		})
		ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, photo.Name).Grow(1).MinWidth(0).FontSize(13).FontWeight(600).SingleLine()
			ui.Text(c, photo.Kind).FontSize(10).Bold().TextColor(t.TextMuted)
		})
		taken := photo.Taken[:min(16, len(photo.Taken))]
		if photo.DateSource == "文件修改时间" {
			taken += " *"
		}
		ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, taken).Grow(1).MinWidth(0).SingleLine().FontSize(11).TextColor(t.TextMuted)
			ui.Text(c, formatBytes(photo.Size)).FontSize(11).TextColor(t.TextMuted)
		})
	})
}

func (a *browser) galleryPointer(layout galleryLayout, ev ui.InputEvent) bool {
	g := &a.gallery
	switch ev.Kind {
	case ui.InputPointerDown:
		if ev.Button != 0 || ev.Pointer == ui.PointerTouch {
			return false
		}
		g.drag = &marquee{
			start:   ui.Point{X: ev.X, Y: ev.Y + g.scroll.Y},
			pointer: ui.Point{X: ev.X, Y: ev.Y},
			mods:    ev.Mods,
			at:      layout.itemAt(ev.X, ev.Y+g.scroll.Y, len(a.filtered)),
		}
		return true
	case ui.InputPointerMove, ui.InputPointerUp:
		d := g.drag
		if d == nil || ev.Button != 0 {
			return false
		}
		d.pointer = ui.Point{X: ev.X, Y: ev.Y}
		if ev.Canceled {
			if d.moved {
				a.restoreSelection(d.base)
			}
		} else {
			a.selectMarquee(layout)
		}
		if ev.Kind == ui.InputPointerUp {
			if !d.moved && !ev.Canceled {
				at := layout.itemAt(ev.X, ev.Y+g.scroll.Y, len(a.filtered))
				if at >= 0 && at == d.at {
					a.selectPhoto(at, d.mods)
					if ev.Clicks == 2 {
						a.openPreview(a.filtered[at], at)
					}
				} else if d.at < 0 && d.mods&(ui.Cmd|ui.Ctrl|ui.Shift) == 0 {
					a.clearSelection()
				}
			}
			g.drag = nil
		}
		return true
	default:
		return false
	}
}

func (d *marquee) box(scrollY float32) ui.Rect {
	x, y := d.pointer.X, d.pointer.Y+scrollY
	return ui.Rect{X: min(x, d.start.X), Y: min(y, d.start.Y),
		W: max(x, d.start.X) - min(x, d.start.X), H: max(y, d.start.Y) - min(y, d.start.Y)}
}

func (a *browser) restoreSelection(base map[int]uint64) {
	a.clearSelection()
	for i, seq := range base {
		a.selected[i] = seq
		a.selectedBytes += a.photos[i].Size
	}
}

func (a *browser) selectMarquee(layout galleryLayout) {
	g, d := &a.gallery, a.gallery.drag
	b := d.box(g.scroll.Y)
	if !d.moved {
		if b.W+b.H < 5 {
			return
		}
		d.base, d.moved = maps.Clone(a.selected), true
	}
	if d.mods&(ui.Cmd|ui.Ctrl|ui.Shift) != 0 {
		a.restoreSelection(d.base)
	} else {
		a.clearSelection()
	}
	first := max(0, int(b.Y/(layout.h+galleryGap))) * layout.cols
	last := min(len(a.filtered), (int((b.Y+b.H)/(layout.h+galleryGap))+1)*layout.cols)
	for pos := first; pos < last; pos++ {
		r := layout.rect(pos)
		if r.X < b.X+b.W && r.X+r.W > b.X && r.Y < b.Y+b.H && r.Y+r.H > b.Y {
			a.setSelected(a.filtered[pos], true)
		}
	}
}

func (a *browser) scrollMarquee(c *ui.Context, layout galleryLayout) {
	g, d := &a.gallery, a.gallery.drag
	if d == nil || !d.moved || g.height < 56 {
		return
	}
	var step float32
	switch {
	case d.pointer.Y < 28:
		step = -14
	case d.pointer.Y > g.height-28:
		step = 14
	default:
		return
	}
	const interval = 20 * time.Millisecond
	if wait := interval - c.Now().Sub(d.lastScroll); wait > 0 {
		c.After(wait)
		return
	}
	y := max(0, min(g.scroll.MaxY, g.scroll.Y+step))
	if y != g.scroll.Y {
		g.scroll.Y, d.lastScroll = y, c.Now()
		a.selectMarquee(layout)
		c.After(interval)
	}
}

func (a *browser) galleryKeys(view ui.Element, layout galleryLayout, height float32) {
	// Scope navigation to the grid so it leaves search fields and other controls alone.
	if len(a.filtered) == 0 {
		return
	}
	for _, nav := range []struct {
		key    ui.Key
		offset int
	}{{ui.KeyLeft, -1}, {ui.KeyRight, 1}, {ui.KeyUp, -layout.cols}, {ui.KeyDown, layout.cols}} {
		for _, mods := range []ui.Modifiers{0, ui.Shift} {
			view.OnShortcut(mods, nav.key, func() {
				pos := max(0, min(len(a.filtered)-1, a.cursor+nav.offset))
				if a.cursor < 0 {
					pos = 0
				}
				a.chooseByKey(pos, mods, layout, height)
			})
		}
	}
	view.OnShortcut(0, ui.KeyHome, func() { a.chooseByKey(0, 0, layout, height) })
	view.OnShortcut(0, ui.KeyEnd, func() { a.chooseByKey(len(a.filtered)-1, 0, layout, height) })
	view.OnShortcut(0, ui.KeyEnter, func() {
		if a.cursor >= 0 {
			a.openPreview(a.filtered[a.cursor], a.cursor)
		}
	})
}

func (a *browser) chooseByKey(pos int, mods ui.Modifiers, layout galleryLayout, height float32) {
	a.selectPhoto(pos, mods)
	r := layout.rect(pos)
	a.gallery.scroll.Y = min(a.gallery.scroll.Y, r.Y)
	a.gallery.scroll.Y = max(a.gallery.scroll.Y, r.Y+r.H-height)
}
