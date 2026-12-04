package ui

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"lightdesk/internal/ui/copyqueue"
	"lightdesk/internal/ui/state"
	"lightdesk/internal/ui/theme"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"lightdesk/internal/library"
)

func TestNativeBrowserInteractions(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a := state.New(ctx, library.New(t.TempDir()))
	updates := make(chan func(), 64)
	a.Update = func(fn func()) { updates <- fn }
	source := nativePhotoFixture(t)
	a.Scan(source)
	waitFor := func(done func() bool, frame func()) {
		t.Helper()
		deadline := time.NewTimer(12 * time.Second)
		defer deadline.Stop()
		for !done() {
			select {
			case update := <-updates:
				update()
				frame()
			case <-deadline.C:
				t.Fatalf("timed out, status %q, task %q", a.Status, a.Task)
			}
		}
	}
	waitFor(func() bool { return a.Task == "" }, func() {})
	if len(a.Photos) != 6 || len(a.Dates) != 2 {
		t.Fatalf("scan failed: %d photos, %d dates, %s", len(a.Photos), len(a.Dates), a.Status)
	}

	tt := ui.NewTester(rootView(a), 1400, 920)
	waitFor(func() bool { return a.Thumbnails.Bitmap(a.Photos[0].ID) != nil }, tt.Frame)
	card := func(i int) ui.Rect {
		t.Helper()
		p := a.Photos[a.Filtered[i]]
		item, found := tt.AccessByRole(ui.RoleListItem, p.Name)
		if !found {
			t.Fatalf("missing %s, texts %q", p.Name, tt.Texts())
		}
		return item.Bounds
	}
	center := func(r ui.Rect) (float32, float32) { return r.X + r.W/2, r.Y + r.H/2 }
	click := func(name string) {
		t.Helper()
		if err := tt.Click(name); err != nil {
			t.Fatal(err)
		}
	}
	chosen := func(n int) {
		t.Helper()
		if len(a.Selected) != n {
			t.Fatalf("selected %d, want %d", len(a.Selected), n)
		}
	}
	first, second, third, fourth := card(0), card(1), card(2), card(3)
	copyToTarget := func(r ui.Rect, byDate bool) {
		t.Helper()
		label := "复制到目标文件夹…"
		if byDate {
			label = "复制到目标文件夹（按拍摄日期建子文件夹）…"
		}
		tt.RightClickAt(center(r))
		for _, removed := range []string{"移动到文件夹", "复制到文件夹"} {
			if slices.Contains(tt.Menu(), removed) {
				t.Fatalf("unexpected menu item %q: %v", removed, tt.Menu())
			}
		}
		if err := tt.ChooseMenuItem(label); err != nil {
			t.Fatal(err)
		}
	}

	tt.ClickAt(center(first))
	chosen(1)
	if err := tt.ClickWith(ui.Cmd, a.Photos[1].Name); err != nil {
		t.Fatal(err)
	}
	chosen(2)
	if err := tt.ClickWith(ui.Cmd, a.Photos[0].Name); err != nil {
		t.Fatal(err)
	}
	chosen(1)
	tt.Advance(600 * time.Millisecond)
	tt.ClickAt(center(first))
	chosen(1)
	if err := tt.ClickWith(ui.Cmd, a.Photos[1].Name); err != nil {
		t.Fatal(err)
	}
	chosen(2)
	if err := tt.ClickWith(ui.Shift, a.Photos[3].Name); err != nil {
		t.Fatal(err)
	}
	chosen(3)

	tt.Key(0, ui.KeySpace)
	if !a.Preview.Open {
		t.Fatal("space did not open preview")
	}
	old := a.Preview.Photo
	tt.Key(0, ui.KeyLeft)
	if a.Preview.Photo == old {
		t.Fatal("left did not navigate the preview")
	}
	waitFor(func() bool { return a.Preview.Image != nil }, tt.Frame)
	tt.Key(0, ui.KeyEscape)
	if a.Preview.Open {
		t.Fatal("Escape did not dismiss preview")
	}
	tt.Key(0, ui.KeyEscape)
	chosen(0)
	tt.Press(first.X+12, first.Y+16)
	tt.Move(third.X+third.W/2, third.Y+third.H/2)
	tt.Release(third.X+third.W/2, third.Y+third.H/2)
	chosen(3)
	tt.Press(first.X+5, first.Y+first.H-29)
	tt.Move(second.X+20, second.Y+second.H-10)
	tt.Release(second.X+20, second.Y+second.H-10)
	chosen(2)
	tt.ClickAt(center(fourth))
	chosen(1)
	tt.ClickAt(center(fourth))
	if !a.Preview.Open {
		t.Fatal("double click did not open preview")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Key(ui.Cmd, ui.KeyA)
	chosen(6)
	tt.ClickAt(center(first))
	chosen(1)

	a.Destination = t.TempDir()
	copyToTarget(first, true)
	if a.CopyQueue == nil || a.CopyQueue.Total != 1 || !tt.HasText("正在估算剩余时间…") {
		t.Fatal("copy button did not start an inline copy task")
	}
	tt.ClickAt(center(second))
	copyToTarget(second, true)
	copyToTarget(second, true)
	if a.CopyQueue == nil || a.CopyQueue.Total != 2 {
		t.Fatal("appending should add new photos once")
	}
	waitFor(func() bool { return a.Task == "" }, tt.Frame)
	noCopyFeedback := func() {
		t.Helper()
		if a.CopyFailures != 0 || tt.HasText("查看复制结果") || tt.HasText("复制结果") || tt.HasText("复制失败 0 张") {
			t.Fatalf("unexpected copy feedback: %v", tt.Texts())
		}
	}
	noCopyFeedback()
	for _, p := range a.Photos[:2] {
		if _, err := os.Stat(filepath.Join(a.Destination, p.Date, p.Name)); err != nil {
			t.Fatal(err)
		}
	}
	copyToTarget(second, true)
	waitFor(func() bool { return a.Task == "" }, tt.Frame)
	noCopyFeedback()

	a.Destination = t.TempDir()
	blocked := filepath.Join(a.Destination, a.Photos[1].Date)
	if err := os.WriteFile(blocked, nil, 0600); err != nil {
		t.Fatal(err)
	}
	copyToTarget(second, true)
	waitFor(func() bool { return a.Task == "" }, tt.Frame)
	selected, hasSelection := tt.Find("已选 1 张")
	failed, hasFailure := tt.Find("复制失败 1 张")
	if !hasSelection || !hasFailure || failed.X < selected.X+selected.W || failed.Y != selected.Y || tt.HasText("查看复制结果") {
		t.Fatalf("copy failure should appear beside the selection: selected=%+v, failed=%+v", selected, failed)
	}
	a.Destination = blocked
	copyToTarget(second, true)
	a.ClearSelection()
	waitFor(func() bool { return a.Task == "" }, tt.Frame)
	if !tt.HasText("已选 0 张") || !tt.HasText("复制失败 1 张") {
		t.Fatalf("copy failure was lost after clearing selection: %v", tt.Texts())
	}

	a.Destination = t.TempDir()
	tt.ClickAt(center(first))
	copyToTarget(first, true)
	tt.ClickAt(center(second))
	copyToTarget(second, true)
	click("取消复制")
	waitFor(func() bool { return a.Task == "" }, tt.Frame)
	if !strings.Contains(a.Status, "复制已取消") {
		t.Fatalf("copy was not cancelled: %q", a.Status)
	}
	noCopyFeedback()
	pending := a.Photos[1]
	if _, err := os.Stat(filepath.Join(a.Destination, pending.Date, pending.Name)); !os.IsNotExist(err) {
		t.Fatalf("queued photo ran after cancellation: %v", err)
	}
	a.Destination = t.TempDir()
	copyToTarget(second, false)
	waitFor(func() bool { return a.Task == "" }, tt.Frame)
	if _, err := os.Stat(filepath.Join(a.Destination, pending.Name)); err != nil {
		t.Fatalf("copy without date folder: %v", err)
	}

	click("描述照片")
	tt.Type("日落海边的猫")
	if a.Search.Draft != "日落海边的猫" {
		t.Fatalf("description field did not accept input: %q", a.Search.Draft)
	}
	tt.Key(ui.Cmd, ui.KeyA)
	if a.Search.Draft != "日落海边的猫" {
		t.Fatal("gallery shortcut interfered with search input")
	}
	tt.Key(0, ui.KeyEscape)
	if len(a.Filtered) != 6 {
		t.Fatalf("clearing search restored %d photos", len(a.Filtered))
	}
	click("10-25")
	if len(a.Filtered) != 1 || !a.SelectedDates["2026-10-25"] {
		t.Fatalf("date filter: %v, %d photos", a.SelectedDates, len(a.Filtered))
	}
	if err := tt.ClickWith(ui.Cmd, "10-26"); err != nil {
		t.Fatal(err)
	}
	if len(a.Filtered) != 6 || len(a.SelectedDates) != 2 {
		t.Fatal("Cmd-click did not add a second date")
	}
	click("10-25")
	if err := tt.ClickWith(ui.Shift, "10-26"); err != nil {
		t.Fatal(err)
	}
	if len(a.SelectedDates) != 2 {
		t.Fatal("Shift-click did not select the date range")
	}
	click("RAW")
	if len(a.Filtered) != 0 {
		t.Fatalf("RAW filter included %d JPEGs", len(a.Filtered))
	}
	a.Destination = t.TempDir()
	if err := tt.RightClick("10-25"); err != nil {
		t.Fatal(err)
	}
	if err := tt.ChooseMenuItem("导出所选 2 个日期"); err != nil {
		t.Fatal(err)
	}
	if a.CopyQueue == nil || a.CopyQueue.Total != 6 {
		t.Fatal("date export did not queue every photo in both dates")
	}
	waitFor(func() bool { return a.Task == "" }, tt.Frame)
	for _, p := range a.Photos {
		if _, err := os.Stat(filepath.Join(a.Destination, p.Date, p.Name)); err != nil {
			t.Fatal(err)
		}
	}
	a.Destination = t.TempDir()
	if err := tt.RightClick("10-25"); err != nil {
		t.Fatal(err)
	}
	if err := tt.ChooseMenuItem("导出 2026-10-25"); err != nil {
		t.Fatal(err)
	}
	if a.CopyQueue == nil || a.CopyQueue.Total != 1 {
		t.Fatal("single-date export included photos from another date")
	}
	waitFor(func() bool { return a.Task == "" }, tt.Frame)
	entries, err := os.ReadDir(a.Destination)
	if err != nil || len(entries) != 1 || entries[0].Name() != "2026-10-25" {
		t.Fatalf("single-date output: %v, %v", entries, err)
	}
	click("全部照片")
}

func TestGalleryScrollsBeyondItsVisibleItems(t *testing.T) {
	a := state.New(context.Background(), nil)
	for i := range 360 {
		name := fmt.Sprintf("PHOTO-%03d.JPG", i)
		a.Photos = append(a.Photos, library.Photo{ID: name, Name: name, Kind: "JPEG"})
	}
	a.ApplyFilters()
	tt := ui.NewTester(rootView(a), 860, 580)
	first, ok := tt.AccessByRole(ui.RoleListItem, a.Photos[0].Name)
	if !ok {
		t.Fatal("initial gallery did not render its first photo")
	}
	last := a.Photos[len(a.Photos)-1].Name
	if _, ok := tt.AccessByRole(ui.RoleListItem, last); ok {
		t.Fatal("an off-screen photo was constructed")
	}
	tt.ClickAt(first.Bounds.X+16, first.Bounds.Y+20)
	tt.Key(0, ui.KeyEnd)
	if !a.IsSelected(len(a.Photos) - 1) {
		t.Fatal("End did not select the last photo")
	}
	if item, ok := tt.AccessByRole(ui.RoleListItem, last); !ok || item.Bounds.H <= 0 {
		t.Fatal("last photo was not brought into view")
	}
	tt.Key(ui.Cmd, ui.KeyA)
	if len(a.Selected) != len(a.Photos) {
		t.Fatal("Select All omitted off-screen photos")
	}
	tt.Key(0, ui.KeyHome)
	grid, ok := tt.AccessByRole(ui.RoleList, "照片网格")
	if !ok {
		t.Fatal("missing gallery bounds")
	}
	x, y := first.Bounds.X+50, grid.Bounds.Y+grid.Bounds.H-5
	tt.Press(x, first.Bounds.Y+42)
	tt.Move(x+26, y)
	tt.Advance(200 * time.Millisecond)
	if a.Gallery.Scroll.Y <= 14 {
		t.Fatal("dragging to the bottom edge did not keep scrolling")
	}
	tt.Release(x+26, y)
}

func nativePhotoFixture(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	for i := range 6 {
		name := filepath.Join(root, fmt.Sprintf("DSC%05d.JPG", i))
		f, err := os.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		img := image.NewRGBA(image.Rect(0, 0, 180, 120))
		for y := range 120 {
			for x := range 180 {
				img.SetRGBA(x, y, color.RGBA{R: uint8(i * 40), G: uint8(x), B: uint8(y), A: 255})
			}
		}
		err = jpeg.Encode(f, img, nil)
		f.Close()
		if err != nil {
			t.Fatal(err)
		}
		day := 26
		if i == 5 {
			day = 25
		}
		stamp := time.Date(2026, time.October, day, 12, 5-i, 0, 0, time.Local)
		if err := os.Chtimes(name, stamp, stamp); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func TestScanBatchesUpdateTheGalleryWithoutLosingSelection(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a := state.New(ctx, library.New(t.TempDir()))
	a.Update = func(func()) {}
	first := library.Photo{ID: "first", Name: "first.JPG", Taken: "2026-10-25 12:00:00", Date: "2026-10-25", Kind: "JPEG"}
	next := library.Photo{ID: "next", Name: "next.JPG", Taken: "2026-10-26 12:00:00", Date: "2026-10-26", Kind: "JPEG"}
	a.SetLibrary(library.Result{Root: t.TempDir(), Photos: []library.Photo{first}})
	a.Task = "扫描照片"
	tt := ui.NewTester(rootView(a), 860, 580)
	item, ok := tt.AccessByRole(ui.RoleListItem, first.Name)
	if !ok {
		t.Fatal("first batch was hidden during the scan")
	}
	x, y := item.Bounds.X+item.Bounds.W/2, item.Bounds.Y+item.Bounds.H/2
	tt.Press(x, y)
	a.AppendScanPhotos([]library.Photo{next})
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleListItem, next.Name); ok {
		t.Fatal("batch reordered the photos during pointer capture")
	}
	tt.Release(x, y)
	if _, ok := tt.AccessByRole(ui.RoleListItem, next.Name); !ok {
		t.Fatal("next batch did not become visible")
	}
	if len(a.Selected) != 1 || !a.IsSelected(0) || a.Filtered[0] != 1 || a.Filtered[a.Cursor] != 0 {
		t.Fatalf("adding a newer photo disrupted ordering or selection: %+v, %+v", a.Filtered, a.Selected)
	}
}

func TestScanPlaceholdersReserveTheGridWithoutSelectingUnloadedPhotos(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a := state.New(ctx, library.New(t.TempDir()))
	a.Update = func(func()) {}
	a.SetLibrary(library.Result{Root: t.TempDir()})
	a.Task = "扫描照片"
	a.ScanTotal = 360
	tt := ui.NewTester(rootView(a), 860, 580)
	if a.Gallery.Scroll.MaxY <= 0 || !tt.HasText("0/360") {
		t.Fatal("the discovered total did not reserve a scrollable grid")
	}
	if _, ok := tt.Find("查看索引详情"); !ok {
		t.Fatal("scan task did not display the bottom-left circular progress ring")
	}
	if len(a.Filtered) != 0 {
		t.Fatal("placeholder tiles appeared in the photo selection")
	}

	// Showing a ready photo in the grid must not shrink the scroll extent.
	fullExtent := a.Gallery.Scroll.MaxY
	a.AppendScanPhotos([]library.Photo{{ID: "ready", Name: "ready.JPG", Kind: "JPEG",
		Taken: "2026-10-26 12:00:00", Date: "2026-10-26"}})
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleListItem, "ready.JPG"); !ok || a.Gallery.Scroll.MaxY != fullExtent {
		t.Fatal("a ready photo changed the reserved grid size or remained hidden")
	}
	tt.Key(ui.Cmd, ui.KeyA)
	if len(a.Selected) != 1 || !a.IsSelected(0) {
		t.Fatal("Select All did not select only the ready photo")
	}

	a.Gallery.Scroll.Y = fullExtent
	tt.Frame()
	if a.Gallery.Scroll.Y != fullExtent {
		t.Fatal("placeholder rows could not be reached")
	}
	a.ScanTotal = 0
	tt.Frame()
	if a.Gallery.Scroll.MaxY != 0 {
		t.Fatal("placeholder rows remained after scan completion")
	}
}

func TestCopyStatusFitsOneRowAtMinimumWindowWidth(t *testing.T) {
	a := state.New(context.Background(), nil)
	a.Destination = "/Volumes/Shared/Exports/One Very Long Folder Name/Another Long Destination Name"
	tt := ui.NewTester(rootView(a), 860, 580)
	now := tt.Now()
	q := &copyqueue.Queue{
		Started: now.Add(-2 * time.Second), Total: 234, TotalBytes: 128 << 20,
		Progress: library.Progress{Done: 9, BytesDone: 32 << 20, Transferred: 32 << 20},
	}
	q.RecordSpeedSample(q.Started, 0)
	q.RecordSpeedSample(now, q.Progress.Transferred)
	a.Task, a.CopyQueue = state.CopyTask, q
	tt.Frame()

	for _, tc := range []struct {
		width, height int
		count         string
	}{
		{860, 580, "9/234 张"},
		{1400, 920, "复制 · 9 / 234 张"},
	} {
		tt.SetSize(tc.width, tc.height)
		labels := []string{tc.count, "16.0 MB/s", "剩余约 6 秒", "取消复制"}
		var centerY, right float32
		for i, label := range labels {
			rect, ok := tt.Find(label)
			if !ok || rect.W <= 0 || rect.H <= 0 || rect.X < right || rect.X+rect.W > float32(tc.width) {
				t.Fatalf("%d DIP: footer item %q did not fit in order: %+v", tc.width, label, rect)
			}
			right = rect.X + rect.W
			y := rect.Y + rect.H/2
			if i == 0 {
				centerY = y
			} else if y < centerY-1 || y > centerY+1 {
				t.Fatalf("%d DIP: %q was outside the footer row: %+v", tc.width, label, rect)
			}
		}
		// Last footer item ("取消复制") should align flush near the right edge of the window.
		if float32(tc.width)-right > 45 {
			t.Fatalf("%d DIP: footer was not aligned flush right (right=%.1f)", tc.width, right)
		}
	}
}

func TestClipboardProgressAnimatesInAndOut(t *testing.T) {
	a := state.New(t.Context(), nil)
	a.SystemPhotos.Active = true
	a.SetLibrary(library.Result{Photos: []library.Photo{{ID: "photo", AssetID: "asset", Name: "照片"}}})
	a.SetSelected(0, true)
	view := ui.NewTester(rootView(a), 860, 580)
	footer := func() []byte {
		frame := view.Image()
		return bytes.Clone(frame.Pix[len(frame.Pix)-80*frame.Stride:])
	}
	selection := footer()
	q := copyqueue.New(t.Context(), "", view.Now())
	q.Clipboard, q.Total = true, 1
	a.Task, a.CopyQueue = state.CopyTask, q
	view.Frame()
	entering := footer()
	view.Advance(100 * time.Millisecond)
	if bytes.Equal(entering, footer()) {
		t.Fatal("clipboard progress did not animate in")
	}
	view.Advance(400 * time.Millisecond)
	if !view.HasText("准备剪贴板 · 0/1 张") {
		t.Fatal("clipboard progress did not appear")
	}

	a.Task, a.CopyQueue = "", nil
	view.Frame()
	if view.HasText("已选 1 张") {
		t.Fatal("selection appeared before clipboard progress finished leaving")
	}
	leaving := footer()
	view.Advance(100 * time.Millisecond)
	if bytes.Equal(leaving, footer()) {
		t.Fatal("clipboard progress did not animate out")
	}
	view.Advance(400 * time.Millisecond)
	if !view.HasText("已选 1 张") {
		t.Fatalf("selection did not return after the exit animation: %v", view.Texts())
	}
	if !bytes.Equal(selection, footer()) {
		t.Fatal("footer differs from its starting state after the exit animation")
	}
}

func TestSystemPhotosCopyOptionsInContextMenu(t *testing.T) {
	a := state.New(t.Context(), nil)
	a.SystemPhotos.Active = true
	a.SetLibrary(library.Result{Photos: []library.Photo{{ID: "photo", AssetID: "asset", Name: "系统相片样本"}}})
	view := ui.NewTester(rootView(a), 860, 580)
	if err := view.RightClick("系统相片样本"); err != nil {
		t.Fatal(err)
	}
	for _, label := range []string{"复制到目标文件夹…", "复制到目标文件夹（按拍摄日期建子文件夹）…"} {
		if !slices.Contains(view.Menu(), label) {
			t.Fatalf("missing %q in system photo menu: %v", label, view.Menu())
		}
	}
}

func TestContentHuggingSelectionPill(t *testing.T) {
	a := state.New(context.Background(), nil)
	a.Photos = []library.Photo{
		{ID: "p1", Name: "DSC00001.JPG", Size: 4_800_000, Date: "2026-10-25", Kind: "JPEG"},
		{ID: "p2", Name: "DSC00002.ARW", Size: 34_200_000, Date: "2026-10-25", Kind: "RAW"},
	}
	a.ApplyFilters()
	tt := ui.NewTester(rootView(a), 1280, 820)

	// No redundant left copy-destination button and no selection pill when nothing is selected.
	if _, ok := tt.Find("复制目标…"); ok {
		t.Fatal("redundant footer copy-destination button should be removed")
	}
	if _, ok := tt.Find("当前所选"); ok {
		t.Fatal("bottom-right selection pill should be hidden when zero photos are selected")
	}

	for _, label := range []string{"创建文件夹", "复制所选", "重新扫描"} {
		if _, found := tt.Find(label); found {
			t.Fatalf("obsolete control %q is visible", label)
		}
	}

	// Selecting photos reveals the content-hugging bottom-right Liquid Glass pill.
	a.SelectAll()
	tt.Frame()
	loupeRect, ok := tt.Find("当前所选")
	if !ok || loupeRect.W <= 0 {
		t.Fatalf("missing bottom-right selection pill: %+v", loupeRect)
	}
	if !tt.HasText("已选 2 张") {
		t.Fatalf("selection pill missing selected count: %q", tt.Texts())
	}
	if loupeRect.W > 280 {
		t.Fatalf("selection pill should hug its text rather than span the stage: %+v", loupeRect)
	}
	if rightGap := float32(1280) - (loupeRect.X + loupeRect.W); rightGap > 36 {
		t.Fatalf("selection pill not anchored bottom-right: gap=%.1f, rect=%+v", rightGap, loupeRect)
	}
}

func TestThemeModeToggleAndShortcut(t *testing.T) {
	a := state.New(context.Background(), nil)
	tt := ui.NewTester(rootView(a), 1100, 720)

	// Starts following system appearance.
	if a.Theme != theme.System || a.EffectiveDark(false) || !a.EffectiveDark(true) {
		t.Fatalf("unexpected initial theme mode: %v", a.Theme)
	}

	if err := tt.Click("切换外观"); err != nil {
		t.Fatal(err)
	}
	if a.Theme != theme.Dark || !a.EffectiveDark(false) {
		t.Fatalf("clicking theme toggle did not activate dark mode: %v", a.Theme)
	}
	if info, ok := tt.AccessByRole(ui.RoleButton, "切换外观"); !ok || !info.Checked {
		t.Fatalf("theme toggle button was not marked selected in dark mode: %+v, ok=%v", info, ok)
	}

	if err := tt.Click("切换外观"); err != nil {
		t.Fatal(err)
	}
	if a.Theme != theme.Light || a.EffectiveDark(true) {
		t.Fatalf("clicking theme toggle did not return to light mode: %v", a.Theme)
	}

	// Cmd+Shift+D toggles between Light and Dark mode.
	tt.Key(ui.Super|ui.Shift, ui.KeyD)
	if a.Theme != theme.Dark {
		t.Fatalf("shortcut did not toggle to dark mode: %v", a.Theme)
	}
	tt.Key(ui.Super|ui.Shift, ui.KeyD)
	if a.Theme != theme.Light {
		t.Fatalf("shortcut did not toggle back to light mode: %v", a.Theme)
	}
}
