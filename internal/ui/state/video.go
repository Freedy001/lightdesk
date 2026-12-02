package state

import (
	"context"
	"errors"
	"math"
	"time"

	"github.com/egoist/mygo"
	"lightdesk/internal/server"
	"lightdesk/internal/server/platform"
)

const (
	videoPreparePoll  = 16 * time.Millisecond
	videoProgressPoll = 200 * time.Millisecond
)

func (a *Browser) openVideoPreview(ctx context.Context, photo server.Photo) {
	if a.Window == nil || a.Update == nil {
		return
	}
	progress := a.reportCloudProgress(ctx)
	lib := a.Lib
	go func() {
		if ctx.Err() != nil {
			return
		}
		var path string
		var item *platform.VideoItem
		var err error
		if photo.AssetID != "" {
			item, err = platform.SystemPhotoVideo(ctx, photo.AssetID, progress)
			if item != nil {
				defer item.Close()
			}
		} else if lib != nil {
			path, err = lib.VideoPath(photo.ID)
		} else {
			err = errors.New("无法访问视频所在的图库")
		}
		if ctx.Err() == nil && err == nil {
			err = platform.LoadVideoPlayback()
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
				onToggle := func() {
					a.Update(func() {
						if ctx.Err() == nil {
							a.ToggleVideoPlayback()
						}
					})
				}
				onEscape := func() {
					if ctx.Err() == nil {
						a.HandlePreviewEscape(time.Now())
						a.Window.Invalidate()
					}
				}
				err = a.Preview.VideoView.Prepare(path, item, a.Window.NativeHandle(), onToggle, onEscape)
			}
			if err != nil {
				a.failPreview(err)
				a.Window.Invalidate()
				return
			}
			a.Preview.VideoPrepared = true
			a.Window.Invalidate()
			deadline := time.Now().Add(40 * time.Second)
			if interval := a.refreshVideoPreview(ctx, deadline); interval > 0 {
				go a.watchVideoPreview(ctx, deadline, interval)
			}
		})
	}()
}

func (a *Browser) watchVideoPreview(ctx context.Context, deadline time.Time, interval time.Duration) {
	timer := time.NewTimer(interval)
	defer timer.Stop()
	for interval > 0 {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		interval = 0
		mygo.RunOnMain(func() { interval = a.refreshVideoPreview(ctx, deadline) })
		if interval > 0 {
			timer.Reset(interval)
		}
	}
}

// refreshVideoPreview checks the active preview on the main thread.
func (a *Browser) refreshVideoPreview(ctx context.Context, deadline time.Time) time.Duration {
	view := a.Preview.VideoView
	if ctx.Err() != nil || view == nil {
		return 0
	}
	ready, err := view.Status()
	if err == nil && (!ready || a.Preview.videoStart != nil) && time.Now().After(deadline) {
		err = errors.New("视频准备超时，请重试")
	}
	if err != nil {
		view.Stop()
		a.Preview.VideoPrepared, a.Preview.VideoReady, a.Preview.VideoPlaying = false, false, false
		a.Preview.videoStart = nil
		a.failPreview(err)
		a.Window.Invalidate()
		return 0
	}
	if !ready {
		return videoPreparePoll
	}
	if !a.Preview.VideoReady {
		a.Preview.VideoReady = true
		queued := false
		a.Preview.videoStart = func() {
			if queued {
				return
			}
			queued = true
			// Update runs after the current frame has been submitted by mygo.
			a.Update(func() {
				if ctx.Err() != nil || !a.Preview.VideoReady {
					return
				}
				a.Preview.videoStart = nil
				view.SetMuted(a.Preview.VideoMuted)
				a.Preview.VideoPlaying = view.Start()
			})
		}
		a.Window.Invalidate()
		return videoProgressPoll
	}
	if a.Preview.videoStart != nil {
		return videoProgressPoll
	}

	playing, cur, dur, muted := view.PlaybackState()
	dirty := playing != a.Preview.VideoPlaying || muted != a.Preview.VideoMuted
	a.Preview.VideoPlaying, a.Preview.VideoMuted = playing, muted
	if dur > 0 && math.Abs(dur-a.Preview.VideoDuration) > 0.05 {
		a.Preview.VideoDuration = dur
		dirty = true
	}
	if math.Abs(cur-a.Preview.VideoTime) > 0.05 {
		a.Preview.VideoTime = cur
		dirty = true
	}
	if dirty {
		a.Window.Invalidate()
	}
	return videoProgressPoll
}

// VideoFrameDrawn is called by the stage when the frame exposing the player is painted.
func (a *Browser) VideoFrameDrawn() {
	if a.Preview.videoStart != nil {
		a.Preview.videoStart()
	}
}

func (a *Browser) VideoControlsEnabled() bool {
	return !a.Preview.Failed && (a.Preview.VideoReady && a.Preview.videoStart == nil ||
		a.Window == nil && a.Preview.VideoView == nil)
}

func (a *Browser) ToggleVideoPlayback() {
	if !a.Preview.Open || a.Preview.Photo < 0 || a.Preview.Photo >= len(a.Photos) ||
		!a.Photos[a.Preview.Photo].IsVideo() || !a.VideoControlsEnabled() {
		return
	}
	if a.Preview.VideoView != nil {
		a.Preview.VideoView.Toggle()
	}
	a.Preview.VideoPlaying = !a.Preview.VideoPlaying
}

func (a *Browser) SeekVideo(seconds float64) {
	if !a.Preview.Open || a.Preview.Photo < 0 || a.Preview.Photo >= len(a.Photos) || !a.Photos[a.Preview.Photo].IsVideo() {
		return
	}
	dur := a.Preview.VideoDuration
	if dur <= 0 {
		dur = a.Photos[a.Preview.Photo].Duration
	}
	if seconds < 0 || math.IsNaN(seconds) || math.IsInf(seconds, 0) {
		seconds = 0
	}
	if dur > 0 && seconds > dur {
		seconds = dur
	}
	a.Preview.VideoTime = seconds
	if a.Preview.VideoView != nil && a.Preview.VideoReady {
		a.Preview.VideoView.Seek(seconds)
	}
}

func (a *Browser) ToggleVideoMute() {
	if !a.Preview.Open || a.Preview.Photo < 0 || a.Preview.Photo >= len(a.Photos) || !a.Photos[a.Preview.Photo].IsVideo() {
		return
	}
	a.Preview.VideoMuted = !a.Preview.VideoMuted
	if a.Preview.VideoView != nil && a.Preview.VideoReady {
		a.Preview.VideoView.SetMuted(a.Preview.VideoMuted)
	}
}

func (a *Browser) CloseVideoView() {
	if a.Preview.VideoView != nil {
		a.Preview.VideoView.Close()
		a.Preview.VideoView = nil
	}
}
