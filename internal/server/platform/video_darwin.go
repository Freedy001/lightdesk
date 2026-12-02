package platform

import (
	"errors"
	"math"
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
	generation                               uint64
	prerollRequested, ready, started         bool
}

// LoadVideoPlayback loads the frameworks without creating any AppKit objects.
func LoadVideoPlayback() error {
	if avFoundation() == 0 || avKit() == 0 {
		return errMediaUnavailable
	}
	return nil
}

func NewVideoView() (*VideoView, error) {
	if err := LoadVideoPlayback(); err != nil {
		return nil, err
	}
	defer withMediaPool()()
	view := mediaSend(mediaClass("AVPlayerView"), "new")
	if view == 0 {
		return nil, errors.New("无法创建 macOS 视频播放器")
	}
	mediaSend(view, "setControlsStyle:", int64(0)) // Controlled by Lightdesk's unified floating Loupe Dock.
	mediaSend(view, "setShowsFullScreenToggleButton:", false)
	mediaSend(view, "setAllowsPictureInPicturePlayback:", false)
	return &VideoView{view: view}, nil
}

func (v *VideoView) NativeView() uintptr { return uintptr(v.view) }

// Prepare installs a paused player so the view can render its first frame.
func (v *VideoView) Prepare(path string, photoItem *VideoItem, window uintptr, toggle, escape func()) error {
	defer withMediaPool()()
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
	if photoItem == nil {
		mediaSend(player, "setAutomaticallyWaitsToMinimizeStalling:", false)
	}
	v.player, v.item = player, item
	v.observeFailure()
	mediaSend(v.view, "setPlayer:", v.player)

	if window != 0 {
		v.monitorKeys(window, toggle, escape)
	}
	return nil
}

func (v *VideoView) monitorKeys(window uintptr, toggle, escape func()) {
	const keyDownMask uint64 = 1 << 10
	keys := objc.NewBlock(func(block objc.Block, event objc.ID) objc.ID {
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
				if toggle != nil {
					toggle()
				} else {
					v.Toggle()
				}
			}
		case 53: // Escape
			if escape != nil {
				// Closing the preview can remove this monitor inside its callback.
				defer block.Copy().Release()
				escape()
			}
		default:
			return event
		}
		return 0
	})
	v.keys = mediaSend(mediaSend(mediaClass("NSEvent"), "addLocalMonitorForEventsMatchingMask:handler:", keyDownMask, keys), "retain")
	keys.Release()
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
	generation := v.generation
	block := objc.NewBlock(func(_ objc.Block, notification objc.ID) {
		if v.generation == generation {
			info := mediaSend(notification, "userInfo")
			v.failure = mediaError(mediaSend(info, "objectForKey:", key), "视频播放中断").Error()
		}
	})
	v.failedObserver = mediaSend(mediaSend(center, "addObserverForName:object:queue:usingBlock:", name, item, queue, block), "retain")
	block.Release()
}

func (v *VideoView) Status() (bool, error) {
	if v.player == 0 {
		return false, nil
	}
	if v.failure != "" {
		return false, errors.New(v.failure)
	}
	defer withMediaPool()()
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
	if v.ready {
		return true, nil
	}
	if itemStatus != ready || playerStatus != ready || mediaSend(v.view, "window") == 0 ||
		objc.Send[bool](v.view, mediaSEL("isHiddenOrHasHiddenAncestor")) {
		return false, nil
	}
	v.ready = objc.Send[bool](v.view, mediaSEL("isReadyForDisplay")) || v.hasAudioOnly()
	if !v.ready && !v.prerollRequested {
		v.prerollRequested = true
		// Load media at the current time while the player's rate stays zero.
		mediaSend(v.player, "prerollAtRate:completionHandler:", float32(1), objc.ID(0))
	}
	return v.ready, nil
}

// Audio-only files never report readyForDisplay. Require an enabled audio
// track before falling back, since an item can initially have no tracks.
func (v *VideoView) hasAudioOnly() bool {
	size := objc.Send[mediaSize](v.item, mediaSEL("presentationSize"))
	if size.W > 0 && size.H > 0 {
		return false
	}
	tracks := mediaSend(v.item, "tracks")
	count := objc.Send[uint64](tracks, mediaSEL("count"))
	hasAudio := false
	for i := uint64(0); i < count; i++ {
		track := mediaSend(tracks, "objectAtIndex:", i)
		if !objc.Send[bool](track, mediaSEL("isEnabled")) {
			continue
		}
		switch mediaText(mediaSend(mediaSend(track, "assetTrack"), "mediaType")) {
		case "vide", "":
			return false
		case "soun":
			hasAudio = true
		}
	}
	return hasAudio
}

// Start begins playback once Status has reported that the installed item is
// ready and the caller has submitted the frame that reveals the native view.
func (v *VideoView) Start() bool {
	if !v.ready || v.started {
		return false
	}
	if ready, err := v.Status(); err != nil || !ready {
		return false
	}
	v.started = true
	mediaSend(v.player, "play")
	return true
}

func (v *VideoView) Toggle() {
	if !v.started {
		return
	}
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

func (v *VideoView) PlaybackState() (playing bool, current, duration float64, muted bool) {
	if v.player == 0 || v.item == 0 {
		return false, 0, 0, false
	}
	const paused = 0
	playing = objc.Send[int64](v.player, mediaSEL("timeControlStatus")) != paused
	muted = objc.Send[bool](v.player, mediaSEL("isMuted"))
	pos := objc.Send[mediaTime](v.player, mediaSEL("currentTime"))
	if pos.Flags&0x1d == 1 && pos.Scale > 0 && pos.Value > 0 {
		current = float64(pos.Value) / float64(pos.Scale)
	}
	dur := objc.Send[mediaTime](v.item, mediaSEL("duration"))
	if dur.Flags&0x1d == 1 && dur.Scale > 0 && dur.Value > 0 {
		duration = float64(dur.Value) / float64(dur.Scale)
	}
	return playing, current, duration, muted
}

func (v *VideoView) Seek(seconds float64) {
	if v.player == 0 {
		return
	}
	if seconds < 0 || math.IsNaN(seconds) || math.IsInf(seconds, 0) {
		seconds = 0
	}
	t := mediaTime{Value: int64(math.Round(seconds * 600)), Scale: 600, Flags: 1}
	mediaSend(v.player, "seekToTime:", t)
}

func (v *VideoView) SetMuted(muted bool) {
	if v.player == 0 {
		return
	}
	mediaSend(v.player, "setMuted:", muted)
}

func (v *VideoView) Stop() {
	defer withMediaPool()()
	v.generation++
	if v.keys != 0 {
		mediaSend(mediaClass("NSEvent"), "removeMonitor:", v.keys)
		mediaSend(v.keys, "release")
		v.keys = 0
	}
	if v.failedObserver != 0 {
		mediaSend(mediaSend(mediaClass("NSNotificationCenter"), "defaultCenter"), "removeObserver:", v.failedObserver)
		mediaSend(v.failedObserver, "release")
		v.failedObserver = 0
	}
	if v.player != 0 {
		mediaSend(v.player, "pause")
		if v.prerollRequested {
			mediaSend(v.player, "cancelPendingPrerolls")
		}
		mediaSend(v.view, "setPlayer:", objc.ID(0))
		mediaSend(v.player, "replaceCurrentItemWithPlayerItem:", objc.ID(0))
		mediaSend(v.player, "release")
	}
	v.player, v.item, v.failure = 0, 0, ""
	v.prerollRequested, v.ready, v.started = false, false, false
}

func (v *VideoView) Close() {
	v.Stop()
	mediaSend(v.view, "release")
	v.view = 0
}
