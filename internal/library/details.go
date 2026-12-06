package library

import (
	"context"
	"image"
	"os"

	"lightdesk/internal/library/media"
)

// PhotoDetails holds lazily loaded technical metadata for the preview inspector popover.
type PhotoDetails = media.Details

// PhotoDetails reads original dimensions and EXIF camera/lens metadata for a single photo.
func (l *Library) PhotoDetails(ctx context.Context, id string) (PhotoDetails, error) {
	if err := ctx.Err(); err != nil {
		return PhotoDetails{}, err
	}
	root, p, ok := l.previewPhoto(id)
	if !ok {
		return PhotoDetails{}, os.ErrNotExist
	}
	f, err := source(root, p)
	if err != nil {
		return PhotoDetails{}, err
	}
	path := f.Name()

	var details PhotoDetails
	if p.Width > 0 && p.Height > 0 {
		details.Width, details.Height = p.Width, p.Height
	}
	if !p.IsVideo() && (details.Width == 0 || details.Height == 0) {
		if cfg, _, cfgErr := image.DecodeConfig(f); cfgErr == nil && cfg.Width > 0 && cfg.Height > 0 {
			details.Width, details.Height = media.ApplyOrientationSize(cfg.Width, cfg.Height, p.Orientation)
		}
	}
	f.Close()

	if tool := Exiftool(); tool != "" {
		exifDetails := media.ReadExifDetails(ctx, tool, path, p.Orientation)
		if exifDetails.Width > 0 && exifDetails.Height > 0 {
			details.Width, details.Height = exifDetails.Width, exifDetails.Height
		}
		if exifDetails.FrameRate > 0 {
			details.FrameRate = exifDetails.FrameRate
		}
		if exifDetails.Camera != "" {
			details.Camera = exifDetails.Camera
		}
	}
	return details, ctx.Err()
}
