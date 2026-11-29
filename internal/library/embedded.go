package library

import (
	"bytes"
	"errors"
	"image/jpeg"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// Sony ARW preview offsets are absolute TIFF file offsets. The scanner reads
// them once in its metadata batch; each preview then needs only a bounded read.
// Other RAW formats and invalid offsets retain the ExifTool fallback.
func readEmbeddedPreview(p Photo) ([]byte, error) {
	if !strings.EqualFold(filepath.Ext(p.Path), ".arw") || p.PreviewStart <= 0 || p.PreviewLength < 4 || p.PreviewLength > 32<<20 || p.PreviewStart > p.Size || p.PreviewLength > p.Size-p.PreviewStart {
		return nil, errors.New("no usable embedded JPEG range")
	}
	f, e := os.Open(p.Path)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	data := make([]byte, int(p.PreviewLength))
	if _, e = io.ReadFull(io.NewSectionReader(f, p.PreviewStart, p.PreviewLength), data); e != nil {
		return nil, e
	}
	if _, e = jpeg.DecodeConfig(bytes.NewReader(data)); e != nil {
		return nil, e
	}
	return data, nil
}
