package media

import (
	"bytes"
	"errors"
	"image/jpeg"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// ReadEmbeddedPreview reads a pre-indexed Sony ARW embedded JPEG range directly
// from path. Other RAW formats and invalid ranges return an error so callers
// can fall back to ExifTool.
func ReadEmbeddedPreview(path string, fileSize, previewStart, previewLength int64) ([]byte, error) {
	if !strings.EqualFold(filepath.Ext(path), ".arw") || previewStart <= 0 || previewLength < 4 || previewLength > 32<<20 || previewStart > fileSize || previewLength > fileSize-previewStart {
		return nil, errors.New("no usable embedded JPEG range")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data := make([]byte, int(previewLength))
	if _, err = io.ReadFull(io.NewSectionReader(f, previewStart, previewLength), data); err != nil {
		return nil, err
	}
	if _, err = jpeg.DecodeConfig(bytes.NewReader(data)); err != nil {
		return nil, err
	}
	return data, nil
}
