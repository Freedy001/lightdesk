package ui

import (
	"image"
	"image/color"
	"lightdesk/internal/ui/state"
	"lightdesk/internal/ui/theme"
	"lightdesk/internal/ui/views/sidebar"
	"lightdesk/internal/ui/views/toolbar"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"lightdesk/internal/server"
)

func TestPortraitBackdropFollowsTheme(t *testing.T) {
	a := state.New(t.Context(), nil)
	photo := server.Photo{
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
	a.SetLibrary(server.Result{Root: "/photos", Photos: []server.Photo{photo}})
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

func TestFilterIndicatorsSlide(t *testing.T) {
	a := state.New(t.Context(), nil)
	theme := ui.LightTheme()
	theme.Accent = ui.Hex("#116D9D")
	theme.SurfacePressed = ui.Hex("#D95431")
	tt := ui.NewTester(func(c *ui.Context) {
		c.SetTheme(theme)
		ui.Column(c).Padding(12).Gap(12).AlignItems(ui.Start).Children(func() {
			sidebar.Tabs(a, c, theme)
			toolbar.FormatSegments(a, c, theme)
		})
	}, 360, 160)

	center := func(want color.RGBA) float64 {
		t.Helper()
		img := tt.Image()
		sum, count := 0, 0
		for y := img.Bounds().Min.Y; y < img.Bounds().Max.Y; y++ {
			for x := img.Bounds().Min.X; x < img.Bounds().Max.X; x++ {
				if img.RGBAAt(x, y) == want {
					sum += x
					count++
				}
			}
		}
		if count == 0 {
			t.Fatalf("indicator color %v not found", want)
		}
		return float64(sum) / float64(count)
	}
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
	}

	for _, tc := range []struct {
		label string
		color color.RGBA
	}{
		{"文件夹", color.RGBA{R: 0x11, G: 0x6D, B: 0x9D, A: 255}},
		{"RAW", color.RGBA{R: 0xD9, G: 0x54, B: 0x31, A: 255}},
	} {
		start := center(tc.color)
		click(tc.label)
		tt.Advance(55 * time.Millisecond)
		moving := center(tc.color)
		tt.Advance(200 * time.Millisecond)
		end := center(tc.color)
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
	if a.Kind != state.JPEGPhotos {
		t.Fatal("format selector did not respond to the right arrow")
	}

	tt.SetPreferences(ui.Preferences{ReduceMotion: true})
	click("全部")
	c := color.RGBA{R: 0xD9, G: 0x54, B: 0x31, A: 255}
	immediate := center(c)
	tt.Advance(200 * time.Millisecond)
	if settled := center(c); immediate != settled {
		t.Errorf("reduced-motion indicator moved from %.1f to %.1f", immediate, settled)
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
