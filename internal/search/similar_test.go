package search

import (
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"lightdesk/internal/library"
)

func TestSimilarThumbnailsWithoutIndex(t *testing.T) {
	root, cache := t.TempDir(), t.TempDir()
	for _, item := range []struct {
		name  string
		color color.RGBA
	}{
		{"target.png", color.RGBA{R: 240, G: 20, B: 30, A: 255}},
		{"exact.png", color.RGBA{R: 240, G: 20, B: 30, A: 255}},
		{"near.png", color.RGBA{R: 180, G: 35, B: 65, A: 255}},
		{"different.png", color.RGBA{R: 10, G: 255, B: 200, A: 255}},
	} {
		img := image.NewRGBA(image.Rect(0, 0, 22, 16))
		for y := range 16 {
			for x := range 22 {
				img.SetRGBA(x, y, item.color)
			}
		}
		file, err := os.Create(filepath.Join(root, item.name))
		if err != nil {
			t.Fatal(err)
		}
		encodeErr := png.Encode(file, img)
		closeErr := file.Close()
		if err := errors.Join(encodeErr, closeErr); err != nil {
			t.Fatal(err)
		}
	}
	writePhoto(t, filepath.Join(root, "removed.png"), 120)
	lib := library.New(cache)
	scanPhotos(t, lib, root)
	scope, photos := lib.SearchSnapshot()
	byName := make(map[string]library.Photo)
	for _, photo := range photos {
		byName[photo.Name] = photo
	}
	if err := os.Remove(filepath.Join(root, "removed.png")); err != nil {
		t.Fatal(err)
	}
	target := byName["target.png"]
	samePath := target
	samePath.ID = "fake-target-alias"
	sameID := byName["different.png"]
	sameID.ID = target.ID
	eligible := append(photos, samePath, sameID, byName["exact.png"], library.Photo{ID: "video", Kind: library.VideoKind})
	req := SimilarRequest{Source: scope, Target: target, Eligible: eligible}
	service := New(lib)
	got, err := service.SearchSimilar(t.Context(), nil, req)
	if err != nil || len(got) != 2 || got[0].Name != "exact.png" || got[1].Name != "near.png" {
		t.Fatalf("local search results = %v, %v", got, err)
	}
	model := &fixtureModel{version: "not-indexed", dims: 2}
	req.Limit = 1
	got, err = service.SearchSimilar(t.Context(), model, req)
	if err != nil || len(got) != 1 || got[0].Name != "exact.png" || model.images != 0 {
		t.Fatalf("unindexed search results = %v, %v, embeddings = %d", got, err, model.images)
	}
	if _, err := os.Stat(filepath.Join(cache, "vectors.sqlite3")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("search created a vector index: %v", err)
	}
	if got := similarCandidates(req); len(got) != len(photos)-1 {
		t.Fatalf("candidate filtering produced %d photos, want %d", len(got), len(photos)-1)
	}
}

func TestSimilarUsesIndexedAndOnDemandTargetVectors(t *testing.T) {
	lib, service, _ := photosFixture(t, 27)
	model := &fixtureModel{version: "similar-2d", dims: 2}
	if err := service.SyncIndex(t.Context(), model, IndexOptions{Enable: true}, func(IndexStatus) {}); err != nil {
		t.Fatal(err)
	}
	scope, photos := lib.SearchSnapshot()
	target := photos[slices.IndexFunc(photos, func(p library.Photo) bool { return p.Name == "photo-26.png" })]
	req := SimilarRequest{Source: scope, Target: target, Eligible: photos}
	model.images = 0
	got, err := service.SearchSimilar(t.Context(), model, req)
	if err != nil || len(got) != 24 || got[0].Name != "photo-25.png" || model.images != 0 {
		t.Fatalf("indexed results = %v, %v, embeddings = %d", got, err, model.images)
	}
	db, err := service.openIndex(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	// Simulate a missing target and a stale row for the nearest indexed candidate.
	if _, err := db.ExecContext(t.Context(), "DELETE FROM photo_vectors WHERE path=?", target.RelativePath()); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(t.Context(), "UPDATE photo_vectors SET modified=modified-1 WHERE path='photo-25.png'"); err != nil {
		t.Fatal(err)
	}
	req.Limit = 1
	got, err = service.SearchSimilar(t.Context(), model, req)
	if err != nil || len(got) != 1 || got[0].Name != "photo-24.png" || model.images != 1 {
		t.Fatalf("on-demand results = %v, %v, embeddings = %d", got, err, model.images)
	}
	if _, err := db.ExecContext(t.Context(), "DELETE FROM photo_vectors"); err != nil {
		t.Fatal(err)
	}
	got, err = service.SearchSimilar(t.Context(), model, req)
	if err != nil || len(got) != 1 || got[0].Name != "photo-25.png" || model.images != 1 {
		t.Fatalf("empty index fallback = %v, %v, embeddings = %d", got, err, model.images)
	}
}

func TestSimilarUnavailableLibraryAndCanceledContext(t *testing.T) {
	service := New(nil)
	if got, err := service.SearchSimilar(t.Context(), nil, SimilarRequest{}); err != nil || len(got) != 0 {
		t.Fatalf("nil library results = %v, %v", got, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := service.SearchSimilar(ctx, nil, SimilarRequest{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled search error = %v", err)
	}
}
