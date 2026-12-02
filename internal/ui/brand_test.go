package ui

import (
	"image"
	"image/color"
	"testing"

	"github.com/egoist/mygo/ui"
	"lightdesk/internal/ui/state"
	"lightdesk/internal/ui/theme"
)

func TestPageLogosFollowAppearance(t *testing.T) {
	a := state.New(t.Context(), nil)
	tt := ui.NewTesterWith(rootView(a), 1050, 620, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	white := color.RGBA{255, 255, 255, 255}
	lightInk := color.RGBA{26, 26, 29, 255}
	darkTile := color.RGBA{16, 16, 18, 255}

	checkLogo := func(name string, rect image.Rectangle, tile, ink color.RGBA) {
		t.Helper()
		img := tt.Image()
		var tilePixels, inkPixels int
		for y := rect.Min.Y; y < rect.Max.Y; y++ {
			for x := rect.Min.X; x < rect.Max.X; x++ {
				switch img.RGBAAt(x, y) {
				case tile:
					tilePixels++
				case ink:
					inkPixels++
				}
			}
		}
		if tilePixels < 10 || inkPixels < 10 {
			t.Errorf("%s logo has %d tile pixels and %d aperture pixels in %v", name, tilePixels, inkPixels, rect)
		}
	}
	checkWelcome := func(tile, ink color.RGBA) {
		t.Helper()
		name, ok := tt.Find(state.AppName)
		if !ok {
			t.Fatal("missing sidebar header")
		}
		checkLogo("sidebar", image.Rect(int(name.X)-33, int(name.Y), int(name.X)-9, int(name.Y)+25), tile, ink)
		title, ok := tt.Find("打开相机或照片文件夹")
		if !ok {
			t.Fatal("missing gallery welcome state")
		}
		x, y := int(title.X+title.W/2), int(title.Y)
		checkLogo("gallery welcome", image.Rect(x-28, y-70, x+28, y-14), tile, ink)
	}

	checkWelcome(white, lightInk)
	tt.SetDark(true)
	checkWelcome(darkTile, white)
	if err := tt.Click("切换外观"); err != nil {
		t.Fatal(err)
	}
	if a.Theme != theme.Light {
		t.Fatalf("theme switch selected %v, want light", a.Theme)
	}
	checkWelcome(white, lightInk)

	a.Task = "扫描照片"
	tt.Frame()
	loading, ok := tt.AccessByRole(ui.RoleStatus, "正在读取照片…")
	if !ok {
		t.Fatal("missing gallery loading status")
	}
	r := loading.Bounds
	checkLogo("gallery loading", image.Rect(int(r.X), int(r.Y), int(r.X+r.W), int(r.Y+r.H)), white, lightInk)
}
