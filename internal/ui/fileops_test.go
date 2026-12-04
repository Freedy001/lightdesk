package ui

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
	"lightdesk/internal/library"
	"lightdesk/internal/ui/state"
)

func testTempTrash(t *testing.T) func(string) (string, error) {
	t.Helper()
	trashDir := t.TempDir()
	seq := 0
	return func(path string) (string, error) {
		seq++
		dst := filepath.Join(trashDir, fmt.Sprintf("%d_%s", seq, filepath.Base(path)))
		if err := os.Rename(path, dst); err != nil {
			return "", err
		}
		return dst, nil
	}
}

func TestMarqueeCopyClipboardAndContextMenuDelete(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	lib := library.New(t.TempDir())
	lib.TrashFile = testTempTrash(t)
	a := state.New(ctx, lib)
	updates := make(chan func(), 64)
	a.Update = func(fn func()) { updates <- fn }

	source := nativePhotoFixture(t)
	a.Scan(source)
	waitFor := func(done func() bool, frame func()) {
		t.Helper()
		deadline := time.NewTimer(10 * time.Second)
		defer deadline.Stop()
		for !done() {
			select {
			case fn := <-updates:
				fn()
				frame()
			case <-deadline.C:
				t.Fatalf("timed out, status=%q, task=%q", a.Status, a.Task)
			}
		}
	}
	waitFor(func() bool { return a.Task == "" }, func() {})

	tt := ui.NewTester(rootView(a), 1400, 920)
	card := func(i int) ui.Rect {
		t.Helper()
		p := a.Photos[a.Filtered[i]]
		item, ok := tt.AccessByRole(ui.RoleListItem, p.Name)
		if !ok {
			t.Fatalf("missing card %s", p.Name)
		}
		return item.Bounds
	}

	// 1. Marquee select first 3 photos and press Cmd+C -> multi-file clipboard.
	first, third := card(0), card(2)
	tt.Press(first.X+10, first.Y+14)
	tt.Move(third.X+third.W/2, third.Y+third.H/2)
	tt.Release(third.X+third.W/2, third.Y+third.H/2)
	if len(a.Selected) != 3 {
		t.Fatalf("marquee selected %d photos, want 3", len(a.Selected))
	}
	tt.Key(ui.Cmd, ui.KeyC)
	files, err := tt.ClipboardData().Files()
	if err != nil {
		t.Fatalf("clipboard Files(): %v", err)
	}
	if len(files) != 3 {
		t.Fatalf("clipboard files = %v, want 3 files", files)
	}
	for i := range 3 {
		want := a.Photos[a.Filtered[i]].Path
		if !slices.Contains(files, want) {
			t.Fatalf("clipboard missing %s, got %v", want, files)
		}
	}

	// 2. Right-click a selected photo card -> immediate delete via context menu (no popup), then Cmd+Z undo!
	if err := tt.RightClick(a.Photos[a.Filtered[0]].Name); err != nil {
		t.Fatalf("right click failed: %v", err)
	}
	if err := tt.ChooseMenuItem("删除 (3 张)"); err != nil {
		t.Fatalf("choose delete menu item: %v (menu=%v)", err, tt.Menu())
	}
	waitFor(func() bool { return len(a.Photos) == 3 }, tt.Frame)
	for _, deleted := range files {
		if _, err := os.Stat(deleted); !os.IsNotExist(err) {
			t.Fatalf("deleted file %s still exists", deleted)
		}
	}

	// 3. Cmd+Z undoes the deletion and restores all 3 files back to disk and gallery.
	tt.Key(ui.Cmd, ui.KeyZ)
	waitFor(func() bool { return len(a.Photos) == 6 }, tt.Frame)
	for _, restored := range files {
		if _, err := os.Stat(restored); err != nil {
			t.Fatalf("restored file %s missing after Cmd+Z: %v", restored, err)
		}
	}
}

func TestPasteAndDropOnlyAllowedInSelectedFolder(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	root := t.TempDir()
	albumA := filepath.Join(root, "AlbumA")
	albumB := filepath.Join(root, "AlbumB")
	if err := os.MkdirAll(albumA, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(albumB, 0755); err != nil {
		t.Fatal(err)
	}
	imgBytes := makeTestPNG(t)
	seedPath := filepath.Join(albumA, "seed.png")
	if err := os.WriteFile(seedPath, imgBytes, 0600); err != nil {
		t.Fatal(err)
	}
	externalDir := t.TempDir()
	ext1 := filepath.Join(externalDir, "ext1.png")
	ext2 := filepath.Join(externalDir, "ext2.png")
	if err := os.WriteFile(ext1, imgBytes, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ext2, imgBytes, 0600); err != nil {
		t.Fatal(err)
	}

	lib := library.New(t.TempDir())
	lib.TrashFile = testTempTrash(t)
	a := state.New(ctx, lib)
	updates := make(chan func(), 64)
	a.Update = func(fn func()) { updates <- fn }
	a.Scan(root)
	waitFor := func(done func() bool, frame func()) {
		t.Helper()
		deadline := time.NewTimer(10 * time.Second)
		defer deadline.Stop()
		for !done() {
			select {
			case fn := <-updates:
				fn()
				frame()
			case <-deadline.C:
				t.Fatalf("timed out, status=%q, photos=%d", a.Status, len(a.Photos))
			}
		}
	}
	waitFor(func() bool { return a.Task == "" }, func() {})

	tt := ui.NewTester(rootView(a), 1400, 920)
	fileClip, err := transfer.FileData(ext1, ext2)
	if err != nil {
		t.Fatal(err)
	}
	tt.SetClipboardData(fileClip)

	// 1. In Shooting Dates tab: Cmd+V paste and DropFiles must NOT import.
	if a.SidebarTab != state.DatesTab {
		t.Fatalf("expected initial tab DatesTab, got %d", a.SidebarTab)
	}
	tt.Key(ui.Cmd, ui.KeyV)
	if !strings.Contains(a.Status, "不支持粘贴") {
		t.Fatalf("expected paste rejection notice in DatesTab, got status=%q", a.Status)
	}
	tt.DropFiles(900, 460, ext1)
	if !strings.Contains(a.Status, "不支持导入") {
		t.Fatalf("expected drop rejection notice in DatesTab, got status=%q", a.Status)
	}
	if len(a.Photos) != 1 {
		t.Fatalf("photos modified while in DatesTab: count=%d", len(a.Photos))
	}

	// 2. Switch to Folders tab without selecting a specific folder: still blocked.
	if err := tt.Click("文件夹"); err != nil {
		t.Fatal(err)
	}
	if a.ActiveFolder() != "" {
		t.Fatalf("expected empty ActiveFolder initially, got %q", a.ActiveFolder())
	}
	tt.Key(ui.Cmd, ui.KeyV)
	if !strings.Contains(a.Status, "不支持粘贴") {
		t.Fatalf("expected paste rejection when no folder selected, got %q", a.Status)
	}

	// 3. Select empty folder AlbumB: Cmd+V pastes both clipboard files!
	if err := tt.Click("AlbumB"); err != nil {
		t.Fatal(err)
	}
	if a.ActiveFolder() != albumB {
		realB, _ := filepath.EvalSymlinks(albumB)
		if a.ActiveFolder() != realB {
			t.Fatalf("ActiveFolder = %q, want %q", a.ActiveFolder(), albumB)
		}
	}
	tt.Key(ui.Cmd, ui.KeyV)
	waitFor(func() bool { return len(a.Photos) == 3 }, tt.Frame)
	if len(a.Filtered) != 2 {
		t.Fatalf("AlbumB filtered count = %d, want 2", len(a.Filtered))
	}

	// 4. Raw PNG image bytes on clipboard can also be pasted into AlbumB.
	pngClip := transfer.New(transfer.NewItem(transfer.Bytes(transfer.PNG, imgBytes)))
	tt.SetClipboardData(pngClip)
	tt.Key(ui.Cmd, ui.KeyV)
	waitFor(func() bool { return len(a.Photos) == 4 }, tt.Frame)

	// 5. External drag-and-drop into selected folder AlbumB imports dropped file.
	ext3 := filepath.Join(externalDir, "dropped.png")
	if err := os.WriteFile(ext3, imgBytes, 0600); err != nil {
		t.Fatal(err)
	}
	tt.DropFiles(900, 460, ext3)
	waitFor(func() bool { return len(a.Photos) == 5 }, tt.Frame)
	if len(a.Filtered) != 4 {
		t.Fatalf("AlbumB filtered count after drop = %d, want 4", len(a.Filtered))
	}
}

func makeTestPNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 16, 12))
	for y := range 12 {
		for x := range 16 {
			img.SetRGBA(x, y, color.RGBA{R: 90, G: 140, B: 210, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestSidebarCreateFolderDragMoveAndCopy(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	albumA := filepath.Join(root, "AlbumA")
	if err := os.MkdirAll(albumA, 0755); err != nil {
		t.Fatal(err)
	}
	imgBytes := makeTestPNG(t)
	for _, name := range []string{"p1.png", "p2.png", "p3.png"} {
		if err := os.WriteFile(filepath.Join(albumA, name), imgBytes, 0600); err != nil {
			t.Fatal(err)
		}
	}

	lib := library.New(t.TempDir())
	lib.TrashFile = testTempTrash(t)
	a := state.New(ctx, lib)
	updates := make(chan func(), 64)
	a.Update = func(fn func()) { updates <- fn }
	a.Scan(root)
	waitFor := func(done func() bool, frame func()) {
		t.Helper()
		deadline := time.NewTimer(10 * time.Second)
		defer deadline.Stop()
		for !done() {
			select {
			case fn := <-updates:
				fn()
				frame()
			case <-deadline.C:
				t.Fatalf("timed out, status=%q, counts=%v", a.Status, a.Folders.Counts)
			}
		}
	}
	waitFor(func() bool { return a.Task == "" }, func() {})

	tt := ui.NewTester(rootView(a), 1400, 920)
	if err := tt.Click("文件夹"); err != nil {
		t.Fatal(err)
	}

	// 1. Right-click root folder row in sidebar -> create new subfolder "Picked".
	rootRect, ok := a.Folders.RowRects[root]
	if !ok {
		t.Fatalf("missing root folder row rect, have %v", a.Folders.RowRects)
	}
	tt.RightClickAt(rootRect.X+rootRect.W/2, rootRect.Y+rootRect.H/2)
	if err := tt.ChooseMenuItem("新建子文件夹…"); err != nil {
		t.Fatalf("choose new subfolder: %v (menu=%v)", err, tt.Menu())
	}
	if !a.NewFolderOpen {
		t.Fatal("new folder dialog did not open")
	}
	tt.Type("Picked")
	if err := tt.Click("确认创建"); err != nil {
		t.Fatalf("confirm create folder: %v", err)
	}
	pickedDir := filepath.Join(root, "Picked")
	if st, err := os.Stat(pickedDir); err != nil || !st.IsDir() {
		t.Fatalf("new folder not created on disk: %v", err)
	}
	if a.ActiveFolder() != pickedDir {
		t.Fatalf("new folder was not selected: active=%q want=%q", a.ActiveFolder(), pickedDir)
	}

	// 2. Switch to AlbumA, marquee-select 2 photos, and drag them onto "Picked" in the sidebar to move.
	if err := tt.Click("AlbumA"); err != nil {
		t.Fatal(err)
	}
	card := func(i int) ui.Rect {
		t.Helper()
		item, ok := tt.AccessByRole(ui.RoleListItem, a.Photos[a.Filtered[i]].Name)
		if !ok {
			t.Fatalf("missing card %d", i)
		}
		return item.Bounds
	}
	c0, c1 := card(0), card(1)
	tt.Press(c0.X+10, c0.Y+14)
	tt.Move(c1.X+c1.W/2, c1.Y+c1.H/2)
	tt.Release(c1.X+c1.W/2, c1.Y+c1.H/2)
	if len(a.Selected) != 2 {
		t.Fatalf("selected %d, want 2", len(a.Selected))
	}

	pickedRect, ok := tt.Find("Picked")
	if !ok {
		t.Fatal("missing Picked folder in sidebar")
	}
	// Press and hold on selected card c0 for >220ms -> photos gather into a fanned stack under cursor!
	tt.Press(c0.X+c0.W/2, c0.Y+c0.H/2)
	tt.Advance(250 * time.Millisecond)
	if a.Gallery.Drag == nil || !a.Gallery.Drag.Transferring || len(a.Gallery.Drag.Stack) != 2 {
		t.Fatalf("hold did not gather photos into stack: drag=%+v", a.Gallery.Drag)
	}
	// Dragging within the gallery now moves the stack instead of drawing a marquee box.
	tt.Move(c1.X+c1.W/2, c1.Y+c1.H/2)
	if len(a.Selected) != 2 {
		t.Fatalf("dragging gathered stack changed selection to %d, want 2", len(a.Selected))
	}
	// Drag stack onto "Picked" folder row and release to move both photos.
	tt.Move(pickedRect.X+pickedRect.W/2, pickedRect.Y+pickedRect.H/2)
	if a.Folders.DropTarget != pickedDir {
		t.Fatalf("DropTarget = %q, want %q", a.Folders.DropTarget, pickedDir)
	}
	tt.Release(pickedRect.X+pickedRect.W/2, pickedRect.Y+pickedRect.H/2)
	waitFor(func() bool { return a.Folders.Counts[pickedDir] == 2 }, tt.Frame)
	if a.Folders.Counts[albumA] != 1 {
		t.Fatalf("AlbumA count after move = %d, want 1", a.Folders.Counts[albumA])
	}

	// 3. Copy the remaining photo in AlbumA into Picked via Cmd+C -> select Picked -> Cmd+V.
	rem := card(0)
	tt.ClickAt(rem.X+rem.W/2, rem.Y+rem.H/2)
	tt.Key(ui.Cmd, ui.KeyC)
	if err := tt.Click("Picked"); err != nil {
		t.Fatal(err)
	}
	tt.Key(ui.Cmd, ui.KeyV)
	waitFor(func() bool { return a.Folders.Counts[pickedDir] == 3 }, tt.Frame)
	if a.Folders.Counts[albumA] != 1 {
		t.Fatalf("AlbumA count after copy = %d, want 1", a.Folders.Counts[albumA])
	}

	// 4. Right-click "Picked" folder -> immediate delete (no popup), then Cmd+Z restores folder & its 3 photos!
	pickedRect, ok = a.Folders.RowRects[pickedDir]
	if !ok {
		t.Fatal("missing Picked row rect before delete")
	}
	tt.RightClickAt(pickedRect.X+pickedRect.W/2, pickedRect.Y+pickedRect.H/2)
	if err := tt.ChooseMenuItem("删除文件夹"); err != nil {
		t.Fatalf("choose delete folder: %v (menu=%v)", err, tt.Menu())
	}
	waitFor(func() bool { return len(a.Photos) == 1 }, tt.Frame)
	if _, err := os.Stat(pickedDir); !os.IsNotExist(err) {
		t.Fatalf("deleted folder %s still exists", pickedDir)
	}
	if a.ActiveFolder() == pickedDir {
		t.Fatal("deleted folder should no longer be selected")
	}

	// Cmd+Z restores the deleted folder and all 3 photos inside it.
	tt.Key(ui.Cmd, ui.KeyZ)
	waitFor(func() bool { return len(a.Photos) == 4 && a.Folders.Counts[pickedDir] == 3 }, tt.Frame)
	if st, err := os.Stat(pickedDir); err != nil || !st.IsDir() {
		t.Fatalf("restored folder %s missing after Cmd+Z: %v", pickedDir, err)
	}
	if a.ActiveFolder() != pickedDir {
		t.Fatalf("restored folder not reselected: active=%q want=%q", a.ActiveFolder(), pickedDir)
	}

	openRename := func(path string) {
		t.Helper()
		row, ok := a.Folders.RowRects[path]
		if !ok {
			t.Fatalf("missing folder row for %q", path)
		}
		tt.RightClickAt(row.X+row.W/2, row.Y+row.H/2)
		if err := tt.ChooseMenuItem("重命名"); err != nil {
			t.Fatal(err)
		}
		if edit := a.Folders.Rename; edit == nil || edit.Path != path || edit.Name != filepath.Base(path) || a.NewFolderOpen {
			t.Fatalf("inline editor did not show the current name %q: %+v", filepath.Base(path), edit)
		}
	}
	rename := func(name string) {
		t.Helper()
		tt.Key(ui.Cmd, ui.KeyA)
		tt.Type(name)
		tt.Key(0, ui.KeyEnter)
		waitFor(func() bool { return a.Task == "" }, tt.Frame)
	}
	tt.Key(ui.Cmd, ui.KeyA)
	openRename(pickedDir)
	rename("AlbumA")
	if edit := a.Folders.Rename; edit == nil || edit.Error != "已存在同名文件夹或文件" || !tt.HasText(edit.Error) {
		t.Fatalf("conflicting name did not leave a visible error and editable draft: %+v", edit)
	}
	rename("选片")
	renamed := filepath.Join(root, "选片")
	if a.Folders.Rename != nil || a.ActiveFolder() != renamed || a.Folders.Counts[renamed] != 3 || len(a.Selected) != 3 {
		t.Fatalf("renamed folder lost its view: active=%q, counts=%v, selection=%v", a.ActiveFolder(), a.Folders.Counts, a.Selected)
	}
	if _, err := os.Stat(pickedDir); !os.IsNotExist(err) {
		t.Fatalf("old path remains after rename: %v", err)
	}
	openRename(root)
	rename("RenamedSource")
	newRoot := filepath.Join(filepath.Dir(root), "RenamedSource")
	newFolder := filepath.Join(newRoot, "选片")
	if a.Root != newRoot || a.ActiveFolder() != newFolder || !a.Folders.Outline.Open.Has(newRoot) || len(a.History.Paths) != 1 || a.History.Paths[0] != newRoot {
		t.Fatalf("source rename lost the current folder or history: source=%q, active=%q, history=%v", a.Root, a.ActiveFolder(), a.History.Paths)
	}
	photo := a.Photos[a.Filtered[0]]
	if filepath.Dir(photo.Path) != newFolder {
		t.Fatalf("photo path was not updated: %q", photo.Path)
	}
	result, err := lib.Copy(ctx, []string{photo.ID}, t.TempDir(), false, func(library.Progress) {})
	if err != nil || result.Copied != 1 {
		t.Fatalf("copy after renaming source: %+v, %v", result, err)
	}
}
