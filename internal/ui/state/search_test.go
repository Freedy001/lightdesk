package state

import (
	"context"
	"image"
	"image/jpeg"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"lightdesk/internal/search"
	"lightdesk/internal/server"
)

type searchTestModel struct {
	started chan struct{}
	release chan struct{}
}

func (m searchTestModel) IndexVersion() string { return "ui-test" }

func (m searchTestModel) Embed(context.Context, string, []byte) ([]float32, error) {
	vector := make([]float32, search.Dimensions)
	vector[0] = 1
	return vector, nil
}

func (m searchTestModel) Rerank(_ context.Context, _ string, photos [][]byte) ([]float64, error) {
	close(m.started)
	<-m.release
	return make([]float64, len(photos)), nil
}

func TestFilterChangeDropsAnOlderSearch(t *testing.T) {
	root := t.TempDir()
	file, err := os.Create(filepath.Join(root, "test.jpg"))
	if err != nil {
		t.Fatal(err)
	}
	err = jpeg.Encode(file, image.NewGray(image.Rect(0, 0, 16, 16)), nil)
	file.Close()
	if err != nil {
		t.Fatal(err)
	}
	app := New(t.Context(), server.New(t.TempDir()))
	model := searchTestModel{started: make(chan struct{}), release: make(chan struct{})}
	app.Search.model = model
	updates := make(chan func(), 32)
	app.Update = func(fn func()) { updates <- fn }
	deadline, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	waitFor := func(ready func() bool) {
		t.Helper()
		for !ready() {
			select {
			case update := <-updates:
				update()
			case <-deadline.Done():
				t.Fatalf("waiting for search UI update: phase %v, index %+v, status %s", app.Search.Phase, app.Search.Index, app.Status)
			}
		}
	}
	released := false
	defer func() {
		if !released {
			close(model.release)
		}
	}()
	app.Scan(root)
	waitFor(func() bool { return app.Task == "" && !app.Search.Indexing })
	app.StartSearchIndex()
	waitFor(func() bool { return !app.Search.Indexing && app.Search.Index.Ready == 1 })
	app.Search.Mode, app.Search.Draft = ContentSearch, "照片"
	app.SubmitContentSearch()
	waitFor(func() bool { return app.Search.Phase == SearchReranking })
	select {
	case <-model.started:
	case <-deadline.Done():
		t.Fatal("reranker did not receive the candidate")
	}
	app.Kind = RawPhotos
	app.ApplyFilters()
	waitFor(func() bool { return app.Search.Phase == SearchEmpty })
	close(model.release)
	released = true
	app.Jobs.Wait()
	for len(updates) > 0 {
		(<-updates)()
	}
	if app.Search.Phase != SearchEmpty || len(app.Filtered) != 0 {
		t.Fatalf("stale rerank replaced the new query: phase %v, results %v", app.Search.Phase, app.Filtered)
	}
}

func TestRerankCommitsAfterMarqueeAndPreservesSelection(t *testing.T) {
	app := New(t.Context(), server.New(t.TempDir()))
	first := server.Photo{ID: "one", Size: 100, Path: "/photos/one.jpg"}
	second := server.Photo{ID: "two", Size: 200, Path: "/photos/two.jpg"}
	app.Photos = []server.Photo{first, second}
	app.Search.Mode = ContentSearch
	app.Search.Submitted = "两张照片"
	app.applySearchUpdate(search.Update{Stage: search.Recalled, Photos: []server.Photo{first, second}, Total: 2}, false)
	app.SelectPhoto(0, 0)
	app.Preview.Open, app.Preview.Photo, app.Preview.At = true, 0, 0
	app.Gallery.Drag = &Marquee{}
	app.applySearchUpdate(search.Update{Stage: search.Ranked, Photos: []server.Photo{second, first}, Done: 2, Total: 2}, false)
	if !slices.Equal(app.Filtered, []int{0, 1}) {
		t.Fatal("rerank moved photos during marquee")
	}
	app.Gallery.Drag = nil
	app.FlushSearchResults()
	if !slices.Equal(app.Filtered, []int{1, 0}) || app.Preview.At != 1 || app.Cursor != 1 || app.Anchor != 1 || !app.IsSelected(0) {
		t.Fatalf("order %v, preview %d, cursor %d, selected %v", app.Filtered, app.Preview.At, app.Cursor, app.Selected)
	}
	if paths := app.SelectedPhotoPaths(); !slices.Equal(paths, []string{first.Path}) {
		t.Fatalf("copy selection changed after rerank: %v", paths)
	}
}
