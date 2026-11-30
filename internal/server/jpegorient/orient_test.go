package jpegorient

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/jpeg"
	"testing"
)

func TestAllEXIFOrientations(t *testing.T) {
	var original bytes.Buffer
	jpeg.Encode(&original, image.NewRGBA(image.Rect(0, 0, 12, 18)), nil)
	for o := 2; o <= 8; o++ {
		data, e := OrientJPEG(original.Bytes(), o)
		if e != nil {
			t.Fatal(e)
		}
		if n := binary.LittleEndian.Uint16(data[30:32]); int(n) != o {
			t.Fatalf("orientation %d: encoded %d", o, n)
		}
		before, _ := jpeg.Decode(bytes.NewReader(original.Bytes()))
		after, e := jpeg.Decode(bytes.NewReader(data))
		if e != nil || before.Bounds() != after.Bounds() {
			t.Fatalf("JPEG data changed: %v", e)
		}
		twice, e := OrientJPEG(data, o)
		if e != nil || !bytes.Equal(data, twice) {
			t.Fatalf("orientation %d: duplicated EXIF", o)
		}
		if !bytes.Equal(data[38:], original.Bytes()[2:]) {
			t.Fatal("JPEG image data was recompressed")
		}
	}
	if _, e := OrientJPEG([]byte("bad"), 6); e == nil {
		t.Fatal("accepted non-JPEG")
	}
}
