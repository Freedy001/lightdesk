package media

import (
	"context"
	"encoding/json"
	"math"
	"os/exec"
	"strings"
	"time"
)

// Details holds lazily loaded technical metadata for the preview inspector popover.
type Details struct {
	Width     int
	Height    int
	FrameRate float64
	Camera    string
}

// ReadExifDetails invokes ExifTool for a single photo or video and parses its
// oriented dimensions, frame rate, and camera/lens label.
func ReadExifDetails(ctx context.Context, tool, path string, fallbackOrient int) Details {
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
		return Details{}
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
		return Details{}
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
			w, h = ApplyOrientationSize(w, h, orient)
		}
	}
	var d Details
	d.Width, d.Height = w, h
	if row.VideoFrameRate > 0 && !math.IsNaN(row.VideoFrameRate) && !math.IsInf(row.VideoFrameRate, 0) {
		d.FrameRate = row.VideoFrameRate
	}
	d.Camera = FormatCameraLens(row.Make, row.Model, row.LensModel, row.LensID)
	return d
}

// FormatCameraLens joins camera make/model and lens metadata without duplicating the make prefix.
func FormatCameraLens(makeStr, model, lensModel, lensID string) string {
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
