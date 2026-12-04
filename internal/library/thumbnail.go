package library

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
	"os"
	"path/filepath"

	_ "golang.org/x/image/bmp"
	"golang.org/x/image/draw"
	_ "golang.org/x/image/tiff"
	_ "golang.org/x/image/webp"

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
	if rgba := readDiskThumbnail(cacheFile, maxSide); rgba != nil {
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
	if rgba := readDiskThumbnail(cacheFile, maxSide); rgba != nil {
		return rgba, ctx.Err()
	}

	req := gridThumbnailRequest{library: l, root: root, photo: photo, id: id, maxSide: maxSide, diskSide: diskSide}
	decoded, err := req.decode(ctx)
	if err != nil {
		return decoded.rgba, err
	}
	if cacheFile != "" {
		writeJPEGThumbnail(cacheFile, decoded.jpeg, decoded.rgba)
	}
	if len(decoded.jpeg) != 0 {
		return decoded.rgba, nil
	}
	return scaleImageToRGBA(decoded.rgba, maxSide), nil
}

func readDiskThumbnail(path string, maxSide int) *image.RGBA {
	if path == "" {
		return nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	return decodeThumbnailRGBA(data, maxSide)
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
	rgba := decodeThumbnailRGBA(data, r.maxSide)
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
	if rgba := decodeThumbnailRGBA(jpeg, r.maxSide); rgba != nil {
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
	data, err := readFileSized(f, 0)
	if err != nil {
		return gridThumbnailResult{}, nil
	}
	return r.decodeImageData(ctx, data)
}

func (r *gridThumbnailRequest) decodeImageData(ctx context.Context, data []byte) (gridThumbnailResult, error) {
	rgba := decodeAnyRGBA(data, r.diskSide)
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
	cacheFile := thumbnailCachePath(l.imageCache, "jpeg-thumbnail-v1", id, maxSide)
	if thumbnail := readDiskThumbnail(cacheFile, maxSide); thumbnail != nil {
		return thumbnail, ctx.Err()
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
	if cacheFile != "" {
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
