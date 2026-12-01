package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"image"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"io"
	"lightdesk/internal/server/platform"
	"os"
	"path/filepath"

	_ "golang.org/x/image/bmp"
	"golang.org/x/image/draw"
	_ "golang.org/x/image/tiff"
	_ "golang.org/x/image/webp"
)

// GridThumbnailCacheSide is the canonical longest-edge resolution stored on disk
// for grid thumbnails so zooming the tile slider never invalidates disk cache files.
const GridThumbnailCacheSide = 512

func gridThumbnailCachePath(cacheDir, kind, id string, diskSide int) string {
	if cacheDir == "" {
		return ""
	}
	prefix := "grid-thumbnail-v1"
	if kind == "JPEG" && diskSide == GridThumbnailCacheSide {
		// Share the canonical 512px cache entry with JPEGThumbnail.
		prefix = "jpeg-thumbnail-v1"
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
	if cacheFile != "" {
		if data, err := os.ReadFile(cacheFile); err == nil {
			if rgba := decodeThumbnailRGBA(data, maxSide); rgba != nil {
				return rgba, ctx.Err()
			}
		}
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
	if cacheFile != "" {
		if data, err := os.ReadFile(cacheFile); err == nil {
			if rgba := decodeThumbnailRGBA(data, maxSide); rgba != nil {
				return rgba, ctx.Err()
			}
		}
	}

	if photo.IsVideo() {
		f, err := source(root, photo)
		if err != nil {
			return nil, err
		}
		f.Close()
		data, err := platform.VideoCover(photo.Path, diskSide)
		if err != nil {
			return nil, err
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		rgba := decodeThumbnailRGBA(data, maxSide)
		if rgba == nil {
			return nil, fmt.Errorf("无法解码视频封面：%s", photo.Name)
		}
		if cacheFile != "" {
			writeJPEGThumbnail(cacheFile, data, nil)
		}
		return rgba, nil
	}

	data, err := l.readThumbnailSource(ctx, root, photo)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	thumbBytes := platform.NativeJPEGThumbnail(data, diskSide)
	if len(thumbBytes) > 0 {
		if rgba := decodeThumbnailRGBA(thumbBytes, maxSide); rgba != nil {
			if cacheFile != "" && ctx.Err() == nil {
				writeJPEGThumbnail(cacheFile, thumbBytes, nil)
			}
			return rgba, ctx.Err()
		}
	}

	diskRGBA := decodeAnyRGBA(data, diskSide)
	if diskRGBA == nil && photo.Kind == "HEIC" {
		if f, openErr := l.OpenPreview(ctx, id); openErr == nil {
			previewData, readErr := readFileSized(f, 0)
			f.Close()
			if readErr == nil {
				diskRGBA = decodeAnyRGBA(previewData, diskSide)
			}
		}
	}
	if diskRGBA == nil {
		return nil, fmt.Errorf("无法解码缩略图：%s", photo.Name)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if cacheFile != "" {
		writeJPEGThumbnail(cacheFile, nil, diskRGBA)
	}
	return scaleImageToRGBA(diskRGBA, maxSide), nil
}

func (l *Library) readThumbnailSource(ctx context.Context, root string, photo Photo) ([]byte, error) {
	if photo.Kind == "RAW" {
		f, err := l.OpenPreview(ctx, photo.ID)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		return readFileSized(f, 0)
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
	return readFileSized(f, photo.Size)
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
	digest := sha256.Sum256(fmt.Appendf(nil, "jpeg-thumbnail-v1|%d|%s", maxSide, id))
	cacheFile := filepath.Join(l.imageCache, fmt.Sprintf("%x.jpg", digest))
	if l.imageCache != "" {
		if data, err := os.ReadFile(cacheFile); err == nil {
			if thumbnail := decodeThumbnailRGBA(data, maxSide); thumbnail != nil {
				return thumbnail, ctx.Err()
			}
		}
	}

	data, err := readFileSized(sourceFile, photo.Size)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	thumbnailData := platform.NativeJPEGThumbnail(data, maxSide)
	var thumbnail image.Image
	if len(thumbnailData) > 0 {
		thumbnail = decodeThumbnailRGBA(thumbnailData, maxSide)
	}
	if thumbnail == nil {
		thumbnailData = nil
		thumbnail, err = scaleJPEG(data, maxSide)
		if err != nil {
			return nil, err
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if l.imageCache != "" {
		writeJPEGThumbnail(cacheFile, thumbnailData, thumbnail)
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
		data, err = readFileSized(f, 0)
		f.Close()
	} else {
		f, openErr := source(root, photo)
		if openErr != nil {
			return nil, openErr
		}
		data, err = readFileSized(f, photo.Size)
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

func readFileSized(f *os.File, hint int64) ([]byte, error) {
	if hint <= 0 {
		if st, err := f.Stat(); err == nil && st.Size() > 0 {
			hint = st.Size()
		}
	}
	if hint > 0 && hint <= 256<<20 {
		buf := make([]byte, hint)
		n, err := io.ReadFull(f, buf)
		if err == nil {
			return buf, nil
		}
		if err == io.ErrUnexpectedEOF {
			return buf[:n], nil
		}
		return nil, err
	}
	return io.ReadAll(f)
}

func decodeThumbnailRGBA(data []byte, maxSide int) *image.RGBA {
	if len(data) == 0 {
		return nil
	}
	if rgba := platform.NativeDecodeRGBA(data, maxSide); rgba != nil {
		return rgba
	}
	img, err := jpeg.Decode(bytes.NewReader(data))
	if err != nil {
		return nil
	}
	return scaleImageToRGBA(img, maxSide)
}

func decodeAnyRGBA(data []byte, maxSide int) *image.RGBA {
	if len(data) == 0 {
		return nil
	}
	if rgba := platform.NativeDecodeRGBA(data, maxSide); rgba != nil {
		return rgba
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil
	}
	return scaleImageToRGBA(img, maxSide)
}

func scaleImageToRGBA(src image.Image, maxSide int) *image.RGBA {
	bounds := src.Bounds()
	w, h := bounds.Dx(), bounds.Dy()
	if w <= 0 || h <= 0 {
		return nil
	}
	longest := max(w, h)
	if maxSide > 0 && longest > maxSide {
		dw, dh := max(1, w*maxSide/longest), max(1, h*maxSide/longest)
		dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
		draw.ApproxBiLinear.Scale(dst, dst.Bounds(), src, bounds, draw.Src, nil)
		return dst
	}
	if rgba, ok := src.(*image.RGBA); ok && bounds.Min == (image.Point{}) && rgba.Stride == 4*w {
		return rgba
	}
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(dst, dst.Bounds(), src, bounds.Min, draw.Src)
	return dst
}

func decodeJPEGThumbnail(data []byte, maxSide int) image.Image {
	config, err := jpeg.DecodeConfig(bytes.NewReader(data))
	if err != nil || max(config.Width, config.Height) > maxSide {
		return nil
	}
	thumbnail, err := jpeg.Decode(bytes.NewReader(data))
	if err != nil {
		return nil
	}
	return thumbnail
}

func scaleJPEG(data []byte, maxSide int) (image.Image, error) {
	original, err := jpeg.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	return scaleImageToRGBA(original, maxSide), nil
}

func writeJPEGThumbnail(path string, data []byte, thumbnail image.Image) {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return
	}
	file, err := os.CreateTemp(dir, "preview-*.jpg")
	if err != nil {
		return
	}
	defer os.Remove(file.Name())

	if len(data) > 0 {
		_, err = file.Write(data)
	} else {
		err = jpeg.Encode(file, thumbnail, &jpeg.Options{Quality: 85})
	}
	closeErr := file.Close()
	if err == nil && closeErr == nil {
		// Atomically publish the complete JPEG, including replacements for corrupt cache files.
		_ = os.Rename(file.Name(), path)
	}
}
