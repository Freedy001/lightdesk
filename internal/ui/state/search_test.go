package state

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"image"
	"image/jpeg"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"lightdesk/internal/platform"
	"lightdesk/internal/search"
	"lightdesk/internal/library"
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

type blockingIndexModel struct {
	searchTestModel
	calls   atomic.Int32
	blocked chan struct{}
	release chan struct{}
}

func (m *blockingIndexModel) Embed(ctx context.Context, query string, image []byte) ([]float32, error) {
	if m.calls.Add(1) == 2 {
		close(m.blocked)
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-m.release:
		}
	}
	return m.searchTestModel.Embed(ctx, query, image)
}

func TestIndexContinuesAfterSwitchingDirectories(t *testing.T) {
	makeSource := func(name string, count int) string {
		root := filepath.Join(t.TempDir(), name)
		if err := os.Mkdir(root, 0700); err != nil {
			t.Fatal(err)
		}
		var imageData bytes.Buffer
		if err := jpeg.Encode(&imageData, image.NewGray(image.Rect(0, 0, 16, 16)), nil); err != nil {
			t.Fatal(err)
		}
		for i := range count {
			path := filepath.Join(root, fmt.Sprintf("%d.jpg", i))
			if err := os.WriteFile(path, imageData.Bytes(), 0600); err != nil {
				t.Fatal(err)
			}
		}
		return root
	}
	first, second := makeSource("first", 3), makeSource("second", 1)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	app := New(ctx, library.New(t.TempDir()))
	model := &blockingIndexModel{
		searchTestModel: searchTestModel{noRerank: true},
		blocked:         make(chan struct{}),
		release:         make(chan struct{}),
	}
	app.Search.model = model
	updates := make(chan func(), 64)
	app.Update = func(fn func()) { updates <- fn }
	waitFor := func(ready func() bool) {
		t.Helper()
		for !ready() {
			select {
			case fn := <-updates:
				fn()
			case <-ctx.Done():
				t.Fatalf("waiting for index: root=%q task=%q status=%+v background=%+v err=%q",
					app.Root, app.Task, app.Search.Index, app.Search.BackgroundIndexes(), app.Search.IndexErr)
			}
		}
	}

	app.Scan(first)
	waitFor(func() bool { return app.Task == "" && app.Search.Index.Total == 3 })
	first = app.Root
	app.StartSearchIndex()
	waitFor(func() bool { return app.Search.Index.Ready == 1 })
	select {
	case <-model.blocked:
	case <-ctx.Done():
		t.Fatal("second photo did not start indexing")
	}

	app.Scan(second)
	waitFor(func() bool { return app.Task == "" && app.Search.Index.Total == 1 })
	background := app.Search.BackgroundIndexes()
	if !app.IndexIndicatorVisible() || len(background) != 1 || background[0].Source != first ||
		background[0].Status.Ready != 1 || background[0].Paused || app.Search.Index.Enabled {
		t.Fatalf("active directory or background progress is incorrect: current=%+v background=%+v", app.Search.Index, background)
	}

	app.Scan(first)
	waitFor(func() bool { return app.Task == "" && app.Search.Indexing && app.Search.Index.Ready == 1 })
	app.Scan(second)
	waitFor(func() bool { return app.Task == "" && app.Search.Index.Total == 1 })
	if got := model.calls.Load(); got != 2 {
		t.Fatalf("switching back restarted the blocked index: %d embeds", got)
	}
	app.StartSearchIndex()
	close(model.release)
	waitFor(func() bool { return app.Search.Index.Ready == 1 && len(app.Search.BackgroundIndexes()) == 0 })
	if got := model.calls.Load(); got != 4 {
		t.Fatalf("indexed %d photos, want 3 from the background directory and 1 from the current directory", got)
	}
	app.Scan(first)
	waitFor(func() bool { return app.Task == "" && app.Search.Index.Ready == 3 && app.Search.run == nil })
	if got := model.calls.Load(); got != 4 {
		t.Fatalf("returning to the completed directory triggered more embeds: %d", got)
	}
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
	app := New(t.Context(), library.New(t.TempDir()))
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
	app := New(t.Context(), library.New(t.TempDir()))
	first := library.Photo{ID: "one", Size: 100, Path: "/photos/one.jpg"}
	second := library.Photo{ID: "two", Size: 200, Path: "/photos/two.jpg"}
	app.Photos = []library.Photo{first, second}
	app.Search.Submitted = "两张照片"
	app.applySearchUpdate(search.Update{Stage: search.Recalled, Photos: []library.Photo{first, second}, Total: 2}, false, false)
	app.SelectPhoto(0, 0)
	app.Preview.Open, app.Preview.Photo, app.Preview.At = true, 0, 0
	app.Gallery.Drag = &Marquee{}
	app.applySearchUpdate(search.Update{Stage: search.Ranked, Photos: []library.Photo{second, first}, Done: 2, Total: 2}, false, false)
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
	app := New(t.Context(), library.New(t.TempDir()))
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
	app.Settings.Tab = SettingsTabRemote
	app.ApplyRemoteSettings()
	if !s.SidebarModelReady() || s.Config.Mode != search.ModeRemote || s.Config.Remote.BaseURL != baseURL {
		t.Fatalf("remote backend failed to activate: err=%q", s.ModelErr)
	}
	model := s.model
	app.Settings.Tab = SettingsTabEnv
	app.SetMirror(search.MirrorHuggingFace)
	s.DraftConfig.HFToken = " token-fixture "
	app.PersistSearchPreferences()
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
	app := New(t.Context(), library.New(t.TempDir()))
	dir := t.TempDir()
	if err := app.LoadUserData(dir); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(t.TempDir(), search.ServerBinaryName())
	if err := os.WriteFile(bin, []byte("fixture server"), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LIGHTDESK_LLAMA_SERVER", bin)
	file := filepath.Join(t.TempDir(), "weights.gguf")
	if err := os.WriteFile(file, []byte("weights"), 0600); err != nil {
		t.Fatal(err)
	}
	s := &app.Search
	for _, slot := range []string{search.SlotEmbed, search.SlotRerank} {
		app.UploadModelFiles(slot, []string{file})
	}
	defer app.ClosePhotoSearch()
	if !s.EmbedStatus.Ready || !s.RerankStatus.Ready || !s.EmbedStatus.MissingProjector() || !s.RerankStatus.MissingProjector() ||
		s.DraftConfig.Embed.Filename != s.DraftConfig.Rerank.Filename ||
		s.ModelsDir() != search.DefaultModelsDir(dir) || !s.HasModel() || s.Config.Mode != search.ModeLocal {
		t.Fatalf("unexpected slot state: embed=%+v rerank=%+v mode=%q hasModel=%t error=%q", s.EmbedStatus, s.RerankStatus, s.Config.Mode, s.HasModel(), s.ModelErr)
	}
	if s.ModelErr == "" {
		t.Fatal("uploading a local model without mmproj should warn the user immediately")
	}
	pairDir := t.TempDir()
	pairWeights := filepath.Join(pairDir, "Qwen3-VL-Reranker-2B.IQ4_XS.gguf")
	pairProj := filepath.Join(pairDir, "Qwen3-VL-Reranker-2B.mmproj-f16.gguf")
	if err := os.WriteFile(pairWeights, []byte("rerank-weights"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(pairProj, []byte("rerank-proj"), 0600); err != nil {
		t.Fatal(err)
	}
	app.UploadModelFiles(search.SlotRerank, []string{pairWeights})
	if !s.RerankStatus.Ready || s.RerankStatus.MissingProjector() || s.RerankStatus.Projector != "Qwen3-VL-Reranker-2B.mmproj-f16.gguf" || s.ModelErr != "" {
		t.Fatalf("infix sibling projector was not paired cleanly: status=%+v err=%q", s.RerankStatus, s.ModelErr)
	}

	// Uploading a GGUF reranker that lacks tokenizer.chat_template.rerank warns immediately.
	incompatDir := t.TempDir()
	var gguf bytes.Buffer
	gguf.WriteString("GGUF")
	_ = binary.Write(&gguf, binary.LittleEndian, uint32(3))
	_ = binary.Write(&gguf, binary.LittleEndian, uint64(0))
	_ = binary.Write(&gguf, binary.LittleEndian, uint64(1))
	key, val := "general.architecture", "qwen3vl"
	_ = binary.Write(&gguf, binary.LittleEndian, uint64(len(key)))
	gguf.WriteString(key)
	_ = binary.Write(&gguf, binary.LittleEndian, uint32(8))
	_ = binary.Write(&gguf, binary.LittleEndian, uint64(len(val)))
	gguf.WriteString(val)
	incompatWeights := filepath.Join(incompatDir, "bad-reranker.gguf")
	incompatProj := filepath.Join(incompatDir, "bad-reranker.mmproj-f16.gguf")
	if err := os.WriteFile(incompatWeights, gguf.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(incompatProj, []byte("proj"), 0600); err != nil {
		t.Fatal(err)
	}
	app.UploadModelFiles(search.SlotRerank, []string{incompatWeights})
	if !s.RerankStatus.IncompatibleReranker() || s.ModelErr == "" {
		t.Fatalf("incompatible reranker GGUF should warn immediately: status=%+v err=%q", s.RerankStatus, s.ModelErr)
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
	if !app.Settings.Open || !s.DownloadPanelOpen || s.DownloadTarget != search.SlotRerank ||
		s.DownloadInput == "" || s.HFTokenErr != search.HFTokenRequiredMessage || s.DownloadingAny() {
		t.Fatalf("download panel or token validation state incorrect: %+v", s.Downloads)
	}
	app.SetMirror(search.MirrorHFMirror)
	if s.HFTokenErr != "" || s.MirrorLabel() != "HF-Mirror" || s.Config.Mirror != search.MirrorHFMirror {
		t.Fatal("switching mirror should immediately persist and clear the token error")
	}
}

func TestSearchStateIgnoresLegacyStoragePath(t *testing.T) {
	app := New(t.Context(), library.New(t.TempDir()))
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

func TestImmediateRerankSlotChangesKeepActiveIndex(t *testing.T) {
	app := New(t.Context(), library.New(t.TempDir()))
	dir := t.TempDir()
	if err := app.LoadUserData(dir); err != nil {
		t.Fatal(err)
	}
	s := &app.Search
	bin := filepath.Join(t.TempDir(), search.ServerBinaryName())
	if err := os.WriteFile(bin, []byte("fixture server"), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LIGHTDESK_LLAMA_SERVER", bin)

	// Upload recall model with projector -> activates immediately without clicking save.
	embedDir := t.TempDir()
	embedFile := filepath.Join(embedDir, "embed.gguf")
	embedProj := filepath.Join(embedDir, "mmproj-embed.gguf")
	if err := os.WriteFile(embedFile, []byte("embed"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(embedProj, []byte("embed-proj"), 0600); err != nil {
		t.Fatal(err)
	}
	app.UploadModelFiles(search.SlotEmbed, []string{embedFile})
	defer app.ClosePhotoSearch()
	if s.model == nil || s.model.SupportsRerank() || s.ModelErr != "" || s.Config.Mode != search.ModeLocal {
		t.Fatalf("uploading recall model should activate immediately: model=%v err=%q", s.model, s.ModelErr)
	}

	model, version := s.model, s.model.IndexVersion()
	index := search.IndexStatus{Enabled: true, Ready: 3, Total: 4}
	s.Index = index

	// Turning rerank on before a rerank model exists unlocks the UI switch without disrupting the active embedder.
	app.SetLocalRerankEnabled(true)
	if !s.DraftConfig.RerankEnabled || s.Config.RerankEnabled || s.model != model || s.model.SupportsRerank() {
		t.Fatalf("enabling empty rerank slot disturbed active runtime: draft=%t cfg=%t", s.DraftConfig.RerankEnabled, s.Config.RerankEnabled)
	}

	// Uploading reranker immediately hot-enables reranking without disturbing the active index.
	rerankDir := t.TempDir()
	rerankFile := filepath.Join(rerankDir, "rerank.gguf")
	rerankProj := filepath.Join(rerankDir, "rerank.mmproj-f16.gguf")
	if err := os.WriteFile(rerankFile, []byte("rerank"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(rerankProj, []byte("rerank-proj"), 0600); err != nil {
		t.Fatal(err)
	}
	app.UploadModelFiles(search.SlotRerank, []string{rerankFile})
	if s.model != model || s.model.IndexVersion() != version || s.Index != index || !s.model.SupportsRerank() || !s.Config.RerankEnabled || s.ModelErr != "" {
		t.Fatalf("uploading reranker did not immediately hot-activate: supports=%t err=%q", s.model.SupportsRerank(), s.ModelErr)
	}

	// Persisted config already reflects the active reranker and projector.
	persisted, err := search.LoadConfig(filepath.Join(dir, "search-config.json"))
	if err != nil || !persisted.RerankEnabled || persisted.Rerank.Projector != "rerank.mmproj-f16.gguf" {
		t.Fatalf("persisted config missing active reranker: %+v, err=%v", persisted, err)
	}

	// Removing reranker immediately disables reranking and deletes only reranker files.
	rerank := s.Config.Rerank
	app.RemoveModelSlot(search.SlotRerank)
	if s.model != model || s.model.IndexVersion() != version || s.Index != index || s.model.SupportsRerank() {
		t.Fatalf("removing the reranker disturbed the active index: %+v, error %q", s.Index, s.ModelErr)
	}
	if search.InspectLocalModel(s.ModelsDir(), rerank).Ready || !s.EmbedStatus.Ready {
		t.Fatal("immediate removal should delete only the reranker")
	}

	// Removing recall model immediately disables the local backend and deletes recall files.
	embed := s.Config.Embed
	app.RemoveModelSlot(search.SlotEmbed)
	if search.InspectLocalModel(s.ModelsDir(), embed).Ready || s.HasModel() || s.Config.Mode != search.ModeUnconfigured {
		t.Fatalf("removing recall should immediately disable the local backend: %q", s.ModelErr)
	}
}

func TestIndexRingsAndGalleryInsets(t *testing.T) {
	app := New(t.Context(), library.New(t.TempDir()))
	s := &app.Search
	if app.AnyIndexRingActive() || s.ModelIndexActive() || s.SidebarModelReady() {
		t.Fatal("new state must have neither progress ring")
	}
	if app.GalleryTopInset() != 68 || SidebarWidth != 218 || GalleryBottomInset != 56 {
		t.Fatal("unexpected gallery geometry")
	}
	app.Task = "扫描照片"
	app.Progress = library.Progress{Phase: "正在读取目录"}
	if !app.ScanActive() || app.ScanFraction() != 0 || app.ScanProgressText() != "正在读取目录" || !app.AnyIndexRingActive() {
		t.Fatal("indeterminate photo scan progress should be visible")
	}
	app.Progress = library.Progress{Done: 3, Total: 10}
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
	if s.ModelIndexPhase() != ModelIndexCompleteWithFailed || !s.ModelIndexActive() || !app.AnyIndexRingActive() || s.ModelIndexFraction() != 1 {
		t.Fatalf("completed index with failed photos should stay active for retry: phase=%v", s.ModelIndexPhase())
	}
	s.Index.Ready, s.Index.Failed = 10, 0
	if s.ModelIndexPhase() != ModelIndexComplete || s.ModelIndexActive() || app.AnyIndexRingActive() || app.IndexIndicatorVisible() || s.ModelIndexFraction() != 1 {
		t.Fatalf("cleanly completed index should no longer require a steady indicator: phase=%v active=%v visible=%v",
			s.ModelIndexPhase(), s.ModelIndexActive(), app.IndexIndicatorVisible())
	}
	s.Indexing = true
	if s.ModelIndexActive() || s.ModelIndexPhase() != ModelIndexComplete {
		t.Fatal("completion should settle the ring before the index job exits")
	}

	// Model download activates the download progress ring and hides on completion.
	s.Index, s.Indexing = search.IndexStatus{}, false
	s.Downloads[search.SlotEmbed] = DownloadState{Active: true, BytesDone: 35, BytesTotal: 100, Stage: "downloading"}
	if !s.DownloadingAny() || !app.AnyIndexRingActive() || s.DownloadRingFraction() != 0.35 || s.DownloadRingIndeterminate() {
		t.Fatalf("active download ring state unexpected: frac=%v indet=%v", s.DownloadRingFraction(), s.DownloadRingIndeterminate())
	}
	s.Downloads[search.SlotEmbed] = DownloadState{Active: false, BytesDone: 100, BytesTotal: 100, Stage: "done"}
	if s.DownloadingAny() || app.AnyIndexRingActive() || app.IndexIndicatorVisible() {
		t.Fatal("completed download with no index should hide the ring")
	}

	app.Warnings = []string{"source warning"}
	if app.GalleryTopInset() != 110 {
		t.Fatal("warning row should reserve 110 points above the gallery")
	}
}

func TestMemoryPressurePauseAndIndexLifecyclePhases(t *testing.T) {
	app := New(t.Context(), library.New(t.TempDir()))
	s := &app.Search
	s.model = searchTestModel{started: make(chan struct{}), release: make(chan struct{})}

	// Unindexed local folder with configured model exposes ModelIndexUnindexed.
	s.Index = search.IndexStatus{Enabled: false, Total: 25}
	if app.ModelIndexPhase() != ModelIndexUnindexed || s.ModelIndexActive() || !app.IndexIndicatorVisible() {
		t.Fatalf("expected unindexed persistent indicator: phase=%v active=%v visible=%v",
			app.ModelIndexPhase(), s.ModelIndexActive(), app.IndexIndicatorVisible())
	}

	// Active indexing paused by macOS memory pressure stays visible as ModelIndexPausedMemory.
	s.Index = search.IndexStatus{Enabled: true, Ready: 10, Total: 25}
	s.Indexing = true
	app.applySearchPressure(platform.MemoryWarning)
	if s.Indexing || s.Paused {
		t.Fatalf("memory warning should stop indexing without setting manual pause: indexing=%v paused=%v", s.Indexing, s.Paused)
	}
	if app.ModelIndexPhase() != ModelIndexPausedMemory || !s.ModelIndexActive() || !app.IndexIndicatorVisible() {
		t.Fatalf("memory warning must keep index indicator visible: phase=%v active=%v visible=%v",
			app.ModelIndexPhase(), s.ModelIndexActive(), app.IndexIndicatorVisible())
	}
	if s.ModelIndexDetailNote() == "" || s.ModelIndexProgressText() != "内存紧张已暂停 · 10 / 25" {
		t.Fatalf("unexpected memory pause text: progress=%q note=%q", s.ModelIndexProgressText(), s.ModelIndexDetailNote())
	}

	// Escalating to MemoryCritical keeps paused indicator and blocks content search with a clear reason.
	app.applySearchPressure(platform.MemoryCritical)
	if app.ModelIndexPhase() != ModelIndexPausedMemory || s.ModelIndexProgressText() != "内存严重不足已暂停 · 10 / 25" {
		t.Fatalf("unexpected critical pressure state: phase=%v text=%q", app.ModelIndexPhase(), s.ModelIndexProgressText())
	}
	s.Draft = "日落"
	app.SubmitContentSearch()
	if s.QueryErr == "" {
		t.Fatal("submitting search under critical memory pressure should explain why search is unavailable")
	}

	// User manually pausing during memory pressure switches to ModelIndexPausedUser.
	app.PauseSearchIndex()
	if app.ModelIndexPhase() != ModelIndexPausedUser || s.ModelIndexDetailNote() == "" {
		t.Fatalf("manual pause under memory pressure unexpected: phase=%v note=%q", app.ModelIndexPhase(), s.ModelIndexDetailNote())
	}

	// Recovering memory pressure does not override an explicit manual pause.
	app.applySearchPressure(platform.MemoryNormal)
	if app.ModelIndexPhase() != ModelIndexPausedUser || s.Indexing {
		t.Fatalf("memory recovery should respect explicit manual pause: phase=%v indexing=%v", app.ModelIndexPhase(), s.Indexing)
	}

	// Indexing error surfaces ModelIndexError and error detail note.
	s.Paused = false
	s.IndexErr = "推理进程意外退出"
	if app.ModelIndexPhase() != ModelIndexError || !s.ModelIndexActive() || s.ModelIndexDetailNote() != "推理进程意外退出" {
		t.Fatalf("index error state unexpected: phase=%v note=%q", app.ModelIndexPhase(), s.ModelIndexDetailNote())
	}

	// Offline source reports ModelIndexOffline.
	s.IndexErr = ""
	s.Offline = true
	if app.ModelIndexPhase() != ModelIndexOffline || !s.ModelIndexActive() {
		t.Fatalf("offline index state unexpected: phase=%v", app.ModelIndexPhase())
	}

	// System Photos hides local content index indicators completely.
	s.Offline = false
	s.Index = search.IndexStatus{Enabled: true, Ready: 25, Total: 25}
	app.SystemPhotos.Active = true
	if app.ModelIndexPhase() != ModelIndexNone || app.IndexIndicatorVisible() {
		t.Fatalf("system photos should hide local index indicator: phase=%v visible=%v",
			app.ModelIndexPhase(), app.IndexIndicatorVisible())
	}
}

func TestManualIndexingContinuesThroughMemoryPressure(t *testing.T) {
	root := t.TempDir()
	var pixels bytes.Buffer
	if err := jpeg.Encode(&pixels, image.NewGray(image.Rect(0, 0, 16, 16)), nil); err != nil {
		t.Fatal(err)
	}
	writePhoto := func(name string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, name), pixels.Bytes(), 0600); err != nil {
			t.Fatal(err)
		}
	}
	writePhoto("first.jpg")
	writePhoto("second.jpg")

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	app := New(ctx, library.New(t.TempDir()))
	model := &blockingIndexModel{
		searchTestModel: searchTestModel{noRerank: true},
		blocked:         make(chan struct{}),
		release:         make(chan struct{}),
	}
	app.Search.model = model
	s := &app.Search
	updates := make(chan func(), 64)
	app.Update = func(fn func()) { updates <- fn }
	waitFor := func(ready func() bool) {
		t.Helper()
		for !ready() {
			select {
			case fn := <-updates:
				fn()
			case <-ctx.Done():
				t.Fatalf("timed out waiting for index state: phase=%v indexing=%v index=%+v err=%q",
					app.ModelIndexPhase(), app.Search.Indexing, app.Search.Index, app.Search.IndexErr)
			}
		}
	}

	app.Scan(root)
	waitFor(func() bool { return app.Task == "" && s.Index.Total == 2 && s.run == nil })

	app.applySearchPressure(platform.MemoryWarning)
	app.refreshSearchIndex(search.IndexOptions{Enable: true})
	waitFor(func() bool { return s.Index.Enabled && s.run == nil })
	if app.ModelIndexPhase() != ModelIndexPausedMemory || !s.CanForceResumeIndex() || model.calls.Load() != 0 {
		t.Fatal("automatic indexing should wait under memory pressure")
	}

	app.StartSearchIndex()
	waitFor(func() bool { return s.Index.Ready == 1 })
	select {
	case <-model.blocked:
	case <-ctx.Done():
		t.Fatal("manual index did not start the second photo")
	}
	run := s.run
	for _, level := range []platform.MemoryPressure{
		platform.MemoryWarning, platform.MemoryNormal, platform.MemoryWarning, platform.MemoryCritical, platform.MemoryCritical,
	} {
		app.applySearchPressure(level)
		if s.run != run || app.ModelIndexPhase() != ModelIndexRunning || s.IndexBlockedByMemory() {
			t.Fatalf("memory pressure %v interrupted the manual index: phase=%v", level, app.ModelIndexPhase())
		}
	}
	close(model.release)
	waitFor(func() bool { return s.run == nil && s.Index.Ready == 2 })
	if app.ModelIndexPhase() != ModelIndexComplete || s.IndexCompletedSeq != 1 {
		t.Fatalf("manual index did not complete: phase=%v completions=%d", app.ModelIndexPhase(), s.IndexCompletedSeq)
	}
	writePhoto("third.jpg")
	app.Scan(root)
	waitFor(func() bool { return app.Task == "" && s.Index.Total == 3 && s.run == nil })
	if app.ModelIndexPhase() != ModelIndexPausedMemory || !s.CanForceResumeIndex() || model.calls.Load() != 2 {
		t.Fatal("a later automatic refresh should pause at critical pressure and offer force-resume")
	}
	app.StartSearchIndex()
	waitFor(func() bool { return s.run == nil && s.Index.Ready == 3 })
}
