package state

import (
	"context"
	"errors"
	"time"

	"github.com/egoist/mygo"
	"lightdesk/internal/server"
	"lightdesk/internal/server/platform"
)

func (a *Browser) openVideoPreview(ctx context.Context, photo server.Photo) {
	if a.Window == nil || a.Update == nil {
		return
	}
	progress := a.reportCloudProgress(ctx)
	go func() {
		var path string
		var item *platform.VideoItem
		var err error
		if photo.AssetID != "" {
			item, err = platform.SystemPhotoVideo(ctx, photo.AssetID, progress)
			if item != nil {
				defer item.Close()
			}
		} else {
			path, err = a.Lib.VideoPath(photo.ID)
		}
		if ctx.Err() != nil {
			return
		}
		mygo.RunOnMain(func() {
			if ctx.Err() != nil {
				return
			}
			if err == nil && a.Preview.VideoView == nil {
				a.Preview.VideoView, err = platform.NewVideoView()
			}
			if err == nil {
				err = a.Preview.VideoView.Play(path, item, a.Window.NativeHandle(), func() {
					a.Update(func() {
						if ctx.Err() == nil {
							a.ClosePreview()
						}
					})
				})
			}
			if err != nil {
				a.failPreview(err)
				a.Window.Invalidate()
				return
			}
			go a.watchVideoPreview(ctx)
		})
	}()
}

func (a *Browser) watchVideoPreview(ctx context.Context) {
	ticker := time.NewTicker(300 * time.Millisecond)
	defer ticker.Stop()
	deadline := time.Now().Add(40 * time.Second)
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			failed := false
			mygo.RunOnMain(func() {
				if ctx.Err() != nil {
					return
				}
				ready, err := a.Preview.VideoView.Status()
				if err == nil && !ready && time.Now().After(deadline) {
					err = errors.New("视频准备超时，请重试")
				}
				if err != nil {
					a.Preview.VideoView.Stop()
					a.Preview.VideoReady = false
					a.failPreview(err)
					a.Window.Invalidate()
					failed = true
					return
				}
				if ready != a.Preview.VideoReady {
					a.Preview.VideoReady = ready
					a.Window.Invalidate()
				}
			})
			if failed {
				return
			}
		}
	}
}

func (a *Browser) ToggleVideoPlayback() {
	if a.Preview.VideoView != nil && a.Preview.VideoReady {
		a.Preview.VideoView.Toggle()
	}
}

func (a *Browser) CloseVideoView() {
	if a.Preview.VideoView != nil {
		a.Preview.VideoView.Close()
		a.Preview.VideoView = nil
	}
}
