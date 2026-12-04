package library

import (
	"context"
	"encoding/json"
	"image"
	"math"
	"os"
	"os/exec"
	"strings"
	"time"
)

// PhotoDetails holds lazily loaded technical metadata for the preview inspector popover.
type PhotoDetails struct {
	Width     int
	Height    int
	FrameRate float64
	Camera    string
}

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
			details.Width, details.Height = applyOrientationSize(cfg.Width, cfg.Height, p.Orientation)
		}
	}
	f.Close()

	if tool := Exiftool(); tool != "" {
		exifDetails := readSinglePhotoExif(ctx, tool, path, p.Orientation)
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

func readSinglePhotoExif(ctx context.Context, tool, path string, fallbackOrient int) PhotoDetails {
	cmdCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	args := []string{
		"-json", "-n",
		"-ImageWidth", "-ImageHeight",
		"-ExifImageWidth", "-ExifImageHeight",
		"-Orientation", "-Rotation",
		"-Make", "-Model", "-LensModel", "-LensID",
		"-VideoFrameRate",
		"-charset", "filename=UTF8",
		"--", path,
	}
	out, err := exec.CommandContext(cmdCtx, tool, args...).Output()
	if err != nil && len(out) == 0 {
		return PhotoDetails{}
	}
	var rows []struct {
		ImageWidth      int     `json:"ImageWidth"`
		ImageHeight     int     `json:"ImageHeight"`
		ExifImageWidth  int     `json:"ExifImageWidth"`
		ExifImageHeight int     `json:"ExifImageHeight"`
		Orientation     int     `json:"Orientation"`
		Rotation        int     `json:"Rotation"`
		Make            string  `json:"Make"`
		Model           string  `json:"Model"`
		LensModel       string  `json:"LensModel"`
		LensID          string  `json:"LensID"`
		VideoFrameRate  float64 `json:"VideoFrameRate"`
	}
	if err := json.Unmarshal(out, &rows); err != nil || len(rows) == 0 {
		return PhotoDetails{}
	}
	row := rows[0]
	w, h := row.ImageWidth, row.ImageHeight
	if w <= 0 || h <= 0 {
		w, h = row.ExifImageWidth, row.ExifImageHeight
	}
	orient := row.Orientation
	if orient == 0 {
		orient = fallbackOrient
	}
	if w > 0 && h > 0 {
		if row.Rotation == 90 || row.Rotation == 270 {
			w, h = h, w
		} else {
			w, h = applyOrientationSize(w, h, orient)
		}
	}
	var d PhotoDetails
	d.Width, d.Height = w, h
	if row.VideoFrameRate > 0 && !math.IsNaN(row.VideoFrameRate) && !math.IsInf(row.VideoFrameRate, 0) {
		d.FrameRate = row.VideoFrameRate
	}
	d.Camera = formatCameraLens(row.Make, row.Model, row.LensModel, row.LensID)
	return d
}

func applyOrientationSize(w, h, orient int) (int, int) {
	if orient >= 5 && orient <= 8 {
		return h, w
	}
	return w, h
}

func formatCameraLens(makeStr, model, lensModel, lensID string) string {
	makeStr = strings.TrimSpace(makeStr)
	model = strings.TrimSpace(model)
	lens := strings.TrimSpace(lensModel)
	if lens == "" {
		lens = strings.TrimSpace(lensID)
	}
	camera := model
	if camera == "" {
		camera = makeStr
	} else if makeStr != "" && !strings.Contains(strings.ToLower(camera), strings.ToLower(makeStr)) {
		camera = makeStr + " " + camera
	}
	switch {
	case camera != "" && lens != "":
		return camera + " · " + lens
	case camera != "":
		return camera
	default:
		return lens
	}
}
