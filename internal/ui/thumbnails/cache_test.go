package thumbnails

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/gif"
	"io"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/image/bmp"
	"golang.org/x/image/tiff"
	"lightdesk/internal/server"
)

func TestBrowseCommonImageFormats(t *testing.T) {
	root := t.TempDir()
	img := image.NewRGBA(image.Rect(0, 0, 2, 1))
	formats := []struct {
		name   string
		kind   string
		encode func(io.Writer) error
	}{
		{"example.GIF", "GIF", func(w io.Writer) error { return gif.Encode(w, img, nil) }},
		{"example.BMP", "BMP", func(w io.Writer) error { return bmp.Encode(w, img) }},
		{"example.TIF", "TIFF", func(w io.Writer) error { return tiff.Encode(w, img, nil) }},
		{"example.tiff", "TIFF", func(w io.Writer) error { return tiff.Encode(w, img, nil) }},
	}
	kinds := map[string]string{"example.WebP": "WebP"}
	for _, format := range formats {
		var data bytes.Buffer
		if err := format.encode(&data); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, format.name), data.Bytes(), 0600); err != nil {
			t.Fatal(err)
		}
		kinds[format.name] = format.kind
	}
	// A lossless 2×1 WebP fixture. The Go WebP package provides a decoder only.
	webp, err := base64.StdEncoding.DecodeString("UklGRiIAAABXRUJQVlA4TBUAAAAvAQAAAA8wZJ/5v0f4/McSKhDR/wAA")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "example.WebP"), webp, 0600); err != nil {
		t.Fatal(err)
	}

	lib := server.New(t.TempDir())
	result, err := lib.Scan(t.Context(), root, func(server.Progress) {})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Photos) != len(kinds) {
		t.Fatalf("found %d images, want %d", len(result.Photos), len(kinds))
	}
	for _, photo := range result.Photos {
		if photo.Kind != kinds[photo.Name] {
			t.Errorf("%s kind = %q, want %q", photo.Name, photo.Kind, kinds[photo.Name])
		}
		bitmap, err := ReadBitmap(t.Context(), lib, photo.ID, 512)
		if err != nil {
			t.Errorf("%s preview: %v", photo.Name, err)
			continue
		}
		if w, h := bitmap.Size(); w != 2 || h != 1 {
			t.Errorf("%s preview size = %d×%d, want 2×1", photo.Name, w, h)
		}
	}
}
