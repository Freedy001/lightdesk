package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"lightdesk/internal/server/platform"
	"os"
	"path/filepath"

	"golang.org/x/image/draw"
)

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
	cacheFile := filepath.Join(l.cache, fmt.Sprintf("%x.jpg", digest))
	if l.cache != "" {
		if data, err := os.ReadFile(cacheFile); err == nil {
			if thumbnail := decodeJPEGThumbnail(data, maxSide); thumbnail != nil {
				return thumbnail, ctx.Err()
			}
		}
	}

	data, err := io.ReadAll(sourceFile)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	thumbnailData := platform.NativeJPEGThumbnail(data, maxSide)
	thumbnail := decodeJPEGThumbnail(thumbnailData, maxSide)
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
	if l.cache != "" {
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
	bounds := original.Bounds()
	longest := max(bounds.Dx(), bounds.Dy())
	if longest <= maxSide {
		return original, nil
	}
	width, height := max(1, bounds.Dx()*maxSide/longest), max(1, bounds.Dy()*maxSide/longest)
	thumbnail := image.NewRGBA(image.Rect(0, 0, width, height))
	draw.ApproxBiLinear.Scale(thumbnail, thumbnail.Bounds(), original, bounds, draw.Src, nil)
	return thumbnail, nil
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
