package library

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"maps"
	"os"
	"slices"

	"lightdesk/internal/library/media"
	"lightdesk/internal/platform"
)

var ErrPhotoSourceUnavailable = errors.New("照片来源已断开")

// PhotoSource identifies a directory scan or a snapshot of the system Photos library.
type PhotoSource struct {
	Root, ID string
	Complete bool
	system   *systemSearchSnapshot
}

const systemSearchSourceID = "photos:system"

type systemSearchSnapshot struct {
	photos map[string]Photo
}

func (s PhotoSource) IsSystemPhotos() bool { return s.system != nil }

func (s PhotoSource) Available() bool {
	if s.IsSystemPhotos() {
		return platform.SystemPhotosStatus() == nil
	}
	if s.ID == "" {
		return false
	}
	info, err := os.Stat(s.Root)
	return err == nil && info.IsDir() && platform.SourceIdentity(s.Root, info) == s.ID
}

func (p Photo) RelativePath() string { return p.relativePath }

func (p Photo) SearchKey() string {
	if p.AssetID != "" {
		return p.AssetID
	}
	return p.relativePath
}

func (l *Library) CacheDir() string { return l.cache }

func (l *Library) PhotoSource() PhotoSource {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.photoSource
}

// SetSystemSearchPhotos publishes the authorized library contents, independent of the current album.
// A complete snapshot permits pruning of assets that have disappeared from the library.
func (l *Library) SetSystemSearchPhotos(photos []Photo, complete bool) PhotoSource {
	images := make(map[string]Photo, len(photos))
	for _, photo := range photos {
		if photo.AssetID != "" && !photo.IsVideo() {
			images[photo.AssetID] = photo
		}
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if current := l.systemSource; current.system != nil && current.Complete == complete && maps.Equal(current.system.photos, images) {
		return current
	}
	l.systemSource = PhotoSource{ID: systemSearchSourceID, Complete: complete, system: &systemSearchSnapshot{photos: images}}
	return l.systemSource
}

func (l *Library) ClearSystemSearchPhotos() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.systemSource = PhotoSource{}
}

func (l *Library) searchSource() PhotoSource {
	if l.systemSource.IsSystemPhotos() {
		return l.systemSource
	}
	return l.photoSource
}

func (l *Library) SearchSourceAvailable(scope PhotoSource) bool {
	l.mu.RLock()
	current := l.searchSource()
	l.mu.RUnlock()
	return current == scope && scope.Available()
}

func (l *Library) SearchSnapshot() (PhotoSource, []Photo) {
	l.mu.RLock()
	scope, source := l.searchSource(), l.photos
	if scope.IsSystemPhotos() {
		source = scope.system.photos
	}
	photos := make([]Photo, 0, len(source))
	for _, photo := range source {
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
	if scope.IsSystemPhotos() {
		l.mu.RLock()
		active := l.systemSource == scope
		l.mu.RUnlock()
		if !active {
			return os.ErrNotExist
		}
		return scope.ValidateIndexPhoto(photo)
	}
	file, err := l.openSearchPhoto(scope, photo)
	if err != nil {
		return err
	}
	return file.Close()
}

// ValidateIndexPhoto checks a photo from an index snapshot after the browser changes sources.
func (s PhotoSource) ValidateIndexPhoto(photo Photo) error {
	if s.IsSystemPhotos() {
		if current, found := s.system.photos[photo.AssetID]; !found || current != photo {
			return os.ErrNotExist
		}
		return nil
	}
	file, err := source(s.Root, photo)
	if err != nil {
		return err
	}
	return file.Close()
}

// IndexJPEG reads a photo from the source captured by the indexing job.
func (l *Library) IndexJPEG(ctx context.Context, scope PhotoSource, photo Photo, side int) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if scope.IsSystemPhotos() {
		if err := scope.ValidateIndexPhoto(photo); err != nil {
			return nil, err
		}
		return platform.SystemPhotoImage(ctx, photo.AssetID, side, nil)
	}
	file, err := source(scope.Root, photo)
	return l.searchFileJPEG(ctx, scope.Root, photo, side, file, err)
}

// SearchJPEG produces the entire upright image for inference, independently of grid tiles.
func (l *Library) SearchJPEG(ctx context.Context, scope PhotoSource, photo Photo, side int) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if scope.IsSystemPhotos() {
		if err := l.ValidateSearchPhoto(scope, photo); err != nil {
			return nil, err
		}
		return platform.SystemPhotoImage(ctx, photo.AssetID, side, nil)
	}
	file, err := l.openSearchPhoto(scope, photo)
	return l.searchFileJPEG(ctx, scope.Root, photo, side, file, err)
}

func (l *Library) searchFileJPEG(ctx context.Context, root string, photo Photo, side int, file *os.File, err error) ([]byte, error) {
	if err != nil {
		return nil, err
	}
	if photo.Kind == "RAW" {
		file.Close()
		file, err = l.openPreview(ctx, root, photo)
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
	return media.DecodeAnyRGBA(data, side)
}
