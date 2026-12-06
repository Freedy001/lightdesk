package media

import (
	"bytes"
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

// ReadFileSized reads all bytes from f, pre-allocating a buffer when a reasonable
// size hint is available or can be obtained via Stat.
func ReadFileSized(f *os.File, hint int64) ([]byte, error) {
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

// ReadDiskThumbnail loads and decodes a cached thumbnail JPEG from disk, bounded by maxSide.
func ReadDiskThumbnail(path string, maxSide int) *image.RGBA {
	if path == "" {
		return nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	return DecodeThumbnailRGBA(data, maxSide)
}

// DecodeThumbnailRGBA decodes JPEG thumbnail bytes to an upright RGBA bitmap bounded by maxSide.
func DecodeThumbnailRGBA(data []byte, maxSide int) *image.RGBA {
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
	return ScaleImageToRGBA(img, maxSide)
}

// DecodeAnyRGBA decodes any supported image format into an upright RGBA bitmap bounded by maxSide.
func DecodeAnyRGBA(data []byte, maxSide int) *image.RGBA {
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
	return ScaleImageToRGBA(img, maxSide)
}

// ScaleImageToRGBA scales src so its longest edge does not exceed maxSide and returns an RGBA image.
func ScaleImageToRGBA(src image.Image, maxSide int) *image.RGBA {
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

// DecodeJPEGThumbnail decodes JPEG bytes only if their dimensions fit within maxSide.
func DecodeJPEGThumbnail(data []byte, maxSide int) image.Image {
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

// ScaleJPEG decodes JPEG bytes and scales them down to maxSide.
func ScaleJPEG(data []byte, maxSide int) (image.Image, error) {
	original, err := jpeg.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	return ScaleImageToRGBA(original, maxSide), nil
}

// WriteJPEGThumbnail atomically writes raw JPEG bytes or encodes thumbnail into path.
func WriteJPEGThumbnail(path string, data []byte, thumbnail image.Image) {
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
