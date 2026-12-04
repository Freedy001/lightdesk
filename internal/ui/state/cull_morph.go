package state

import (
	"time"

	"github.com/egoist/mygo/ui"
)

// MergeFlight animates an absorbed photo flying into its target burst stack during regrouping.
type MergeFlight struct {
	PhotoID string
	From    ui.Rect
	To      ui.Rect
	Angle   float32
}

// BurstMorph tracks an active smooth regroup animation (reflow slide, merge flight, and split fan-out).
type BurstMorph struct {
	StartAt   time.Time
	Duration  time.Duration
	LastEase  float32
	FromRects map[string]ui.Rect
	Merges    []MergeFlight
}

func (a *Browser) snapshotGallerySlots() (rects map[string]ui.Rect, covers map[string]bool) {
	w := a.Gallery.Width
	if w <= 0 {
		w = 960
	}
	h := a.Gallery.Height
	if h <= 0 {
		h = 640
	}
	topInset := a.GalleryTopInset()
	layout := a.GridLayout(w, topInset)
	count := a.GalleryItemCount()
	if count == 0 {
		return nil, nil
	}
	stride := layout.RowStride()
	y := min(a.Gallery.Scroll.Y, max(0, layout.Content-h))
	start := max(0, (max(0, int((y-topInset)/stride))-1)*layout.Cols)
	end := min(count, (max(0, int((y+h-topInset)/stride))+2)*layout.Cols)

	rects = make(map[string]ui.Rect, end-start)
	covers = make(map[string]bool, end-start)
	prevMorph := a.Cull.Morph
	for pos := start; pos < end; pos++ {
		it, ok := a.GalleryItemAt(pos)
		if !ok {
			continue
		}
		r := layout.Rect(pos)
		coverID := a.Photos[it.PhotoIdx].ID
		// Preserve mid-flight visual position when dragging slider continuously.
		if prevMorph != nil && prevMorph.LastEase < 1 {
			if from, has := prevMorph.FromRects[coverID]; has {
				e := prevMorph.LastEase
				r.X = from.X + (r.X-from.X)*e
				r.Y = from.Y + (r.Y-from.Y)*e
			}
		}
		rects[coverID] = r
		covers[coverID] = true
		if it.Collapsed && it.Burst != nil {
			for _, memberIdx := range it.Burst.PhotoIndices {
				id := a.Photos[memberIdx].ID
				if _, exists := rects[id]; !exists {
					rects[id] = r
				}
			}
		}
	}
	return rects, covers
}

func (a *Browser) beginBurstMorph(oldRects map[string]ui.Rect, oldCovers map[string]bool) {
	if len(oldRects) == 0 {
		a.Cull.Morph = nil
		return
	}
	w := a.Gallery.Width
	if w <= 0 {
		w = 960
	}
	h := a.Gallery.Height
	if h <= 0 {
		h = 640
	}
	topInset := a.GalleryTopInset()
	layout := a.GridLayout(w, topInset)
	// Keep scroll anchored inside new content bounds instead of jumping to top.
	maxScroll := max(float32(0), layout.Content-h)
	if a.Gallery.Scroll.Y > maxScroll {
		a.Gallery.Scroll.Y = maxScroll
		a.Gallery.LastScrollY = maxScroll
	}

	count := a.GalleryItemCount()
	stride := layout.RowStride()
	y := min(a.Gallery.Scroll.Y, maxScroll)
	start := max(0, (max(0, int((y-topInset)/stride))-1)*layout.Cols)
	end := min(count, (max(0, int((y+h-topInset)/stride))+2)*layout.Cols)

	fromRects := make(map[string]ui.Rect)
	var merges []MergeFlight
	const maxMerges = 28

	for pos := start; pos < end; pos++ {
		it, ok := a.GalleryItemAt(pos)
		if !ok {
			continue
		}
		newRect := layout.Rect(pos)
		coverID := a.Photos[it.PhotoIdx].ID
		if prev, ok := oldRects[coverID]; ok && rectMoved(prev, newRect) {
			fromRects[coverID] = prev
		}
		if it.Collapsed && it.Burst != nil && len(it.Burst.PhotoIndices) > 1 {
			flightIdx := 0
			for _, memberIdx := range it.Burst.PhotoIndices {
				if len(merges) >= maxMerges {
					break
				}
				id := a.Photos[memberIdx].ID
				if id == coverID || !oldCovers[id] {
					continue
				}
				if prev, ok := oldRects[id]; ok {
					angle := float32(3.8)
					if flightIdx%2 == 1 {
						angle = -4.2
					}
					merges = append(merges, MergeFlight{
						PhotoID: id,
						From:    prev,
						To:      newRect,
						Angle:   angle,
					})
					flightIdx++
				}
			}
		}
	}

	if len(fromRects) == 0 && len(merges) == 0 {
		a.Cull.Morph = nil
		return
	}
	a.Cull.Morph = &BurstMorph{
		Duration:  320 * time.Millisecond,
		FromRects: fromRects,
		Merges:    merges,
	}
}

func rectMoved(a, b ui.Rect) bool {
	dx, dy := a.X-b.X, a.Y-b.Y
	if dx < 0 {
		dx = -dx
	}
	if dy < 0 {
		dy = -dy
	}
	return dx > 1 || dy > 1
}

// BurstMorphProgress returns the current cubic-out progress [0, 1] of an active regroup animation.
func (a *Browser) BurstMorphProgress(now time.Time, reduceMotion bool) (float32, bool) {
	m := a.Cull.Morph
	if m == nil {
		return 1, false
	}
	if reduceMotion {
		a.Cull.Morph = nil
		return 1, false
	}
	if m.StartAt.IsZero() {
		m.StartAt = now
	}
	elapsed := now.Sub(m.StartAt)
	if elapsed >= m.Duration {
		a.Cull.Morph = nil
		return 1, false
	}
	t := max(float32(0), float32(elapsed)/float32(m.Duration))
	inv := 1 - t
	ease := 1 - inv*inv*inv
	m.LastEase = ease
	return ease, true
}
