package media

import (
	"bytes"
	"errors"
)

// OrientJPEG gives an embedded JPEG a minimal EXIF orientation header so
// decoders apply it without a lossy decode/rotate/re-encode pass. Any existing
// EXIF block is replaced so there is exactly one orientation source.
func OrientJPEG(data []byte, orientation int) ([]byte, error) {
	if orientation < 2 || orientation > 8 {
		return data, nil
	}
	if len(data) < 4 || data[0] != 0xff || data[1] != 0xd8 {
		return nil, errors.New("invalid JPEG")
	}
	header := []byte{0xff, 0xe1, 0, 34, 'E', 'x', 'i', 'f', 0, 0, 'I', 'I', 42, 0, 8, 0, 0, 0, 1, 0, 0x12, 1, 3, 0, 1, 0, 0, 0, byte(orientation), 0, 0, 0, 0, 0, 0, 0}
	out := make([]byte, 0, len(data)+len(header))
	out = append(out, data[:2]...)
	out = append(out, header...)
	for pos := 2; pos < len(data); {
		start := pos
		if data[pos] != 0xff {
			return nil, errors.New("invalid JPEG marker")
		}
		for pos < len(data) && data[pos] == 0xff {
			pos++
		}
		if pos >= len(data) {
			return nil, errors.New("truncated JPEG marker")
		}
		marker := data[pos]
		pos++
		if marker == 0xda || marker == 0xd9 {
			out = append(out, data[start:]...)
			return out, nil
		}
		if pos+2 > len(data) {
			return nil, errors.New("truncated JPEG segment")
		}
		size := int(data[pos])<<8 | int(data[pos+1])
		if size < 2 || size > len(data)-pos {
			return nil, errors.New("invalid JPEG segment length")
		}
		end := pos + size
		if !(marker == 0xe1 && bytes.HasPrefix(data[pos+2:end], []byte("Exif\x00\x00"))) {
			out = append(out, data[start:end]...)
		}
		pos = end
	}
	return nil, errors.New("missing JPEG image data")
}

// ApplyOrientationSize swaps width and height for EXIF orientations 5..8.
func ApplyOrientationSize(w, h, orient int) (int, int) {
	if orient >= 5 && orient <= 8 {
		return h, w
	}
	return w, h
}
