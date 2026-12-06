package state

import (
	"context"
	"fmt"
	"time"

	"github.com/egoist/mygo/ui"
	"lightdesk/internal/library"
	"lightdesk/internal/platform"
	"lightdesk/internal/search"
)

// ModelIndexPhase represents the user-visible lifecycle state of vector content indexing.
type ModelIndexPhase int

const (
	ModelIndexNone ModelIndexPhase = iota
	ModelIndexUnindexed
	ModelIndexRunning
	ModelIndexPausedMemory
	ModelIndexPausedUser
	ModelIndexOffline
	ModelIndexError
	ModelIndexCompleteWithFailed
	ModelIndexComplete
)

type PhotoSearch struct {
	Draft, Submitted  string
	SimilarPhoto      *library.Photo
	Field             ui.Handle
	IndexPopoverOpen  bool
	DownloadPanelOpen bool
	DownloadTarget    string
	DownloadInput     string
	HFTokenVisible    bool
	HFTokenErr        string

	Config      search.Config
	DraftConfig search.Config

	ModelErr     string
	LoadingModel bool
	RuntimeReady bool
	EmbedStatus  search.LocalModelStatus
	RerankStatus search.LocalModelStatus
	Uploads      map[string]bool
	Downloads    map[string]DownloadState

	// Cached vector info for historical model versions.
	OldCache search.VersionCacheStats

	// Remote API test probe status.
	RemoteTesting bool
	RemoteTestOK  bool
	RemoteTestMsg string
	RemoteDims    int

	*photoIndexState
	IndexCompletedSeq uint64
	Phase             SearchPhase
	Done, Total       int
	QueryErr          string
	Pressure          platform.MemoryPressure

	service              *search.Service
	model                search.Backend
	configFile           string
	defaultModelsDir     string
	source               library.PhotoSource
	scanning             bool
	indexSources         map[string]*photoIndexState
	searchEpoch          uint64
	cacheEpoch           uint64
	queryCancel          context.CancelFunc
	downloadCancels      map[string]context.CancelFunc
	pendingRemovals      []search.LocalModelSpec
	remoteDirty          bool
	pendingMode          search.BackendMode
	postApplyWarn        string
	candidates, deferred []library.Photo
}

func newPhotoSearch(lib *library.Library) PhotoSearch {
	cfg := search.DefaultConfig()
	return PhotoSearch{
		photoIndexState:   &photoIndexState{},
		indexSources:      make(map[string]*photoIndexState),
		Config:            cfg,
		DraftConfig:       cfg,
		DownloadPanelOpen: true,
		DownloadTarget:    search.SlotEmbed,
		Uploads:           make(map[string]bool),
		Downloads:         make(map[string]DownloadState),
		downloadCancels:   make(map[string]context.CancelFunc),
		service:           search.New(lib),
	}
}

func (s *PhotoSearch) HasModel() bool { return s.model != nil }

func (s *PhotoSearch) CanSearch() bool {
	return s.HasModel() && s.Index.Ready > 0 && !s.LoadingModel && !s.Offline && !s.scanning && s.Pressure != platform.MemoryCritical
}

func (a *Browser) ScanActive() bool { return a.Task == "扫描照片" }

func (a *Browser) ScanFraction() float64 {
	return progressFraction(a.Progress.Done, a.Progress.Total)
}

func (a *Browser) ScanProgressText() string {
	if !a.ScanActive() {
		return ""
	}
	if a.Progress.Total <= 0 {
		if a.Progress.Phase != "" {
			return a.Progress.Phase
		}
		return "扫描照片…"
	}
	return fmt.Sprintf("已扫描 %d / %d", a.Progress.Done, a.Progress.Total)
}

func (s *PhotoSearch) IndexBlockedByMemory() bool {
	return s.photoIndexState.blockedByMemory(s.Pressure)
}

func (s *PhotoSearch) CanForceResumeIndex() bool {
	return !s.Offline && s.Pressure != platform.MemoryNormal
}

func (s *PhotoSearch) ModelIndexPhase() ModelIndexPhase {
	if s.scanning || s.LoadingModel {
		return ModelIndexNone
	}
	if s.Index.Enabled && s.Index.Total > 0 {
		if s.Offline {
			return ModelIndexOffline
		}
		if s.Index.Ready+s.Index.Failed >= s.Index.Total {
			if s.Index.Failed > 0 {
				return ModelIndexCompleteWithFailed
			}
			return ModelIndexComplete
		}
		switch {
		case s.Indexing:
			return ModelIndexRunning
		case s.IndexErr != "":
			return ModelIndexError
		case s.Paused:
			return ModelIndexPausedUser
		case s.IndexBlockedByMemory():
			return ModelIndexPausedMemory
		default:
			return ModelIndexNone
		}
	}
	switch {
	case s.Indexing:
		return ModelIndexRunning
	case s.IndexErr != "":
		return ModelIndexError
	case s.HasModel() && !s.Offline && s.Index.Total > 0 && !s.Index.Enabled:
		return ModelIndexUnindexed
	default:
		return ModelIndexNone
	}
}

func (a *Browser) ModelIndexPhase() ModelIndexPhase {
	if a.Source() == SystemMedia && !a.Search.source.IsSystemPhotos() {
		return ModelIndexNone
	}
	return a.Search.ModelIndexPhase()
}

func (s *PhotoSearch) ModelIndexActive() bool {
	switch s.ModelIndexPhase() {
	case ModelIndexRunning, ModelIndexPausedMemory, ModelIndexPausedUser,
		ModelIndexOffline, ModelIndexError, ModelIndexCompleteWithFailed:
		return true
	default:
		return false
	}
}

func (s *PhotoSearch) ModelIndexFraction() float64 {
	return progressFraction(s.Index.Ready+s.Index.Failed, s.Index.Total)
}

func (s *PhotoSearch) ModelIndexProgressText() string {
	switch s.ModelIndexPhase() {
	case ModelIndexPausedMemory:
		if s.Pressure == platform.MemoryCritical {
			return fmt.Sprintf("内存严重不足已暂停 · %d / %d", s.Index.Ready, s.Index.Total)
		}
		return fmt.Sprintf("内存紧张已暂停 · %d / %d", s.Index.Ready, s.Index.Total)
	case ModelIndexPausedUser:
		return fmt.Sprintf("建库已暂停 · %d / %d", s.Index.Ready, s.Index.Total)
	case ModelIndexOffline:
		return fmt.Sprintf("来源已断开 · %d / %d", s.Index.Ready, s.Index.Total)
	case ModelIndexError:
		if s.Index.Total > 0 {
			return fmt.Sprintf("建库中断 · %d / %d", s.Index.Ready, s.Index.Total)
		}
		return "内容索引中断"
	case ModelIndexCompleteWithFailed:
		return fmt.Sprintf("已索引 %d / %d · %d 张失败", s.Index.Ready, s.Index.Total, s.Index.Failed)
	case ModelIndexComplete:
		return fmt.Sprintf("已索引 %d / %d 张 · 可按画面搜索", s.Index.Ready, s.Index.Total)
	case ModelIndexUnindexed:
		return fmt.Sprintf("共 %d 张照片尚未建立索引", s.Index.Total)
	case ModelIndexRunning:
		if s.Index.Total <= 0 {
			return "正在准备内容索引…"
		}
		if s.Index.Failed > 0 {
			return fmt.Sprintf("已索引 %d / %d · %d 张失败", s.Index.Ready, s.Index.Total, s.Index.Failed)
		}
		return fmt.Sprintf("已索引 %d / %d", s.Index.Ready, s.Index.Total)
	default:
		if !s.Index.Enabled && s.Index.Total <= 0 {
			return "待建立内容索引"
		}
		return fmt.Sprintf("已索引 %d / %d", s.Index.Ready, s.Index.Total)
	}
}

func (s *PhotoSearch) ModelIndexDetailNote() string {
	switch s.ModelIndexPhase() {
	case ModelIndexRunning:
		if s.CanForceResumeIndex() && !s.IndexBlockedByMemory() {
			return "系统内存不足，正在按手动指令继续建库。"
		}
		return ""
	case ModelIndexPausedMemory:
		if s.Pressure == platform.MemoryCritical {
			return "系统内存严重不足，建库与搜索已自动暂停。内存恢复后将自动建库，也可点「强制继续」。"
		}
		if s.Index.Ready > 0 {
			return fmt.Sprintf("系统内存紧张，已自动暂停（已索引的 %d 张仍可搜索）；恢复后将自动继续，也可点「强制继续」。", s.Index.Ready)
		}
		return "系统内存紧张，已自动暂停建库；恢复后将自动继续，也可点「强制继续」。"
	case ModelIndexPausedUser:
		if s.CanForceResumeIndex() {
			return "当前系统内存不足，可点「强制继续」立即建库。"
		}
		return ""
	case ModelIndexError:
		return s.IndexErr
	default:
		return ""
	}
}

func progressFraction(done, total int) float64 {
	if total <= 0 {
		return 0
	}
	return min(1, max(0, float64(done)/float64(total)))
}

func (a *Browser) AnyIndexRingActive() bool {
	return a.ScanActive() || (a.ModelIndexPhase() != ModelIndexNone && a.Search.ModelIndexActive()) ||
		a.Search.DownloadingAny() || len(a.Search.BackgroundIndexes()) > 0 || a.SyncIndicatorVisible()
}

func (a *Browser) IndexIndicatorVisible() bool {
	phase := a.ModelIndexPhase()
	return a.ScanActive() || a.Search.DownloadingAny() || (phase != ModelIndexNone && phase != ModelIndexComplete) ||
		len(a.Search.BackgroundIndexes()) > 0 || a.SyncIndicatorVisible()
}

func (s *PhotoSearch) SidebarModelReady() bool { return s.HasModel() && !s.LoadingModel }

func (s *PhotoSearch) SidebarModelCaption() string {
	switch {
	case s.DownloadingAny():
		return s.DownloadSummary()
	case s.LoadingModel:
		return "正在加载模型…"
	case !s.HasModel():
		return "配置搜索模型"
	case s.Config.Mode == search.ModeRemote:
		return s.Config.Remote.EmbedModel
	default:
		return s.Config.Embed.Filename
	}
}

func (a *Browser) StartPhotoSearch() {
	s := &a.Search
	cfg, err := search.LoadConfig(s.configFile)
	if err != nil {
		s.ModelErr = "无法读取搜索模型配置：" + err.Error()
	} else {
		s.Config = cfg
		s.DraftConfig = cfg
		if cfg.Mode == search.ModeRemote {
			a.Settings.Tab = SettingsTabRemote
		} else {
			a.Settings.Tab = SettingsTabLocal
		}
		a.RefreshSearchAssetStatus()
		if cfg.Mode != search.ModeUnconfigured {
			a.activateSearchConfig(cfg, false, false)
		}
	}
	if a.Update == nil {
		return
	}
	a.Jobs.Go(func() {
		platform.WatchMemoryPressure(a.Ctx, func(level platform.MemoryPressure) {
			a.Update(func() { a.applySearchPressure(level) })
		})
	})
	a.Jobs.Go(a.watchSearchSource)
}

func (a *Browser) ClosePhotoSearch() {
	for _, cancel := range a.Search.downloadCancels {
		cancel()
	}
	closeBackend(a.Search.model)
}

func closeBackend(b search.Backend) {
	if b == nil {
		return
	}
	if closer, ok := b.(interface{ Close() }); ok {
		closer.Close()
	}
}

func (a *Browser) runSearchJob(job func(update func(func()))) {
	if a.Update == nil {
		job(func(fn func()) { fn() })
		return
	}
	a.Jobs.Go(func() { job(a.Update) })
}

func (a *Browser) watchSearchSource() {
	ticker := time.NewTicker(3 * time.Second)
	defer ticker.Stop()
	var reported library.PhotoSource
	for {
		select {
		case <-a.Ctx.Done():
			return
		case <-ticker.C:
			scope := a.Lib.PhotoSource()
			if scope.ID == "" || scope.Available() {
				reported = library.PhotoSource{}
			} else if scope != reported {
				reported = scope
				a.Update(func() {
					if !a.Search.scanning && a.Search.source == scope {
						a.markSearchOffline()
					}
				})
			}
		}
	}
}

func (a *Browser) applySearchPressure(level platform.MemoryPressure) {
	s := &a.Search
	if a.Ctx.Err() != nil {
		return
	}
	old := s.Pressure
	s.Pressure = level
	if runtime, ok := s.model.(search.MemoryPressureAware); ok {
		trim := runtime.SetPressure(level)
		if level != platform.MemoryNormal {
			a.Jobs.Go(func() { trim(a.Ctx) })
		}
	}
	a.applyIndexPressure(s.photoIndexState, old)
	for _, index := range s.indexSources {
		if index != s.photoIndexState {
			a.applyIndexPressure(index, old)
		}
	}
	if level == platform.MemoryCritical && s.queryCancel != nil {
		a.CancelContentSearch()
		s.QueryErr = "系统内存不足，搜索已暂停"
	}
	if old != platform.MemoryNormal && level == platform.MemoryNormal && !s.Indexing {
		a.refreshSearchIndex(search.IndexOptions{})
	}
}

func (a *Browser) suspendSearchForScan() {
	s := &a.Search
	s.scanning = true
	s.stopQuery()
}

func (a *Browser) finishSearchScan(preserveIndexSettings bool) {
	s := &a.Search
	s.scanning = false
	scope := a.Lib.PhotoSource()
	changed := scope.ID != s.source.ID || scope.Root != s.source.Root
	options := search.IndexOptions{}
	if changed {
		if preserveIndexSettings {
			options.Enable = s.Index.Enabled
		}
		s.setIndexSource(scope)
	}
	s.source = scope
	s.Offline = scope.ID != "" && !scope.Available()
	if changed {
		s.QueryErr = ""
		s.Submitted, s.SimilarPhoto, s.Phase = "", nil, SearchIdle
		a.applyBrowseFilters()
	} else if s.SimilarPhoto != nil {
		a.searchSimilarWithFilters()
	} else if s.Submitted != "" {
		a.searchWithFilters(false)
	}
	a.refreshSearchIndex(options)
	a.refreshSearchCacheInfo()
}

func (a *Browser) markSearchOffline() {
	s := &a.Search
	s.Offline = true
	s.stopQuery()
	s.photoIndexState.stop()
	if s.Submitted != "" || s.SimilarPhoto != nil {
		s.Phase = SearchError
		a.setSearchResults(nil, false)
	}
}

func (a *Browser) StartSearchIndex() {
	a.Search.Paused = false
	a.refreshSearchIndex(search.IndexOptions{Enable: true, Manual: true})
}

func (a *Browser) PauseSearchIndex() {
	a.Search.Paused = true
	a.Search.photoIndexState.stop()
}

func (a *Browser) RetrySearchIndex() {
	a.Search.Paused = false
	a.refreshSearchIndex(search.IndexOptions{Retry: true, Manual: true})
}
