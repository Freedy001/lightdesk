package state

import "github.com/egoist/mygo/ui"

const (
	SidebarWidth                   = 218
	TopBarHeight                   = 68
	galleryTopWithWarn             = 110
	GalleryBottomInset             = 56
	GalleryScrollbarRightInset     = 2
	GalleryScrollbarTrackWidth     = 11
	GalleryMetadataVerticalPadding = 2
)

// Layout describes the computed virtualized photo grid geometry.
type Layout struct {
	Cols    int
	W, H    float32
	Top     float32
	Content float32
	gap     float32
	sidePad float32
}

func (a *Browser) GalleryTopInset() float32 {
	top := float32(TopBarHeight)
	if len(a.Warnings) > 0 {
		top = galleryTopWithWarn
	}
	if a.BurstModeActive() {
		top += 42
	}
	return top
}

func (a *Browser) GridLayout(width, topInset float32) Layout {
	gap, sidePad := float32(14), float32(20)
	if a.Gallery.CompactSquares {
		gap, sidePad = 3, 8
	}
	// Keep the rightmost tile clear of the scrollbar's full hit area.
	rightPad := max(sidePad, GalleryScrollbarRightInset+GalleryScrollbarTrackWidth+3)
	avail := max(width-sidePad-rightPad, 1)
	cols := max(1, int((float64(avail)+float64(gap))/(a.TileWidth+float64(gap))))
	w := (avail - gap*float32(cols-1)) / float32(cols)
	h := float32(a.TileWidth*0.67 + 32 + 2*GalleryMetadataVerticalPadding)
	if a.Gallery.CompactSquares {
		h = w
	}
	layout := Layout{Cols: cols, W: w, H: h, Top: topInset, gap: gap, sidePad: sidePad}
	rows := (a.GalleryCount() + cols - 1) / cols
	if rows > 0 {
		layout.Content = topInset + float32(rows-1)*layout.RowStride() + h + GalleryBottomInset
	}
	return layout
}

func (l Layout) RowStride() float32 { return l.H + l.gap }

func (l Layout) Rect(i int) ui.Rect {
	return ui.Rect{
		X: l.sidePad + float32(i%l.Cols)*(l.W+l.gap),
		Y: l.Top + float32(i/l.Cols)*l.RowStride(),
		W: l.W,
		H: l.H,
	}
}

func (l Layout) ItemAt(x, y float32, count int) int {
	rx, ry := x-l.sidePad, y-l.Top
	if rx < 0 || ry < 0 {
		return -1
	}
	col, row := int(rx/(l.W+l.gap)), int(ry/l.RowStride())
	i := row*l.Cols + col
	if col < l.Cols && i < count && l.Rect(i).Contains(x, y) {
		return i
	}
	return -1
}
