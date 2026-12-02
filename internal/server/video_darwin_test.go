package server

import (
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/ebitengine/purego/objc"
	"github.com/egoist/mygo"
	_ "github.com/egoist/mygo/native"
	"github.com/egoist/mygo/ui"
	"lightdesk/internal/server/platform"
)

func TestMain(m *testing.M) {
	if os.Getenv("LIGHTDESK_TEST_NATIVE_VIDEO_WINDOW") != "1" {
		os.Exit(m.Run())
	}
	// Keep AppKit on the process's main thread while testing drives it.
	mygo.App.SetActivationPolicy(mygo.ActivationPolicyAccessory)
	mygo.App.OnWindowAllClosed(func() {})
	code := make(chan int, 1)
	startup := time.AfterFunc(15*time.Second, func() {
		fmt.Fprintln(os.Stderr, "AppKit test window environment did not finish launching")
		os.Exit(1)
	})
	mygo.App.WhenReady(func() {
		startup.Stop()
		go func() {
			code <- m.Run()
			mygo.App.Quit()
		}()
	})
	if err := mygo.App.Run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	select {
	case status := <-code:
		os.Exit(status)
	default:
		os.Exit(1)
	}
}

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

func TestNativeVideoPlaybackWaitsForDisplay(t *testing.T) {
	if os.Getenv("LIGHTDESK_TEST_NATIVE_VIDEO_WINDOW") != "1" {
		t.Skip("set LIGHTDESK_TEST_NATIVE_VIDEO_WINDOW=1 to exercise playback in a macOS window")
	}
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg is required to generate playback fixtures")
	}
	dir := t.TempDir()
	movie, audio := filepath.Join(dir, "movie.mp4"), filepath.Join(dir, "audio.mov")
	out, err := exec.CommandContext(t.Context(), ffmpeg, "-nostdin", "-hide_banner", "-loglevel", "error",
		"-f", "lavfi", "-i", "color=c=blue:s=160x96:r=30:d=4",
		"-f", "lavfi", "-i", "sine=frequency=440:duration=4",
		"-map", "0:v:0", "-map", "1:a:0", "-c:v", "libx264", "-c:a", "aac", movie,
		"-map", "1:a:0", "-c:a", "aac", audio).CombinedOutput()
	if err != nil {
		t.Fatalf("generate fixtures: %v\n%s", err, out)
	}

	var view *platform.VideoView
	var window *mygo.Window
	mounted := false // main thread only
	mygo.RunOnMain(func() {
		view, err = platform.NewVideoView()
		if err == nil {
			window = mygo.NewWindow(mygo.WindowOptions{
				Title: "Lightdesk Video Test", Width: 360, Height: 240,
				Content: ui.View(func(c *ui.Context) {
					if mounted {
						ui.NativeView(c, view).Fill()
					}
				}),
			})
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		mygo.RunOnMain(func() {
			window.Close()
			view.Close()
		})
	})
	prepare := func(path string) {
		t.Helper()
		mygo.RunOnMain(func() {
			err = view.Prepare(path, nil, window.NativeHandle(), nil, nil)
			if err == nil {
				view.SetMuted(true)
			}
		})
		if err != nil {
			t.Fatal(err)
		}
	}

	type observation struct {
		ready, display, playing bool
		position, duration      float64
		err                     error
	}
	sample := func() (s observation) {
		mygo.RunOnMain(func() {
			s.ready, s.err = view.Status()
			s.display = objc.Send[bool](objc.ID(view.NativeView()), objc.RegisterName("isReadyForDisplay"))
			s.playing, s.position, s.duration, _ = view.PlaybackState()
		})
		if s.err != nil {
			t.Fatal(s.err)
		}
		return s
	}
	waitFor := func(label string, check func(observation) bool) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for {
			s := sample()
			if check(s) {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("waiting for %s: %+v", label, s)
			}
			time.Sleep(16 * time.Millisecond)
		}
	}
	checkPaused := func(s observation) {
		t.Helper()
		if s.playing || s.position != 0 {
			t.Fatalf("prepared playback advanced: %+v", s)
		}
	}

	prepare(movie)
	var earlyStart bool
	mygo.RunOnMain(func() {
		earlyStart = view.Start()
		view.Toggle()
	})
	if earlyStart {
		t.Fatal("unmounted player accepted Start")
	}
	waitFor("detached item duration", func(s observation) bool {
		checkPaused(s)
		if s.ready {
			t.Fatalf("unmounted video reported ready: %+v", s)
		}
		return s.duration > 0
	})

	mygo.RunOnMain(func() {
		mounted = true
		window.Invalidate()
	})
	waitForFirstFrame := func() {
		waitFor("paused first video frame", func(s observation) bool {
			checkPaused(s)
			if s.ready && !s.display {
				t.Fatalf("video was ready before its first frame: %+v", s)
			}
			return s.ready
		})
	}
	waitForFirstFrame()

	// Cancel after the first frame but before autoplay. A stale start must
	// leave the player stopped, including during replacement.
	mygo.RunOnMain(func() {
		view.Stop()
		earlyStart = view.Start()
	})
	if earlyStart || sample().ready {
		t.Fatal("stopped player accepted a stale start")
	}
	prepare(movie)
	waitForFirstFrame()
	start := func() {
		t.Helper()
		var started bool
		mygo.RunOnMain(func() { started = view.Start() })
		if !started {
			t.Fatal("ready item refused to start")
		}
		waitFor("advancing playback", func(s observation) bool { return s.playing && s.position > 0 })
	}
	start()

	prepare(audio)
	waitFor("ready audio-only item", func(s observation) bool {
		checkPaused(s)
		if s.display {
			t.Fatalf("audio-only item reported a video frame: %+v", s)
		}
		return s.ready
	})
	start()
}
