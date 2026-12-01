package server

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"os"
	"slices"

	"lightdesk/internal/server/platform"
)

var ErrPhotoSourceUnavailable = errors.New("照片来源已断开")

// PhotoSource identifies the latest committed directory scan.
type PhotoSource struct {
	Root, ID string
	Complete bool
}

func (s PhotoSource) Available() bool {
	if s.ID == "" {
		return false
	}
	info, err := os.Stat(s.Root)
	return err == nil && info.IsDir() && platform.SourceIdentity(s.Root, info) == s.ID
}

func (p Photo) RelativePath() string { return p.relativePath }

func (l *Library) CacheDir() string { return l.cache }

func (l *Library) PhotoSource() PhotoSource {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.photoSource
}

func (l *Library) SearchSnapshot() (PhotoSource, []Photo) {
	l.mu.RLock()
	scope := l.photoSource
	photos := make([]Photo, 0, len(l.photos))
	for _, photo := range l.photos {
		if !photo.IsVideo() {
			photos = append(photos, photo)
		}
	}
	l.mu.RUnlock()
	slices.SortFunc(photos, ComparePhotos)
	return scope, photos
}

func (l *Library) openSearchPhoto(scope PhotoSource, photo Photo) (*os.File, error) {
	l.mu.RLock()
	current, found := l.photos[photo.ID]
	sameSource := l.photoSource.ID == scope.ID && l.root == scope.Root
	l.mu.RUnlock()
	if !sameSource || !found || current.IsVideo() || current.Path != photo.Path || current.Size != photo.Size || current.Modified != photo.Modified {
		return nil, os.ErrNotExist
	}
	return source(scope.Root, current)
}

func (l *Library) ValidateSearchPhoto(scope PhotoSource, photo Photo) error {
	file, err := l.openSearchPhoto(scope, photo)
	if err != nil {
		return err
	}
	return file.Close()
}

// SearchJPEG produces the entire upright image for local inference, independently of grid tiles.
func (l *Library) SearchJPEG(ctx context.Context, scope PhotoSource, photo Photo, side int) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	file, err := l.openSearchPhoto(scope, photo)
	if err != nil {
		return nil, err
	}
	if photo.Kind == "RAW" {
		file.Close()
		file, err = l.OpenPreview(ctx, photo.ID)
		if err != nil {
			return nil, err
		}
	}
	defer file.Close()

	pixels := platform.NativeDecodeFileRGBA(file.Name(), side)
	if pixels == nil {
		pixels = decodeSearchFallback(file, side)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if pixels == nil {
		return nil, fmt.Errorf("无法解码照片：%s", photo.Name)
	}
	var out bytes.Buffer
	if err := jpeg.Encode(&out, pixels, &jpeg.Options{Quality: 90}); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

func decodeSearchFallback(file *os.File, side int) *image.RGBA {
	const maxEncoded = 128 << 20
	config, _, err := image.DecodeConfig(io.LimitReader(file, maxEncoded))
	if err != nil || config.Width <= 0 || config.Height <= 0 || int64(config.Width)*int64(config.Height) > 64<<20 {
		return nil
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return nil
	}
	data, err := io.ReadAll(io.LimitReader(file, maxEncoded+1))
	if err != nil || len(data) > maxEncoded {
		return nil
	}
	return decodeAnyRGBA(data, side)
}
