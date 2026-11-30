package state

import "github.com/egoist/mygo/ui"

const (
	SidebarWidth       = 236
	galleryTopBase     = 140
	galleryTopWithWarn = 180
	GalleryBottomInset = 72
	GalleryGap         = 14
	GallerySidePad     = 20
)

// Layout describes the computed virtualized photo grid geometry.
type Layout struct {
	Cols    int
	W, H    float32
	Top     float32
	Content float32
}

func (a *Browser) GalleryTopInset() float32 {
	top := float32(galleryTopBase)
	if len(a.Warnings) > 0 {
		top = galleryTopWithWarn
	}
	if a.Search.Mode == ContentSearch && a.Root != "" {
		top += 36
	}
	return top
}

func (a *Browser) GridLayout(width, topInset float32) Layout {
	avail := max(width-GallerySidePad*2, 1)
	cols := max(1, int((float64(avail)+GalleryGap)/(a.TileWidth+GalleryGap)))
	w := (avail - GalleryGap*float32(cols-1)) / float32(cols)
	h := float32(a.TileWidth*0.67 + 56)
	rows := (a.GalleryCount() + cols - 1) / cols
	content := float32(0)
	if rows > 0 {
		content = topInset + float32(rows)*(h+GalleryGap) - GalleryGap + GalleryBottomInset
	}
	return Layout{Cols: cols, W: w, H: h, Top: topInset, Content: content}
}

func (l Layout) Rect(i int) ui.Rect {
	return ui.Rect{
		X: GallerySidePad + float32(i%l.Cols)*(l.W+GalleryGap),
		Y: l.Top + float32(i/l.Cols)*(l.H+GalleryGap),
		W: l.W,
		H: l.H,
	}
}

func (l Layout) ItemAt(x, y float32, count int) int {
	rx, ry := x-GallerySidePad, y-l.Top
	if rx < 0 || ry < 0 {
		return -1
	}
	col, row := int(rx/(l.W+GalleryGap)), int(ry/(l.H+GalleryGap))
	i := row*l.Cols + col
	if col < l.Cols && i < count && l.Rect(i).Contains(x, y) {
		return i
	}
	return -1
}
