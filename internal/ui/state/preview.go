package state

import (
	"context"

	"lightdesk/internal/server"
	"lightdesk/internal/ui/thumbnails"
)

// RequestThumbnails queues background thumbnail loads for the visible filtered photo indices.
func (a *Browser) RequestThumbnails(visible []int) {
	if a.Preview.Open {
		return
	}
	workers := 2
	if a.Task == "扫描照片" {
		workers = 1
	}
	photos := make([]server.Photo, len(visible))
	for i, idx := range visible {
		photos[i] = a.Photos[idx]
	}
	a.Thumbnails.Request(photos, workers, a.Lib, a.Update)
}

func (a *Browser) OpenPreview(i, pos int) {
	a.ClosePreview()
	ctx, cancel := context.WithCancel(a.Ctx)
	a.Preview.cancel = cancel
	a.Preview.Open = true
	a.Preview.Photo, a.Preview.At = i, pos
	id := a.Photos[i].ID
	go func() {
		select {
		case a.Preview.slot <- struct{}{}:
			defer func() { <-a.Preview.slot }()
		case <-ctx.Done():
			return
		}
		bitmap, err := thumbnails.ReadBitmap(ctx, a.Lib, id, 3200)
		a.Update(func() {
			if ctx.Err() == nil {
				a.Preview.Image, a.Preview.Failed = bitmap, err != nil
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
	a.Preview.Open, a.Preview.Failed, a.Preview.Image = false, false, nil
}
