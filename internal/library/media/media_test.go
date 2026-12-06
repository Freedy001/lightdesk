package media

import (
	"bytes"
	"image"
	"image/jpeg"
	"os"
	"path/filepath"
	"testing"
)

func TestDetailsHelpers(t *testing.T) {
	if gotW, gotH := ApplyOrientationSize(320, 200, 6); gotW != 200 || gotH != 320 {
		t.Fatalf("orientation 6 size = %dx%d, want 200x320", gotW, gotH)
	}
	if got := FormatCameraLens("SONY", "ILCE-7CM2", "FE 35mm F1.8", ""); got != "SONY ILCE-7CM2 · FE 35mm F1.8" {
		t.Fatalf("FormatCameraLens = %q", got)
	}
	if got := FormatCameraLens("Canon", "Canon EOS R5", "RF 50mm f/1.2L", ""); got != "Canon EOS R5 · RF 50mm f/1.2L" {
		t.Fatalf("FormatCameraLens dedupe = %q", got)
	}
}

func TestReadEmbeddedPreviewBounds(t *testing.T) {
	var jpg bytes.Buffer
	if err := jpeg.Encode(&jpg, image.NewRGBA(image.Rect(0, 0, 12, 18)), nil); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "test.ARW")
	data := append(bytes.Repeat([]byte{0}, 128), jpg.Bytes()...)
	if err := os.WriteFile(path, data, 0644); err != nil {
		t.Fatal(err)
	}
	size := int64(len(data))
	got, err := ReadEmbeddedPreview(path, size, 128, int64(jpg.Len()))
	if err != nil || !bytes.Equal(got, jpg.Bytes()) {
		t.Fatalf("ReadEmbeddedPreview: %v", err)
	}
	for _, tc := range []struct{ start, length int64 }{
		{128, 1 << 40},
		{1 << 62, 300},
		{1, 20},
	} {
		if _, err := ReadEmbeddedPreview(path, size, tc.start, tc.length); err == nil {
			t.Fatalf("accepted invalid range %+v", tc)
		}
	}
}
