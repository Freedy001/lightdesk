package ui

import (
	"image"
	"image/jpeg"
	"lightdesk/internal/ui/state"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"lightdesk/internal/server"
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

	a := state.New(t.Context(), server.New(t.TempDir()))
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
	a.SetLibrary(server.Result{Root: t.TempDir()})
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
