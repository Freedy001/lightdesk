package ui

import (
	"image"
	"image/jpeg"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"lightdesk/internal/library"
	"lightdesk/internal/ui/state"
)

func TestBrowseFoldersAndShootingDates(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	album := filepath.Join(root, "Album A")
	child := filepath.Join(album, "Nested")
	empty := filepath.Join(root, "Empty folder")
	other := filepath.Join(root, "Album B")
	hidden := filepath.Join(root, ".hidden")
	for _, path := range []string{child, empty, other, hidden} {
		if err := os.MkdirAll(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(other, filepath.Join(root, "Link to B")); err != nil {
		t.Fatal(err)
	}
	for _, shot := range []struct {
		dir, name string
		day       int
	}{
		{root, "root.jpg", 26},
		{album, "outer.jpg", 25},
		{child, "inner.jpg", 25},
		{other, "other.jpg", 26},
	} {
		path := filepath.Join(shot.dir, shot.name)
		file, err := os.Create(path)
		if err != nil {
			t.Fatal(err)
		}
		err = jpeg.Encode(file, image.NewRGBA(image.Rect(0, 0, 32, 24)), nil)
		closeErr := file.Close()
		if err != nil || closeErr != nil {
			t.Fatalf("create JPEG: %v %v", err, closeErr)
		}
		stamp := time.Date(2026, time.October, shot.day, 12, 0, 0, 0, time.Local)
		if err := os.Chtimes(path, stamp, stamp); err != nil {
			t.Fatal(err)
		}
	}

	a := state.New(t.Context(), library.New(t.TempDir()))
	updates := make(chan func(), 16)
	a.Update = func(fn func()) {
		select {
		case updates <- fn:
		case <-t.Context().Done():
		}
	}
	a.Scan(root)
	timeout := time.NewTimer(10 * time.Second)
	defer timeout.Stop()
	for a.Task != "" {
		select {
		case fn := <-updates:
			fn()
		case <-timeout.C:
			t.Fatal("timed out waiting for folder scan")
		}
	}
	a.Jobs.Wait()
	if got := a.Folders.Children[root]; !slices.Equal(got, []string{album, other, empty}) {
		t.Fatalf("root folder children = %v", got)
	}

	tt := ui.NewTester(rootView(a), 1100, 720)
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	expectPhotos := func(want ...string) {
		t.Helper()
		var got []string
		for _, i := range a.Filtered {
			got = append(got, a.Photos[i].Name)
		}
		slices.Sort(got)
		if !slices.Equal(got, want) || a.GalleryCount() != len(want) {
			t.Fatalf("filtered photos = %v, gallery count = %d, want %v", got, a.GalleryCount(), want)
		}
	}
	click("10-25")
	expectPhotos("inner.jpg", "outer.jpg")

	click("文件夹")
	expectPhotos("inner.jpg", "other.jpg", "outer.jpg", "root.jpg")
	if tt.HasText("Nested") {
		t.Fatal("subfolder should be collapsed initially")
	}
	click("Album A")
	expectPhotos("outer.jpg")
	tt.Key(0, ui.KeyRight)
	click("Nested")
	expectPhotos("inner.jpg")

	click("拍摄时间")
	expectPhotos("inner.jpg", "outer.jpg")
	click("文件夹")
	expectPhotos("inner.jpg")

	restore := a.SnapshotLibrary()
	a.SetLibrary(library.Result{Root: t.TempDir()})
	restore()
	tt.Frame()
	expectPhotos("inner.jpg")
	if a.ActiveFolder() != child || !tt.HasText("Nested") {
		t.Fatal("restoring a cancelled scan lost the folder selection")
	}

	click("Empty folder")
	expectPhotos()
	if !tt.HasText("这个文件夹中没有照片") {
		t.Fatal("empty folder should show an empty gallery")
	}
	click("全部照片")
	expectPhotos("inner.jpg", "other.jpg", "outer.jpg", "root.jpg")
	if a.Folders.Row != -1 {
		t.Fatal("all photos did not clear the folder selection")
	}
}

func TestSidebarRenamesFolderInPlace(t *testing.T) {
	source, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(source, "Library")
	name := "Album A"
	if runtime.GOOS != "windows" {
		name += " "
	}
	album := filepath.Join(root, name)
	child := filepath.Join(album, "Nested")
	for _, dir := range []string{child, filepath.Join(root, "Album B")} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	oldPath := filepath.Join(child, "photo.png")
	if err := os.WriteFile(oldPath, makeTestPNG(t), 0600); err != nil {
		t.Fatal(err)
	}
	lib := library.New(t.TempDir())
	a := state.New(t.Context(), lib)
	updates := make(chan func(), 64)
	a.Update = func(fn func()) { updates <- fn }
	waitTask := func() {
		t.Helper()
		deadline := time.NewTimer(10 * time.Second)
		defer deadline.Stop()
		for a.Task != "" {
			select {
			case fn := <-updates:
				fn()
			case <-deadline.C:
				t.Fatalf("timed out waiting for %q", a.Task)
			}
		}
	}
	a.Scan(root)
	waitTask()
	view := ui.NewTester(rootView(a), 1100, 720)
	click := func(label string) {
		t.Helper()
		if err := view.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	click("文件夹")
	albumRow := a.Folders.RowRects[album]
	view.ClickAt(albumRow.X+albumRow.W/2, albumRow.Y+albumRow.H/2)
	view.Key(0, ui.KeyRight)
	click("Nested")
	view.Key(0, ui.KeyF2)
	if edit := a.Folders.Rename; edit == nil || edit.Path != child {
		t.Fatalf("F2 did not start editing the selected folder: %+v", edit)
	}
	view.Type("Discarded")
	view.Key(0, ui.KeyEscape)
	if a.Folders.Rename != nil || !view.HasText("Nested") {
		t.Fatal("Escape did not cancel the inline edit")
	}
	albumRow = a.Folders.RowRects[album]
	view.RightClickAt(albumRow.X+albumRow.W/2, albumRow.Y+albumRow.H/2)
	if err := view.ChooseMenuItem("重命名"); err != nil {
		t.Fatal(err)
	}
	if edit := a.Folders.Rename; edit == nil || edit.Path != album || a.NewFolderOpen {
		t.Fatalf("context menu did not edit the target in place: %+v", edit)
	}
	view.Type("新的相簿")
	view.Key(0, ui.KeyEnter)
	waitTask()
	view.Frame()
	newAlbum := filepath.Join(root, "新的相簿")
	newChild := filepath.Join(newAlbum, "Nested")
	newPath := filepath.Join(newChild, "photo.png")
	if a.Folders.Rename != nil || !view.HasText("新的相簿") || !view.HasText("Nested") {
		t.Fatal("renamed folder or its expanded child is missing from the sidebar")
	}
	if a.ActiveFolder() != newChild || a.Folders.Counts[newChild] != 1 || a.GalleryCount() != 1 || a.Photos[a.Filtered[0]].Path != newPath {
		t.Fatalf("folder selection, count or photo path did not follow rename: %q, %+v", a.ActiveFolder(), a.Photos)
	}
	if _, err := os.Stat(oldPath); !os.IsNotExist(err) {
		t.Fatalf("old photo path still resolves: %v", err)
	}
	preview, err := lib.OpenPreview(t.Context(), a.Photos[a.Filtered[0]].ID)
	if err != nil {
		t.Fatalf("open renamed photo: %v", err)
	}
	preview.Close()

	row := a.Folders.RowRects[root]
	view.ClickAt(row.X+row.W/2, row.Y+row.H/2)
	view.Key(0, ui.KeyEnter)
	if edit := a.Folders.Rename; edit == nil || edit.Path != root {
		t.Fatalf("Return did not start editing the root folder: %+v", edit)
	}
	view.Type("Discarded Library")
	click("Album B")
	if a.Folders.Rename != nil || a.Root != root {
		t.Fatal("changing focus did not cancel the inline edit")
	}
}
