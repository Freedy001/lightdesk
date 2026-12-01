package state

import (
	"context"
	"encoding/json"
	"image"
	"image/jpeg"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"

	"lightdesk/internal/search"
	"lightdesk/internal/server"
)

type searchTestModel struct {
	started  chan struct{}
	release  chan struct{}
	noRerank bool
}

func (m searchTestModel) IndexVersion() string { return "ui-test" }
func (m searchTestModel) Dimensions() int      { return search.Dimensions }
func (m searchTestModel) SupportsRerank() bool { return !m.noRerank }
func (m searchTestModel) EmbedSide() int       { return 512 }
func (m searchTestModel) RerankSide() int      { return 1024 }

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
	app.Search.Draft = "照片"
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

func TestSearchSettingsRemoteAndEnvironment(t *testing.T) {
	app := New(t.Context(), server.New(t.TempDir()))
	dir := t.TempDir()
	if err := app.LoadUserData(dir); err != nil {
		t.Fatal(err)
	}
	s := &app.Search
	if !s.DownloadPanelOpen || s.DownloadTarget != search.SlotEmbed || s.IndexPopoverOpen {
		t.Fatalf("unexpected initial settings: panel=%t target=%q popover=%t", s.DownloadPanelOpen, s.DownloadTarget, s.IndexPopoverOpen)
	}
	const baseURL = "http://127.0.0.1:8080/v1"
	s.DraftConfig.Remote.BaseURL = baseURL
	s.DraftConfig.Remote.EmbedModel = "photo-embedding-test"
	s.DialogTab = SearchTabRemote
	app.SaveSearchSettings()
	if !s.SidebarModelReady() || s.Config.Mode != search.ModeRemote || s.Config.Remote.BaseURL != baseURL {
		t.Fatalf("remote backend failed to activate: err=%q", s.ModelErr)
	}
	model := s.model
	s.DialogTab = SearchTabEnv
	app.SetMirror(search.MirrorHuggingFace)
	s.DraftConfig.HFToken = " token-fixture "
	app.SaveSearchSettings()
	if s.model != model || s.Config.Mode != search.ModeRemote || s.Config.Mirror != search.MirrorHuggingFace {
		t.Fatalf("environment settings switched backend: %+v", s.Config.Remote)
	}

	configPath := filepath.Join(dir, "search-config.json")
	stat, err := os.Stat(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && stat.Mode().Perm() != 0600 {
		t.Fatalf("search settings permissions = %o, want 0600", stat.Mode().Perm())
	}
	cfg, err := search.LoadConfig(configPath)
	if err != nil || cfg.HFToken != "token-fixture" || cfg.Schema != 3 {
		t.Fatalf("persisted schema = %d, token saved = %t, error = %v", cfg.Schema, cfg.HFToken == "token-fixture", err)
	}
}

func TestSearchSlotUploadRemovalAndTokenValidation(t *testing.T) {
	app := New(t.Context(), server.New(t.TempDir()))
	dir := t.TempDir()
	if err := app.LoadUserData(dir); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "weights.gguf")
	if err := os.WriteFile(file, []byte("weights"), 0600); err != nil {
		t.Fatal(err)
	}
	s := &app.Search
	for _, slot := range []string{search.SlotEmbed, search.SlotRerank} {
		app.UploadModelFiles(slot, []string{file})
	}
	if !s.EmbedStatus.Ready || !s.RerankStatus.Ready || s.DraftConfig.Embed.Filename != s.DraftConfig.Rerank.Filename ||
		s.ModelsDir() != search.DefaultModelsDir(dir) {
		t.Fatalf("unexpected slot state: embed=%+v rerank=%+v error=%q", s.EmbedStatus, s.RerankStatus, s.ModelErr)
	}
	app.RemoveModelSlot(search.SlotRerank)
	if s.RerankStatus.Ready || !s.EmbedStatus.Ready || s.DraftConfig.RerankEnabled {
		t.Fatalf("slot removal affected another slot: embed=%+v rerank=%+v", s.EmbedStatus, s.RerankStatus)
	}
	s.DownloadPanelOpen = false
	app.OpenDownloadFor(search.SlotRerank)
	app.FillSampleModelRepo()
	app.SetMirror(search.MirrorHuggingFace)
	app.StartCustomDownload()
	if !s.DetailsOpen || !s.DownloadPanelOpen || s.DownloadTarget != search.SlotRerank ||
		s.DownloadInput == "" || s.HFTokenErr != search.HFTokenRequiredMessage || s.DownloadingAny() {
		t.Fatalf("download panel or token validation state incorrect: %+v", s.Downloads)
	}
	app.SetMirror(search.MirrorHFMirror)
	if s.HFTokenErr != "" || s.MirrorLabel() != "HF-Mirror" {
		t.Fatal("switching mirror should clear the token error")
	}
}

func TestSearchStateIgnoresLegacyStoragePath(t *testing.T) {
	app := New(t.Context(), server.New(t.TempDir()))
	dir := t.TempDir()
	if err := app.LoadUserData(dir); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(map[string]any{"schema": 2, "mirror": "auto", "models_dir": t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(app.Search.configFile, data, 0600); err != nil {
		t.Fatal(err)
	}
	app.StartPhotoSearch()
	if app.Search.ModelErr != "" || app.Search.Config.Schema != 3 ||
		app.Search.ModelsDir() != search.DefaultModelsDir(dir) {
		t.Fatalf("legacy path took effect: path=%q error=%q", app.Search.ModelsDir(), app.Search.ModelErr)
	}
}

func TestSavingRerankSlotChangesKeepsActiveIndex(t *testing.T) {
	app := New(t.Context(), server.New(t.TempDir()))
	if err := app.LoadUserData(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	s := &app.Search
	bin := filepath.Join(t.TempDir(), search.ServerBinaryName())
	if err := os.WriteFile(bin, []byte("fixture server"), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LIGHTDESK_LLAMA_SERVER", bin)
	for _, slot := range []string{search.SlotEmbed, search.SlotRerank} {
		dir := t.TempDir()
		file := filepath.Join(dir, slot+".gguf")
		if err := os.WriteFile(file, []byte(slot), 0600); err != nil {
			t.Fatal(err)
		}
		app.UploadModelFiles(slot, []string{file})
	}
	s.DraftConfig.RerankEnabled = true
	app.SaveSearchSettings()
	defer app.ClosePhotoSearch()
	if s.model == nil || !s.model.SupportsRerank() || s.ModelErr != "" {
		t.Fatalf("failed to start local backend: %q", s.ModelErr)
	}
	model, version := s.model, s.model.IndexVersion()
	index := search.IndexStatus{Enabled: true, Ready: 3, Total: 4}
	s.Index = index
	rerank := s.Config.Rerank
	app.RemoveModelSlot(search.SlotRerank)
	if !search.InspectLocalModel(s.ModelsDir(), rerank).Ready {
		t.Fatal("removed an active reranker before settings were saved")
	}
	app.SaveSearchSettings()
	if s.model != model || s.model.IndexVersion() != version || s.Index != index || s.model.SupportsRerank() {
		t.Fatalf("removing the reranker disturbed the active index: %+v, error %q", s.Index, s.ModelErr)
	}
	if search.InspectLocalModel(s.ModelsDir(), rerank).Ready || !s.EmbedStatus.Ready {
		t.Fatal("saved removal should delete only the reranker")
	}

	embed := s.Config.Embed
	app.RemoveModelSlot(search.SlotEmbed)
	app.SaveSearchSettings()
	if search.InspectLocalModel(s.ModelsDir(), embed).Ready || s.HasModel() || s.Config.Mode != search.ModeUnconfigured {
		t.Fatalf("removing recall should disable the local backend: %q", s.ModelErr)
	}
}

func TestIndexRingsAndGalleryInsets(t *testing.T) {
	app := New(t.Context(), server.New(t.TempDir()))
	s := &app.Search
	if app.AnyIndexRingActive() || s.ModelIndexActive() || s.SidebarModelReady() {
		t.Fatal("new state must have neither progress ring")
	}
	if app.GalleryTopInset() != 68 || SidebarWidth != 218 || GalleryBottomInset != 56 {
		t.Fatal("unexpected gallery geometry")
	}
	app.Task = "扫描照片"
	app.Progress = server.Progress{Phase: "正在读取目录"}
	if !app.ScanActive() || app.ScanFraction() != 0 || app.ScanProgressText() != "正在读取目录" || !app.AnyIndexRingActive() {
		t.Fatal("indeterminate photo scan progress should be visible")
	}
	app.Progress = server.Progress{Done: 3, Total: 10}
	if app.ScanFraction() != 0.3 || app.ScanProgressText() != "已扫描 3 / 10" {
		t.Fatal("photo scan progress should reflect scan counts")
	}
	app.Task = ""
	if app.ScanActive() || app.ScanProgressText() != "" || app.AnyIndexRingActive() {
		t.Fatal("completed photo scan should hide the outer ring")
	}

	s.Paused = true
	s.Index = search.IndexStatus{Total: 10}
	if s.ModelIndexActive() {
		t.Fatal("pause cannot show a ring for an index that has never started")
	}
	s.Indexing, s.Paused = true, false
	s.Index = search.IndexStatus{Enabled: true, Ready: 4, Failed: 1, Total: 10}
	if !s.ModelIndexActive() || !app.AnyIndexRingActive() || s.ModelIndexFraction() != 0.5 || s.ModelIndexProgressText() == "" {
		t.Fatal("running model index should display processed progress")
	}
	app.PauseSearchIndex()
	if !s.ModelIndexActive() || s.ModelIndexProgressText() != "建库已暂停 · 4 / 10" {
		t.Fatal("paused, unfinished model index should remain visible")
	}
	s.Index.Ready = 9
	if s.ModelIndexActive() || app.AnyIndexRingActive() || s.ModelIndexFraction() != 1 {
		t.Fatal("model index ring should hide once all photos have been processed")
	}
	s.Indexing = true
	if s.ModelIndexActive() {
		t.Fatal("completion should hide the ring before the index job exits")
	}

	// Model download activates the download progress ring and hides on completion.
	s.Downloads[search.SlotEmbed] = DownloadState{Active: true, BytesDone: 35, BytesTotal: 100, Stage: "downloading"}
	if !s.DownloadingAny() || !app.AnyIndexRingActive() || s.DownloadRingFraction() != 0.35 || s.DownloadRingIndeterminate() {
		t.Fatalf("active download ring state unexpected: frac=%v indet=%v", s.DownloadRingFraction(), s.DownloadRingIndeterminate())
	}
	s.Downloads[search.SlotEmbed] = DownloadState{Active: false, BytesDone: 100, BytesTotal: 100, Stage: "done"}
	if s.DownloadingAny() || app.AnyIndexRingActive() {
		t.Fatal("completed download should hide the ring")
	}

	app.Warnings = []string{"source warning"}
	if app.GalleryTopInset() != 110 {
		t.Fatal("warning row should reserve 110 points above the gallery")
	}
}
