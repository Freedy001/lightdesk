package library

import (
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"path/filepath"
	"testing"

	"lightdesk/internal/library/media"
)

func TestPhotoDetailsReadsDimensionsAndFormatsCamera(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sample.jpg")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	img := image.NewRGBA(image.Rect(0, 0, 320, 200))
	for y := range 200 {
		for x := range 320 {
			img.SetRGBA(x, y, color.RGBA{R: 60, G: 90, B: 140, A: 255})
		}
	}
	if err := jpeg.Encode(f, img, nil); err != nil {
		f.Close()
		t.Fatal(err)
	}
	f.Close()

	lib := New(t.TempDir())
	res, err := lib.Scan(t.Context(), dir, func(Progress) {})
	if err != nil || len(res.Photos) != 1 {
		t.Fatalf("scan: %+v, %v", res, err)
	}
	details, err := lib.PhotoDetails(t.Context(), res.Photos[0].ID)
	if err != nil {
		t.Fatalf("PhotoDetails: %v", err)
	}
	if details.Width != 320 || details.Height != 200 {
		t.Fatalf("PhotoDetails size = %dx%d, want 320x200", details.Width, details.Height)
	}

	if gotW, gotH := media.ApplyOrientationSize(320, 200, 6); gotW != 200 || gotH != 320 {
		t.Fatalf("orientation 6 size = %dx%d, want 200x320", gotW, gotH)
	}
	if got := media.FormatCameraLens("SONY", "ILCE-7CM2", "FE 35mm F1.8", ""); got != "SONY ILCE-7CM2 · FE 35mm F1.8" {
		t.Fatalf("FormatCameraLens = %q", got)
	}
	if got := media.FormatCameraLens("Canon", "Canon EOS R5", "RF 50mm f/1.2L", ""); got != "Canon EOS R5 · RF 50mm f/1.2L" {
		t.Fatalf("FormatCameraLens dedupe = %q", got)
	}
}
