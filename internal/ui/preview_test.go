package ui

import (
	"context"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"lightdesk/internal/library"
	"lightdesk/internal/ui/state"
)

func TestPreviewWheelZoomDoubleClickAndDragPan(t *testing.T) {
	a := state.New(t.Context(), nil)
	photos := []library.Photo{
		{ID: "p1", Name: "DSC00001.jpg", Path: "/photos/DSC00001.jpg", Date: "2026-10-25", Taken: "2026-10-25 12:00:00", DateSource: "EXIF 拍摄时间", Kind: "JPEG", Size: 10 << 20},
		{ID: "p2", Name: "DSC00002.jpg", Path: "/photos/DSC00002.jpg", Date: "2026-10-25", Taken: "2026-10-25 12:01:00", DateSource: "EXIF 拍摄时间", Kind: "JPEG", Size: 10 << 20},
	}
	img := image.NewRGBA(image.Rect(0, 0, 1200, 800))
	for y := range 800 {
		for x := range 1200 {
			img.SetRGBA(x, y, color.RGBA{R: 70, G: 110, B: 170, A: 255})
		}
	}
	bmp := ui.NewBitmap(img)
	a.SetLibrary(library.Result{Root: "/photos", Photos: photos})
	a.Thumbnails.Put(photos[0].ID, bmp)
	a.Thumbnails.Put(photos[1].ID, bmp)

	tt := ui.NewTesterWith(rootView(a), 1400, 920, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	a.OpenPreview(a.Filtered[0], 0)
	// Thumbnail placeholder should be shown immediately before full image finishes.
	if a.PreviewBitmap() == nil {
		t.Fatal("expected cached grid thumbnail placeholder immediately on OpenPreview")
	}
	a.Preview.Image = bmp
	tt.Frame()
	tt.Advance(time.Second)

	panel, ok := tt.AccessByRole(ui.RoleDialog, "照片预览")
	if !ok {
		t.Fatal("missing preview dialog")
	}
	if panel.Bounds.W != 1400 || panel.Bounds.H != 920 {
		t.Fatalf("preview dialog size = %.0fx%.0f, want full window 1400x920", panel.Bounds.W, panel.Bounds.H)
	}
	if tt.HasText("EXIF 拍摄时间") {
		t.Fatal("preview header should not show DateSource text")
	}
	cx, cy := panel.Bounds.X+panel.Bounds.W/2, panel.Bounds.Y+panel.Bounds.H/2

	// 1. Mouse wheel up zooms in; wheel down zooms back out.
	tt.Wheel(cx, cy, 0, -120)
	tt.Frame()
	if a.Preview.Zoom <= 1.2 {
		t.Fatalf("wheel up did not zoom in: zoom = %.2f", a.Preview.Zoom)
	}
	// The zoomed photo should keep its color all the way to both window edges.
	frame := tt.Image()
	sampleX := int(panel.Bounds.X + panel.Bounds.W/4)
	for _, y := range []int{8, frame.Bounds().Dy() - 9} {
		if got, want := frame.RGBAAt(sampleX, y), img.RGBAAt(0, 0); got != want {
			t.Errorf("zoomed photo edge at y=%d = %v, want %v", y, got, want)
		}
	}
	zoomedIn := a.Preview.Zoom
	tt.Wheel(cx, cy, 0, 120)
	tt.Frame()
	if a.Preview.Zoom >= zoomedIn {
		t.Fatalf("wheel down did not zoom out: zoom = %.2f (was %.2f)", a.Preview.Zoom, zoomedIn)
	}

	// 2. Reset via double-click toggle: when at 1x, double-click zooms in to 2.5x.
	a.ResetPreviewView()
	tt.Frame()
	tt.ClickAt(cx+60, cy-40)
	tt.ClickAt(cx+60, cy-40)
	tt.Frame()
	if a.Preview.Zoom < 2.4 {
		t.Fatalf("double-click did not zoom in: zoom = %.2f", a.Preview.Zoom)
	}
	if a.Preview.PanX == 0 && a.Preview.PanY == 0 {
		t.Fatal("double-click off-center should anchor pan toward clicked point")
	}

	// 3. Single-button mouse drag pans the zoomed image.
	panBeforeX, panBeforeY := a.Preview.PanX, a.Preview.PanY
	tt.Advance(600 * time.Millisecond) // avoid counting as triple-click
	tt.Press(cx, cy)
	tt.Move(cx+80, cy+50)
	if !a.Preview.Panning {
		t.Fatal("expected Panning=true during pointer drag")
	}
	tt.Release(cx+80, cy+50)
	tt.Frame()
	if a.Preview.Panning {
		t.Fatal("expected Panning=false after release")
	}
	if a.Preview.PanX == panBeforeX && a.Preview.PanY == panBeforeY {
		t.Fatalf("drag did not pan image: pan = (%.1f, %.1f)", a.Preview.PanX, a.Preview.PanY)
	}

	// 4. Double-click while zoomed resets back to 1x fit.
	tt.Advance(600 * time.Millisecond)
	tt.ClickAt(cx, cy)
	tt.ClickAt(cx, cy)
	tt.Frame()
	if a.Preview.Zoom != state.PreviewMinZoom || a.Preview.PanX != 0 || a.Preview.PanY != 0 {
		t.Fatalf("second double-click did not reset view: zoom=%.2f pan=(%.1f,%.1f)", a.Preview.Zoom, a.Preview.PanX, a.Preview.PanY)
	}

	// 5. Stepping to next photo resets zoom/pan.
	tt.Wheel(cx, cy, 0, -160)
	tt.Frame()
	tt.Key(0, ui.KeyRight)
	tt.Frame()
	if a.Preview.Photo != a.Filtered[1] || a.Preview.Zoom != state.PreviewMinZoom {
		t.Fatalf("step preview failed to reset zoom: photo=%d want=%d zoom=%.2f", a.Preview.Photo, a.Filtered[1], a.Preview.Zoom)
	}
}

func TestPreviewCacheInstantReopenAndPrefetch(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a := state.New(ctx, library.New(t.TempDir()))
	updates := make(chan func(), 64)
	a.Update = func(fn func()) { updates <- fn }

	source := nativePhotoFixture(t)
	a.Scan(source)
	waitFor := func(done func() bool) {
		t.Helper()
		deadline := time.NewTimer(10 * time.Second)
		defer deadline.Stop()
		for !done() {
			select {
			case fn := <-updates:
				fn()
			case <-deadline.C:
				t.Fatal("timed out waiting for preview update")
			}
		}
	}
	waitFor(func() bool { return a.Task == "" })

	// Open photo 0 and wait for decode + prefetch of photo 1.
	a.OpenPreview(a.Filtered[0], 0)
	waitFor(func() bool { return a.Preview.Image != nil })

	// Close and reopen photo 0: must hit LRU cache synchronously (instant).
	a.ClosePreview()
	a.OpenPreview(a.Filtered[0], 0)
	if a.Preview.Image == nil {
		t.Fatal("reopening cached photo was not instantaneous")
	}

	// Drain prefetch updates briefly, then step to photo 1.
	drainDeadline := time.NewTimer(2 * time.Second)
	defer drainDeadline.Stop()
	for len(updates) > 0 {
		(<-updates)()
	}
	a.StepPreview(1)
	waitFor(func() bool { return a.Preview.Image != nil })
	a.ClosePreview()
}

func makePreviewTestBitmap(w, h int, c color.RGBA) *ui.Bitmap {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetRGBA(x, y, c)
		}
	}
	return ui.NewBitmap(img)
}

func TestPreviewRedesignedChromeMetaFilmstripAndPureMode(t *testing.T) {
	a := state.New(t.Context(), nil)
	photos := []library.Photo{
		{ID: "p1", Name: "DSC04821.ARW", Path: "/Volumes/Card/DCIM/DSC04821.ARW", Date: "2026-10-25", Taken: "2026-10-25 17:42:18", DateSource: "EXIF 拍摄时间", Kind: "RAW", Size: 62 << 20},
		{ID: "p2", Name: "DSC04839.JPG", Path: "/Volumes/Card/DCIM/DSC04839.JPG", Date: "2026-10-25", Taken: "2026-10-25 18:19:04", DateSource: "EXIF 拍摄时间", Kind: "JPEG", Size: 14 << 20},
		{ID: "p3", Name: "IMG_2940.HEIC", Path: "/Volumes/Card/DCIM/IMG_2940.HEIC", Date: "2026-10-26", Taken: "2026-10-26 09:14:52", DateSource: "EXIF 拍摄时间", Kind: "HEIC", Size: 4 << 20},
	}
	bmp := makePreviewTestBitmap(1200, 800, color.RGBA{R: 70, G: 110, B: 170, A: 255})
	a.SetLibrary(library.Result{Root: "/Volumes/Card", Photos: photos})
	for _, p := range photos {
		a.Thumbnails.Put(p.ID, bmp)
	}

	tt := ui.NewTesterWith(rootView(a), 1400, 920, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	a.OpenPreview(a.Filtered[0], 0)
	a.Preview.Image = bmp
	tt.Frame()
	tt.Advance(time.Second)

	// 1. Redesigned safe insets: top=0 (photo covers top bar), bottom=54, side=16.
	if a.Preview.TopInset != 0 || a.Preview.BottomInset != 54 || a.Preview.SideInset != 16 {
		t.Fatalf("insets = (%.0f, %.0f, %.0f), want (0, 54, 16)", a.Preview.TopInset, a.Preview.BottomInset, a.Preview.SideInset)
	}
	normalRect := a.PreviewImageRect(1400, 920, bmp)
	if normalRect.Y != 0 {
		t.Fatalf("normal 3:2 photo should fill right up to top edge (Y=0), got %+v", normalRect)
	}

	// 2. Top Time-Only Capsule shows short time (metadata popover stays closed at rest).
	if !tt.HasText("2026-10-26 09:14") {
		t.Fatalf("expected short time in top capsule, texts=%q", tt.Texts())
	}
	if _, ok := tt.Find("文件详情"); ok {
		t.Fatal("metadata popover should stay closed until top capsule is clicked")
	}
	if tt.HasText("EXIF 拍摄时间") {
		t.Fatalf("DateSource should never appear in preview, texts=%q", tt.Texts())
	}

	// 3. Bottom Loupe Dock is compact and content-hugging, not full-width.
	dock, ok := tt.AccessByRole(ui.RoleToolbar, "预览操作栏")
	if !ok {
		t.Fatal("missing bottom Loupe Dock toolbar")
	}
	if dock.Bounds.W > 520 || dock.Bounds.H > 40 {
		t.Fatalf("Loupe Dock should be compact 36px pill, got %+v", dock.Bounds)
	}
	if dock.Bounds.Y+dock.Bounds.H < 900 {
		t.Fatalf("Loupe Dock should sit near bottom edge, got %+v", dock.Bounds)
	}

	// 4. Open Metadata Popover via top capsule click and verify details.
	if err := tt.Click("查看文件详情"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !a.Preview.MetaOpen {
		t.Fatal("clicking top time capsule did not open metadata popover")
	}
	for _, want := range []string{"IMG_2940.HEIC", "HEIC", "2026-10-26 09:14:52", "1200 × 800", "/Volumes/Card/DCIM"} {
		if !tt.HasText(want) {
			t.Fatalf("metadata popover missing %q, texts=%q", want, tt.Texts())
		}
	}
	// Escape closes metadata popover first without closing preview.
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if a.Preview.MetaOpen || !a.Preview.Open {
		t.Fatalf("Escape should close metadata popover only: metaOpen=%v open=%v", a.Preview.MetaOpen, a.Preview.Open)
	}

	// 5. Open Mini-Filmstrip via 'G' shortcut, jump to second photo, keep filmstrip open.
	tt.Key(0, ui.KeyG)
	tt.Frame()
	if !a.Preview.FilmstripOpen {
		t.Fatal("pressing G did not open mini-filmstrip")
	}
	if _, ok := tt.AccessByRole(ui.RoleList, "快速切换照片"); !ok {
		t.Fatal("mini-filmstrip list missing when FilmstripOpen=true")
	}
	secondPhoto := a.Photos[a.Filtered[1]]
	if err := tt.Click(secondPhoto.Name); err != nil {
		t.Fatalf("clicking filmstrip thumbnail failed: %v", err)
	}
	tt.Frame()
	if a.Preview.At != 1 || a.Preview.Photo != a.Filtered[1] || !a.Preview.FilmstripOpen {
		t.Fatalf("filmstrip jump failed: at=%d photo=%d open=%v", a.Preview.At, a.Preview.Photo, a.Preview.FilmstripOpen)
	}
	// Escape closes filmstrip without closing preview.
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if a.Preview.FilmstripOpen || !a.Preview.Open {
		t.Fatalf("Escape should close filmstrip only: filmstrip=%v open=%v", a.Preview.FilmstripOpen, a.Preview.Open)
	}

	// 6. Selection culling via 'S' shortcut updates selection, badge, and transient toast.
	tt.Key(0, ui.KeyS)
	tt.Frame()
	if !a.IsSelected(a.Preview.Photo) {
		t.Fatal("pressing S did not select current photo")
	}
	if !tt.HasText("已选") || !tt.HasText("已选择 "+secondPhoto.Name) {
		t.Fatalf("expected selected pill & toast, texts=%q", tt.Texts())
	}
	tt.Advance(2 * time.Second)
	tt.Frame()
	if a.Preview.ToastText != "" {
		t.Fatalf("expected feedback toast to auto-dismiss after 1.6s, still %q", a.Preview.ToastText)
	}

	// 7. Flank edge chevron wakes near right edge and steps to next photo.
	if _, ok := tt.Find("快捷下一张"); ok {
		t.Fatal("edge chevron should stay hidden at rest")
	}
	tt.Move(1350, 460)
	tt.Frame()
	if _, ok := tt.Find("快捷下一张"); !ok {
		t.Fatal("right edge chevron did not appear when pointer approached right flank")
	}
	if err := tt.Click("快捷下一张"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.Preview.At != 2 {
		t.Fatalf("clicking right edge chevron did not advance: at=%d", a.Preview.At)
	}

	// 8. Pure Fullscreen mode via 'H' expands photo full-bleed (0/0/0) and Escape exits it first.
	a.Preview.Image = bmp
	tt.Key(0, ui.KeyH)
	tt.Frame()
	if !a.Preview.Pure {
		t.Fatal("pressing H did not activate Pure Fullscreen")
	}
	if a.Preview.TopInset != 0 || a.Preview.BottomInset != 0 || a.Preview.SideInset != 0 {
		t.Fatalf("Pure mode insets = (%.0f, %.0f, %.0f), want (0, 0, 0)", a.Preview.TopInset, a.Preview.BottomInset, a.Preview.SideInset)
	}
	pureRect := a.PreviewImageRect(1400, 920, bmp)
	if pureRect.W*pureRect.H <= normalRect.W*normalRect.H {
		t.Fatalf("Pure mode photo area should grow: pure=%+v normal=%+v", pureRect, normalRect)
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if a.Preview.Pure || !a.Preview.Open {
		t.Fatalf("Escape should exit Pure mode first: pure=%v open=%v", a.Preview.Pure, a.Preview.Open)
	}

	// 9. Final Escape dismisses preview dialog cleanly.
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if a.Preview.Open {
		t.Fatal("final Escape did not close preview")
	}
}

func TestPreviewVideoInlineDockControls(t *testing.T) {
	a := state.New(t.Context(), nil)
	photos := []library.Photo{
		{ID: "v1", Name: "C0194.MP4", Path: "/Volumes/Card/CLIP/C0194.MP4", Date: "2026-10-26", Taken: "2026-10-26 17:58:11", Kind: library.VideoKind, Duration: 84, Size: 186 << 20},
	}
	cover := makePreviewTestBitmap(640, 360, color.RGBA{R: 40, G: 60, B: 90, A: 255})
	a.SetLibrary(library.Result{Root: "/Volumes/Card", Photos: photos})
	a.Thumbnails.Put("v1", cover)

	tt := ui.NewTesterWith(rootView(a), 1200, 800, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	a.OpenPreview(a.Filtered[0], 0)
	tt.Frame()

	// Video mode hides zoom controls and displays inline scrubber + time readout + mute + center play.
	if _, ok := tt.Find("重置缩放"); ok {
		t.Fatal("zoom reset control should be hidden in video preview mode")
	}
	if !tt.HasText("00:00 / 01:24") {
		t.Fatalf("expected inline video duration readout, texts=%q", tt.Texts())
	}
	if _, ok := tt.Find("播放视频"); !ok {
		t.Fatal("expected translucent center Play button while video is paused")
	}

	// Space toggles video playback instead of closing preview.
	tt.Key(0, ui.KeySpace)
	tt.Frame()
	if !a.Preview.Open || !a.Preview.VideoPlaying {
		t.Fatalf("Space on video should start playback without closing: open=%v playing=%v", a.Preview.Open, a.Preview.VideoPlaying)
	}
	if _, ok := tt.Find("播放视频"); ok {
		t.Fatal("center Play button should hide while video is playing")
	}

	// Clicking midpoint of scrubber seeks near 50% duration.
	scrub, ok := tt.AccessByRole(ui.RoleSlider, "视频进度")
	if !ok {
		t.Fatal("missing inline video scrubber slider")
	}
	tt.ClickAt(scrub.Bounds.X+scrub.Bounds.W/2, scrub.Bounds.Y+scrub.Bounds.H/2)
	tt.Frame()
	if a.Preview.VideoTime < 35 || a.Preview.VideoTime > 49 {
		t.Fatalf("scrubber click did not seek near midpoint: time=%.1f", a.Preview.VideoTime)
	}

	// Mute button toggles VideoMuted.
	if err := tt.Click("静音切换"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !a.Preview.VideoMuted {
		t.Fatal("clicking mute button did not mute video")
	}

	// Metadata popover shows video duration + size.
	tt.Key(0, ui.KeyI)
	tt.Frame()
	if !tt.HasText("时长与大小") || !tt.HasText("C0194.MP4") {
		t.Fatalf("video metadata popover missing expected fields, texts=%q", tt.Texts())
	}
}

func TestPreviewVideoPreparingKeepsCoverAndBlocksPlayback(t *testing.T) {
	a := state.New(t.Context(), nil)
	video := library.Photo{ID: "video", Name: "video.mp4", Kind: library.VideoKind}
	a.SetLibrary(library.Result{Photos: []library.Photo{video}})
	cover := makePreviewTestBitmap(320, 180, color.RGBA{R: 220, G: 20, B: 20, A: 255})
	a.Thumbnails.Put(video.ID, cover)

	// Supply a window so the preview follows its real loading UI. With no
	// Update callback it stays in preparation for this headless test.
	a.Window = &mygo.Window{}
	a.OpenPreview(0, 0)
	tt := ui.NewTesterWith(rootView(a), 1200, 800, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()
	tt.Advance(time.Second)
	if !tt.HasText("正在准备视频…") || a.Preview.Placeholder != cover {
		t.Fatal("preparing video should show the cached cover and loading indicator")
	}
	if px := tt.Image().RGBAAt(350, 320); px.A != 255 || px.R <= px.G {
		t.Fatalf("expected opaque cover over the stage, got %v", px)
	}
	tt.Key(0, ui.KeySpace)
	tt.ClickAt(350, 320)
	if a.Preview.VideoPlaying || a.Preview.VideoReady {
		t.Fatal("stage and keyboard input must leave a preparing video paused")
	}
	if _, ok := tt.Find("播放视频"); ok {
		t.Fatal("center play button appeared before video was ready")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if a.Preview.Open || a.Preview.VideoPrepared || a.Preview.VideoPlaying {
		t.Fatal("Escape left the video preview active")
	}
}

func TestPreviewVideoSuspendsLocalGridThumbnails(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"first.jpg", "filmstrip.jpg", "grid.jpg"} {
		f, err := os.Create(filepath.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		err = jpeg.Encode(f, image.NewRGBA(image.Rect(0, 0, 32, 32)), nil)
		f.Close()
		if err != nil {
			t.Fatal(err)
		}
	}
	lib := library.New(t.TempDir())
	res, err := lib.Scan(t.Context(), root, func(library.Progress) {})
	if err != nil || len(res.Photos) != 3 {
		t.Fatalf("scan: %v, %d photos", err, len(res.Photos))
	}
	videoIndex := len(res.Photos)
	res.Photos = append(res.Photos, library.Photo{ID: "video", Name: "video.mp4", Kind: library.VideoKind})
	a := state.New(t.Context(), lib)
	a.SetLibrary(res)
	updates := make(chan func())
	firstDecoded := make(chan struct{})
	var first sync.Once
	a.Update = func(update func()) {
		first.Do(func() { close(firstDecoded) })
		select {
		case updates <- update:
		case <-t.Context().Done():
		}
	}
	nextUpdate := func() func() {
		t.Helper()
		select {
		case update := <-updates:
			return update
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for thumbnail")
			return nil
		}
	}

	// The sole worker blocks on its first update, leaving the other two
	// jobs queued until OpenPreview has had a chance to suspend the grid.
	a.Thumbnails.Request(res.Photos[:videoIndex], 1, lib, a.Update)
	var videoPos int
	for pos, idx := range a.Filtered {
		if idx == videoIndex {
			videoPos = pos
			break
		}
	}
	select {
	case <-firstDecoded:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for first thumbnail")
	}
	a.OpenPreview(videoIndex, videoPos)
	nextUpdate()()
	select {
	case <-updates:
		t.Fatal("queued grid thumbnails continued loading behind the video")
	case <-time.After(100 * time.Millisecond):
	}

	a.SetPreviewFilmstripOpen(true)
	a.RequestFilmstripThumbnails([]int{1})
	a.RequestGalleryThumbnails(0, len(a.Filtered), state.Layout{W: 190, Cols: 4})
	nextUpdate()()
	if a.Thumbnails.Bitmap(res.Photos[1].ID) == nil || a.Thumbnails.Bitmap(res.Photos[2].ID) != nil {
		t.Fatal("filmstrip should load its thumbnail while the grid is suspended")
	}
	a.ClosePreview()
	a.RequestThumbnails([]int{2})
	nextUpdate()()
	if a.Thumbnails.Bitmap(res.Photos[2].ID) == nil {
		t.Fatal("grid thumbnail loading did not resume after closing the video")
	}
}
