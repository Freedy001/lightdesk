package ui

import (
	"maps"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
)

const (
	galleryGap     = 14
	gallerySidePad = 20
)

type galleryState struct {
	scroll, dates ui.ScrollState
	width, height float32
	drag          *marquee
}

type galleryLayout struct {
	cols    int
	w, h    float32
	top     float32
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

func (a *browser) gridLayout(width, topInset float32) galleryLayout {
	avail := max(width-gallerySidePad*2, 1)
	cols := max(1, int((float64(avail)+galleryGap)/(a.tileWidth+galleryGap)))
	w := (avail - galleryGap*float32(cols-1)) / float32(cols)
	h := float32(a.tileWidth*0.67 + 56)
	rows := (a.galleryCount() + cols - 1) / cols
	content := float32(0)
	if rows > 0 {
		content = topInset + float32(rows)*(h+galleryGap) - galleryGap + galleryBottomInset
	}
	return galleryLayout{cols: cols, w: w, h: h, top: topInset, content: content}
}

func (l galleryLayout) rect(i int) ui.Rect {
	return ui.Rect{
		X: gallerySidePad + float32(i%l.cols)*(l.w+galleryGap),
		Y: l.top + float32(i/l.cols)*(l.h+galleryGap),
		W: l.w,
		H: l.h,
	}
}

func (l galleryLayout) itemAt(x, y float32, count int) int {
	rx, ry := x-gallerySidePad, y-l.top
	if rx < 0 || ry < 0 {
		return -1
	}
	col, row := int(rx/(l.w+galleryGap)), int(ry/(l.h+galleryGap))
	i := row*l.cols + col
	if col < l.cols && i < count && l.rect(i).Contains(x, y) {
		return i
	}
	return -1
}

func (a *browser) galleryView(c *ui.Context, t *ui.Theme, p palette, topInset float32) {
	g := &a.gallery
	w, h := g.width, g.height
	if w == 0 {
		winW, winH := c.Size()
		w, h = max(winW-sidebarWidth-1, 1), winH
	}
	layout := a.gridLayout(w, topInset)
	a.scrollMarquee(c, layout)
	y := min(g.scroll.Y, max(0, layout.content-h))
	count := a.galleryCount()
	stride := layout.h + galleryGap
	start := min(count, max(0, int((y-topInset)/stride))*layout.cols)
	end := min(count, max(0, int((y+h-topInset)/stride)+1)*layout.cols)
	ready := min(len(a.filtered), end)

	view := ui.Scroll(c.Key("gallery")).Absolute().Fill().
		ScrollbarInsets(topInset, 2, galleryBottomInset, 0).
		TrackScroll(&g.scroll).Focusable().FocusRingOffset(-2).
		Role(ui.RoleList).Label("照片网格").Multiselectable(true)
	view.HandleInput(func(ev ui.InputEvent) bool { return a.galleryPointer(layout, ev) })
	view.DrawOver(func(painter *ui.Painter, r ui.Rect) {
		if g.width != r.W || g.height != r.H || g.scroll.Y != y {
			g.width, g.height = r.W, r.H
			c.Invalidate()
		}
		if d := g.drag; d != nil && d.moved {
			b := d.box(g.scroll.Y)
			x0, y0 := max(b.X, 0), max(b.Y-g.scroll.Y, 0)
			bw, bh := min(b.X+b.W, r.W)-x0, min(b.Y+b.H-g.scroll.Y, r.H)-y0
			if bw > 0 && bh > 0 {
				rect := ui.Rect{X: r.X + x0, Y: r.Y + y0, W: bw, H: bh}
				painter.Fill(rect, t.Accent.Alpha(0.18), 8)
				painter.Stroke(rect, t.Accent.Alpha(0.85), 8, 1.5)
			}
		}
	})
	a.galleryKeys(view, layout, h)
	view.Children(func() {
		ui.Box(c).FillWidth().Height(layout.content).Shrink(0).Children(func() {
			for pos := start; pos < ready; pos++ {
				a.photoCard(c, t, p, pos, layout.rect(pos), view.Focused())
			}
			for pos := max(start, ready); pos < end; pos++ {
				placeholderCard(c.Key(pos), p, layout.rect(pos))
			}
		})
	})
	if start < ready {
		a.requestThumbnails(a.filtered[start:ready])
	}
}

func absFloat32(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}

func shimmerGradient(base, hi ui.Color, phase float32) ui.LinearGradient {
	center := -0.35 + phase*1.70
	left := max(float32(0), min(float32(1), center-0.28))
	mid := max(float32(0), min(float32(1), center))
	right := max(float32(0), min(float32(1), center+0.28))
	return ui.LinearGradient{
		Angle: 115,
		Oklab: true,
		Stops: []ui.GradientStop{
			{Color: base, At: 0},
			{Color: base, At: left},
			{Color: hi, At: mid},
			{Color: base, At: right},
			{Color: base, At: 1},
		},
	}
}

func placeholderCard(c *ui.Context, p palette, bounds ui.Rect) {
	card := ui.Column(c).Absolute().Left(bounds.X).Top(bounds.Y).Size(bounds.W, bounds.H).
		Padding(7).Gap(7).Radius(14).Background(p.cardBg).Border(1, p.cardBorder).
		Shadow(0, 2, 10, 0, p.cardShadow).
		AccessHidden(true)
	phase := card.Loop("shimmer", 1350*time.Millisecond, ui.Linear)
	grad := shimmerGradient(p.shimmerBase, p.shimmerHi, phase)
	card.Children(func() {
		ui.Box(c).FillWidth().Grow(1).Radius(9).LinearGradient(grad)
		ui.Box(c).WidthPercent(56).Height(10).Radius(5).LinearGradient(grad)
		ui.Box(c).WidthPercent(38).Height(8).Radius(4).Background(p.shimmerBase)
	})
}

func (a *browser) photoCard(c *ui.Context, t *ui.Theme, p palette, pos int, bounds ui.Rect, focused bool) {
	i := a.filtered[pos]
	photo := a.photos[i]
	selected := a.isSelected(i)

	card := ui.Column(c.Key(photo.ID)).Absolute().Left(bounds.X).Top(bounds.Y).
		Size(bounds.W, bounds.H).Padding(7).Gap(6).Radius(14).Clip().
		Cursor(ui.CursorPointer).
		Role(ui.RoleListItem).Label(photo.Name).PositionInSet(pos+1, len(a.filtered)).
		AccessSelected(selected).Tooltip(photo.Path + "\n" + photo.DateSource).
		OnClick(func() { a.selectPhoto(pos, 0) })

	hovered := card.Hovered() && a.gallery.drag == nil
	bg, border := p.cardBg, p.cardBorder
	borderW := float32(1)
	if selected {
		bg, border = p.cardSelected, t.Accent
		borderW = 1.5
		card.Shadow(0, 6, 20, 0, t.Accent.Alpha(0.24))
	} else if focused && pos == a.cursor {
		bg, border = p.cardHoverBg, t.Accent.Alpha(0.85)
		borderW = 1.5
		card.Shadow(0, 6, 18, 0, p.cardHoverShd)
	} else if hovered {
		bg, border = p.cardHoverBg, p.cardHoverBdr
		card.Shadow(0, 10, 24, 0, p.cardHoverShd)
	} else {
		card.Shadow(0, 2, 10, 0, p.cardShadow)
	}
	card.Background(bg).Border(borderW, border).
		InsetShadow(0, 1, 0, 0, p.cardInsetHi).
		Transition(colorEase)

	// Silky GPU-only spring lift on hover (suppressed while dragging marquee)
	pose := ui.Pose{}
	if hovered {
		pose = ui.Pose{Y: -3, Scale: 1.012}
	}
	card.AnimatePose(pose, ui.Snappy)

	card.Children(func() {
		// Photo thumbnail frame
		item, ready := a.thumbnails.items[photo.ID]
		thumbBox := ui.Box(c).FillWidth().Grow(1).MinHeight(0).Center().Clip().Radius(9)
		switch {
		case item.bitmap != nil:
			thumbBox.Background(p.thumbBg)
		case ready:
			thumbBox.Background(p.shimmerBase)
		default:
			phase := thumbBox.Loop("thumb-shimmer", 1350*time.Millisecond, ui.Linear)
			thumbBox.LinearGradient(shimmerGradient(p.shimmerBase, p.shimmerHi, phase))
		}
		thumbBox.Children(func() {
			if item.bitmap != nil {
				img := ui.Image(c, item.bitmap).Fill().Fit(ui.Contain)
				shown := ui.Local(img, "thumb-shown", func() bool { return false })
				imgPose := ui.Pose{}
				if !*shown {
					imgPose, *shown = ui.Pose{Scale: 0.97, Fade: 0.65}, true
					c.Invalidate()
				}
				img.AnimatePose(imgPose, ui.Smooth)
			} else if ready {
				ui.Text(c, "无可用预览").FontSize(11.5).TextColor(t.TextMuted)
			} else {
				// Subtle theme-matched loading emblem breathing over the light/dark shimmer wave
				pulse := thumbBox.Loop("thumb-pulse", 1350*time.Millisecond, ui.EaseInOut)
				alpha := float32(0.22 + 0.24*(1-absFloat32(1-2*pulse)))
				emblemCol := ui.RGBA(100, 116, 139, alpha)
				if p.dark {
					emblemCol = ui.RGBA(203, 213, 225, alpha*0.85)
				}
				ui.Icon(c, iconMountain).FontSize(22).TextColor(emblemCol)
			}

			// Translucent glass selection checkbox pill (top-right so top-left marquee press stays unobstructed)
			checked := selected
			cbBg := ui.RGBA(24, 24, 26, 0.58)
			if !p.dark {
				cbBg = ui.RGBA(255, 255, 255, 0.84)
			}
			if selected {
				cbBg = t.Accent.Alpha(0.24)
			}
			ui.Checkbox(c, &checked, "").Absolute().Top(6).Right(6).Padding(3).Radius(7).
				Background(cbBg).Border(1, ui.RGBA(255, 255, 255, 0.25)).
				Label("选择 " + photo.Name).
				// Leave the checkbox's pointer interaction to the native control.
				HandleInput(func(ui.InputEvent) bool { return false }).
				OnChange(func() { a.setSelected(i, checked) })
		})

		// Card metadata footer
		ui.Column(c).FillWidth().Gap(2).Padding(0, 2).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
				ui.Text(c, photo.Name).Grow(1).MinWidth(0).FontSize(12.5).FontWeight(600).SingleLine()
				kindBg, kindFg := p.pillBg, p.pillText
				switch photo.Kind {
				case "RAW":
					kindBg, kindFg = p.rawBg, p.rawText
				case "JPEG":
					kindBg, kindFg = p.jpegBg, p.jpegText
				}
				ui.Box(c).Padding(1.5, 5.5).Radius(5).Background(kindBg).Children(func() {
					ui.Text(c, photo.Kind).FontSize(9.5).Bold().TextColor(kindFg)
				})
			})
			taken := photo.Taken[:min(16, len(photo.Taken))]
			if photo.DateSource == "文件修改时间" {
				taken += " *"
			}
			ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
				ui.Text(c, taken).Grow(1).MinWidth(0).SingleLine().FontSize(10.5).TextColor(t.TextMuted)
				ui.Text(c, formatBytes(photo.Size)).FontSize(10.5).TextColor(t.TextMuted)
			})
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
						a.previewDir = 0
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
	stride := layout.h + galleryGap
	first := max(0, int((b.Y-layout.top)/stride)) * layout.cols
	last := min(len(a.filtered), max(0, int((b.Y+b.H-layout.top)/stride)+1)*layout.cols)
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
	case d.pointer.Y < layout.top+24:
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
			a.previewDir = 0
			a.openPreview(a.filtered[a.cursor], a.cursor)
		}
	})
}

func (a *browser) chooseByKey(pos int, mods ui.Modifiers, layout galleryLayout, height float32) {
	a.selectPhoto(pos, mods)
	r := layout.rect(pos)
	a.gallery.scroll.Y = min(a.gallery.scroll.Y, max(0, r.Y-layout.top))
	a.gallery.scroll.Y = max(a.gallery.scroll.Y, r.Y+r.H-(height-galleryBottomInset))
}
