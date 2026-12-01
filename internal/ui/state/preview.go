package state

import (
	"context"
	"runtime"
	"time"

	"github.com/egoist/mygo/ui"
	"lightdesk/internal/server"
	"lightdesk/internal/ui/thumbnails"
)

const (
	previewBaseMaxSide  = 2400
	previewLargeMaxSide = 2560
	previewHiResMaxSide = 4800
	previewCacheCap     = 6

	PreviewMinZoom     float32 = 1.0
	PreviewMaxZoom     float32 = 8.0
	PreviewDoubleZoom  float32 = 2.5
	previewStageMargin float32 = 16
)

// ThumbnailTargetSide selects a discrete longest-edge resolution matching the
// rendered card pixel size so mygo skips main-thread CPU halving while keeping
// Retina thumbnails sharp and RAM usage compact.
func ThumbnailTargetSide(cardWidth, displayScale float32) int {
	if displayScale <= 0 {
		displayScale = 2
	}
	need := int(max(cardWidth-14, 64) * displayScale)
	switch {
	case need <= 192:
		return 192
	case need <= 256:
		return 256
	case need <= 384:
		return 384
	default:
		return server.GridThumbnailCacheSide
	}
}

func (a *Browser) thumbnailWorkers() int {
	if a.SystemPhotos.Active {
		return 4
	}
	cpus := runtime.NumCPU()
	if a.Task == "扫描照片" {
		return min(4, max(2, cpus/2))
	}
	return min(8, max(4, cpus))
}

// RequestThumbnails queues background thumbnail loads for the visible filtered photo indices.
func (a *Browser) RequestThumbnails(visible []int) {
	if a.Preview.Open || len(visible) == 0 {
		a.SuspendSystemThumbnails()
		return
	}
	photos := make([]server.Photo, len(visible))
	for i, idx := range visible {
		photos[i] = a.Photos[idx]
	}
	a.Thumbnails.RequestGrid(photos, nil, ThumbnailTargetSide(float32(a.TileWidth), a.Gallery.DisplayScale), a.thumbnailWorkers(), a.Lib, a.Update)
}

// RequestGalleryThumbnails queues visible viewport photos at highest priority
// followed by directional overscan prefetch rows at the current tile resolution.
func (a *Browser) RequestGalleryThumbnails(start, ready int, layout Layout) {
	if a.Preview.Open || start >= ready || len(a.Filtered) == 0 {
		a.SuspendSystemThumbnails()
		return
	}
	visibleCount := ready - start
	visible := make([]server.Photo, visibleCount)
	for i := range visibleCount {
		visible[i] = a.Photos[a.Filtered[start+i]]
	}

	targetSide := ThumbnailTargetSide(layout.W, a.Gallery.DisplayScale)
	if a.SystemPhotos.Active {
		a.Thumbnails.RequestGrid(visible, nil, targetSide, a.thumbnailWorkers(), a.Lib, a.Update)
		return
	}

	cols := max(1, layout.Cols)
	visibleRows := max(1, (visibleCount+cols-1)/cols)
	aheadCount := min(160, max(4, visibleRows*2)*cols)
	behindCount := min(80, max(2, visibleRows)*cols)

	belowStart := ready
	belowEnd := min(len(a.Filtered), ready+aheadCount)
	aboveEnd := start
	aboveStart := max(0, start-behindCount)
	if a.Gallery.ScrollDir < 0 {
		aboveStart = max(0, start-aheadCount)
		belowEnd = min(len(a.Filtered), ready+behindCount)
	}

	prefetch := make([]server.Photo, 0, (belowEnd-belowStart)+(aboveEnd-aboveStart))
	appendBelow := func() {
		for pos := belowStart; pos < belowEnd; pos++ {
			prefetch = append(prefetch, a.Photos[a.Filtered[pos]])
		}
	}
	appendAbove := func() {
		for pos := aboveEnd - 1; pos >= aboveStart; pos-- {
			prefetch = append(prefetch, a.Photos[a.Filtered[pos]])
		}
	}
	if a.Gallery.ScrollDir < 0 {
		appendAbove()
		appendBelow()
	} else {
		appendBelow()
		appendAbove()
	}

	a.Thumbnails.RequestGrid(visible, prefetch, targetSide, a.thumbnailWorkers(), a.Lib, a.Update)
}

func (a *Browser) SuspendSystemThumbnails() {
	if a.SystemPhotos.Active {
		a.Thumbnails.RequestGrid(nil, nil, 0, a.thumbnailWorkers(), a.Lib, a.Update)
	}
}

func (a *Browser) ensurePreviewRuntime() {
	if a.Preview.slot == nil {
		a.Preview.slot = make(chan struct{}, 2)
	}
	if a.Preview.prefetchSlot == nil {
		a.Preview.prefetchSlot = make(chan struct{}, 1)
	}
	if a.Preview.cache == nil {
		a.Preview.cache = make(map[string]previewCacheItem)
	}
	if a.Preview.prefetching == nil {
		a.Preview.prefetching = make(map[string]bool)
	}
	if a.Preview.Zoom < PreviewMinZoom {
		a.Preview.Zoom = PreviewMinZoom
	}
}

func (a *Browser) previewTargetSide() int {
	scale := a.Preview.DisplayScale
	if scale <= 0 {
		scale = 2
	}
	need := int(max(a.Preview.StageW, a.Preview.StageH) * scale)
	if need > 2800 {
		return previewLargeMaxSide
	}
	return previewBaseMaxSide
}

func (a *Browser) previewCacheGet(id string) (previewCacheItem, bool) {
	item, ok := a.Preview.cache[id]
	if !ok {
		return previewCacheItem{}, false
	}
	a.Preview.cacheClock++
	item.used = a.Preview.cacheClock
	a.Preview.cache[id] = item
	return item, true
}

func (a *Browser) previewCachePut(id string, bitmap *ui.Bitmap, maxSide int) {
	if bitmap == nil {
		return
	}
	a.ensurePreviewRuntime()
	a.Preview.cacheClock++
	a.Preview.cache[id] = previewCacheItem{
		bitmap:  bitmap,
		maxSide: maxSide,
		used:    a.Preview.cacheClock,
	}
	for len(a.Preview.cache) > previewCacheCap {
		var oldest string
		for k, v := range a.Preview.cache {
			if k == id {
				continue
			}
			if oldest == "" || v.used < a.Preview.cache[oldest].used {
				oldest = k
			}
		}
		if oldest == "" {
			break
		}
		delete(a.Preview.cache, oldest)
	}
}

// ResetPreviewCache cancels background prefetches and clears cached preview bitmaps.
func (a *Browser) ResetPreviewCache() {
	if a.Preview.prefetchCancel != nil {
		a.Preview.prefetchCancel()
		a.Preview.prefetchCancel = nil
	}
	a.Preview.cache = make(map[string]previewCacheItem)
	a.Preview.prefetching = make(map[string]bool)
}

func (a *Browser) OpenPreview(i, pos int) {
	a.ensurePreviewRuntime()
	a.ClosePreview()
	ctx, cancel := context.WithCancel(a.Ctx)
	a.Preview.cancel = cancel
	a.Preview.Open = true
	a.Preview.Photo, a.Preview.At = i, pos
	a.ResetPreviewView()

	photo := a.Photos[i]
	id := photo.ID
	a.SuspendSystemThumbnails()
	a.Preview.Placeholder = a.Thumbnails.Bitmap(id)
	if photo.IsVideo() {
		a.openVideoPreview(ctx, photo)
		return
	}
	if cached, ok := a.previewCacheGet(id); ok {
		a.Preview.Image = cached.bitmap
		a.Preview.LoadedSide = cached.maxSide
		a.Preview.Placeholder = nil
		a.prefetchAdjacent(pos)
		return
	}

	if a.Lib == nil || a.Update == nil {
		return
	}

	targetSide := a.previewTargetSide()
	go func() {
		select {
		case a.Preview.slot <- struct{}{}:
			defer func() { <-a.Preview.slot }()
		case <-ctx.Done():
			return
		}
		bitmap, err := a.readPhotoBitmap(ctx, photo, targetSide)
		a.Update(func() {
			if ctx.Err() != nil {
				return
			}
			if err != nil {
				a.failPreview(err)
				return
			}
			if bitmap != nil {
				a.previewCachePut(id, bitmap, targetSide)
				a.Preview.Image = bitmap
				a.Preview.LoadedSide = targetSide
				a.Preview.Placeholder = nil
				if a.Preview.Zoom > 1.5 {
					a.ensureHiResPreview()
				}
				a.prefetchAdjacent(a.Preview.At)
			}
		})
	}()
}

func (a *Browser) readPhotoBitmap(ctx context.Context, photo server.Photo, side int) (*ui.Bitmap, error) {
	if photo.AssetID != "" {
		return thumbnails.ReadSystemBitmap(ctx, photo.AssetID, side, a.reportCloudProgress(ctx))
	}
	return thumbnails.ReadBitmap(ctx, a.Lib, photo.ID, side)
}

func (a *Browser) reportCloudProgress(ctx context.Context) func(float64) {
	var last time.Time
	return func(progress float64) {
		now := time.Now()
		if progress < 1 && now.Sub(last) < 100*time.Millisecond {
			return
		}
		last = now
		a.Update(func() {
			if ctx.Err() == nil {
				a.Preview.CloudProgress = max(0, min(1, progress))
			}
		})
	}
}

func (a *Browser) failPreview(err error) {
	a.Preview.Failed, a.Preview.Error = true, err.Error()
	if err == context.DeadlineExceeded {
		a.Preview.Error = "加载超时，请检查网络后重试"
	}
}

func (a *Browser) RetryPreview() {
	if a.Preview.Open && a.Preview.Failed {
		a.OpenPreview(a.Preview.Photo, a.Preview.At)
	}
}

func (a *Browser) prefetchAdjacent(pos int) {
	if a.SystemPhotos.Active || a.Lib == nil || a.Update == nil || !a.Preview.Open {
		return
	}
	if a.Preview.prefetchCancel != nil {
		a.Preview.prefetchCancel()
	}
	clear(a.Preview.prefetching)
	ctx, cancel := context.WithCancel(a.Ctx)
	a.Preview.prefetchCancel = cancel

	var ids []string
	for _, delta := range []int{1, -1} {
		next := pos + delta
		if next < 0 || next >= len(a.Filtered) {
			continue
		}
		photo := a.Photos[a.Filtered[next]]
		if photo.IsVideo() {
			continue
		}
		id := photo.ID
		if _, ok := a.Preview.cache[id]; ok || a.Preview.prefetching[id] {
			continue
		}
		a.Preview.prefetching[id] = true
		ids = append(ids, id)
	}
	if len(ids) == 0 {
		return
	}

	targetSide := a.previewTargetSide()
	go func() {
		for _, id := range ids {
			if ctx.Err() != nil {
				return
			}
			select {
			case a.Preview.prefetchSlot <- struct{}{}:
			case <-ctx.Done():
				return
			}
			bitmap, err := thumbnails.ReadBitmap(ctx, a.Lib, id, targetSide)
			<-a.Preview.prefetchSlot
			a.Update(func() {
				if ctx.Err() != nil {
					return
				}
				delete(a.Preview.prefetching, id)
				if err == nil && bitmap != nil {
					a.previewCachePut(id, bitmap, targetSide)
				}
			})
		}
	}()
}

func (a *Browser) ensureHiResPreview() {
	if !a.Preview.Open || a.Lib == nil || a.Update == nil || a.Preview.HiResLoading {
		return
	}
	if a.Preview.Image == nil || a.Preview.LoadedSide >= previewHiResMaxSide {
		return
	}
	w, h := a.Preview.Image.Size()
	// If the decoded image is already smaller than the base cap, the source itself is smaller.
	if max(w, h) < a.Preview.LoadedSide-8 {
		a.Preview.LoadedSide = previewHiResMaxSide
		return
	}
	if a.Preview.hiresCancel != nil {
		a.Preview.hiresCancel()
	}
	ctx, cancel := context.WithCancel(a.Ctx)
	a.Preview.hiresCancel = cancel
	a.Preview.HiResLoading = true

	photo := a.Photos[a.Preview.Photo]
	go func() {
		select {
		case a.Preview.slot <- struct{}{}:
			defer func() { <-a.Preview.slot }()
		case <-ctx.Done():
			return
		}
		bitmap, err := a.readPhotoBitmap(ctx, photo, previewHiResMaxSide)
		a.Update(func() {
			if ctx.Err() != nil {
				return
			}
			a.Preview.HiResLoading = false
			if err == nil && bitmap != nil && a.Preview.Open && a.Photos[a.Preview.Photo].ID == photo.ID {
				a.Preview.Image = bitmap
				a.Preview.LoadedSide = previewHiResMaxSide
			}
		})
	}()
}

func (a *Browser) StepPreview(delta int) {
	pos := a.Preview.At + delta
	if a.Preview.At >= 0 && pos >= 0 && pos < len(a.Filtered) {
		a.Preview.Dir = delta
		a.OpenPreview(a.Filtered[pos], pos)
	}
}

func (a *Browser) ClosePreview() {
	if a.Preview.cancel != nil {
		a.Preview.cancel()
		a.Preview.cancel = nil
	}
	if a.Preview.hiresCancel != nil {
		a.Preview.hiresCancel()
		a.Preview.hiresCancel = nil
	}
	if a.Preview.prefetchCancel != nil {
		a.Preview.prefetchCancel()
		a.Preview.prefetchCancel = nil
	}
	if a.Preview.VideoView != nil {
		a.Preview.VideoView.Stop()
	}
	clear(a.Preview.prefetching)
	a.Preview.Open = false
	a.Preview.Failed, a.Preview.Error = false, ""
	a.Preview.CloudProgress, a.Preview.VideoReady = -1, false
	a.Preview.Image = nil
	a.Preview.Placeholder = nil
	a.Preview.LoadedSide = 0
	a.Preview.HiResLoading = false
	a.ResetPreviewView()
}

// PreviewBitmap returns the full preview bitmap if ready, or the cached grid
// thumbnail placeholder while full decoding is in flight.
func (a *Browser) PreviewBitmap() *ui.Bitmap {
	if a.Preview.Image != nil {
		return a.Preview.Image
	}
	return a.Preview.Placeholder
}

// ResetPreviewView resets zoom and pan back to fit-to-window.
func (a *Browser) ResetPreviewView() {
	a.Preview.Zoom = PreviewMinZoom
	a.Preview.PanX = 0
	a.Preview.PanY = 0
	a.Preview.Panning = false
}

func (a *Browser) previewSafeInsets() (top, bottom float32) {
	top, bottom = a.Preview.TopInset, a.Preview.BottomInset
	if top <= 0 {
		top = previewStageMargin
	}
	if bottom <= 0 {
		bottom = previewStageMargin
	}
	return top, bottom
}

// PreviewImageRect computes the stage-local destination rectangle for bmp at
// the current zoom and pan inside a stage of size (stageW, stageH).
func (a *Browser) PreviewImageRect(stageW, stageH float32, bmp *ui.Bitmap) ui.Rect {
	if bmp == nil || stageW <= 0 || stageH <= 0 {
		return ui.Rect{}
	}
	bw, bh := bmp.Size()
	if bw <= 0 || bh <= 0 {
		return ui.Rect{}
	}
	top, bottom := a.previewSafeInsets()
	availW := max(float32(1), stageW-2*previewStageMargin)
	availH := max(float32(1), stageH-top-bottom)
	fit := min(availW/float32(bw), availH/float32(bh))
	zoom := max(PreviewMinZoom, a.Preview.Zoom)
	drawW := float32(bw) * fit * zoom
	drawH := float32(bh) * fit * zoom
	centerX := stageW / 2
	centerY := top + availH/2
	return ui.Rect{
		X: centerX - drawW/2 + a.Preview.PanX,
		Y: centerY - drawH/2 + a.Preview.PanY,
		W: drawW,
		H: drawH,
	}
}

// ClampPreviewPan restricts pan offsets so the zoomed image never leaves empty
// dead space while allowing top/bottom edges to clear the floating glass bars.
func (a *Browser) ClampPreviewPan(stageW, stageH float32) {
	if a.Preview.Zoom <= PreviewMinZoom+0.001 {
		a.Preview.Zoom = PreviewMinZoom
		a.Preview.PanX, a.Preview.PanY = 0, 0
		return
	}
	bmp := a.PreviewBitmap()
	if bmp == nil || stageW <= 0 || stageH <= 0 {
		return
	}
	top, bottom := a.previewSafeInsets()
	availH := max(float32(1), stageH-top-bottom)
	r := a.PreviewImageRect(stageW, stageH, bmp)
	maxX := max(float32(0), (r.W-stageW)/2)
	maxY := max(float32(0), (r.H-availH)/2)
	a.Preview.PanX = max(-maxX, min(maxX, a.Preview.PanX))
	a.Preview.PanY = max(-maxY, min(maxY, a.Preview.PanY))
}

// ZoomPreviewAt scales the preview by factor around stage-local point (px, py).
func (a *Browser) ZoomPreviewAt(factor, px, py, stageW, stageH float32) {
	if factor <= 0 || a.PreviewBitmap() == nil {
		return
	}
	oldZoom := max(PreviewMinZoom, a.Preview.Zoom)
	newZoom := max(PreviewMinZoom, min(PreviewMaxZoom, oldZoom*factor))
	if factor < 1 && newZoom < 1.02 {
		newZoom = PreviewMinZoom
	}
	if newZoom == PreviewMinZoom {
		a.ResetPreviewView()
		return
	}
	top, bottom := a.previewSafeInsets()
	availH := max(float32(1), stageH-top-bottom)
	centerX := stageW / 2
	centerY := top + availH/2
	ratio := newZoom / oldZoom
	cx := px - centerX
	cy := py - centerY
	a.Preview.PanX = cx - (cx-a.Preview.PanX)*ratio
	a.Preview.PanY = cy - (cy-a.Preview.PanY)*ratio
	a.Preview.Zoom = newZoom
	a.ClampPreviewPan(stageW, stageH)
	if newZoom > 1.5 {
		a.ensureHiResPreview()
	}
}

// TogglePreviewZoom toggles between fit-to-window (1x) and zoomed-in (2.5x)
// anchored at stage-local point (px, py).
func (a *Browser) TogglePreviewZoom(px, py, stageW, stageH float32) {
	if a.PreviewBitmap() == nil {
		return
	}
	if a.Preview.Zoom > PreviewMinZoom+0.05 {
		a.ResetPreviewView()
		return
	}
	a.ZoomPreviewAt(PreviewDoubleZoom, px, py, stageW, stageH)
}

// StepPreviewZoom zooms in or out around the center of the safe photo area.
func (a *Browser) StepPreviewZoom(factor float32) {
	w, h := a.Preview.StageW, a.Preview.StageH
	top, bottom := a.previewSafeInsets()
	centerY := top + max(float32(1), h-top-bottom)/2
	a.ZoomPreviewAt(factor, w/2, centerY, w, h)
}

// StartPreviewPan begins a drag pan when zoomed in.
func (a *Browser) StartPreviewPan(x, y float32) bool {
	if a.Preview.Zoom <= PreviewMinZoom+0.001 || a.PreviewBitmap() == nil {
		return false
	}
	a.Preview.Panning = true
	a.Preview.panStartX, a.Preview.panStartY = x, y
	a.Preview.panOrigX, a.Preview.panOrigY = a.Preview.PanX, a.Preview.PanY
	return true
}

// MovePreviewPan updates pan offset during an active pointer drag.
func (a *Browser) MovePreviewPan(x, y, stageW, stageH float32) {
	if !a.Preview.Panning {
		return
	}
	a.Preview.PanX = a.Preview.panOrigX + (x - a.Preview.panStartX)
	a.Preview.PanY = a.Preview.panOrigY + (y - a.Preview.panStartY)
	a.ClampPreviewPan(stageW, stageH)
}

// EndPreviewPan finishes or cancels an active pointer drag.
func (a *Browser) EndPreviewPan(canceled bool) {
	if !a.Preview.Panning {
		return
	}
	if canceled {
		a.Preview.PanX, a.Preview.PanY = a.Preview.panOrigX, a.Preview.panOrigY
	}
	a.Preview.Panning = false
}
