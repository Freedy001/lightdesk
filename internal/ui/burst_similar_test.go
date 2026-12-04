package ui

import (
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"lightdesk/internal/cull"
	"lightdesk/internal/library"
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

	lib := library.New(cache)
	res, err := lib.Scan(t.Context(), dir, func(library.Progress) {})
	if err != nil {
		t.Fatal(err)
	}
	a := state.New(t.Context(), lib)
	a.SetLibrary(res)

	var sky1 library.Photo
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

func TestBurstCullToggleSettingsAndCompareReview(t *testing.T) {
	userDir := t.TempDir()
	a := state.New(t.Context(), library.New(t.TempDir()))
	if err := a.LoadUserData(userDir); err != nil {
		t.Fatal(err)
	}
	photos := []library.Photo{
		{ID: "b1", Name: "b1.jpg", Taken: "2026-12-01 14:00:00", Date: "2026-12-01", Kind: "JPEG"},
		{ID: "b2", Name: "b2.jpg", Taken: "2026-12-01 14:03:20", Date: "2026-12-01", Kind: "JPEG"},
		{ID: "b3", Name: "b3.jpg", Taken: "2026-12-01 14:08:45", Date: "2026-12-01", Kind: "JPEG"},
		{ID: "s1", Name: "s1.jpg", Taken: "2026-12-01 14:08:46", Date: "2026-12-01", Kind: "JPEG"},
	}
	a.SetLibrary(library.Result{Root: "/photos", Photos: photos})
	// Pre-populate deterministic scores: b1/b2/b3 share similar dHash (even minutes apart), s1 is visually distinct; b2 is sharpest.
	a.Cull.Scores["b1"] = cull.FrameScore{PhotoID: "b1", DHash: 0x0000, Sharpness: 45, Exposure: 80, Composite: 53.75, HasHash: true, Analyzed: true}
	a.Cull.Scores["b2"] = cull.FrameScore{PhotoID: "b2", DHash: 0x000f, Sharpness: 95, Exposure: 92, Composite: 94.25, HasHash: true, Analyzed: true}
	a.Cull.Scores["b3"] = cull.FrameScore{PhotoID: "b3", DHash: 0x00ff, Sharpness: 60, Exposure: 85, Composite: 66.25, HasHash: true, Analyzed: true}
	a.Cull.Scores["s1"] = cull.FrameScore{PhotoID: "s1", DHash: 0xffffffff00000000, Sharpness: 88, Exposure: 90, Composite: 88.5, HasHash: true, Analyzed: true}

	tt := ui.NewTesterWith(rootView(a), 1200, 720, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})

	// 1. Verify Pair A burst button sits directly after compact-square button and fits at 860 DIP.
	for _, width := range []int{860, 1200} {
		tt.SetSize(width, 640)
		layoutBtn, ok1 := tt.AccessByRole(ui.RoleToggleButton, "紧凑正方形")
		burstBtn, ok2 := tt.AccessByRole(ui.RoleToggleButton, "连拍选片")
		if !ok1 || !ok2 {
			t.Fatalf("%d DIP: missing layout or burst toggle button", width)
		}
		gap := burstBtn.Bounds.X - (layoutBtn.Bounds.X + layoutBtn.Bounds.W)
		if gap <= 0 || gap > 10 || burstBtn.Bounds.X+burstBtn.Bounds.W > float32(width) {
			t.Fatalf("%d DIP: burst button %+v misplaced relative to layout button %+v", width, burstBtn.Bounds, layoutBtn.Bounds)
		}
	}
	tt.SetSize(1200, 720)

	// 2. Verify culling settings live inside bottom-left Settings -> 选片 tab and persist.
	if err := tt.Click("设置"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("选片"); err != nil {
		t.Fatalf("failed to click 选片 settings tab: %v", err)
	}
	if !tt.HasText("相似画面分组规则") {
		t.Fatal("expected burst grouping presets in 选片 settings tab")
	}
	if tt.HasText("时间间隔阈值") || tt.HasText("汉明码距离阈值") {
		t.Fatal("time window and Hamming slider should not live inside 选片 settings tab")
	}
	if err := tt.Click("宽松"); err != nil {
		t.Fatal(err)
	}
	if a.Cull.Config.Sensitivity != cull.SensitivityLoose || a.Cull.Config.MaxHammingDistance() != 22 {
		t.Fatalf("loose preset = %+v", a.Cull.Config)
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()

	// 3. Toggle Pair A burst button ON -> 4 photos collapse to 2 display items (1 burst + 1 single).
	if err := tt.Click("连拍选片"); err != nil {
		t.Fatal(err)
	}
	if !a.Cull.Enabled || a.BurstGroupCount() != 1 || a.GalleryItemCount() != 2 {
		t.Fatalf("burst enabled=%t groups=%d items=%d, want true, 1, 2", a.Cull.Enabled, a.BurstGroupCount(), a.GalleryItemCount())
	}

	// Adjust Hamming distance (+1 -> 23) directly from the top burst strip control and verify persistence.
	if err := tt.Click("增大汉明码距离阈值"); err != nil {
		t.Fatalf("clicking top burst strip Hamming stepper failed: %v", err)
	}
	if a.Cull.Config.Sensitivity != cull.SensitivityCustom || a.Cull.Config.MaxHammingDistance() != 23 {
		t.Fatalf("custom adjusted config = %+v (ham=%d)", a.Cull.Config, a.Cull.Config.MaxHammingDistance())
	}
	loadedCfg, err := cull.LoadConfig(filepath.Join(userDir, "cull-config.json"))
	if err != nil || loadedCfg.Sensitivity != cull.SensitivityCustom || loadedCfg.MaxHammingDistance() != 23 {
		t.Fatalf("custom cull config not persisted: cfg=%+v err=%v", loadedCfg, err)
	}

	// 4. One-click auto-pick recommended frame selects b2 and supports undo.
	if err := tt.Click("一键预选推荐帧"); err != nil {
		t.Fatal(err)
	}
	b2Idx := -1
	for idx, p := range a.Photos {
		if p.ID == "b2" {
			b2Idx = idx
		}
	}
	if b2Idx < 0 || !a.IsSelected(b2Idx) || len(a.Selected) != 1 {
		t.Fatalf("expected auto-pick to select only recommended frame b2, selected=%v", a.Selected)
	}
	if err := tt.Click("撤销预选"); err != nil {
		t.Fatal(err)
	}
	if len(a.Selected) != 0 {
		t.Fatalf("expected undo to clear auto-picked selection, got %d", len(a.Selected))
	}

	// 5. Open burst review workbench, verify Compare Mode, B promote, C toggle, X pick, Esc exit.
	if err := tt.Click("逐组选片"); err != nil {
		t.Fatal(err)
	}
	if !a.Preview.Open || !a.Cull.Review.Active || !a.Cull.Review.CompareMode {
		t.Fatalf("expected burst review compare mode open: open=%t active=%t compare=%t",
			a.Preview.Open, a.Cull.Review.Active, a.Cull.Review.CompareMode)
	}
	tt.Key(0, ui.KeyX)
	if len(a.Selected) != 1 {
		t.Fatalf("pressing X in burst review should select focused frame, got %d", len(a.Selected))
	}
	prevBase := a.Cull.Review.BaseFrame
	cand := a.Cull.Review.ActiveFrame
	if cand != prevBase {
		tt.Key(0, ui.KeyB)
		if a.Cull.Review.BaseFrame != cand {
			t.Fatalf("pressing B should promote candidate %d to base, got %d", cand, a.Cull.Review.BaseFrame)
		}
	}
	tt.Key(0, ui.KeyC)
	if a.Cull.Review.CompareMode {
		t.Fatal("pressing C should switch from compare mode to single mode")
	}
	tt.Key(0, ui.KeyEscape)
	if a.Preview.Open || a.Cull.Review.Active {
		t.Fatal("pressing Esc should exit burst review")
	}
	_ = time.Second
}

func TestHammingChangeCreatesMergeAndSplitMorphAnimation(t *testing.T) {
	a := state.New(t.Context(), library.New(t.TempDir()))
	// Order is newest-first: p3 (slot 0), p2 (slot 1), p1 (slot 2), p0 (slot 3).
	photos := []library.Photo{
		{ID: "p0", Name: "p0.jpg", Taken: "2026-12-01 13:59:55", Date: "2026-12-01", Kind: "JPEG"},
		{ID: "p1", Name: "p1.jpg", Taken: "2026-12-01 14:00:00", Date: "2026-12-01", Kind: "JPEG"},
		{ID: "p2", Name: "p2.jpg", Taken: "2026-12-01 14:00:05", Date: "2026-12-01", Kind: "JPEG"},
		{ID: "p3", Name: "p3.jpg", Taken: "2026-12-01 14:00:10", Date: "2026-12-01", Kind: "JPEG"},
	}
	a.SetLibrary(library.Result{Root: "/photos", Photos: photos})
	// p1 and p2 are 12 bits apart; p0 and p3 are distinct.
	a.Cull.Scores["p0"] = cull.FrameScore{PhotoID: "p0", DHash: 0x0f0f0f0f0f0f0f0f, Sharpness: 80, Exposure: 85, Composite: 81.25, HasHash: true, Analyzed: true}
	a.Cull.Scores["p1"] = cull.FrameScore{PhotoID: "p1", DHash: 0x0000, Sharpness: 90, Exposure: 90, Composite: 90, HasHash: true, Analyzed: true}
	a.Cull.Scores["p2"] = cull.FrameScore{PhotoID: "p2", DHash: 0x0fff, Sharpness: 70, Exposure: 80, Composite: 72.5, HasHash: true, Analyzed: true}
	a.Cull.Scores["p3"] = cull.FrameScore{PhotoID: "p3", DHash: 0xfffffffff0000000, Sharpness: 85, Exposure: 85, Composite: 85, HasHash: true, Analyzed: true}

	cfg := cull.DefaultConfig()
	cfg.SetMaxHammingDistance(8) // strict: all 4 stay separate
	a.SetCullConfig(cfg)
	a.SetBurstCullingEnabled(true)

	tt := ui.NewTester(rootView(a), 1200, 720)
	tt.Advance(500 * time.Millisecond) // finish initial settle
	if a.GalleryItemCount() != 4 {
		t.Fatalf("expected 4 unmerged items at distance 8, got %d", a.GalleryItemCount())
	}

	// Increase Hamming distance to 16 -> p2 & p1 merge into 1 stack (cover p1) and p0 slides left to fill the gap.
	cfg.SetMaxHammingDistance(16)
	a.SetCullConfig(cfg)
	if a.Cull.Morph == nil || len(a.Cull.Morph.Merges) == 0 {
		t.Fatalf("expected merge flight animation when p2 merges with p1, morph=%+v", a.Cull.Morph)
	}
	if _, sliding := a.Cull.Morph.FromRects["p0"]; !sliding {
		t.Fatalf("expected trailing photo p0 to smoothly slide left, fromRects=%+v", a.Cull.Morph.FromRects)
	}

	// Render mid-flight and completion frames cleanly.
	tt.Frame()
	tt.Advance(150 * time.Millisecond)
	if a.Cull.Morph == nil {
		t.Fatal("expected morph animation still active at 150ms")
	}
	tt.Advance(250 * time.Millisecond)
	if a.Cull.Morph != nil {
		t.Fatal("expected morph animation to clear after duration")
	}

	// Lower Hamming distance back to 8 -> p1 fans back out from the stack rect and p0 slides right.
	cfg.SetMaxHammingDistance(8)
	a.SetCullConfig(cfg)
	if a.Cull.Morph == nil {
		t.Fatal("expected split fan-out morph when lowering Hamming distance")
	}
	if _, fanned := a.Cull.Morph.FromRects["p1"]; !fanned {
		t.Fatalf("expected p1 to smoothly glide back to its own slot on split, fromRects=%+v", a.Cull.Morph.FromRects)
	}
	if _, sliding := a.Cull.Morph.FromRects["p0"]; !sliding {
		t.Fatalf("expected p0 to smoothly slide right on split, fromRects=%+v", a.Cull.Morph.FromRects)
	}
}
