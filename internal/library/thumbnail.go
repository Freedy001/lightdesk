package library

import (
	"context"
	"crypto/sha256"
	"fmt"
	"image"
	"os"
	"path/filepath"

	"lightdesk/internal/library/media"
	"lightdesk/internal/platform"
)

// GridThumbnailCacheSide is the canonical longest-edge resolution stored on disk
// for grid thumbnails so zooming the tile slider never invalidates disk cache files.
const GridThumbnailCacheSide = 512

func gridThumbnailCachePath(cacheDir, kind, id string, diskSide int) string {
	prefix := "grid-thumbnail-v1"
	if kind == "JPEG" && diskSide == GridThumbnailCacheSide {
		// Share the canonical 512px cache entry with JPEGThumbnail.
		prefix = "jpeg-thumbnail-v1"
	}
	return thumbnailCachePath(cacheDir, prefix, id, diskSide)
}

func thumbnailCachePath(cacheDir, prefix, id string, diskSide int) string {
	if cacheDir == "" {
		return ""
	}
	digest := sha256.Sum256(fmt.Appendf(nil, "%s|%d|%s", prefix, diskSide, id))
	return filepath.Join(cacheDir, fmt.Sprintf("%x.jpg", digest))
}

// GridThumbnail returns an upright RGBA grid thumbnail bounded by maxSide for any
// supported photo kind. On disk cache hit it reads only the local cache file
// (without touching the source volume) and decodes natively directly to RGBA.
func (l *Library) GridThumbnail(ctx context.Context, id string, maxSide int) (*image.RGBA, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	root, photo, ok := l.previewPhoto(id)
	if !ok {
		return nil, os.ErrNotExist
	}
	if maxSide <= 0 {
		return nil, fmt.Errorf("invalid thumbnail size %d", maxSide)
	}

	diskSide := max(GridThumbnailCacheSide, maxSide)
	cacheFile := gridThumbnailCachePath(l.imageCache, photo.Kind, id, diskSide)
	if rgba := media.ReadDiskThumbnail(cacheFile, maxSide); rgba != nil {
		return rgba, ctx.Err()
	}

	// Bound concurrent cache-miss generations so large uncached files (e.g. 50MB PNGs)
	// cannot saturate RAM/disk or starve already-cached thumbnail loads.
	if l.thumbGenSlots != nil {
		select {
		case l.thumbGenSlots <- struct{}{}:
			defer func() { <-l.thumbGenSlots }()
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// Re-check disk cache after acquiring slot in case another worker just wrote it.
	if rgba := media.ReadDiskThumbnail(cacheFile, maxSide); rgba != nil {
		return rgba, ctx.Err()
	}

	req := gridThumbnailRequest{library: l, root: root, photo: photo, id: id, maxSide: maxSide, diskSide: diskSide}
	decoded, err := req.decode(ctx)
	if err != nil {
		return decoded.rgba, err
	}
	if cacheFile != "" {
		media.WriteJPEGThumbnail(cacheFile, decoded.jpeg, decoded.rgba)
	}
	if len(decoded.jpeg) != 0 {
		return decoded.rgba, nil
	}
	return media.ScaleImageToRGBA(decoded.rgba, maxSide), nil
}

type gridThumbnailRequest struct {
	library           *Library
	root, id          string
	photo             Photo
	maxSide, diskSide int
	data              []byte
}

type gridThumbnailResult struct {
	rgba *image.RGBA
	jpeg []byte // Native JPEG bytes at diskSide, when the decoder produced them.
}

func (r *gridThumbnailRequest) decode(ctx context.Context) (gridThumbnailResult, error) {
	// A decoder returns an empty result to let the next one try. Source I/O
	// errors and failures to decode video covers end the chain.
	for _, decode := range [...]func(context.Context) (gridThumbnailResult, error){
		r.decodeVideo, r.decodeNativeImage, r.decodeGenericImage, r.decodeHEICPreview,
	} {
		result, err := decode(ctx)
		if result.rgba != nil || err != nil {
			return result, err
		}
	}
	return gridThumbnailResult{}, fmt.Errorf("无法解码缩略图：%s", r.photo.Name)
}

func (r *gridThumbnailRequest) decodeVideo(ctx context.Context) (gridThumbnailResult, error) {
	if !r.photo.IsVideo() {
		return gridThumbnailResult{}, nil
	}
	f, err := source(r.root, r.photo)
	if err != nil {
		return gridThumbnailResult{}, err
	}
	f.Close()
	data, err := platform.VideoCover(r.photo.Path, r.diskSide)
	if err != nil {
		return gridThumbnailResult{}, err
	}
	if err := ctx.Err(); err != nil {
		return gridThumbnailResult{}, err
	}
	rgba := media.DecodeThumbnailRGBA(data, r.maxSide)
	if rgba == nil {
		return gridThumbnailResult{}, fmt.Errorf("无法解码视频封面：%s", r.photo.Name)
	}
	return gridThumbnailResult{rgba: rgba, jpeg: data}, nil
}

func (r *gridThumbnailRequest) decodeNativeImage(ctx context.Context) (gridThumbnailResult, error) {
	// The image stages share one read of the original or embedded preview.
	data, err := r.library.readThumbnailSource(ctx, r.root, r.photo)
	if err != nil {
		return gridThumbnailResult{}, err
	}
	if err := ctx.Err(); err != nil {
		return gridThumbnailResult{}, err
	}
	r.data = data
	jpeg := platform.NativeJPEGThumbnail(data, r.diskSide)
	if rgba := media.DecodeThumbnailRGBA(jpeg, r.maxSide); rgba != nil {
		return gridThumbnailResult{rgba: rgba, jpeg: jpeg}, ctx.Err()
	}
	return gridThumbnailResult{}, nil
}

func (r *gridThumbnailRequest) decodeGenericImage(ctx context.Context) (gridThumbnailResult, error) {
	return r.decodeImageData(ctx, r.data)
}

func (r *gridThumbnailRequest) decodeHEICPreview(ctx context.Context) (gridThumbnailResult, error) {
	if r.photo.Kind != "HEIC" {
		return gridThumbnailResult{}, nil
	}
	f, err := r.library.OpenPreview(ctx, r.id)
	if err != nil {
		return gridThumbnailResult{}, nil
	}
	defer f.Close()
	data, err := media.ReadFileSized(f, 0)
	if err != nil {
		return gridThumbnailResult{}, nil
	}
	return r.decodeImageData(ctx, data)
}

func (r *gridThumbnailRequest) decodeImageData(ctx context.Context, data []byte) (gridThumbnailResult, error) {
	rgba := media.DecodeAnyRGBA(data, r.diskSide)
	if rgba == nil {
		return gridThumbnailResult{}, nil
	}
	if err := ctx.Err(); err != nil {
		return gridThumbnailResult{}, err
	}
	return gridThumbnailResult{rgba: rgba}, nil
}

func (l *Library) readThumbnailSource(ctx context.Context, root string, photo Photo) ([]byte, error) {
	if photo.Kind == "RAW" {
		f, err := l.OpenPreview(ctx, photo.ID)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		return media.ReadFileSized(f, 0)
	}
	if photo.Kind == "HEIC" && l.imageCache != "" {
		if data, err := os.ReadFile(l.previewCachePath(photo.ID)); err == nil && len(data) > 0 {
			return data, nil
		}
	}
	f, err := source(root, photo)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return media.ReadFileSized(f, photo.Size)
}

// JPEGThumbnail returns a grid-sized image for a JPEG in the current scan.
func (l *Library) JPEGThumbnail(ctx context.Context, id string, maxSide int) (image.Image, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	root, photo, ok := l.previewPhoto(id)
	if !ok || photo.Kind != "JPEG" {
		return nil, os.ErrNotExist
	}
	if maxSide <= 0 {
		return nil, fmt.Errorf("invalid thumbnail size %d", maxSide)
	}

	sourceFile, err := source(root, photo)
	if err != nil {
		return nil, err
	}
	defer sourceFile.Close()
	// Photo IDs include the source, relative path, file size and modification
	// time. Use a distinct key so grid images never replace full previews.
	cacheFile := thumbnailCachePath(l.imageCache, "jpeg-thumbnail-v1", id, maxSide)
	if thumbnail := media.ReadDiskThumbnail(cacheFile, maxSide); thumbnail != nil {
		return thumbnail, ctx.Err()
	}

	data, err := media.ReadFileSized(sourceFile, photo.Size)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	thumbnailData := platform.NativeJPEGThumbnail(data, maxSide)
	var thumbnail image.Image
	if len(thumbnailData) > 0 {
		thumbnail = media.DecodeThumbnailRGBA(thumbnailData, maxSide)
	}
	if thumbnail == nil {
		thumbnailData = nil
		thumbnail, err = media.ScaleJPEG(data, maxSide)
		if err != nil {
			return nil, err
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if cacheFile != "" {
		media.WriteJPEGThumbnail(cacheFile, thumbnailData, thumbnail)
	}
	return thumbnail, nil
}

// DecodePreview decodes a preview image for id into an upright RGBA bitmap
// bounded by maxSide using the platform's native image decoder when available.
// A (nil, nil) result tells the caller to fall back to Go decoding via OpenPreview.
func (l *Library) DecodePreview(ctx context.Context, id string, maxSide int) (*image.RGBA, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	root, photo, ok := l.previewPhoto(id)
	if !ok {
		return nil, os.ErrNotExist
	}
	if photo.IsVideo() {
		return nil, fmt.Errorf("请使用视频播放器打开：%s", photo.Name)
	}
	var (
		data []byte
		err  error
	)
	if photo.Kind == "RAW" {
		f, openErr := l.OpenPreview(ctx, id)
		if openErr != nil {
			return nil, openErr
		}
		data, err = media.ReadFileSized(f, 0)
		f.Close()
	} else {
		f, openErr := source(root, photo)
		if openErr != nil {
			return nil, openErr
		}
		data, err = media.ReadFileSized(f, photo.Size)
		f.Close()
	}
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return platform.NativeDecodeRGBA(data, maxSide), ctx.Err()
}
