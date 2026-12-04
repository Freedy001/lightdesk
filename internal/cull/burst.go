package cull

import (
	"bytes"
	"image"
	"image/jpeg"
	"math"
	"math/bits"
	"strings"
	"time"

	"golang.org/x/image/draw"

	"lightdesk/internal/library"
)

type FrameScore struct {
	PhotoID   string
	Sharpness float64
	Exposure  float64
	Composite float64
	DHash     uint64
	Reason    string
	HasHash   bool
	Analyzed  bool
}

type BurstGroup struct {
	ID            string
	PhotoIndices  []int
	RecommendedID string
	Reasons       map[string]string
}

func ParseTakenTime(taken string) (time.Time, bool) {
	taken = strings.TrimSpace(taken)
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02 15:04:05", "2006:01:02 15:04:05"} {
		// Go also accepts fractional seconds after the seconds field in EXIF layouts.
		if t, err := time.Parse(layout, taken); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

func ComputeDHash(img image.Image) uint64 {
	if img == nil || img.Bounds().Empty() {
		return 0
	}
	pixels := image.NewGray(image.Rect(0, 0, 9, 8))
	draw.BiLinear.Scale(pixels, pixels.Bounds(), img, img.Bounds(), draw.Src, nil)
	var hash uint64
	for y := range 8 {
		row := pixels.Pix[y*pixels.Stride:]
		for x := range 8 {
			hash <<= 1
			if row[x] > row[x+1] {
				hash |= 1
			}
		}
	}
	return hash
}

func HammingDistance(a, b uint64) int {
	return bits.OnesCount64(a ^ b)
}

func AnalyzeImage(photoID string, img image.Image) FrameScore {
	score := FrameScore{PhotoID: photoID}
	if img == nil || img.Bounds().Empty() {
		return score
	}
	score.DHash = ComputeDHash(img)
	score.HasHash, score.Analyzed = true, true

	// Keep the analysis resolution comparable across originals and previews.
	const analysisSide = 256
	bounds := img.Bounds()
	w, h := bounds.Dx(), bounds.Dy()
	if side := max(w, h); side > analysisSide {
		w, h = max(1, w*analysisSide/side), max(1, h*analysisSide/side)
	}
	pixels := image.NewGray(image.Rect(0, 0, w, h))
	draw.BiLinear.Scale(pixels, pixels.Bounds(), img, bounds, draw.Src, nil)

	var histogram [256]int
	var weight, sum, sumSquares float64
	for y := range h {
		for x := range w {
			i := y*w + x
			luma := pixels.Pix[i]
			histogram[luma]++
			if x == 0 || x == w-1 || y == 0 || y == h-1 {
				continue
			}
			laplacian := float64(int(pixels.Pix[i-1]) + int(pixels.Pix[i+1]) +
				int(pixels.Pix[i-w]) + int(pixels.Pix[i+w]) - 4*int(luma))
			pixelWeight := 1.0
			if cx, cy := (float64(x)+0.5)/float64(w), (float64(y)+0.5)/float64(h); cx >= 0.2 && cx < 0.8 && cy >= 0.2 && cy < 0.8 {
				pixelWeight = 3
			}
			weight += pixelWeight
			sum += pixelWeight * laplacian
			sumSquares += pixelWeight * laplacian * laplacian
		}
	}
	if weight > 0 {
		mean := sum / weight
		variance := max(0, sumSquares/weight-mean*mean)
		score.Sharpness = 100 * variance / (variance + 1500)
	}

	var dark, bright int
	for _, count := range histogram[:8] {
		dark += count
	}
	for _, count := range histogram[249:] {
		bright += count
	}
	darkRatio, brightRatio := float64(dark)/float64(w*h), float64(bright)/float64(w*h)
	clipped := max(0, darkRatio-0.02) + max(0, brightRatio-0.02)
	score.Exposure = 100 * max(0, 1-1.4*clipped)
	score.Composite = 0.75*score.Sharpness + 0.25*score.Exposure
	score.Reason = "画面均衡"
	if max(darkRatio, brightRatio) >= 0.10 {
		if darkRatio > brightRatio {
			score.Reason = "曝光偏暗"
		} else {
			score.Reason = "高光偏亮"
		}
	}
	return score
}

func AnalyzeJPEG(photoID string, jpegBytes []byte) (FrameScore, error) {
	img, err := jpeg.Decode(bytes.NewReader(jpegBytes))
	if err != nil {
		return FrameScore{PhotoID: photoID}, err
	}
	return AnalyzeImage(photoID, img), nil
}

func GroupPhotos(photos []library.Photo, indices []int, cfg Config, scores map[string]FrameScore) []BurstGroup {
	hashLimit := cfg.MaxHammingDistance()
	var groups []BurstGroup
	var previousVideo bool
	var previousScore FrameScore
	for _, index := range indices {
		if index < 0 || index >= len(photos) {
			continue
		}
		photo := photos[index]
		video := cfg.SkipVideos && photo.IsVideo()
		score := scores[photo.ID]
		hasVisualMatch := score.HasHash && previousScore.HasHash &&
			HammingDistance(score.DHash, previousScore.DHash) <= hashLimit
		if len(groups) > 0 && !video && !previousVideo && hasVisualMatch {
			group := &groups[len(groups)-1]
			group.PhotoIndices = append(group.PhotoIndices, index)
		} else {
			groups = append(groups, BurstGroup{PhotoIndices: []int{index}})
		}
		previousVideo, previousScore = video, score
	}
	for i := range groups {
		group := &groups[i]
		firstID := photos[group.PhotoIndices[0]].ID
		group.ID = "single:" + firstID
		if len(group.PhotoIndices) > 1 {
			group.ID = "burst:" + firstID
		}
		if cfg.AutoRecommend {
			RankGroup(photos, group, scores)
		} else {
			rankGroup(photos, group, scores, false)
		}
	}
	return groups
}

func RankGroup(photos []library.Photo, group *BurstGroup, scores map[string]FrameScore) {
	rankGroup(photos, group, scores, true)
}

func rankGroup(photos []library.Photo, group *BurstGroup, scores map[string]FrameScore, autoRecommend bool) {
	if group == nil {
		return
	}
	group.RecommendedID = ""
	group.Reasons = make(map[string]string)
	var best FrameScore
	var haveFirst, haveScore bool
	minSharpness, maxSharpness := math.Inf(1), math.Inf(-1)
	for _, index := range group.PhotoIndices {
		if index < 0 || index >= len(photos) {
			continue
		}
		id := photos[index].ID
		if !haveFirst {
			group.RecommendedID, haveFirst = id, true
		}
		if score, ok := scores[id]; ok {
			minSharpness = min(minSharpness, score.Sharpness)
			maxSharpness = max(maxSharpness, score.Sharpness)
			if !haveScore || score.Composite > best.Composite {
				best, haveScore = score, true
				if autoRecommend {
					group.RecommendedID = id
				}
			}
		}
	}
	for _, index := range group.PhotoIndices {
		if index < 0 || index >= len(photos) {
			continue
		}
		id := photos[index].ID
		score, ok := scores[id]
		if !ok {
			group.Reasons[id] = "待分析"
			continue
		}
		sharpnessGap := (maxSharpness - score.Sharpness) / max(15, maxSharpness-minSharpness)
		reason := score.Reason
		if reason != "曝光偏暗" && reason != "高光偏亮" {
			switch {
			case len(group.PhotoIndices) == 1:
				reason = "画面均衡"
			case autoRecommend && id == group.RecommendedID:
				reason = "画面均衡"
				if minSharpness < maxSharpness && sharpnessGap == 0 {
					reason = "焦点最锐"
				}
			case sharpnessGap >= 0.4:
				reason = "略模糊"
			default:
				reason = "锐度接近"
			}
		}
		if autoRecommend && id == group.RecommendedID {
			reason = "推荐 · " + reason
		}
		group.Reasons[id] = reason
	}
}
