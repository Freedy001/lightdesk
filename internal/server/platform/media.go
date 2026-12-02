package platform

import (
	"errors"
	"time"
)

var errMediaUnavailable = errors.New("当前平台不支持此媒体功能")

type SystemPhoto struct {
	ID       string
	Created  time.Time
	Modified time.Time
	Video    bool
	Duration float64
	Width    int
	Height   int
}

type SystemAlbum struct {
	ID, Title string
	Favorite  bool
}

type SystemPhotosSnapshot struct {
	Assets []SystemPhoto
	Albums []SystemAlbum
	Album  string
}
