package ui

import (
	"context"
	"io"

	"a7c-browser/internal/server"
	"github.com/egoist/mygo/ui"
)

type thumbnail struct {
	bitmap *ui.Bitmap
	used   uint64
}

type thumbnailCache struct {
	ctx     context.Context
	cancel  context.CancelFunc
	items   map[string]thumbnail
	loading map[string]bool
	frame   uint64
}

func (t *thumbnailCache) reset(parent context.Context) {
	if t.cancel != nil {
		t.cancel()
	}
	t.ctx, t.cancel = context.WithCancel(parent)
	t.items = make(map[string]thumbnail)
	t.loading = make(map[string]bool)
}

func (a *browser) requestThumbnails(visible []int) {
	t := &a.thumbnails
	if t.ctx == nil || a.previewOpen {
		return
	}
	workers := 2
	if a.task == "扫描照片" {
		workers = 1
	}
	t.frame++
	for _, i := range visible {
		id := a.photos[i].ID
		if item, ok := t.items[id]; ok {
			item.used = t.frame
			t.items[id] = item
			continue
		}
		// Only decoded thumbnails around the viewport are requested. Bound the
		// number of full-size files being read and decoded at any time.
		if len(t.loading) >= workers || t.loading[id] {
			continue
		}
		t.loading[id] = true
		ctx := t.ctx
		go func() {
			bitmap, _ := readBitmap(ctx, a.lib, id, 512)
			a.update(func() {
				if ctx.Err() == nil {
					delete(t.loading, id)
					t.items[id] = thumbnail{bitmap: bitmap, used: t.frame}
				}
			})
		}()
	}
	for limit := max(96, len(visible)*2); len(t.items) > limit; {
		var oldest string
		for id, item := range t.items {
			if oldest == "" || item.used < t.items[oldest].used {
				oldest = id
			}
		}
		delete(t.items, oldest)
	}
}

func readBitmap(ctx context.Context, lib *server.Library, id string, maxSide int) (*ui.Bitmap, error) {
	f, err := lib.OpenPreview(ctx, id)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(f)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return ui.DecodeBitmapScaled(data, maxSide)
}

func (a *browser) openPreview(i, pos int) {
	a.closePreview()
	ctx, cancel := context.WithCancel(a.ctx)
	a.previewCancel = cancel
	a.previewOpen = true
	a.previewPhoto, a.previewAt = i, pos
	id := a.photos[i].ID
	go func() {
		select {
		case a.previewSlot <- struct{}{}:
			defer func() { <-a.previewSlot }()
		case <-ctx.Done():
			return
		}
		bitmap, err := readBitmap(ctx, a.lib, id, 3200)
		a.update(func() {
			if ctx.Err() == nil {
				a.previewImage, a.previewFailed = bitmap, err != nil
			}
		})
	}()
}

func (a *browser) stepPreview(delta int) {
	pos := a.previewAt + delta
	if a.previewAt >= 0 && pos >= 0 && pos < len(a.filtered) {
		a.previewDir = delta
		a.openPreview(a.filtered[pos], pos)
	}
}

func (a *browser) closePreview() {
	if a.previewCancel != nil {
		a.previewCancel()
		a.previewCancel = nil
	}
	a.previewOpen, a.previewFailed, a.previewImage = false, false, nil
}
