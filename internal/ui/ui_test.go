package ui

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"a7c-browser/internal/server"
	"github.com/egoist/mygo/ui"
)

func TestNativeBrowserInteractions(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a := newBrowser(ctx, server.New(t.TempDir()))
	updates := make(chan func(), 64)
	a.update = func(fn func()) { updates <- fn }
	source := nativePhotoFixture(t)
	a.scan(source)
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
				t.Fatalf("timed out, status %q, task %q", a.status, a.task)
			}
		}
	}
	waitFor(func() bool { return a.task == "" }, func() {})
	if len(a.photos) != 6 || len(a.dates) != 2 {
		t.Fatalf("scan failed: %d photos, %d dates, %s", len(a.photos), len(a.dates), a.status)
	}

	tt := ui.NewTester(a.view, 1400, 920)
	waitFor(func() bool { return a.thumbnails.items[a.photos[0].ID].bitmap != nil }, tt.Frame)
	card := func(i int) ui.Rect {
		t.Helper()
		p := a.photos[a.filtered[i]]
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
		if len(a.selected) != n {
			t.Fatalf("selected %d, want %d", len(a.selected), n)
		}
	}
	first, second, third, fourth := card(0), card(1), card(2), card(3)

	click("选择 " + a.photos[0].Name)
	click("选择 " + a.photos[1].Name)
	chosen(2)
	click("选择 " + a.photos[0].Name)
	chosen(1)
	tt.ClickAt(center(first))
	chosen(1)
	if err := tt.ClickWith(ui.Cmd, a.photos[1].Name); err != nil {
		t.Fatal(err)
	}
	chosen(2)
	if err := tt.ClickWith(ui.Shift, a.photos[3].Name); err != nil {
		t.Fatal(err)
	}
	chosen(3)

	tt.Key(0, ui.KeySpace)
	if !a.previewOpen {
		t.Fatal("space did not open preview")
	}
	old := a.previewPhoto
	tt.Key(0, ui.KeyLeft)
	if a.previewPhoto == old {
		t.Fatal("left did not navigate the preview")
	}
	waitFor(func() bool { return a.previewImage != nil }, tt.Frame)
	tt.Key(0, ui.KeyEscape)
	if a.previewOpen {
		t.Fatal("Escape did not dismiss preview")
	}
	click("取消选择")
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
	if !a.previewOpen {
		t.Fatal("double click did not open preview")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Key(ui.Cmd, ui.KeyA)
	chosen(6)
	tt.ClickAt(center(first))
	chosen(1)

	a.destination = t.TempDir()
	tt.Key(ui.Cmd, ui.KeyC)
	if a.copyQueue == nil || a.copyQueue.total != 1 || !tt.HasText("正在估算剩余时间…") {
		t.Fatal("copy shortcut did not start an inline copy task")
	}
	tt.ClickAt(center(second))
	click("追加复制")
	click("追加复制")
	if a.copyQueue == nil || a.copyQueue.total != 2 {
		t.Fatal("appending should add new photos once")
	}
	waitFor(func() bool { return a.task == "" }, tt.Frame)
	click("查看复制结果")
	if !a.resultsOpen || !strings.Contains(a.copyResult, "已复制 2 张") {
		t.Fatalf("missing copy result: %q", a.copyResult)
	}
	for _, p := range a.photos[:2] {
		if _, err := os.Stat(filepath.Join(a.destination, p.Date, p.Name)); err != nil {
			t.Fatal(err)
		}
	}
	tt.Key(0, ui.KeyEscape)
	click("复制所选")
	waitFor(func() bool { return a.task == "" }, tt.Frame)
	if !strings.Contains(a.copyResult, "跳过同名文件 1 张") {
		t.Fatalf("copy collision went unreported: %q", a.copyResult)
	}

	a.destination = t.TempDir()
	tt.ClickAt(center(first))
	click("复制所选")
	tt.ClickAt(center(second))
	click("追加复制")
	click("取消复制")
	waitFor(func() bool { return a.task == "" }, tt.Frame)
	if !strings.Contains(a.copyResult, "复制已取消") {
		t.Fatalf("copy was not cancelled: %q", a.copyResult)
	}
	pending := a.photos[1]
	if _, err := os.Stat(filepath.Join(a.destination, pending.Date, pending.Name)); !os.IsNotExist(err) {
		t.Fatalf("queued photo ran after cancellation: %v", err)
	}

	click("搜索文件名")
	tt.Type("NO_SUCH_PHOTO")
	if len(a.filtered) != 0 || !tt.HasText("没有符合条件的照片") {
		t.Fatal("search did not filter the gallery")
	}
	tt.Key(ui.Cmd, ui.KeyA)
	if a.query != "NO_SUCH_PHOTO" {
		t.Fatal("gallery shortcut interfered with search")
	}
	tt.Key(0, ui.KeyEscape)
	if len(a.filtered) != 6 {
		t.Fatalf("clearing search restored %d photos", len(a.filtered))
	}
	click("10-25")
	if len(a.filtered) != 1 || !a.selectedDates["2026-10-25"] {
		t.Fatalf("date filter: %v, %d photos", a.selectedDates, len(a.filtered))
	}
	if err := tt.ClickWith(ui.Cmd, "10-26"); err != nil {
		t.Fatal(err)
	}
	if len(a.filtered) != 6 || len(a.selectedDates) != 2 {
		t.Fatal("Cmd-click did not add a second date")
	}
	click("10-25")
	if err := tt.ClickWith(ui.Shift, "10-26"); err != nil {
		t.Fatal(err)
	}
	if len(a.selectedDates) != 2 {
		t.Fatal("Shift-click did not select the date range")
	}
	click("RAW")
	if len(a.filtered) != 0 {
		t.Fatalf("RAW filter included %d JPEGs", len(a.filtered))
	}
	a.destination = t.TempDir()
	a.byDate = false
	if err := tt.RightClick("10-25"); err != nil {
		t.Fatal(err)
	}
	if err := tt.ChooseMenuItem("导出所选 2 个日期"); err != nil {
		t.Fatal(err)
	}
	if a.copyQueue == nil || a.copyQueue.total != 6 {
		t.Fatal("date export did not queue every photo in both dates")
	}
	waitFor(func() bool { return a.task == "" }, tt.Frame)
	for _, p := range a.photos {
		if _, err := os.Stat(filepath.Join(a.destination, p.Date, p.Name)); err != nil {
			t.Fatal(err)
		}
	}
	a.destination = t.TempDir()
	if err := tt.RightClick("10-25"); err != nil {
		t.Fatal(err)
	}
	if err := tt.ChooseMenuItem("导出 2026-10-25"); err != nil {
		t.Fatal(err)
	}
	if a.copyQueue == nil || a.copyQueue.total != 1 {
		t.Fatal("single-date export included photos from another date")
	}
	waitFor(func() bool { return a.task == "" }, tt.Frame)
	entries, err := os.ReadDir(a.destination)
	if err != nil || len(entries) != 1 || entries[0].Name() != "2026-10-25" {
		t.Fatalf("single-date output: %v, %v", entries, err)
	}
	click("全部照片")
}

func TestGalleryScrollsBeyondItsVisibleItems(t *testing.T) {
	a := newBrowser(context.Background(), nil)
	for i := range 360 {
		name := fmt.Sprintf("PHOTO-%03d.JPG", i)
		a.photos = append(a.photos, server.Photo{ID: name, Name: name, Kind: "JPEG"})
	}
	a.applyFilters()
	tt := ui.NewTester(a.view, 860, 580)
	first, ok := tt.AccessByRole(ui.RoleListItem, a.photos[0].Name)
	if !ok {
		t.Fatal("initial gallery did not render its first photo")
	}
	last := a.photos[len(a.photos)-1].Name
	if _, ok := tt.AccessByRole(ui.RoleListItem, last); ok {
		t.Fatal("an off-screen photo was constructed")
	}
	tt.ClickAt(first.Bounds.X+16, first.Bounds.Y+20)
	tt.Key(0, ui.KeyEnd)
	if !a.isSelected(len(a.photos) - 1) {
		t.Fatal("End did not select the last photo")
	}
	if item, ok := tt.AccessByRole(ui.RoleListItem, last); !ok || item.Bounds.H <= 0 {
		t.Fatal("last photo was not brought into view")
	}
	tt.Key(ui.Cmd, ui.KeyA)
	if len(a.selected) != len(a.photos) {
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
	if a.gallery.scroll.Y <= 14 {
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
	a := newBrowser(ctx, server.New(t.TempDir()))
	a.update = func(func()) {}
	first := server.Photo{ID: "first", Name: "first.JPG", Taken: "2026-10-25 12:00:00", Date: "2026-10-25", Kind: "JPEG"}
	next := server.Photo{ID: "next", Name: "next.JPG", Taken: "2026-10-26 12:00:00", Date: "2026-10-26", Kind: "JPEG"}
	a.setLibrary(server.Result{Root: t.TempDir(), Photos: []server.Photo{first}})
	a.task = "扫描照片"
	tt := ui.NewTester(a.view, 860, 580)
	item, ok := tt.AccessByRole(ui.RoleListItem, first.Name)
	if !ok {
		t.Fatal("first batch was hidden during the scan")
	}
	x, y := item.Bounds.X+item.Bounds.W/2, item.Bounds.Y+item.Bounds.H/2
	tt.Press(x, y)
	a.appendScanPhotos([]server.Photo{next})
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleListItem, next.Name); ok {
		t.Fatal("batch reordered the photos during pointer capture")
	}
	tt.Release(x, y)
	if _, ok := tt.AccessByRole(ui.RoleListItem, next.Name); !ok {
		t.Fatal("next batch did not become visible")
	}
	if len(a.selected) != 1 || !a.isSelected(0) || a.filtered[0] != 1 || a.filtered[a.cursor] != 0 {
		t.Fatalf("adding a newer photo disrupted ordering or selection: %+v, %+v", a.filtered, a.selected)
	}
}

func TestScanPlaceholdersReserveTheGridWithoutSelectingUnloadedPhotos(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a := newBrowser(ctx, server.New(t.TempDir()))
	a.update = func(func()) {}
	a.setLibrary(server.Result{Root: t.TempDir()})
	a.task = "扫描照片"
	a.scanTotal = 360
	tt := ui.NewTester(a.view, 860, 580)
	if a.gallery.scroll.MaxY <= 0 || !tt.HasText("正在读取 0 / 360 张照片") {
		t.Fatal("the discovered total did not reserve a scrollable grid")
	}
	if len(a.filtered) != 0 {
		t.Fatal("placeholder tiles appeared in the photo selection")
	}

	// Showing a ready photo in the grid must not shrink the scroll extent.
	fullExtent := a.gallery.scroll.MaxY
	a.appendScanPhotos([]server.Photo{{ID: "ready", Name: "ready.JPG", Kind: "JPEG",
		Taken: "2026-10-26 12:00:00", Date: "2026-10-26"}})
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleListItem, "ready.JPG"); !ok || a.gallery.scroll.MaxY != fullExtent {
		t.Fatal("a ready photo changed the reserved grid size or remained hidden")
	}
	tt.Key(ui.Cmd, ui.KeyA)
	if len(a.selected) != 1 || !a.isSelected(0) {
		t.Fatal("Select All did not select only the ready photo")
	}

	a.gallery.scroll.Y = fullExtent
	tt.Frame()
	if a.gallery.scroll.Y != fullExtent {
		t.Fatal("placeholder rows could not be reached")
	}
	a.scanTotal = 0
	tt.Frame()
	if a.gallery.scroll.MaxY != 0 {
		t.Fatal("placeholder rows remained after scan completion")
	}
}

func TestCopyStatusFitsOneRowAtMinimumWindowWidth(t *testing.T) {
	a := newBrowser(context.Background(), nil)
	a.destination = "/Volumes/Shared/Exports/One Very Long Folder Name/Another Long Destination Name"
	tt := ui.NewTester(a.view, 860, 580)
	now := tt.Now()
	q := &copyQueue{
		started: now.Add(-2 * time.Second), total: 234, totalBytes: 128 << 20,
		progress: server.Progress{Done: 9, BytesDone: 32 << 20, Transferred: 32 << 20},
	}
	q.recordSpeedSample(q.started, 0)
	q.recordSpeedSample(now, q.progress.Transferred)
	a.task, a.copyQueue = copyTask, q
	tt.Frame()

	for _, tc := range []struct {
		width, height int
		count         string
	}{
		{860, 580, "9/234 张"},
		{1400, 920, "复制 · 9 / 234 张"},
	} {
		tt.SetSize(tc.width, tc.height)
		labels := []string{a.destination, tc.count, "16.0 MB/s", "剩余约 6 秒", "取消复制"}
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
		if float32(tc.width)-right > 40 {
			t.Fatalf("%d DIP: footer was not aligned flush right (right=%.1f)", tc.width, right)
		}
	}
}

func TestHeaderFolderSwitchAndRightAlignedStatus(t *testing.T) {
	a := newBrowser(context.Background(), nil)
	a.status = "扫描完成 · 403 张照片 · 复用 403 张缓存"
	tt := ui.NewTester(a.view, 1280, 820)

	// No redundant left copy-destination button in the footer.
	if _, ok := tt.Find("复制目标…"); ok {
		t.Fatal("redundant footer copy-destination button should be removed")
	}

	// "创建文件夹" switch sits directly to the left of "复制所选" in the top-right header.
	sw, ok := tt.AccessByRole(ui.RoleSwitch, "创建文件夹")
	if !ok {
		t.Fatal("missing macOS switch labeled 创建文件夹")
	}
	copyRect, ok := tt.Find("复制所选")
	if !ok {
		t.Fatal("missing 复制所选 button")
	}
	if sw.Bounds.X+sw.Bounds.W > copyRect.X || sw.Bounds.Y > 80 {
		t.Fatalf("switch %+v should sit to the left of 复制所选 %+v in header", sw.Bounds, copyRect)
	}

	// Clicking the switch toggles a.byDate.
	before := a.byDate
	tt.ClickAt(sw.Bounds.X+sw.Bounds.W/2, sw.Bounds.Y+sw.Bounds.H/2)
	if a.byDate == before {
		t.Fatal("clicking 创建文件夹 switch did not toggle a.byDate")
	}

	// Footer status text sits flush to the right edge.
	statusRect, ok := tt.Find(a.status)
	if !ok {
		t.Fatalf("missing footer status text %q", a.status)
	}
	if rightGap := float32(1280) - (statusRect.X + statusRect.W); rightGap > 40 {
		t.Fatalf("footer status text not flush right: gap=%.1f, rect=%+v", rightGap, statusRect)
	}
}

func TestThemeModeToggleAndShortcut(t *testing.T) {
	a := newBrowser(context.Background(), nil)
	tt := ui.NewTester(a.view, 1100, 720)

	// Starts following system appearance.
	if a.theme != themeSystem || a.effectiveDark(false) || !a.effectiveDark(true) {
		t.Fatalf("unexpected initial theme mode: %v", a.theme)
	}

	if err := tt.Click("夜间模式"); err != nil {
		t.Fatal(err)
	}
	if a.theme != themeDark || !a.effectiveDark(false) {
		t.Fatalf("clicking dark toggle did not activate dark mode: %v", a.theme)
	}
	if info, ok := tt.AccessByRole(ui.RoleButton, "夜间模式"); !ok || !info.Checked {
		t.Fatalf("dark toggle button was not marked pressed: %+v, ok=%v", info, ok)
	}

	if err := tt.Click("浅色模式"); err != nil {
		t.Fatal(err)
	}
	if a.theme != themeLight || a.effectiveDark(true) {
		t.Fatalf("clicking light toggle did not activate light mode: %v", a.theme)
	}

	// Cmd+Shift+D toggles between Light and Dark mode.
	tt.Key(ui.Super|ui.Shift, ui.KeyD)
	if a.theme != themeDark {
		t.Fatalf("shortcut did not toggle to dark mode: %v", a.theme)
	}
	tt.Key(ui.Super|ui.Shift, ui.KeyD)
	if a.theme != themeLight {
		t.Fatalf("shortcut did not toggle back to light mode: %v", a.theme)
	}
}
