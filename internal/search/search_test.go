package search

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"lightdesk/internal/library"
)

type fixtureModel struct {
	version  string
	dims     int
	noRerank bool
	images   int
	batches  []int
	rankErr  error
}

func (f *fixtureModel) IndexVersion() string { return f.version }
func (f *fixtureModel) Dimensions() int {
	if f.dims > 0 {
		return f.dims
	}
	return Dimensions
}
func (f *fixtureModel) SupportsRerank() bool { return !f.noRerank }
func (f *fixtureModel) EmbedSide() int       { return embeddingSide }
func (f *fixtureModel) RerankSide() int      { return rerankingSide }

func (f *fixtureModel) Embed(_ context.Context, query string, pixels []byte) ([]float32, error) {
	values := make([]float32, f.Dimensions())
	if query != "" {
		values[0] = 1
		return values, nil
	}
	f.images++
	brightness, err := grayJPEG(pixels)
	values[0], values[1] = float32(brightness), float32(math.Sqrt(1-brightness*brightness))
	return values, err
}

func (f *fixtureModel) Rerank(_ context.Context, _ string, photos [][]byte) ([]float64, error) {
	f.batches = append(f.batches, len(photos))
	if f.rankErr != nil {
		return nil, f.rankErr
	}
	scores := make([]float64, len(photos))
	for i, photo := range photos {
		brightness, err := grayJPEG(photo)
		if err != nil {
			return nil, err
		}
		scores[i] = 1 - brightness
	}
	return scores, nil
}

func grayJPEG(pixels []byte) (float64, error) {
	img, kind, err := image.Decode(bytes.NewReader(pixels))
	if err != nil {
		return 0, err
	}
	if kind != "jpeg" {
		return 0, fmt.Errorf("received %s rather than JPEG", kind)
	}
	r, _, _, _ := img.At(0, 0).RGBA()
	return float64(r) / 65535, nil
}

func photosFixture(t *testing.T, count int) (*library.Library, *Service, string) {
	t.Helper()
	root, cache := t.TempDir(), t.TempDir()
	for i := range count {
		writePhoto(t, filepath.Join(root, fmt.Sprintf("photo-%02d.png", i)), uint8(10+7*i))
	}
	lib := library.New(cache)
	scanPhotos(t, lib, root)
	return lib, New(lib), root
}

func writePhoto(t *testing.T, path string, gray uint8) {
	t.Helper()
	pixels := image.NewGray(image.Rect(0, 0, 24, 16))
	for y := range pixels.Bounds().Dy() {
		for x := range pixels.Bounds().Dx() {
			pixels.SetGray(x, y, color.Gray{Y: gray})
		}
	}
	var data bytes.Buffer
	if err := png.Encode(&data, pixels); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
}

func scanPhotos(t *testing.T, lib *library.Library, root string) {
	t.Helper()
	if _, err := lib.Scan(t.Context(), root, func(library.Progress) {}); err != nil {
		t.Fatal(err)
	}
}

func TestSystemPhotoIndexUsesAssetIDsAndInvalidatesEdits(t *testing.T) {
	lib, service, _ := photosFixture(t, 1)
	local, _ := lib.SearchSnapshot()
	first := library.Photo{ID: "first:1", AssetID: "first/L0/001", Modified: 1}
	second := library.Photo{ID: "second:1", AssetID: "second/L0/001", Modified: 1}
	video := library.Photo{ID: "video:1", AssetID: "video/L0/001", Kind: library.VideoKind}
	scope := lib.SetSystemSearchPhotos([]library.Photo{first, second, video}, true)
	if scope.ID == local.ID || !scope.IsSystemPhotos() || !scope.Complete {
		t.Fatalf("unexpected search source: %+v", scope)
	}
	if current, photos := lib.SearchSnapshot(); current != scope || !slices.Equal(photos, []library.Photo{first, second}) {
		t.Fatalf("system photo snapshot = %+v, %+v", current, photos)
	}
	if same := lib.SetSystemSearchPhotos([]library.Photo{second, first}, true); same != scope {
		t.Fatal("unchanged photos replaced the search snapshot")
	}

	ctx := t.Context()
	db, err := service.openIndex(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.ExecContext(ctx, "INSERT INTO search_sources VALUES (?)", scope.ID); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{first.AssetID, second.AssetID} {
		if _, err := db.ExecContext(ctx, `INSERT INTO photo_vectors (source, version, path, size, modified, vector)
			VALUES (?, 'test', ?, 0, 1, zeroblob(4))`, scope.ID, id); err != nil {
			t.Fatal(err)
		}
	}
	_, photos := lib.SearchSnapshot()
	status, pending, removed, err := readIndexState(ctx, db, scope, photos, "test")
	if err != nil || status.Ready != 2 || len(pending)+len(removed) != 0 {
		t.Fatalf("ready=%+v, pending=%v, removed=%v, err=%v", status, pending, removed, err)
	}

	edited := first
	edited.ID, edited.Modified = "first:2", 2
	updated := lib.SetSystemSearchPhotos([]library.Photo{edited}, true)
	if updated == scope || updated.ID != scope.ID || lib.ValidateSearchPhoto(scope, first) == nil || lib.ValidateSearchPhoto(updated, edited) != nil {
		t.Fatal("edited and removed assets should invalidate the previous snapshot")
	}
	_, photos = lib.SearchSnapshot()
	status, pending, removed, err = readIndexState(ctx, db, updated, photos, "test")
	if err != nil || status.Ready != 0 || !slices.Equal(pending, []library.Photo{edited}) || !slices.Equal(removed, []string{second.AssetID}) {
		t.Fatalf("after edit: ready=%+v, pending=%v, removed=%v, err=%v", status, pending, removed, err)
	}
	lib.ClearSystemSearchPhotos()
	if current, _ := lib.SearchSnapshot(); current != local {
		t.Fatalf("system source leaked into local search: %+v", current)
	}
}

func TestContentSearchStagesAndScope(t *testing.T) {
	lib, service, _ := photosFixture(t, 25)
	model := &fixtureModel{version: "test-1"}
	var status IndexStatus
	if err := service.SyncIndex(t.Context(), model, IndexOptions{Enable: true}, func(change IndexStatus) { status = change }); err != nil {
		t.Fatal(err)
	}
	if status.Ready != 25 || model.images != 25 {
		t.Fatalf("status %+v, %d images sent to embedding", status, model.images)
	}
	for _, name := range []string{"index.sqlite3", "vectors.sqlite3"} {
		if _, err := os.Stat(filepath.Join(lib.CacheDir(), name)); err != nil {
			t.Fatal(err)
		}
	}
	if err := lib.PruneCache(t.Context(), time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	scope, photos := lib.SearchSnapshot()
	var events []Update
	req := Request{Source: scope, Query: "穿红衣服的人", Eligible: photos}
	if err := service.Search(t.Context(), model, req, func(event Update) { events = append(events, event) }); err != nil {
		t.Fatal(err)
	}
	first, last := events[0], events[len(events)-1]
	if first.Stage != Recalled || len(first.Photos) != 20 || first.Photos[0].Name != "photo-24.png" {
		t.Fatalf("unexpected coarse order: %+v", first)
	}
	if last.Stage != Ranked || last.Photos[0].Name != "photo-05.png" || !slices.Equal(model.batches, []int{4, 4, 4, 4, 4}) {
		t.Fatalf("unexpected rerank head %s and batches %v", last.Photos[0].Name, model.batches)
	}

	// Disabling reranker should emit Ranked immediately without calling Rerank.
	model.noRerank = true
	model.batches = nil
	events = nil
	if err := service.Search(t.Context(), model, req, func(event Update) { events = append(events, event) }); err != nil {
		t.Fatal(err)
	}
	if len(events) != 2 || events[0].Stage != Recalled || events[1].Stage != Ranked || len(model.batches) != 0 {
		t.Fatalf("no-rerank search unexpected events=%+v batches=%v", events, model.batches)
	}
	model.noRerank = false

	// Restrict recall before selecting top K, then simulate a failed rerank.
	model.rankErr = errors.New("test reranker unavailable")
	events = nil
	req.Eligible = slices.Clone(photos[:3])
	if err := service.Search(t.Context(), model, req, func(event Update) { events = append(events, event) }); !errors.Is(err, model.rankErr) {
		t.Fatalf("unexpected rerank error: %v", err)
	}
	if len(events) != 1 || events[0].Stage != Recalled || len(events[0].Photos) != len(req.Eligible) {
		t.Fatalf("coarse results not available after rerank failure: %+v", events)
	}
	for _, hit := range events[0].Photos {
		if !slices.ContainsFunc(req.Eligible, func(p library.Photo) bool { return p.ID == hit.ID }) {
			t.Fatalf("result outside eligible scope: %s", hit.Name)
		}
	}
}

func TestLocalSearchRerankPreservesCallerDeadline(t *testing.T) {
	lib, service, _ := photosFixture(t, 8)
	scope, photos := lib.SearchSnapshot()
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	deadline, _ := ctx.Deadline()

	model := newRuntime(runtimeConfig{
		Reranker:      &modelFiles{Projector: artifact{Path: "fixture.gguf"}},
		RerankEnabled: true,
	})
	done := make(chan struct{})
	model.rerank = &modelProcess{addr: "http://mock.local", done: done}
	defer func() {
		close(done)
		model.Close()
	}()
	model.client.Transport = handlerTransport{handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got, _ := r.Context().Deadline()
		if !got.Equal(deadline) {
			t.Errorf("rerank request deadline = %v, want caller deadline %v", got, deadline)
		}
		_, _ = io.WriteString(w, `{"results":[
			{"index":0,"relevance_score":0.1},
			{"index":1,"relevance_score":0.2},
			{"index":2,"relevance_score":0.3},
			{"index":3,"relevance_score":0.4}
		]}`)
	})}

	var progress []int
	var final Update
	req := Request{Source: scope, Query: "照片", Candidates: photos}
	if err := service.Search(ctx, model, req, func(event Update) {
		final = event
		if event.Stage == Scoring {
			progress = append(progress, event.Done)
		}
	}); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(progress, []int{4, 8}) || final.Stage != Ranked || len(final.Photos) != 8 {
		t.Fatalf("rerank progress = %v, final stage = %v, ranked photos = %d", progress, final.Stage, len(final.Photos))
	}
}

func TestIndexMultiDimensionAndVersionRetention(t *testing.T) {
	lib, service, root := photosFixture(t, 3)
	model := &fixtureModel{version: "v-768", dims: 768, noRerank: true}
	var status IndexStatus
	if err := service.SyncIndex(t.Context(), model, IndexOptions{Enable: true}, func(change IndexStatus) { status = change }); err != nil {
		t.Fatal(err)
	}
	if status.Ready != 3 {
		t.Fatalf("768d index ready=%d, want 3", status.Ready)
	}

	// Switch to 2048d model: previous version should remain cached for instant switch-back.
	model2 := &fixtureModel{version: "v-2048", dims: 2048, noRerank: true}
	if err := service.SyncIndex(t.Context(), model2, IndexOptions{}, func(change IndexStatus) { status = change }); err != nil {
		t.Fatal(err)
	}
	scope, photos := lib.SearchSnapshot()
	stats, err := service.OldCacheStats(t.Context(), scope.ID, model2.version)
	if err != nil || stats.Versions != 1 || stats.Rows != 3 || stats.Bytes != 3*768*4 {
		t.Fatalf("old cache stats = %+v, err=%v", stats, err)
	}

	// Switching back to v-768 should reuse all 3 cached vectors with zero re-encoding.
	beforeImages := model.images
	if err := service.SyncIndex(t.Context(), model, IndexOptions{}, func(change IndexStatus) { status = change }); err != nil {
		t.Fatal(err)
	}
	if model.images != beforeImages || status.Ready != 3 {
		t.Fatalf("switching back re-encoded photos: before=%d after=%d status=%+v", beforeImages, model.images, status)
	}

	// Verify searching with 768d model works cleanly.
	var got []library.Photo
	if err := service.Search(t.Context(), model, Request{Source: scope, Query: "明亮", Eligible: photos}, func(u Update) {
		if u.Stage == Ranked {
			got = u.Photos
		}
	}); err != nil || len(got) != 3 {
		t.Fatalf("768d search failed: len=%d err=%v", len(got), err)
	}

	// Explicit prune deletes non-active versions.
	if err := service.PruneOldVersions(t.Context(), scope.ID, model.version); err != nil {
		t.Fatal(err)
	}
	stats, err = service.OldCacheStats(t.Context(), scope.ID, model.version)
	if err != nil || stats.Versions != 0 || stats.Rows != 0 {
		t.Fatalf("after prune old cache stats = %+v, err=%v", stats, err)
	}
	_ = root
}

func TestLegacyVectorSchemaMigration(t *testing.T) {
	lib, service, _ := photosFixture(t, 2)
	dbPath := filepath.Join(lib.CacheDir(), "vectors.sqlite3")
	u := url.URL{Scheme: "file", Path: filepath.ToSlash(dbPath)}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		t.Fatal(err)
	}
	const legacyDDL = `
CREATE TABLE search_sources (source TEXT PRIMARY KEY) WITHOUT ROWID;
CREATE TABLE photo_vectors (
	source TEXT NOT NULL,
	version TEXT NOT NULL,
	path TEXT NOT NULL,
	size INTEGER NOT NULL,
	modified INTEGER NOT NULL,
	vector BLOB,
	failure TEXT NOT NULL DEFAULT '',
	PRIMARY KEY (source, version, path),
	CHECK ((vector IS NOT NULL AND length(vector) = 8192 AND failure = '') OR
	       (vector IS NULL AND failure <> ''))
) WITHOUT ROWID;`
	if _, err := db.Exec(legacyDDL); err != nil {
		t.Fatal(err)
	}
	db.Close()

	// Indexing a 512d model should transparently migrate the legacy 8192-byte CHECK table.
	model := &fixtureModel{version: "v-512", dims: 512, noRerank: true}
	var status IndexStatus
	if err := service.SyncIndex(t.Context(), model, IndexOptions{Enable: true}, func(s IndexStatus) { status = s }); err != nil {
		t.Fatalf("legacy schema migration failed: %v", err)
	}
	if status.Ready != 2 {
		t.Fatalf("migrated index ready=%d, want 2", status.Ready)
	}
}

func TestIndexResumeAndInvalidation(t *testing.T) {
	lib, service, root := photosFixture(t, 3)
	model := &fixtureModel{version: "test-1"}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	err := service.SyncIndex(ctx, model, IndexOptions{Enable: true}, func(status IndexStatus) {
		if status.Ready == 1 {
			cancel()
		}
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("pausing build: %v", err)
	}
	var status IndexStatus
	syncIndex := func(options IndexOptions) {
		t.Helper()
		if err := service.SyncIndex(t.Context(), model, options, func(change IndexStatus) { status = change }); err != nil {
			t.Fatal(err)
		}
	}
	syncIndex(IndexOptions{})
	if status.Ready != 3 || model.images != 3 {
		t.Fatalf("resume rebuilt existing rows: %+v, %d embeds", status, model.images)
	}

	writePhoto(t, filepath.Join(root, "photo-01.png"), 200)
	past := time.Now().Add(-time.Hour)
	if err := os.Chtimes(filepath.Join(root, "photo-01.png"), past, past); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(root, "photo-02.png")); err != nil {
		t.Fatal(err)
	}
	broken := filepath.Join(root, "broken.jpg")
	if err := os.WriteFile(broken, []byte("broken image"), 0600); err != nil {
		t.Fatal(err)
	}
	scanPhotos(t, lib, root)
	syncIndex(IndexOptions{})
	if status.Ready != 2 || status.Failed != 1 || model.images != 4 {
		t.Fatalf("incremental sync: %+v, %d embeds", status, model.images)
	}
	syncIndex(IndexOptions{Retry: true})
	if status.Failed != 1 {
		t.Fatalf("failed photo not recorded on retry: %+v", status)
	}

	model.version = "test-2"
	syncIndex(IndexOptions{})
	if err := service.PruneOldVersions(t.Context(), lib.PhotoSource().ID, model.version); err != nil {
		t.Fatal(err)
	}
	db, err := service.openIndex(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var obsolete int
	err = db.QueryRow("SELECT COUNT(*) FROM photo_vectors WHERE version<>? OR path=?", model.version, "photo-02.png").Scan(&obsolete)
	db.Close()
	if err != nil || obsolete != 0 || model.images != 6 {
		t.Fatalf("version cleanup: %d obsolete, %d embeds, %v", obsolete, model.images, err)
	}

	if err := os.Remove(filepath.Join(lib.CacheDir(), "vectors.sqlite3")); err != nil {
		t.Fatal(err)
	}
	scope, photos := lib.SearchSnapshot()
	err = service.Search(t.Context(), model, Request{Source: scope, Query: "照片", Eligible: photos}, func(Update) {})
	if !errors.Is(err, ErrIndexRequired) {
		t.Fatalf("missing vector database returned %v", err)
	}
	syncIndex(IndexOptions{Inspect: true})
	if status.Enabled || status.Ready != 0 {
		t.Fatalf("missing vector file should require setup: %+v", status)
	}
}

func TestIndexDoesNotDeleteOnSourceDisconnect(t *testing.T) {
	lib, service, root := photosFixture(t, 2)
	model := &fixtureModel{version: "test"}
	if err := service.SyncIndex(t.Context(), model, IndexOptions{Enable: true}, func(IndexStatus) {}); err != nil {
		t.Fatal(err)
	}
	unmounted := filepath.Join(t.TempDir(), "unmounted")
	if err := os.Rename(root, unmounted); err != nil {
		t.Fatal(err)
	}
	if err := service.SyncIndex(t.Context(), model, IndexOptions{}, func(IndexStatus) {}); !errors.Is(err, library.ErrPhotoSourceUnavailable) {
		t.Fatalf("missing source returned %v", err)
	}
	if err := os.Rename(unmounted, root); err != nil {
		t.Fatal(err)
	}
	scanPhotos(t, lib, root)
	if err := service.SyncIndex(t.Context(), model, IndexOptions{}, func(IndexStatus) {}); err != nil {
		t.Fatal(err)
	}
	if model.images != 2 {
		t.Fatalf("reconnecting recomputed indexed photos: %d embeds", model.images)
	}
}

func TestUnitVectorValidation(t *testing.T) {
	v := make([]float32, Dimensions)
	if _, err := unitVector(v[:1], Dimensions); err == nil {
		t.Fatal("short vector accepted")
	}
	if _, err := unitVector(v, Dimensions); err == nil {
		t.Fatal("zero vector accepted")
	}
	v[0] = float32(math.Inf(1))
	if _, err := unitVector(v, Dimensions); err == nil {
		t.Fatal("infinite vector accepted")
	}
	v[0], v[1] = 3, 4
	normalized, err := unitVector(v, Dimensions)
	if err != nil || normalized[0] != 0.6 || normalized[1] != 0.8 {
		t.Fatalf("normalization failed: %v %v", normalized[:2], err)
	}
}
