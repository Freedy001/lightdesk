package ui

import (
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
	"lightdesk/internal/server"
	"lightdesk/internal/ui/state"
)

func writeTestJPEG(t *testing.T, path string, fill color.RGBA, accent color.RGBA) {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 128, 96))
	for y := 0; y < 96; y++ {
		for x := 0; x < 128; x++ {
			c := fill
			if x >= 32 && x < 96 && y >= 24 && y < 72 {
				c = accent
			}
			img.SetRGBA(x, y, c)
		}
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := jpeg.Encode(f, img, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatal(err)
	}
}

func TestSimilarPhotoSearchTagAndReturn(t *testing.T) {
	dir := t.TempDir()
	cache := t.TempDir()
	// Two visually similar sky-blue photos and one visually distinct dark-red photo.
	writeTestJPEG(t, filepath.Join(dir, "sky1.jpg"), color.RGBA{R: 40, G: 120, B: 230, A: 255}, color.RGBA{R: 240, G: 245, B: 255, A: 255})
	writeTestJPEG(t, filepath.Join(dir, "sky2.jpg"), color.RGBA{R: 44, G: 122, B: 226, A: 255}, color.RGBA{R: 236, G: 242, B: 252, A: 255})
	writeTestJPEG(t, filepath.Join(dir, "red1.jpg"), color.RGBA{R: 210, G: 30, B: 20, A: 255}, color.RGBA{R: 30, G: 10, B: 10, A: 255})

	lib := server.New(cache)
	res, err := lib.Scan(t.Context(), dir, func(server.Progress) {})
	if err != nil {
		t.Fatal(err)
	}
	a := state.New(t.Context(), lib)
	a.SetLibrary(res)

	var sky1 server.Photo
	for _, p := range a.Photos {
		if p.Name == "sky1.jpg" {
			sky1 = p
			break
		}
	}
	if sky1.ID == "" {
		t.Fatal("sky1.jpg not found in scanned library")
	}

	tt := ui.NewTesterWith(rootView(a), 1200, 720, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	if _, ok := tt.Find("描述照片"); !ok {
		t.Fatal("expected normal search field before similar search")
	}

	// Right-click sky1.jpg and choose "查找相似图片" from the context menu.
	if err := tt.RightClick("sky1.jpg"); err != nil {
		t.Fatalf("right-click sky1.jpg failed: %v", err)
	}
	if err := tt.ChooseMenuItem("查找相似图片"); err != nil {
		t.Fatalf("choosing 查找相似图片 menu item failed: %v", err)
	}
	tt.Frame()

	if !a.SimilarResultsActive() {
		t.Fatal("expected SimilarResultsActive() to be true")
	}
	if len(a.Filtered) != 1 || a.Photos[a.Filtered[0]].Name != "sky2.jpg" {
		got := make([]string, len(a.Filtered))
		for i, idx := range a.Filtered {
			got[i] = a.Photos[idx].Name
		}
		t.Fatalf("expected only sky2.jpg as similar result, got %v", got)
	}

	// Search bar should now show the occupying tag and close button instead of text SearchField.
	if _, ok := tt.Find("描述照片"); ok {
		t.Fatal("normal search field should be replaced by similar photo tag")
	}
	if !tt.HasText("相似于 sky1.jpg") {
		t.Fatal("expected similar tag label in toolbar")
	}
	if err := tt.Click("退出相似查找"); err != nil {
		t.Fatalf("clicking similar tag close button failed: %v", err)
	}

	if a.SimilarResultsActive() {
		t.Fatal("similar search should be cleared after clicking ×")
	}
	if len(a.Filtered) != 3 {
		t.Fatalf("expected all 3 photos restored after exiting similar search, got %d", len(a.Filtered))
	}
	if _, ok := tt.Find("描述照片"); !ok {
		t.Fatal("normal search field should return after exiting similar search")
	}
}
