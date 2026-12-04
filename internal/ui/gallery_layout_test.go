package ui

import (
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"lightdesk/internal/library"
	"lightdesk/internal/ui/state"
)

func TestGalleryLayoutToggleCropsThumbnailsAndKeepsPreview(t *testing.T) {
	a := state.New(t.Context(), nil)
	photos := []library.Photo{
		{ID: "wide", Name: "wide.png", Taken: "2026-12-01 12:01:00", Kind: "PNG", Size: 2_831_155},
		{ID: "tall", Name: "tall.png", Taken: "2026-12-01 12:00:00", Kind: "PNG"},
	}
	a.SetLibrary(library.Result{Root: "/photos", Photos: photos})
	edge, middle := color.RGBA{R: 196, A: 255}, color.RGBA{G: 180, A: 255}
	for i, bounds := range []image.Rectangle{image.Rect(0, 0, 90, 30), image.Rect(0, 0, 30, 90)} {
		img := image.NewRGBA(bounds)
		draw.Draw(img, bounds, image.NewUniform(edge), image.Point{}, draw.Src)
		draw.Draw(img, image.Rect((bounds.Dx()-30)/2, (bounds.Dy()-30)/2, (bounds.Dx()+30)/2, (bounds.Dy()+30)/2),
			image.NewUniform(middle), image.Point{}, draw.Src)
		a.Thumbnails.Put(photos[i].ID, ui.NewBitmap(img))
	}
	tt := ui.NewTesterWith(rootView(a), 860, 640, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	card := func(i int) ui.AccessInfo {
		t.Helper()
		item, ok := tt.AccessByRole(ui.RoleListItem, photos[i].Name)
		if !ok {
			t.Fatalf("missing card for %s", photos[i].Name)
		}
		return item
	}
	const toggleLabel = "紧凑正方形"
	checkToggle := func(on bool) {
		t.Helper()
		btn, ok := tt.AccessByRole(ui.RoleToggleButton, toggleLabel)
		if !ok || btn.Checked != on {
			t.Fatalf("gallery layout toggle present = %t, checked = %t, want checked = %t", ok, btn.Checked, on)
		}
		appearance, ok := tt.AccessByRole(ui.RoleButton, "切换外观")
		gap := btn.Bounds.X - (appearance.Bounds.X + appearance.Bounds.W)
		if !ok || gap <= 0 || gap > 8 || btn.Bounds.Y != appearance.Bounds.Y || btn.Bounds.W != appearance.Bounds.W {
			t.Fatalf("layout button %+v should sit directly after appearance button %+v", btn.Bounds, appearance.Bounds)
		}
	}
	checkToggle(false)
	const takenLabel = "2026-12-01 12:01"
	if _, ok := tt.AccessByRole(ui.RoleText, photos[0].Name); ok {
		t.Fatal("original gallery layout should hide the filename in the card")
	}
	taken, hasTaken := tt.AccessByRole(ui.RoleText, takenLabel)
	size, hasSize := tt.AccessByRole(ui.RoleText, "2.7 MB")
	kind, hasKind := tt.AccessByRole(ui.RoleText, "PNG")
	centerY := func(r ui.Rect) float64 { return float64(r.Y + r.H/2) }
	if !hasTaken || !hasSize || !hasKind || taken.Bounds.X >= size.Bounds.X || size.Bounds.X >= kind.Bounds.X ||
		math.Abs(centerY(taken.Bounds)-centerY(size.Bounds)) > 1 || math.Abs(centerY(taken.Bounds)-centerY(kind.Bounds)) > 1 {
		t.Fatalf("expected one metadata row in time, size, type order, got %v, %v, %v", taken.Bounds, size.Bounds, kind.Bounds)
	}
	first := card(0).Bounds
	if got := tt.Image().RGBAAt(int(first.X)+14, int(first.Y+first.H/3)); got != edge {
		t.Fatalf("original gallery layout should show the outer part of the photo, got %v", got)
	}
	tt.ClickAt(first.X+first.W/2, first.Y+first.H/2)
	if err := tt.Click(toggleLabel); err != nil {
		t.Fatal(err)
	}
	tt.Move(2, 580)
	checkToggle(true)
	firstSquare, secondSquare := card(0), card(1)
	if !firstSquare.Selected || !a.IsSelected(0) {
		t.Fatal("switching gallery layouts cleared the selection")
	}
	if !strings.Contains(firstSquare.Description, takenLabel) || tt.HasText(takenLabel) {
		t.Fatal("square layout should show metadata on demand")
	}
	if gap := secondSquare.Bounds.X - (firstSquare.Bounds.X + firstSquare.Bounds.W); gap < 1 || gap > 4 {
		t.Fatalf("square tile gap = %.2f DIP, want about 3", gap)
	}
	frame := tt.Image()
	for _, item := range []ui.AccessInfo{firstSquare, secondSquare} {
		r := item.Bounds
		if math.Abs(float64(r.W-r.H)) > 0.5 {
			t.Fatalf("%s is not a square: %+v", item.Name, r)
		}
		if got := frame.RGBAAt(int(r.X)+14, int(r.Y)+14); got != middle {
			t.Fatalf("%s square tile does not show a filled center crop: %v", item.Name, got)
		}
	}
	if got := frame.RGBAAt(int(firstSquare.Bounds.X)+1, int(firstSquare.Bounds.Y+firstSquare.Bounds.H/2)); got == middle {
		t.Fatal("selected square tile should have a visible border")
	}
	// An unselected tile should open the original uncropped photo on double-click.
	tt.Advance(600 * time.Millisecond)
	r := secondSquare.Bounds
	tt.ClickAt(r.X+r.W/2, r.Y+r.H/2)
	tt.ClickAt(r.X+r.W/2, r.Y+r.H/2)
	if !a.Preview.Open || a.Preview.Photo != 1 || a.PreviewBitmap() == nil {
		t.Fatal("double-clicking a square tile did not open the expected photo")
	}
	if w, h := a.PreviewBitmap().Size(); w != 30 || h != 90 {
		t.Fatalf("preview bitmap = %d × %d, want original 30 × 90", w, h)
	}
	tt.Key(0, ui.KeyEscape)
	if err := tt.Click(toggleLabel); err != nil {
		t.Fatal(err)
	}
	checkToggle(false)
	if !tt.HasText(takenLabel) {
		t.Fatal("switching back should restore the metadata footer")
	}

	a.Search.Submitted, a.Search.Phase = "搜索样本", state.SearchReranking
	a.Search.Done, a.Search.Total = 1234, 9999
	a.SelectAll()
	tt.Frame()
	if err := tt.Click(toggleLabel); err != nil {
		t.Fatal(err)
	}
	checkToggle(true)
	slider, found := tt.AccessByRole(ui.RoleSlider, "缩略图大小")
	appearance, _ := tt.AccessByRole(ui.RoleButton, "切换外观")
	if !found || slider.Bounds.W < 40 || slider.Bounds.X+slider.Bounds.W >= appearance.Bounds.X {
		t.Fatalf("thumbnail size slider %+v should have space before appearance button %+v during search", slider.Bounds, appearance.Bounds)
	}
	tt.SetSize(1440, 640)
	slider, found = tt.AccessByRole(ui.RoleSlider, "缩略图大小")
	if !found || slider.Bounds.W < 72 {
		t.Fatalf("thumbnail size slider %+v should expand in wider windows", slider.Bounds)
	}
}

func TestGalleryCompactSquaresKeepScrollbarClearOfCards(t *testing.T) {
	a := state.New(t.Context(), nil)
	photos := make([]library.Photo, 24)
	for i := range photos {
		name := fmt.Sprintf("photo-%02d.png", i)
		photos[i] = library.Photo{ID: name, Name: name, Kind: "PNG"}
	}
	a.SetLibrary(library.Result{Root: "/photos", Photos: photos})
	const width = 860
	tt := ui.NewTesterWith(rootView(a), width, 640, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	if err := tt.Click("紧凑正方形"); err != nil {
		t.Fatal(err)
	}
	grid := a.GridLayout(a.Gallery.Width, a.GalleryTopInset())
	last := a.Filtered[grid.Cols-1]
	card, ok := tt.AccessByRole(ui.RoleListItem, a.Photos[last].Name)
	if !ok {
		t.Fatal("missing rightmost tile in the first row")
	}

	barX, barY := float32(width-7), grid.Top+16
	tt.Move(barX, barY)
	r := card.Bounds
	tt.ClickAt(r.X+r.W-1, r.Y+r.H/2)
	if !a.IsSelected(last) || a.Gallery.Scroll.Y != 0 {
		t.Fatal("clicking the right edge of a square tile should select it without scrolling")
	}
	tt.Move(barX, barY)
	tt.Press(barX, barY)
	tt.Move(barX, barY+72)
	tt.Release(barX, barY+72)
	if a.Gallery.Scroll.Y <= 0 || !a.IsSelected(last) {
		t.Fatal("dragging the scrollbar should scroll without changing the selection")
	}
}

func TestGalleryLayoutPreservesScrollAndPersists(t *testing.T) {
	dir := t.TempDir()
	a := state.New(t.Context(), nil)
	if err := a.LoadUserData(dir); err != nil || a.Gallery.CompactSquares {
		t.Fatalf("initial gallery mode = %t, load error = %v", a.Gallery.CompactSquares, err)
	}
	a.ScanTotal = 100
	a.Gallery.Width, a.Gallery.Height = 805, 600
	top := a.GalleryTopInset()
	before := a.GridLayout(a.Gallery.Width, top)
	pos := 5 * before.Cols
	a.Gallery.Scroll.Y = before.Rect(pos).Y - top + before.RowStride()/4

	checkReload := func(on bool) {
		t.Helper()
		reloaded := state.New(t.Context(), nil)
		if err := reloaded.LoadUserData(dir); err != nil || reloaded.Gallery.CompactSquares != on {
			t.Fatalf("reloaded square mode = %t, want %t, load error = %v", reloaded.Gallery.CompactSquares, on, err)
		}
	}
	a.SetGalleryCompactSquares(true)
	after := a.GridLayout(a.Gallery.Width, top)
	if after.Cols <= before.Cols {
		t.Fatalf("compact layout columns = %d, previous = %d", after.Cols, before.Cols)
	}
	if want := after.Rect(pos).Y - top + after.RowStride()/4; math.Abs(float64(a.Gallery.Scroll.Y-want)) > 0.5 {
		t.Fatalf("scroll after compact layout = %.2f, want %.2f to keep the first visible photo in view", a.Gallery.Scroll.Y, want)
	}
	checkReload(true)
	a.SetGalleryCompactSquares(false)
	checkReload(false)
}
