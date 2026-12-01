package server

import (
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"lightdesk/internal/server/platform"
)

func TestLocalVideoScanCoverAndCopy(t *testing.T) {
	if os.Getenv("LIGHTDESK_TEST_NATIVE_VIDEO") != "1" {
		t.Skip("set LIGHTDESK_TEST_NATIVE_VIDEO=1 to exercise the macOS video decoder")
	}
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg is required to generate H.264 and HEVC fixtures")
	}
	dir := t.TempDir()
	encode := func(args ...string) {
		t.Helper()
		base := []string{"-nostdin", "-hide_banner", "-loglevel", "error"}
		if out, err := exec.CommandContext(t.Context(), ffmpeg, append(base, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("generate video: %v\n%s", err, out)
		}
	}
	h264 := filepath.Join(dir, "landscape.mp4")
	encode("-f", "lavfi", "-i", "color=c=blue:s=160x96:r=10:d=2", "-c:v", "libx264", h264)
	encode("-display_rotation", "90", "-i", h264, "-c", "copy", filepath.Join(dir, "rotated.mp4"))
	encode("-f", "lavfi", "-i", "color=c=red:s=96x160:r=10:d=2", "-c:v", "libx265",
		"-x265-params", "log-level=error:pools=1", "-tag:v", "hvc1", filepath.Join(dir, "portrait.mov"))
	corrupt := filepath.Join(dir, "broken.mov")
	if err := os.WriteFile(corrupt, []byte("malformed video"), 0600); err != nil {
		t.Fatal(err)
	}

	library := New(t.TempDir())
	report := func(Progress) {}
	result, err := library.Scan(t.Context(), dir, report)
	if err != nil || len(result.Photos) != 4 {
		t.Fatalf("scan: %+v, %v", result, err)
	}
	var valid []string
	for _, p := range result.Photos {
		if !p.IsVideo() {
			t.Fatalf("not recognized as a video: %+v", p)
		}
		path, err := library.VideoPath(p.ID)
		if err != nil || path != p.Path {
			t.Fatalf("preview path = %q, %v, want %q", path, err, p.Path)
		}
		if p.Name == "broken.mov" {
			if _, err := platform.VideoCover(path, 160); err == nil {
				t.Fatal("expected native cover error for a damaged movie")
			}
			continue
		}
		if math.Abs(p.Duration-2) > 0.01 {
			t.Fatalf("%s duration = %f, want 2s", p.Name, p.Duration)
		}
		thumb, err := library.GridThumbnail(t.Context(), p.ID, 160)
		if err != nil {
			t.Fatalf("%s cover: %v", p.Name, err)
		}
		bounds := thumb.Bounds()
		if landscape := bounds.Dx() > bounds.Dy(); landscape != (p.Name == "landscape.mp4") {
			t.Fatalf("%s cover has wrong orientation: %v", p.Name, bounds)
		}
		valid = append(valid, p.ID)
	}
	if _, indexed := library.SearchSnapshot(); len(indexed) != 0 {
		t.Fatalf("video files in image index: %v", indexed)
	}
	if copied, err := library.Copy(t.Context(), valid, t.TempDir(), false, report); err != nil || copied.Copied != 3 {
		t.Fatalf("copy: %+v, %v", copied, err)
	}

	cached, err := New(library.cache).Scan(t.Context(), dir, report)
	if err != nil || cached.CacheHits < len(valid) {
		t.Fatalf("cached scan: %+v, %v", cached, err)
	}
	for _, p := range cached.Photos {
		if p.Name != "broken.mov" && math.Abs(p.Duration-2) > 0.01 {
			t.Fatalf("cached %s duration = %f, want 2s", p.Name, p.Duration)
		}
	}
}
