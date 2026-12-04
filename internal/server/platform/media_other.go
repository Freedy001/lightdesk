//go:build !darwin

package platform

import "context"

const SupportsNativeMedia = false

func VideoDuration(string) float64 { return 0 }

func VideoCover(string, int) ([]byte, error) { return nil, errMediaUnavailable }

func AuthorizeSystemPhotos(context.Context) error { return errMediaUnavailable }

func SystemPhotosStatus() error { return errMediaUnavailable }

func ObserveSystemPhotos(chan<- struct{}) (func(), error) { return nil, errMediaUnavailable }

func ReadSystemPhotos(context.Context, string, bool) (SystemPhotosSnapshot, error) {
	return SystemPhotosSnapshot{}, errMediaUnavailable
}

func ReadSystemPhotoOriginal(context.Context, string, ReceivePhotoOriginal) error {
	return errMediaUnavailable
}

func ClipboardChangeCount() int64 { return 0 }

func SystemPhotoImage(context.Context, string, int, func(float64)) ([]byte, error) {
	return nil, errMediaUnavailable
}

func SystemPhotoVideo(context.Context, string, func(float64)) (*VideoItem, error) {
	return nil, errMediaUnavailable
}

type VideoItem struct{}

func (v *VideoItem) Close() {}

type VideoView struct{}

func LoadVideoPlayback() error { return errMediaUnavailable }

func NewVideoView() (*VideoView, error) { return nil, errMediaUnavailable }

func (v *VideoView) NativeView() uintptr { return 0 }

func (v *VideoView) Prepare(string, *VideoItem, uintptr, func(), func()) error {
	return errMediaUnavailable
}

func (v *VideoView) Status() (bool, error) { return false, errMediaUnavailable }

func (v *VideoView) Start() bool { return false }

func (v *VideoView) Toggle() {}

func (v *VideoView) PlaybackState() (bool, float64, float64, bool) { return false, 0, 0, false }

func (v *VideoView) Seek(float64) {}

func (v *VideoView) SetMuted(bool) {}

func (v *VideoView) Stop() {}

func (v *VideoView) Close() {}
