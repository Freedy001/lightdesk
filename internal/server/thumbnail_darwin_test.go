package server

import (
	"image"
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
}
