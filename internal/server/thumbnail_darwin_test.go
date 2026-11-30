package server

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"lightdesk/internal/server/jpegorient"
	"lightdesk/internal/server/platform"
	"testing"
)

func TestImageIOJPEGThumbnail(t *testing.T) {
	data := platform.NativeJPEGThumbnail(jpegThumbnailFixture(t), 512)
	thumbnail := decodeJPEGThumbnail(data, 512)
	if thumbnail == nil {
		t.Fatal("Image I/O failed to return a JPEG thumbnail")
	}
	if size := thumbnail.Bounds().Size(); size != (image.Point{512, 256}) {
		t.Fatalf("Image I/O thumbnail size = %v", size)
	}

	// Oriented JPEG (EXIF 6 = 90° CW) must be saved upright.
	oriented, err := jpegorient.OrientJPEG(jpegThumbnailFixture(t), 6)
	if err != nil {
		t.Fatal(err)
	}
	uprightData := platform.NativeJPEGThumbnail(oriented, 512)
	upright := decodeJPEGThumbnail(uprightData, 512)
	if upright == nil {
		t.Fatal("Image I/O failed to generate upright thumbnail for EXIF-oriented JPEG")
	}
	if size := upright.Bounds().Size(); size != (image.Point{256, 512}) {
		t.Fatalf("oriented thumbnail size = %v, want (256,512)", size)
	}
}

func TestImageIODecodeRGBA(t *testing.T) {
	// 1. Downscale + EXIF orientation (6 = rotate 90° CW): 1024x512 -> 256x512
	oriented, err := jpegorient.OrientJPEG(jpegThumbnailFixture(t), 6)
	if err != nil {
		t.Fatal(err)
	}
	got := platform.NativeDecodeRGBA(oriented, 512)
	if got == nil {
		t.Fatal("NativeDecodeRGBA returned nil for oriented JPEG")
	}
	if size := got.Bounds().Size(); size != (image.Point{256, 512}) {
		t.Fatalf("oriented JPEG size = %v, want (256,512)", size)
	}

	// 2. Verify exact RGBA channel order and no upscaling on small PNG (2x1)
	small := image.NewRGBA(image.Rect(0, 0, 2, 1))
	small.SetRGBA(0, 0, color.RGBA{R: 255, G: 0, B: 0, A: 255})
	small.SetRGBA(1, 0, color.RGBA{R: 0, G: 0, B: 255, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, small); err != nil {
		t.Fatal(err)
	}
	decoded := platform.NativeDecodeRGBA(buf.Bytes(), 512)
	if decoded == nil {
		t.Fatal("NativeDecodeRGBA returned nil for small PNG")
	}
	if size := decoded.Bounds().Size(); size != (image.Point{2, 1}) {
		t.Fatalf("small PNG size = %v, want (2,1)", size)
	}
	if c := decoded.RGBAAt(0, 0); c.R < 240 || c.G > 15 || c.B > 15 || c.A != 255 {
		t.Fatalf("pixel (0,0) = %v, want red", c)
	}
	if c := decoded.RGBAAt(1, 0); c.R > 15 || c.G > 15 || c.B < 240 || c.A != 255 {
		t.Fatalf("pixel (1,0) = %v, want blue", c)
	}
}
