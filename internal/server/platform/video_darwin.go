package platform

import (
	"errors"
	"sync"

	"github.com/ebitengine/purego/objc"
)

type mediaTime struct {
	Value int64
	Scale int32
	Flags uint32
	Epoch int64
}

var avFoundation = sync.OnceValue(func() uintptr { return mediaFramework("AVFoundation") })
var avKit = sync.OnceValue(func() uintptr { return mediaFramework("AVKit") })

func videoURL(path string) objc.ID {
	return mediaSend(mediaClass("NSURL"), "fileURLWithPath:", mediaString(path))
}

func videoAsset(path string) objc.ID {
	return mediaSend(mediaClass("AVURLAsset"), "URLAssetWithURL:options:", videoURL(path), objc.ID(0))
}

func VideoDuration(path string) float64 {
	defer withMediaPool()()
	if avFoundation() == 0 {
		return 0
	}
	t := objc.Send[mediaTime](videoAsset(path), mediaSEL("duration"))
	// Valid, finite CMTime with a positive timescale.
	if t.Flags&0x1d != 1 || t.Scale <= 0 || t.Value <= 0 {
		return 0
	}
	return float64(t.Value) / float64(t.Scale)
}

func VideoCover(path string, maxSide int) ([]byte, error) {
	defer withMediaPool()()
	io := loadJPEGImageIO()
	if avFoundation() == 0 || io == nil {
		return nil, errMediaUnavailable
	}
	generator := mediaSend(mediaClass("AVAssetImageGenerator"), "assetImageGeneratorWithAsset:", videoAsset(path))
	if generator == 0 {
		return nil, errors.New("无法创建视频封面生成器")
	}
	mediaSend(generator, "setAppliesPreferredTrackTransform:", true)
	mediaSend(generator, "setMaximumSize:", mediaSize{float64(maxSide), float64(maxSide)})
	var failure objc.ID
	image := mediaSend(generator, "copyCGImageAtTime:actualTime:error:", mediaTime{Scale: 1, Flags: 1}, uintptr(0), &failure)
	if image == 0 {
		return nil, mediaError(failure, "无法生成视频封面")
	}
	defer io.release(uintptr(image))
	data := io.encodeJPEG(uintptr(image))
	if len(data) == 0 {
		return nil, errors.New("无法编码视频封面")
	}
	return data, nil
}

// VideoItem owns the PhotoKit result until it is installed in a player.
type VideoItem struct{ item objc.ID }

func (v *VideoItem) Close() {
	if v != nil && v.item != 0 {
		defer withMediaPool()()
		mediaSend(v.item, "release")
		v.item = 0
	}
}

// VideoView lives on the AppKit main thread. The NSView is reused, with a new
// AVPlayer for each preview so leaving a video releases its playback resources.
type VideoView struct {
	view, player, item, keys, failedObserver objc.ID
	failure                                  string
}

func NewVideoView() (*VideoView, error) {
	if avFoundation() == 0 || avKit() == 0 {
		return nil, errMediaUnavailable
	}
	view := mediaSend(mediaClass("AVPlayerView"), "new")
	if view == 0 {
		return nil, errors.New("无法创建 macOS 视频播放器")
	}
	mediaSend(view, "setControlsStyle:", int64(1)) // Inline controls, including scrubber and volume.
	mediaSend(view, "setShowsFullScreenToggleButton:", false)
	mediaSend(view, "setAllowsPictureInPicturePlayback:", false)
	return &VideoView{view: view}, nil
}

func (v *VideoView) NativeView() uintptr { return uintptr(v.view) }

func (v *VideoView) Play(path string, photoItem *VideoItem, window uintptr, escape func()) error {
	v.Stop()
	item := objc.ID(0)
	if photoItem != nil {
		item = photoItem.item
	} else {
		item = mediaSend(mediaClass("AVPlayerItem"), "playerItemWithURL:", videoURL(path))
	}
	if item == 0 {
		return errors.New("无法打开视频")
	}
	player := mediaSend(mediaSend(mediaClass("AVPlayer"), "alloc"), "initWithPlayerItem:", item)
	if player == 0 {
		return errors.New("无法创建视频播放器")
	}
	v.player, v.item = player, item
	v.observeFailure()
	mediaSend(v.view, "setPlayer:", v.player)

	const keyDownMask uint64 = 1 << 10
	keys := objc.NewBlock(func(_ objc.Block, event objc.ID) objc.ID {
		if mediaSend(event, "window") != objc.ID(window) {
			return event
		}
		const commandControlOptionShift = (1 << 17) | (1 << 18) | (1 << 19) | (1 << 20)
		if objc.Send[uint64](event, mediaSEL("modifierFlags"))&commandControlOptionShift != 0 {
			return event
		}
		switch objc.Send[uint16](event, mediaSEL("keyCode")) {
		case 49: // Space
			if !objc.Send[bool](event, mediaSEL("isARepeat")) {
				v.Toggle()
			}
		case 53: // Escape
			escape()
		default:
			return event
		}
		return 0
	})
	v.keys = mediaSend(mediaClass("NSEvent"), "addLocalMonitorForEventsMatchingMask:handler:", keyDownMask, keys)
	keys.Release()
	mediaSend(v.player, "play")
	return nil
}

func (v *VideoView) observeFailure() {
	handle := avFoundation()
	name := mediaObjectSymbol(handle, "AVPlayerItemFailedToPlayToEndTimeNotification")
	key := mediaObjectSymbol(handle, "AVPlayerItemFailedToPlayToEndTimeErrorKey")
	if name == 0 || key == 0 {
		return
	}
	center := mediaSend(mediaClass("NSNotificationCenter"), "defaultCenter")
	queue := mediaSend(mediaClass("NSOperationQueue"), "mainQueue")
	item := v.item
	block := objc.NewBlock(func(_ objc.Block, notification objc.ID) {
		if v.item == item {
			info := mediaSend(notification, "userInfo")
			v.failure = mediaError(mediaSend(info, "objectForKey:", key), "视频播放中断").Error()
		}
	})
	v.failedObserver = mediaSend(center, "addObserverForName:object:queue:usingBlock:", name, item, queue, block)
	block.Release()
}

func (v *VideoView) Status() (bool, error) {
	if v.failure != "" {
		return false, errors.New(v.failure)
	}
	const ready, failed = 1, 2
	itemStatus := objc.Send[int64](v.item, mediaSEL("status"))
	playerStatus := objc.Send[int64](v.player, mediaSEL("status"))
	if itemStatus == failed || playerStatus == failed {
		reason := mediaSend(v.item, "error")
		if reason == 0 {
			reason = mediaSend(v.player, "error")
		}
		return false, mediaError(reason, "文件损坏，或视频编码不受支持")
	}
	return itemStatus == ready && playerStatus == ready, nil
}

func (v *VideoView) Toggle() {
	const paused = 0
	if objc.Send[int64](v.player, mediaSEL("timeControlStatus")) != paused {
		mediaSend(v.player, "pause")
		return
	}
	position := objc.Send[mediaTime](v.player, mediaSEL("currentTime"))
	duration := objc.Send[mediaTime](v.item, mediaSEL("duration"))
	if position.Scale > 0 && duration.Scale > 0 && duration.Flags&0x1d == 1 &&
		float64(position.Value)/float64(position.Scale) >= float64(duration.Value)/float64(duration.Scale)-0.05 {
		mediaSend(v.player, "seekToTime:", mediaTime{Scale: 1, Flags: 1})
	}
	mediaSend(v.player, "play")
}

func (v *VideoView) Stop() {
	if v.keys != 0 {
		mediaSend(mediaClass("NSEvent"), "removeMonitor:", v.keys)
		v.keys = 0
	}
	if v.failedObserver != 0 {
		mediaSend(mediaSend(mediaClass("NSNotificationCenter"), "defaultCenter"), "removeObserver:", v.failedObserver)
		v.failedObserver = 0
	}
	if v.player != 0 {
		mediaSend(v.player, "pause")
		mediaSend(v.view, "setPlayer:", objc.ID(0))
		mediaSend(v.player, "replaceCurrentItemWithPlayerItem:", objc.ID(0))
		mediaSend(v.player, "release")
	}
	v.player, v.item, v.failure = 0, 0, ""
}

func (v *VideoView) Close() {
	v.Stop()
	mediaSend(v.view, "release")
	v.view = 0
}
