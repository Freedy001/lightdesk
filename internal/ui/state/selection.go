package state

import (
	"github.com/egoist/mygo/ui"
	"maps"
	"slices"
)

func (a *Browser) SelectDate(date string, mods ui.Modifiers) {
	multi := mods&(ui.Cmd|ui.Ctrl) != 0
	switch {
	case date == "":
		a.SelectedDates, a.dateAnchor = nil, ""
	case mods&ui.Shift != 0 && a.dateAnchor != "":
		if !multi || a.SelectedDates == nil {
			a.SelectedDates = make(map[string]bool)
		}
		start, end := min(date, a.dateAnchor), max(date, a.dateAnchor)
		for _, group := range a.Dates {
			if group.Date >= start && group.Date <= end {
				a.SelectedDates[group.Date] = true
			}
		}
	case multi:
		if a.SelectedDates[date] {
			delete(a.SelectedDates, date)
		} else {
			if a.SelectedDates == nil {
				a.SelectedDates = make(map[string]bool)
			}
			a.SelectedDates[date] = true
		}
		a.dateAnchor = date
	default:
		a.SelectedDates, a.dateAnchor = map[string]bool{date: true}, date
	}
	a.ApplyFilters()
}

func (a *Browser) ClearSelection() {
	clear(a.Selected)
	a.SelectedBytes = 0
}

// CancelGalleryDrag restores the selection before the drag began.
func (a *Browser) CancelGalleryDrag() {
	if drag := a.Gallery.Drag; drag != nil {
		if drag.Moved {
			a.RestoreSelection(drag.Base)
		}
		a.Gallery.Drag = nil
		if a.Folders != nil {
			a.Folders.DropTarget = ""
		}
	}
}

func (a *Browser) IsSelected(i int) bool { return a.Selected[i] != 0 }

func (a *Browser) SetSelected(i int, on bool) {
	if a.IsSelected(i) == on {
		return
	}
	if on {
		a.selectionSeq++
		a.Selected[i] = a.selectionSeq
		a.SelectedBytes += a.Photos[i].Size
	} else {
		delete(a.Selected, i)
		a.SelectedBytes -= a.Photos[i].Size
	}
}

func (a *Browser) SelectAll() {
	for _, i := range a.Filtered {
		a.SetSelected(i, true)
	}
}

func (a *Browser) SelectPhoto(i int, mods ui.Modifiers) {
	item, ok := a.GalleryItemAt(i)
	if !ok {
		return
	}
	multi := mods&(ui.Cmd|ui.Ctrl) != 0
	switch {
	case mods&ui.Shift != 0 && a.Anchor >= 0:
		if !multi {
			a.ClearSelection()
		}
		for j := min(a.Anchor, i); j <= max(a.Anchor, i); j++ {
			if it, valid := a.GalleryItemAt(j); valid {
				a.SetSelected(it.PhotoIdx, true)
			}
		}
	case multi:
		a.SetSelected(item.PhotoIdx, !a.IsSelected(item.PhotoIdx))
		a.Anchor = i
	default:
		a.ClearSelection()
		a.SetSelected(item.PhotoIdx, true)
		a.Anchor = i
	}
	a.Cursor = i
}

func (a *Browser) OpenSelection() {
	if a.BurstModeActive() && a.Cursor >= 0 {
		if item, ok := a.GalleryItemAt(a.Cursor); ok && item.Collapsed && item.Burst != nil && len(item.Burst.PhotoIndices) > 1 {
			a.OpenBurstReview(item.Burst.ID, -1)
			return
		}
	}
	var first uint64
	var photo int
	for i, seq := range a.Selected {
		if first == 0 || seq < first {
			first, photo = seq, i
		}
	}
	if first != 0 {
		a.OpenPreview(photo, slices.Index(a.Filtered, photo))
	}
}

func (a *Browser) RestoreSelection(base map[int]uint64) {
	a.ClearSelection()
	for i, seq := range base {
		a.Selected[i] = seq
		a.SelectedBytes += a.Photos[i].Size
	}
}

func (a *Browser) SelectMarquee(layout Layout) {
	g, d := &a.Gallery, a.Gallery.Drag
	b := d.Box(g.Scroll.Y)
	if !d.Moved {
		if b.W+b.H < 5 {
			return
		}
		d.Base, d.Moved = maps.Clone(a.Selected), true
	}
	if d.Mods&(ui.Cmd|ui.Ctrl|ui.Shift) != 0 {
		a.RestoreSelection(d.Base)
	} else {
		a.ClearSelection()
	}
	stride := layout.RowStride()
	count := a.GalleryItemCount()
	first := max(0, int((b.Y-layout.Top)/stride)) * layout.Cols
	last := min(count, max(0, int((b.Y+b.H-layout.Top)/stride)+1)*layout.Cols)
	for pos := first; pos < last; pos++ {
		r := layout.Rect(pos)
		if r.X < b.X+b.W && r.X+r.W > b.X && r.Y < b.Y+b.H && r.Y+r.H > b.Y {
			if it, ok := a.GalleryItemAt(pos); ok {
				a.SetSelected(it.PhotoIdx, true)
			}
		}
	}
}

func (d *Marquee) Box(scrollY float32) ui.Rect {
	x, y := d.Pointer.X, d.Pointer.Y+scrollY
	return ui.Rect{X: min(x, d.Start.X), Y: min(y, d.Start.Y),
		W: max(x, d.Start.X) - min(x, d.Start.X), H: max(y, d.Start.Y) - min(y, d.Start.Y)}
}
