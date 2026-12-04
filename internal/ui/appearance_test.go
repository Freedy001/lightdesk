package ui

import (
	"fmt"
	"image"
	"image/color"
	"lightdesk/internal/ui/state"
	"lightdesk/internal/ui/theme"
	"lightdesk/internal/ui/views/sidebar"
	"lightdesk/internal/ui/views/toolbar"
	"math"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"lightdesk/internal/platform"
	"lightdesk/internal/library"
)

func TestPortraitBackdropFollowsTheme(t *testing.T) {
	a := state.New(t.Context(), nil)
	photo := library.Photo{
		ID: "portrait", Name: "portrait.jpg", Path: "/photos/portrait.jpg",
		Date: "2026-10-25", Taken: "2026-10-25 12:00:00", Kind: "JPEG",
	}
	portrait := image.NewRGBA(image.Rect(0, 0, 24, 96))
	for y := range 96 {
		for x := range 24 {
			portrait.SetRGBA(x, y, color.RGBA{R: 100, G: 130, B: 190, A: 255})
		}
	}
	bitmap := ui.NewBitmap(portrait)
	a.SetLibrary(library.Result{Root: "/photos", Photos: []library.Photo{photo}})
	a.Thumbnails.Put(photo.ID, bitmap)
	tt := ui.NewTesterWith(rootView(a), 860, 580, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})

	for _, tc := range []struct {
		mode        theme.Mode
		wantGrid    color.RGBA
		wantPreview color.RGBA
	}{
		{theme.Dark, color.RGBA{A: 255}, color.RGBA{R: 0x14, G: 0x14, B: 0x16, A: 255}},
		{theme.Light, color.RGBA{R: 255, G: 255, B: 255, A: 255}, color.RGBA{R: 0xF2, G: 0xF2, B: 0xF5, A: 255}},
	} {
		a.Theme = tc.mode
		tt.Frame()
		card, ok := tt.AccessByRole(ui.RoleListItem, photo.Name)
		if !ok {
			t.Fatal("missing portrait photo card")
		}
		x, y := int(card.Bounds.X+16), int(card.Bounds.Y+55)
		if got := tt.Image().RGBAAt(x, y); got != tc.wantGrid {
			t.Errorf("theme %d grid backdrop = %v, want %v", tc.mode, got, tc.wantGrid)
		}

		a.Preview.Open, a.Preview.At, a.Preview.Image = true, 0, bitmap
		tt.Frame()
		tt.Advance(time.Second)
		panel, ok := tt.AccessByRole(ui.RoleDialog, "照片预览")
		if !ok {
			t.Fatal("missing preview dialog")
		}
		x, y = int(panel.Bounds.X+28), int(panel.Bounds.Y+panel.Bounds.H/2)
		if got := tt.Image().RGBAAt(x, y); got != tc.wantPreview {
			t.Errorf("theme %d preview backdrop = %v, want %v", tc.mode, got, tc.wantPreview)
		}
		a.ClosePreview()
	}
}

func TestGalleryClearsSelectionBorderOnBlankClick(t *testing.T) {
	a := state.New(t.Context(), nil)
	a.Theme = theme.Dark
	a.SetLibrary(library.Result{Root: "/photos", Photos: []library.Photo{
		{ID: "first", Name: "first.jpg", Date: "2026-10-25", Kind: "JPEG"},
		{ID: "second", Name: "second.jpg", Date: "2026-10-25", Kind: "JPEG"},
	}})
	tt := ui.NewTesterWith(rootView(a), 1100, 660, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	card, ok := tt.AccessByRole(ui.RoleListItem, a.Photos[a.Filtered[0]].Name)
	if !ok {
		t.Fatal("missing first photo card")
	}
	r := card.Bounds
	y := r.Y + r.H/2
	borderColor := func() color.RGBA {
		return tt.Image().RGBAAt(int(r.X), int(y))
	}
	idleBorder := borderColor()

	tt.ClickAt(r.X+16, y)
	tt.Move(r.X-10, y)
	tt.Advance(time.Second)
	if len(a.Selected) != 1 || borderColor() == idleBorder {
		t.Fatal("clicking the card did not highlight its border")
	}

	tt.ClickAt(r.X-10, y)
	tt.Advance(time.Second)
	if len(a.Selected) != 0 {
		t.Fatal("clicking the gallery gutter did not clear the selection")
	}
	if got := borderColor(); got != idleBorder {
		t.Errorf("deselected card has border color %v, want idle color %v", got, idleBorder)
	}

	tt.Key(0, ui.KeyRight)
	if !a.IsSelected(a.Filtered[1]) {
		t.Fatal("keyboard navigation did not select the next photo after clearing the selection")
	}
}

func TestFilterIndicatorsSlide(t *testing.T) {
	a := state.New(t.Context(), nil)
	uiTheme := ui.LightTheme()
	uiTheme.Accent = ui.Hex("#116D9D")
	pal := theme.Palette{
		SegmentTrackBg:  ui.RGBA(24, 24, 27, 0.06),
		SegmentPillTint: ui.Hex("#D95431"),
		SegmentPillBdr:  ui.Hex("#D95431"),
		SegmentPillHi:   ui.RGBA(255, 255, 255, 0.2),
		SegmentPillShd:  ui.Transparent,
	}
	tt := ui.NewTester(func(c *ui.Context) {
		c.SetTheme(uiTheme)
		ui.Column(c).Padding(12).Gap(12).AlignItems(ui.Start).Children(func() {
			sidebar.Tabs(a, c, uiTheme)
			toolbar.FormatSegments(a, c, uiTheme, pal, false)
		})
	}, 360, 160)

	center := func(match func(color.RGBA) bool) float64 {
		t.Helper()
		img := tt.Image()
		sum, count := 0, 0
		for y := img.Bounds().Min.Y; y < img.Bounds().Max.Y; y++ {
			for x := img.Bounds().Min.X; x < img.Bounds().Max.X; x++ {
				if match(img.RGBAAt(x, y)) {
					sum += x
					count++
				}
			}
		}
		if count == 0 {
			t.Fatal("indicator pixels not found")
		}
		return float64(sum) / float64(count)
	}
	isAccent := func(p color.RGBA) bool {
		return p == color.RGBA{R: 0x11, G: 0x6D, B: 0x9D, A: 255}
	}
	isCoralGlass := func(p color.RGBA) bool {
		return int(p.R)-int(p.B) > 80 && p.R > 160
	}
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
	}

	for _, tc := range []struct {
		label string
		match func(color.RGBA) bool
	}{
		{"文件夹", isAccent},
		{"RAW", isCoralGlass},
	} {
		start := center(tc.match)
		click(tc.label)
		tt.Advance(55 * time.Millisecond)
		moving := center(tc.match)
		tt.Advance(320 * time.Millisecond)
		end := center(tc.match)
		if !(start < moving && moving < end) {
			t.Errorf("%s indicator centers = %.1f, %.1f, %.1f", tc.label, start, moving, end)
		}
	}
	if a.SidebarTab != state.FoldersTab || a.Kind != state.RawPhotos {
		t.Fatalf("wrong selection: tab %d, format %d", a.SidebarTab, a.Kind)
	}
	raw, ok := tt.Find("RAW")
	if !ok {
		t.Fatal("missing RAW label")
	}
	img := tt.Image()
	visible := false
	for y := int(raw.Y); y < int(raw.Y+raw.H); y++ {
		for x := int(raw.X); x < int(raw.X+raw.W); x++ {
			pixel := img.RGBAAt(x, y)
			visible = visible || pixel.R < 80 && pixel.G < 80 && pixel.B < 80
		}
	}
	if !visible {
		t.Error("selected RAW label was covered by the highlight")
	}
	tt.Key(0, ui.KeyRight)
	if a.Kind != state.NonRawPhotos {
		t.Fatal("format selector did not respond to the right arrow")
	}

	tt.SetPreferences(ui.Preferences{ReduceMotion: true})
	click("全部")
	immediate := center(isCoralGlass)
	tt.Advance(320 * time.Millisecond)
	if settled := center(isCoralGlass); math.Abs(immediate-settled) > 0.5 {
		t.Errorf("reduced-motion indicator moved from %.1f to %.1f", immediate, settled)
	}
}

func TestDarkModeFormatHighlightContrastAndSlide(t *testing.T) {
	a := state.New(t.Context(), nil)
	a.Theme = theme.Dark
	a.SetLibrary(library.Result{Root: "/photos", Photos: []library.Photo{
		{ID: "p1", Name: "IMG_0001.JPG", Date: "2026-10-25", Kind: "JPEG"},
		{ID: "p2", Name: "IMG_0002.ARW", Date: "2026-10-25", Kind: "RAW"},
		{ID: "p3", Name: "IMG_0003.PNG", Date: "2026-10-25", Kind: "PNG"},
		{ID: "p4", Name: "IMG_0004.MOV", Date: "2026-10-25", Kind: library.VideoKind},
		{ID: "p5", Name: "IMG_0005.HEIC", Date: "2026-10-25", Kind: "HEIC"},
	}})
	tt := ui.NewTester(rootView(a), 1200, 720)

	allSeg, ok := tt.AccessByRole(ui.RoleRadio, "全部")
	if !ok {
		t.Fatal("missing 全部 segment")
	}
	rawSeg, ok := tt.AccessByRole(ui.RoleRadio, "RAW")
	if !ok {
		t.Fatal("missing RAW segment")
	}
	photoSeg, ok := tt.AccessByRole(ui.RoleRadio, "照片")
	if !ok {
		t.Fatal("missing 照片 segment")
	}
	if _, ok := tt.AccessByRole(ui.RoleRadio, "其他"); ok {
		t.Fatal("unexpected 其他 segment after merging photo formats")
	}
	allRect, rawRect, photoRect := allSeg.Bounds, rawSeg.Bounds, photoSeg.Bounds

	// Sample the strip right below the top edge of a segment (inside the pill, above text glyphs)
	// to verify the dark-mode glass highlight stands out clearly from inactive segments.
	avgLuma := func(r ui.Rect) float64 {
		img := tt.Image()
		var sum float64
		var n int
		y0, y1 := int(r.Y)+2, int(r.Y)+6
		x0, x1 := int(r.X)+6, int(r.X+r.W)-6
		for y := y0; y < y1; y++ {
			for x := x0; x < x1; x++ {
				p := img.RGBAAt(x, y)
				sum += 0.2126*float64(p.R) + 0.7152*float64(p.G) + 0.0722*float64(p.B)
				n++
			}
		}
		if n == 0 {
			t.Fatalf("empty sample rect for %+v", r)
		}
		return sum / float64(n)
	}

	activeLuma := avgLuma(allRect)
	inactiveLuma := avgLuma(rawRect)
	if activeLuma-inactiveLuma < 35 {
		t.Fatalf("dark-mode active format glass highlight too dim: active=%.1f inactive=%.1f (delta=%.1f)",
			activeLuma, inactiveLuma, activeLuma-inactiveLuma)
	}

	// Track the brightest horizontal centroid while switching 全部 -> 照片.
	trackTop, trackBot := int(allRect.Y)+2, int(allRect.Y)+6
	trackLeft, trackRight := int(allRect.X), int(photoRect.X+photoRect.W)
	brightCenter := func() float64 {
		img := tt.Image()
		var wSum, xSum float64
		for y := trackTop; y < trackBot; y++ {
			for x := trackLeft; x < trackRight; x++ {
				p := img.RGBAAt(x, y)
				l := 0.2126*float64(p.R) + 0.7152*float64(p.G) + 0.0722*float64(p.B)
				if l > inactiveLuma+25 {
					w := l - inactiveLuma
					xSum += float64(x) * w
					wSum += w
				}
			}
		}
		if wSum == 0 {
			t.Fatal("dark-mode format highlight pill not visible in track")
		}
		return xSum / wSum
	}

	startX := brightCenter()
	tt.ClickAt(photoRect.X+photoRect.W/2, photoRect.Y+photoRect.H/2)
	if got := slices.Sorted(slices.Values(a.Filtered)); !slices.Equal(got, []int{0, 2, 4}) {
		t.Fatalf("photo filter results = %v, want JPEG, PNG and HEIC", got)
	}
	tt.Advance(55 * time.Millisecond)
	midX := brightCenter()
	tt.Advance(320 * time.Millisecond)
	endX := brightCenter()
	if !(startX < midX && midX < endX) {
		t.Fatalf("dark-mode format highlight did not glide smoothly: start=%.1f mid=%.1f end=%.1f", startX, midX, endX)
	}
	if gotActive, gotInactive := avgLuma(photoRect), avgLuma(allRect); gotActive-gotInactive < 35 {
		t.Fatalf("after switching to 照片, dark-mode highlight contrast too low: photo=%.1f all=%.1f", gotActive, gotInactive)
	}
}

func TestSearchBarWidthStableAcrossFormatSwitches(t *testing.T) {
	a := state.New(t.Context(), nil)
	photos := make([]library.Photo, 0, 1249)
	for i := range 1234 {
		photos = append(photos, library.Photo{
			ID: fmt.Sprintf("jpg-%04d", i), Name: fmt.Sprintf("DSC%04d.JPG", i),
			Date: "2026-10-25", Kind: "JPEG",
		})
	}
	for i := range 15 {
		photos = append(photos, library.Photo{
			ID: fmt.Sprintf("raw-%02d", i), Name: fmt.Sprintf("DSC%04d.ARW", i),
			Date: "2026-10-25", Kind: "RAW",
		})
	}
	a.SetLibrary(library.Result{Root: "/photos", Photos: photos})
	tt := ui.NewTester(rootView(a), 1280, 720)
	labels := []string{"RAW", "照片"}
	if platform.SupportsNativeMedia {
		labels = append(labels, "视频")
	}
	labels = append(labels, "全部")

	for _, width := range []int{1280, 860} {
		tt.SetSize(width, 640)
		if err := tt.Click("全部"); err != nil {
			t.Fatal(err)
		}
		base, ok := tt.Find("描述照片")
		if !ok || base.W <= 0 {
			t.Fatalf("%d DIP: search field missing: %+v", width, base)
		}
		for _, label := range labels {
			if err := tt.Click(label); err != nil {
				t.Fatal(err)
			}
			got, ok := tt.Find("描述照片")
			if !ok {
				t.Fatalf("%d DIP (%s): search field missing", width, label)
			}
			if math.Abs(float64(got.X-base.X)) > 0.5 || math.Abs(float64(got.W-base.W)) > 0.5 {
				t.Fatalf("%d DIP (%s): search field shifted/resized from %+v to %+v", width, label, base, got)
			}
		}
	}
}

func TestThemeModePersists(t *testing.T) {
	dir := t.TempDir()
	a := &state.Browser{}
	if err := a.LoadUserData(dir); err != nil {
		t.Fatal(err)
	}
	if a.Theme != theme.System {
		t.Fatalf("default theme = %d, want system", a.Theme)
	}
	a.SetThemeMode(theme.Light)
	b := &state.Browser{}
	if err := b.LoadUserData(dir); err != nil {
		t.Fatal(err)
	}
	if b.Theme != theme.Light {
		t.Errorf("reloaded theme = %d, want light", b.Theme)
	}
}
