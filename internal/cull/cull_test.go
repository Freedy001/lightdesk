package cull

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"lightdesk/internal/library"
)

func TestConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cull.json")
	if cfg, err := LoadConfig(path); err != nil || cfg != DefaultConfig() {
		t.Fatalf("missing config = %+v, %v", cfg, err)
	}
	for _, tc := range []struct {
		sensitivity Sensitivity
		distance    int
	}{
		{SensitivityStrict, 10},
		{SensitivityStandard, 16},
		{SensitivityLoose, 22},
		{"invalid", 16},
	} {
		cfg := Config{Sensitivity: tc.sensitivity}
		if cfg.MaxHammingDistance() != tc.distance {
			t.Fatalf("thresholds for %q = %d", cfg.Sensitivity, cfg.MaxHammingDistance())
		}
		data, err := MarshalConfig(cfg)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		cfg.Normalize()
		if got, err := LoadConfig(path); err != nil || got != cfg {
			t.Fatalf("round trip = %+v, %v, want %+v", got, err, cfg)
		}
	}
	if err := os.WriteFile(path, []byte(`{"sensitivity":"strict","autoRecommend":false}`), 0600); err != nil {
		t.Fatal(err)
	}
	want := DefaultConfig()
	want.Sensitivity, want.AutoRecommend = SensitivityStrict, false
	if got, err := LoadConfig(path); err != nil || got != want {
		t.Fatalf("partial config = %+v, %v, want %+v", got, err, want)
	}
	if err := os.WriteFile(path, []byte(`{"sensitivity": 3}`), 0600); err != nil {
		t.Fatal(err)
	}
	if got, err := LoadConfig(path); err == nil || got != DefaultConfig() {
		t.Fatalf("invalid config = %+v, %v", got, err)
	}

	// Custom Hamming distance persists and syncs sensitivity state.
	custom := DefaultConfig()
	custom.SetMaxHammingDistance(26)
	if custom.Sensitivity != SensitivityCustom || custom.MaxHammingDistance() != 26 {
		t.Fatalf("custom config = %+v", custom)
	}
	data, err := MarshalConfig(custom)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if got, err := LoadConfig(path); err != nil || got != custom {
		t.Fatalf("custom round trip = %+v, %v, want %+v", got, err, custom)
	}
	custom.ApplySensitivity(SensitivityStrict)
	if custom.Sensitivity != SensitivityStrict || custom.MaxHammingDistance() != 10 {
		t.Fatalf("apply preset failed: %+v", custom)
	}
}

func TestParseTakenTime(t *testing.T) {
	want := time.Date(2026, 12, 2, 12, 13, 14, 0, time.UTC)
	for _, tc := range []struct {
		taken string
		nanos time.Duration
	}{
		{"2026-12-02 12:13:14", 0},
		{"2026-12-02 12:13:14.123456789", 123456789},
		{"2026:12:02 12:13:14", 0},
		{"2026:12:02 12:13:14.5", 500 * time.Millisecond},
		{"2026-12-02T20:13:14+08:00", 0},
	} {
		if got, ok := ParseTakenTime(tc.taken); !ok || !got.Equal(want.Add(tc.nanos)) {
			t.Errorf("%q = %v, %t", tc.taken, got, ok)
		}
	}
	for _, taken := range []string{"", "0000:00:00 00:00:00", "2026-12-02"} {
		if _, ok := ParseTakenTime(taken); ok {
			t.Errorf("accepted invalid timestamp %q", taken)
		}
	}
}

func grayFrame(w, h int, value func(x, y int) uint8) *image.Gray {
	img := image.NewGray(image.Rect(10, 11, 10+w, 11+h))
	for y := range h {
		for x := range w {
			img.SetGray(10+x, 11+y, color.Gray{Y: value(x, y)})
		}
	}
	return img
}

func TestDHashAndAnalyzeImage(t *testing.T) {
	up := grayFrame(9, 8, func(x, _ int) uint8 { return uint8(20 * x) })
	down := grayFrame(9, 8, func(x, _ int) uint8 { return uint8(160 - 20*x) })
	upHash, downHash := ComputeDHash(up), ComputeDHash(down)
	if upHash != 0 || downHash != ^uint64(0) || HammingDistance(upHash, downHash) != 64 {
		t.Fatalf("opposite gradients hash to %016x and %016x", upHash, downHash)
	}
	flat := AnalyzeImage("flat", grayFrame(64, 64, func(_, _ int) uint8 { return 128 }))
	center := grayFrame(64, 64, func(x, y int) uint8 {
		if x >= 24 && x < 40 && y >= 24 && y < 40 {
			return uint8(64 + 128*((x+y)%2))
		}
		return 128
	})
	edge := grayFrame(64, 64, func(x, y int) uint8 {
		if x >= 2 && x < 18 && y >= 2 && y < 18 {
			return uint8(64 + 128*((x+y)%2))
		}
		return 128
	})
	sharp, peripheral := AnalyzeImage("center", center), AnalyzeImage("edge", edge)
	if flat.Sharpness != 0 || sharp.Sharpness <= peripheral.Sharpness || peripheral.Sharpness <= flat.Sharpness {
		t.Fatalf("sharpness flat=%v, center=%v, edge=%v", flat.Sharpness, sharp.Sharpness, peripheral.Sharpness)
	}
	for _, tc := range []struct {
		value  uint8
		reason string
	}{{7, "曝光偏暗"}, {249, "高光偏亮"}} {
		got := AnalyzeImage(tc.reason, grayFrame(8, 8, func(_, _ int) uint8 { return tc.value }))
		if got.Exposure >= flat.Exposure || got.Reason != tc.reason {
			t.Errorf("clipped frame = %+v", got)
		}
	}
	var data bytes.Buffer
	if err := jpeg.Encode(&data, center, nil); err != nil {
		t.Fatal(err)
	}
	got, err := AnalyzeJPEG("jpeg", data.Bytes())
	if err != nil || !got.Analyzed || !got.HasHash || got.PhotoID != "jpeg" ||
		got.Composite != 0.75*got.Sharpness+0.25*got.Exposure || got.Composite < 0 || got.Composite > 100 {
		t.Fatalf("JPEG analysis = %+v, %v", got, err)
	}
	if got, err := AnalyzeJPEG("bad", []byte("bad JPEG")); err == nil || got.Analyzed || got.HasHash {
		t.Fatalf("invalid JPEG analysis = %+v, %v", got, err)
	}
}

func TestGroupPhotosAndRank(t *testing.T) {
	// Adjacent photos with similar dHash group together regardless of time gap;
	// photos with distinct dHash or missing hash stay separate.
	photos := []library.Photo{
		{ID: "a", Taken: "2026-12-02 12:00:00"},
		{ID: "b", Taken: "2026-12-02 12:15:30"}, // 15 minutes later, still visually similar to a
		{ID: "video", Taken: "2026-12-02 12:15:31", Kind: library.VideoKind},
		{ID: "c", Taken: "2026-12-02 12:15:32"},
		{ID: "d", Taken: "2026-12-02 12:15:33"},
		{ID: "e", Taken: "2026-12-02 12:15:34"}, // unhashed: must NOT blindly merge with d
		{ID: "unknown"},
	}
	indices := []int{5, 4, 3, 2, 1, 0, 6}
	scores := map[string]FrameScore{
		"a": {HasHash: true, DHash: 0x0000, Sharpness: 80, Composite: 83},
		"b": {HasHash: true, DHash: 0x00ff, Sharpness: 25, Composite: 38},      // dist 8 from a -> grouped
		"c": {HasHash: true, DHash: 0x0000, Sharpness: 80, Composite: 83},      // dist 17 from d -> split
		"d": {HasHash: true, DHash: 0x1ffff, Sharpness: 60, Composite: 70},     // 17 bits set
	}
	cfg := DefaultConfig() // standard: MaxHamming = 16
	groups := GroupPhotos(photos, indices, cfg, scores)
	want := [][]int{{5}, {4}, {3}, {2}, {1, 0}, {6}}
	wantIDs := []string{"single:e", "single:d", "single:c", "single:video", "burst:b", "single:unknown"}
	if len(groups) != len(want) {
		t.Fatalf("groups = %+v", groups)
	}
	for i, group := range groups {
		if group.ID != wantIDs[i] || !slices.Equal(group.PhotoIndices, want[i]) {
			t.Errorf("group %d = %+v, want %s %v", i, group, wantIDs[i], want[i])
		}
	}
	if groups[4].RecommendedID != "a" || groups[4].Reasons["a"] != "推荐 · 焦点最锐" ||
		groups[4].Reasons["b"] != "略模糊" || groups[5].RecommendedID != "unknown" {
		t.Fatalf("recommendations = %+v", groups)
	}
	// Raising MaxHammingDistance to 18 merges d and c (dist 17) while still keeping unhashed e separate.
	cfg.SetMaxHammingDistance(18)
	if got := GroupPhotos(photos, []int{5, 4, 3}, cfg, scores); len(got) != 2 || !slices.Equal(got[1].PhotoIndices, []int{4, 3}) {
		t.Fatalf("custom hamming grouping = %+v", got)
	}
	cfg.AutoRecommend = false
	if got := GroupPhotos(photos, []int{1, 0}, cfg, scores); len(got) != 1 || got[0].RecommendedID != "b" {
		t.Fatalf("auto recommendation disabled = %+v", got)
	}
}
