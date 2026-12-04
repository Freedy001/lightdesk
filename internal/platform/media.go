package platform

import (
	"errors"
	"io"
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
	Assets        []SystemPhoto
	LibraryAssets []SystemPhoto // nil when only the selected album was fetched
	Albums        []SystemAlbum
	Album         string
	Complete      bool // full access to the library, including assets outside the selected album
}

// ReceivePhotoOriginal consumes the original filename and a scoped data reader.
// The reader must finish writing before the receiver returns.
type ReceivePhotoOriginal func(name string, writeTo func(io.Writer) error) error
