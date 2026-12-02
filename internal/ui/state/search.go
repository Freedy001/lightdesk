package state

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"lightdesk/internal/search"
	"lightdesk/internal/server"
	"lightdesk/internal/server/platform"
	"lightdesk/internal/ui/usersettings"
)

const (
	SearchTabLocal = iota
	SearchTabRemote
	SearchTabEnv
)

type SearchPhase int

const (
	SearchIdle SearchPhase = iota
	SearchRecalling
	SearchReranking
	SearchComplete
	SearchIncomplete
	SearchEmpty
	SearchError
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

const RuntimeDownloadKey = "runtime"

// DownloadState tracks live progress for a model slot or the runtime archive.
type DownloadState struct {
	Active     bool
	BytesDone  int64
	BytesTotal int64
	SpeedBPS   float64
	Stage      string
	Err        string
}

func (d DownloadState) Fraction() float64 {
	if d.BytesTotal <= 0 {
		return 0
	}
	f := float64(d.BytesDone) / float64(d.BytesTotal)
	return min(1, max(0, f))
}

type PhotoSearch struct {
	Draft, Submitted  string
	Field             ui.Handle
	DetailsOpen       bool
	DialogTab         int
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

	Index               search.IndexStatus
	Indexing, Paused    bool
	IgnoreMemoryWarning bool
	IndexErr            string
	IndexCompletedSeq   uint64
	Offline             bool
	Phase               SearchPhase
	Done, Total         int
	QueryErr            string
	Pressure            platform.MemoryPressure

	service                  *search.Service
	model                    search.Backend
	configFile               string
	defaultModelsDir         string
	source                   server.PhotoSource
	scanning                 bool
	indexEpoch, searchEpoch  uint64
	cacheEpoch               uint64
	indexCancel, queryCancel context.CancelFunc
	downloadCancels          map[string]context.CancelFunc
	pendingRemovals          []search.LocalModelSpec
	remoteDirty              bool
	pendingMode              search.BackendMode
	postApplyWarn            string
	candidates, deferred     []server.Photo
}

func newPhotoSearch(lib *server.Library) PhotoSearch {
	cfg := search.DefaultConfig()
	return PhotoSearch{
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

func (s *PhotoSearch) DownloadingAny() bool {
	return len(s.ActiveDownloadKeys()) > 0
}

func (s *PhotoSearch) ActiveDownloadKeys() []string {
	var keys []string
	for _, id := range []string{search.SlotEmbed, search.SlotRerank, RuntimeDownloadKey} {
		if s.Downloads[id].Active {
			keys = append(keys, id)
		}
	}
	return keys
}

func (s *PhotoSearch) DownloadItemLabel(key string) string {
	switch key {
	case search.SlotEmbed:
		return "召回模型"
	case search.SlotRerank:
		return "精排模型"
	default:
		return "推理运行时"
	}
}

func (s *PhotoSearch) DownloadRingFraction() float64 {
	var done, total int64
	for _, key := range s.ActiveDownloadKeys() {
		dl := s.Downloads[key]
		if dl.BytesTotal > 0 {
			done += min(dl.BytesDone, dl.BytesTotal)
			total += dl.BytesTotal
		}
	}
	if total <= 0 {
		return 0
	}
	return min(1, max(0, float64(done)/float64(total)))
}

func (s *PhotoSearch) DownloadRingIndeterminate() bool {
	keys := s.ActiveDownloadKeys()
	if len(keys) == 0 {
		return false
	}
	for _, key := range keys {
		dl := s.Downloads[key]
		if dl.BytesTotal > 0 && dl.Stage != "verifying" && dl.Stage != "extracting" {
			return false
		}
	}
	return true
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
	if s.Pressure == platform.MemoryCritical {
		return true
	}
	return s.Pressure == platform.MemoryWarning && !s.IgnoreMemoryWarning
}

func (s *PhotoSearch) CanForceResumeIndex() bool {
	return !s.Offline && s.Pressure == platform.MemoryWarning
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
		case s.Pressure != platform.MemoryNormal:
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
	if a.SystemPhotos.Active {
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
		if s.Pressure == platform.MemoryWarning && s.IgnoreMemoryWarning {
			return "系统内存紧张，正按手动指令继续建库（已自动卸载闲置精排进程）。"
		}
		return ""
	case ModelIndexPausedMemory:
		if s.Pressure == platform.MemoryCritical {
			return "系统内存严重不足，建库与搜索已自动暂停，内存恢复后将自动继续。"
		}
		if s.Index.Ready > 0 {
			return fmt.Sprintf("系统内存紧张，已自动暂停（已索引的 %d 张仍可搜索）；恢复后将自动继续，也可点「强制继续」。", s.Index.Ready)
		}
		return "系统内存紧张，已自动暂停建库；恢复后将自动继续，也可点「强制继续」。"
	case ModelIndexPausedUser:
		if s.Pressure == platform.MemoryCritical {
			return "当前系统内存严重不足，待内存恢复后可继续建库。"
		}
		if s.Pressure == platform.MemoryWarning {
			return "当前系统内存紧张，可等待恢复，或点「强制继续」立即建库。"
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
	return a.ScanActive() || (!a.SystemPhotos.Active && a.Search.ModelIndexActive()) || a.Search.DownloadingAny()
}

func (a *Browser) IndexIndicatorVisible() bool {
	phase := a.ModelIndexPhase()
	return a.ScanActive() || a.Search.DownloadingAny() || (phase != ModelIndexNone && phase != ModelIndexComplete)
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

func (s *PhotoSearch) ModelsDir() string { return s.defaultModelsDir }

func (s *PhotoSearch) RuntimeDir(lib *server.Library) string {
	if lib == nil {
		return ""
	}
	return search.DefaultRuntimeDir(lib.CacheDir())
}

func (s *PhotoSearch) DownloadSummary() string {
	for _, id := range s.ActiveDownloadKeys() {
		dl := s.Downloads[id]
		label := s.DownloadItemLabel(id)
		switch dl.Stage {
		case "verifying":
			return fmt.Sprintf("正在校验 %s…", label)
		case "extracting":
			return fmt.Sprintf("正在解压 %s…", label)
		default:
			progress := "正在下载 " + label
			if dl.BytesTotal > 0 {
				progress += fmt.Sprintf(" · %d%%", int(dl.Fraction()*100))
			}
			if dl.SpeedBPS > 0 {
				progress += fmt.Sprintf(" · %.1f MB/s", dl.SpeedBPS/(1<<20))
			}
			return progress
		}
	}
	return ""
}

func localEmbedChanged(active, next search.Config) bool {
	return active.Mode != search.ModeLocal ||
		next.Embed.Filename != active.Embed.Filename ||
		next.Embed.Projector != active.Embed.Projector ||
		next.Accel != active.Accel
}

func localRerankChanged(active, next search.Config) bool {
	return next.RerankEnabled != active.RerankEnabled ||
		next.RerankEnabled && (next.Rerank.Filename != active.Rerank.Filename ||
			next.Rerank.Projector != active.Rerank.Projector)
}

func (s *PhotoSearch) RemoteDirty() bool { return s.remoteDirty }

func (s *PhotoSearch) MirrorLabel() string {
	switch s.DraftConfig.Mirror {
	case search.MirrorHuggingFace:
		return "Hugging Face"
	case search.MirrorHFMirror:
		return "HF-Mirror"
	case search.MirrorCustom:
		return "自定义镜像"
	default:
		return "ModelScope"
	}
}

func (s *PhotoSearch) setMirror(mode search.MirrorMode) {
	switch mode {
	case search.MirrorHuggingFace, search.MirrorHFMirror, search.MirrorCustom:
	default:
		mode = search.MirrorModelScope
	}
	s.DraftConfig.Mirror = mode
	s.HFTokenErr = ""
}

func AccelOptions() []string {
	return []string{"自动", "优先 GPU", "仅 CPU"}
}

func (s *PhotoSearch) AccelLabel() string {
	switch s.DraftConfig.Accel {
	case search.AccelGPU:
		return "优先 GPU"
	case search.AccelCPU:
		return "仅 CPU"
	default:
		return "自动"
	}
}

func (s *PhotoSearch) SetAccelByLabel(label string) {
	switch label {
	case "优先 GPU":
		s.DraftConfig.Accel = search.AccelGPU
	case "仅 CPU":
		s.DraftConfig.Accel = search.AccelCPU
	default:
		s.DraftConfig.Accel = search.AccelAuto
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
			s.DialogTab = SearchTabRemote
		} else {
			s.DialogTab = SearchTabLocal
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

func (a *Browser) OpenSearchSettings() {
	s := &a.Search
	s.DetailsOpen = true
	a.RefreshSearchAssetStatus()
	a.refreshSearchCacheInfo()
}

func (a *Browser) RefreshSearchAssetStatus() {
	s := &a.Search
	s.EmbedStatus = search.InspectLocalSlot(s.ModelsDir(), search.SlotEmbed, s.DraftConfig.Embed)
	s.RerankStatus = search.InspectLocalSlot(s.ModelsDir(), search.SlotRerank, s.DraftConfig.Rerank)
	_, s.RuntimeReady = search.ResolveRuntimeBinary(s.RuntimeDir(a.Lib), s.DraftConfig.Accel)
}

func (a *Browser) refreshSearchCacheInfo() {
	s := &a.Search
	if a.Update == nil || s.service == nil || a.Ctx.Err() != nil {
		return
	}
	s.cacheEpoch++
	epoch := s.cacheEpoch
	sourceID := s.source.ID
	activeVersion := ""
	if s.model != nil {
		activeVersion = s.model.IndexVersion()
	}
	a.Jobs.Go(func() {
		stats, _ := s.service.OldCacheStats(a.Ctx, sourceID, activeVersion)
		a.Update(func() {
			if s.cacheEpoch == epoch {
				s.OldCache = stats
			}
		})
	})
}

func (a *Browser) TestRemoteConnection() {
	s := &a.Search
	if s.RemoteTesting || a.Update == nil || a.Ctx.Err() != nil {
		return
	}
	cfg := s.DraftConfig.Remote
	s.RemoteTesting = true
	s.RemoteTestOK = false
	s.RemoteTestMsg = "正在检测接口连通性与向量维度…"
	a.Jobs.Go(func() {
		res, err := search.TestRemote(a.Ctx, cfg)
		a.Update(func() {
			s.RemoteTesting = false
			if err != nil {
				s.RemoteTestOK = false
				s.RemoteTestMsg = err.Error()
				return
			}
			s.RemoteTestOK = true
			s.RemoteDims = res.Dimensions
			s.DraftConfig.Remote.Dimensions = res.Dimensions
			s.RemoteTestMsg = fmt.Sprintf("已连通 · 自动识别 %d 维向量（%d ms）", res.Dimensions, max(1, res.Latency.Milliseconds()))
			a.ApplyRemoteSettings()
			a.refreshSearchCacheInfo()
		})
	})
}

func localSlot(cfg *search.Config, slot string) *search.LocalModelSpec {
	switch slot {
	case search.SlotEmbed:
		return &cfg.Embed
	case search.SlotRerank:
		return &cfg.Rerank
	default:
		return nil
	}
}

func modelReferences(configs ...search.Config) []string {
	var names []string
	for _, cfg := range configs {
		names = append(names, cfg.Embed.Filename, cfg.Embed.Projector, cfg.Rerank.Filename, cfg.Rerank.Projector)
	}
	return names
}

func (a *Browser) UploadModelFiles(slot string, paths []string) {
	s := &a.Search
	if len(paths) == 0 || localSlot(&s.DraftConfig, slot) == nil || s.LoadingModel ||
		s.Uploads[slot] || s.Downloads[slot].Active || a.Ctx.Err() != nil {
		return
	}
	s.Uploads[slot], s.ModelErr = true, ""
	paths = slices.Clone(paths)
	modelsDir := s.ModelsDir()
	a.runSearchJob(func(update func(func())) {
		spec, err := search.ImportLocalModel(a.Ctx, modelsDir, slot, paths)
		update(func() {
			delete(s.Uploads, slot)
			a.finishModelTransfer(slot, spec, err)
		})
	})
}

func (a *Browser) PickModelFile(slot string) {
	s := &a.Search
	if a.Update == nil || a.Picking || s.LoadingModel || s.Uploads[slot] ||
		s.Downloads[slot].Active || localSlot(&s.DraftConfig, slot) == nil || a.Ctx.Err() != nil {
		return
	}
	a.Picking = true
	options := mygo.OpenDialogOptions{
		Parent: a.Window, Title: "选择照片检索模型文件", Multiple: true,
		Filters: []mygo.FileFilter{{Name: "模型文件", Extensions: []string{"gguf", "bin"}}},
	}
	a.Jobs.Go(func() {
		paths, err := mygo.Dialog.Open(options)
		a.Update(func() {
			a.Picking = false
			if err != nil {
				s.ModelErr = err.Error()
			} else {
				a.UploadModelFiles(slot, paths)
			}
		})
	})
}

func (a *Browser) RemoveModelSlot(slot string) {
	s := &a.Search
	draft := localSlot(&s.DraftConfig, slot)
	if draft == nil || s.LoadingModel || s.Uploads[slot] || s.Downloads[slot].Active {
		return
	}
	removed := *draft
	*draft = search.LocalModelSpec{}
	if slot == search.SlotRerank {
		s.DraftConfig.RerankEnabled = false
	}
	s.ModelErr, s.postApplyWarn = "", ""
	keep := modelReferences(s.Config, s.DraftConfig)
	if err := search.RemoveLocalModel(s.ModelsDir(), removed, keep...); err != nil {
		s.ModelErr = err.Error()
	}
	if removed.Filename != "" && (slices.Contains(keep, removed.Filename) || removed.Projector != "" && slices.Contains(keep, removed.Projector)) {
		s.pendingRemovals = append(s.pendingRemovals, removed)
	}
	a.ApplyLocalSettings()
	a.refreshSearchCacheInfo()
}

func (a *Browser) SetDownloadTarget(slot string) {
	if localSlot(&a.Search.DraftConfig, slot) != nil {
		a.Search.DownloadTarget = slot
	}
}

func (a *Browser) OpenDownloadFor(slot string) {
	if localSlot(&a.Search.DraftConfig, slot) == nil {
		return
	}
	a.SetDownloadTarget(slot)
	a.Search.DetailsOpen = true
	a.Search.DialogTab = SearchTabLocal
	a.Search.DownloadPanelOpen = true
}

func (a *Browser) FillSampleModelRepo() {
	if a.Search.DownloadTarget == search.SlotRerank {
		a.Search.DownloadInput = "gorse-io/Qwen3-VL-Reranker-2B-GGUF"
	} else {
		a.Search.DownloadInput = "gorse-io/Qwen3-VL-Embedding-2B-GGUF"
	}
}

func (a *Browser) SetMirror(m search.MirrorMode) {
	a.Search.setMirror(m)
	a.PersistSearchPreferences()
}

func (a *Browser) SetLocalRerankEnabled(enabled bool) {
	s := &a.Search
	s.DraftConfig.RerankEnabled = enabled
	s.ModelErr, s.postApplyWarn = "", ""
	a.ApplyLocalSettings()
}

func (a *Browser) SetLocalAccel(label string) {
	s := &a.Search
	s.SetAccelByLabel(label)
	s.ModelErr, s.postApplyWarn = "", ""
	a.ApplyLocalSettings()
}

func (a *Browser) MarkRemoteDirty() {
	a.Search.remoteDirty = true
	a.Search.ModelErr = ""
}

// PersistSearchPreferences immediately saves download preferences without restarting the active model.
func (a *Browser) PersistSearchPreferences() {
	s := &a.Search
	cfg := s.Config
	cfg.Mirror = s.DraftConfig.Mirror
	cfg.CustomMirror = s.DraftConfig.CustomMirror
	cfg.HFToken = s.DraftConfig.HFToken
	cfg.Normalize()
	if cfg == s.Config {
		return
	}
	s.Config = cfg
	if err := a.persistSearchConfig(cfg); err != nil {
		s.ModelErr = "无法保存搜索设置：" + err.Error()
	}
}

// DismissSearchSettings flushes any in-progress text field edits when the settings sheet closes.
func (a *Browser) DismissSearchSettings() {
	a.PersistSearchPreferences()
	if a.Search.remoteDirty {
		a.ApplyRemoteSettings()
	}
}

func (a *Browser) StartCustomDownload() {
	s := &a.Search
	slot := s.DownloadTarget
	if localSlot(&s.DraftConfig, slot) == nil || s.LoadingModel || s.Uploads[slot] ||
		s.Downloads[slot].Active || a.Ctx.Err() != nil {
		return
	}
	s.HFTokenErr, s.ModelErr = "", ""
	input := strings.TrimSpace(s.DownloadInput)
	if input == "" {
		s.ModelErr = "请输入模型仓库、文件路径或下载直链"
		return
	}
	cfg, modelsDir := s.DraftConfig, s.ModelsDir()
	token := ""
	if cfg.Mirror == search.MirrorHuggingFace {
		token = strings.TrimSpace(cfg.HFToken)
		if token == "" {
			s.HFTokenErr = search.HFTokenRequiredMessage
			return
		}
	}

	ctx, cancel := context.WithCancel(a.Ctx)
	s.downloadCancels[slot] = cancel
	s.Downloads[slot] = DownloadState{Active: true, Stage: "downloading"}
	a.runSearchJob(func(update func(func())) {
		defer cancel()
		spec, err := search.DownloadCustomModel(ctx, nil, modelsDir, slot, input, cfg.Mirror, cfg.CustomMirror, token, s.reportDownload(update, slot))
		update(func() {
			s.finishDownload(slot, err)
			if errors.Is(err, search.ErrHFAccess) && s.DraftConfig.Mirror == cfg.Mirror && strings.TrimSpace(s.DraftConfig.HFToken) == token {
				s.HFTokenErr = err.Error()
			}
			a.finishModelTransfer(slot, spec, err)
		})
	})
}

func (a *Browser) CancelSlotDownload(slot string) {
	if cancel := a.Search.downloadCancels[slot]; cancel != nil {
		cancel()
	}
}

func (s *PhotoSearch) reportDownload(update func(func()), key string) func(search.DownloadProgress) {
	return func(p search.DownloadProgress) {
		update(func() {
			s.Downloads[key] = DownloadState{
				Active: true, BytesDone: p.BytesDone, BytesTotal: p.BytesTotal,
				SpeedBPS: p.SpeedBPS, Stage: p.Stage,
			}
		})
	}
}

func (s *PhotoSearch) finishDownload(key string, err error) {
	delete(s.downloadCancels, key)
	progress := s.Downloads[key]
	progress.Active = false
	if errors.Is(err, context.Canceled) {
		progress.Stage = "paused"
	} else if err != nil {
		progress.Err = err.Error()
	}
	s.Downloads[key] = progress
}

func (a *Browser) finishModelTransfer(slot string, spec search.LocalModelSpec, err error) {
	s := &a.Search
	if err == nil {
		*localSlot(&s.DraftConfig, slot) = spec
		s.postApplyWarn = ""
		status := search.InspectLocalSlot(s.ModelsDir(), slot, spec)
		switch {
		case status.IncompatibleReranker():
			s.postApplyWarn = "该精排模型 GGUF 缺少 llama.cpp 精排模板（tokenizer.chat_template.rerank），无法用于多模态精排；请换用兼容仓库（如 gorse-io/Qwen3-VL-Reranker-2B-GGUF）"
		case status.MissingProjector():
			s.postApplyWarn = fmt.Sprintf("%s未配对 mmproj 视觉投影文件，图片检索或精排会失败；请从包含 mmproj 的仓库重新下载，或将主权重与 mmproj .gguf 一并导入", s.DownloadItemLabel(slot))
		}
		a.ApplyLocalSettings()
		if s.ModelErr == "" && s.postApplyWarn != "" {
			s.ModelErr = s.postApplyWarn
		}
	} else if !errors.Is(err, context.Canceled) {
		s.ModelErr = err.Error()
		a.RefreshSearchAssetStatus()
	}
	a.refreshSearchCacheInfo()
}

func (a *Browser) runSearchJob(job func(update func(func()))) {
	if a.Update == nil {
		job(func(fn func()) { fn() })
		return
	}
	a.Jobs.Go(func() { job(a.Update) })
}

// ApplyLocalSettings immediately activates and persists local model changes.
func (a *Browser) ApplyLocalSettings() {
	s := &a.Search
	if a.Ctx.Err() != nil {
		return
	}
	a.RefreshSearchAssetStatus()
	if s.LoadingModel {
		s.pendingMode = search.ModeLocal
		return
	}
	cfg := s.DraftConfig
	switch {
	case s.EmbedStatus.Ready:
		cfg.Mode = search.ModeLocal
		if cfg.RerankEnabled && !s.RerankStatus.Ready {
			// Keep the switch enabled in DraftConfig so the rerank drop plate stays unlocked
			// until a reranker file is imported or downloaded.
			cfg.RerankEnabled = false
		}
	case s.Config.Mode == search.ModeLocal:
		cfg.Mode = search.ModeUnconfigured
		cfg.RerankEnabled = false
	default:
		cfg.Mode = s.Config.Mode
		if cfg.RerankEnabled && !s.RerankStatus.Ready {
			cfg.RerankEnabled = false
		}
	}
	cfg.Normalize()
	s.ModelErr = ""
	switch cfg.Mode {
	case search.ModeLocal:
		if rt, ok := s.model.(*search.Runtime); ok && !localEmbedChanged(s.Config, cfg) {
			if localRerankChanged(s.Config, cfg) {
				a.reconfigureSearchRerank(rt, cfg)
			} else {
				a.commitSearchConfig(cfg)
			}
			return
		}
		a.activateSearchConfig(cfg, true, true)
	case search.ModeUnconfigured:
		if s.HasModel() {
			a.activateSearchConfig(cfg, true, false)
		} else {
			a.commitSearchConfig(cfg)
		}
	default:
		a.commitSearchConfig(cfg)
	}
}

// ApplyRemoteSettings immediately activates and persists external service changes.
func (a *Browser) ApplyRemoteSettings() {
	s := &a.Search
	s.remoteDirty = false
	if a.Ctx.Err() != nil {
		return
	}
	if s.LoadingModel {
		s.pendingMode = search.ModeRemote
		return
	}
	cfg := s.DraftConfig
	cfg.Mode = search.ModeRemote
	cfg.Normalize()
	s.ModelErr, s.postApplyWarn = "", ""
	if s.HasModel() && s.Config.Mode == search.ModeRemote && s.Config.Remote == cfg.Remote {
		a.commitSearchConfig(cfg)
		return
	}
	a.activateSearchConfig(cfg, true, true)
}

func (a *Browser) flushPendingSearchApply() {
	s := &a.Search
	if s.LoadingModel || s.pendingMode == "" {
		return
	}
	next := s.pendingMode
	s.pendingMode = ""
	if next == search.ModeRemote {
		a.ApplyRemoteSettings()
	} else {
		a.ApplyLocalSettings()
	}
}

func (a *Browser) reconfigureSearchRerank(rt *search.Runtime, cfg search.Config) {
	s := &a.Search
	s.LoadingModel, s.ModelErr = true, ""
	runtimeDir, modelsDir := s.RuntimeDir(a.Lib), s.ModelsDir()
	a.runSearchJob(func(update func(func())) {
		err := rt.ReconfigureRerank(a.Ctx, runtimeDir, modelsDir, cfg.RerankEnabled, cfg.Rerank)
		update(func() {
			s.LoadingModel = false
			if err != nil {
				s.ModelErr = err.Error()
				s.postApplyWarn = ""
				a.flushPendingSearchApply()
				return
			}
			a.commitSearchConfig(cfg)
			a.flushPendingSearchApply()
		})
	})
}

func (a *Browser) activateSearchConfig(cfg search.Config, persist, enableIndex bool) {
	if a.Ctx.Err() != nil {
		return
	}
	s := &a.Search
	s.LoadingModel, s.ModelErr = true, ""
	old := s.model
	activeVersion := ""
	if old != nil {
		activeVersion = old.IndexVersion()
	}
	runtimeDir, modelsDir := s.RuntimeDir(a.Lib), s.ModelsDir()

	var archive *search.RuntimeArchive
	ctx := a.Ctx
	var cancel context.CancelFunc
	if cfg.Mode == search.ModeLocal {
		embedOK := search.InspectLocalModel(modelsDir, cfg.Embed).Ready
		rerankOK := !cfg.RerankEnabled || search.InspectLocalModel(modelsDir, cfg.Rerank).Ready
		if !embedOK || !rerankOK {
			s.LoadingModel = false
			s.ModelErr = "请先导入或下载缺少的模型文件"
			s.postApplyWarn = ""
			a.flushPendingSearchApply()
			return
		}
		if _, ok := search.ResolveRuntimeBinary(runtimeDir, cfg.Accel); !ok {
			target := search.RuntimeTarget(cfg.Accel)
			archive = search.FindRuntimeArchive(target)
			if archive == nil || runtimeDir == "" {
				s.LoadingModel = false
				s.ModelErr = fmt.Sprintf("当前平台（%s）暂无可用的 llama-server 运行时", target)
				s.postApplyWarn = ""
				a.flushPendingSearchApply()
				return
			}
			ctx, cancel = context.WithCancel(a.Ctx)
			s.downloadCancels[RuntimeDownloadKey] = cancel
			s.Downloads[RuntimeDownloadKey] = DownloadState{Active: true, BytesTotal: archive.SizeBytes, Stage: "downloading"}
		}
	}

	a.runSearchJob(func(update func(func())) {
		if cancel != nil {
			defer cancel()
			_, err := search.DownloadAndExtractRuntime(ctx, nil, runtimeDir, *archive, cfg.Mirror, cfg.CustomMirror, s.reportDownload(update, RuntimeDownloadKey))
			update(func() { s.finishDownload(RuntimeDownloadKey, err) })
			if err != nil {
				update(func() {
					s.LoadingModel = false
					if !errors.Is(err, context.Canceled) {
						s.ModelErr = "下载推理运行时失败：" + err.Error()
					}
					s.postApplyWarn = ""
					a.RefreshSearchAssetStatus()
					a.flushPendingSearchApply()
				})
				return
			}
		}
		var model search.Backend
		var err error
		switch cfg.Mode {
		case search.ModeRemote:
			model, err = search.NewRemoteBackend(cfg.Remote)
		case search.ModeLocal:
			model, err = search.LoadLocalRuntime(ctx, runtimeDir, modelsDir, cfg)
		}
		update(func() {
			s.LoadingModel = false
			if a.Ctx.Err() != nil {
				closeBackend(model)
				return
			}
			if err != nil {
				s.ModelErr = err.Error()
				s.postApplyWarn = ""
				s.DetailsOpen = s.DetailsOpen || persist
				a.flushPendingSearchApply()
				return
			}
			a.stopSearchIndex()
			s.stopQuery()
			s.model = model
			if model == nil || model.IndexVersion() != activeVersion {
				s.Index, s.IndexErr, s.Paused, s.IgnoreMemoryWarning = search.IndexStatus{}, "", false, false
			}
			if s.Submitted != "" {
				a.ClearContentSearch()
			}
			closeBackend(old)
			if persist {
				a.commitSearchConfig(cfg)
			} else {
				s.Config, s.DraftConfig = cfg, cfg
			}
			a.RefreshSearchAssetStatus()
			a.applySearchPressure(s.Pressure)
			a.refreshSearchIndex(search.IndexOptions{Enable: enableIndex})
			a.refreshSearchCacheInfo()
			a.flushPendingSearchApply()
		})
	})
}

func (a *Browser) commitSearchConfig(cfg search.Config) {
	s := &a.Search
	s.Config = cfg
	s.DraftConfig.Mode = cfg.Mode
	if err := a.persistSearchConfig(cfg); err != nil {
		s.ModelErr = "无法保存搜索设置：" + err.Error()
		s.DetailsOpen = true
		return
	}
	keep := modelReferences(s.Config, s.DraftConfig)
	var failedRemovals []search.LocalModelSpec
	for _, removed := range s.pendingRemovals {
		if err := search.RemoveLocalModel(s.ModelsDir(), removed, keep...); err != nil {
			s.ModelErr = err.Error()
			failedRemovals = append(failedRemovals, removed)
		}
	}
	s.pendingRemovals = failedRemovals
	if s.ModelErr == "" && s.postApplyWarn != "" {
		s.ModelErr = s.postApplyWarn
	}
	s.postApplyWarn = ""
	a.RefreshSearchAssetStatus()
}

func (a *Browser) persistSearchConfig(cfg search.Config) error {
	if a.Search.configFile == "" {
		return nil
	}
	data, err := search.MarshalConfig(cfg)
	if err != nil {
		return err
	}
	return usersettings.WriteFile(a.Search.configFile, data)
}

func (a *Browser) ClearOldVectorCache() {
	s := &a.Search
	if a.Update == nil || s.service == nil || a.Ctx.Err() != nil {
		return
	}
	sourceID := s.source.ID
	activeVersion := ""
	if s.model != nil {
		activeVersion = s.model.IndexVersion()
	}
	a.Jobs.Go(func() {
		err := s.service.PruneOldVersions(a.Ctx, sourceID, activeVersion)
		a.Update(func() {
			if err != nil {
				s.ModelErr = "清理旧索引缓存失败：" + err.Error()
				return
			}
			a.refreshSearchCacheInfo()
		})
	})
}

func (a *Browser) watchSearchSource() {
	ticker := time.NewTicker(3 * time.Second)
	defer ticker.Stop()
	var reported server.PhotoSource
	for {
		select {
		case <-a.Ctx.Done():
			return
		case <-ticker.C:
			scope := a.Lib.PhotoSource()
			if scope.ID == "" || scope.Available() {
				reported = server.PhotoSource{}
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
	if level == platform.MemoryNormal || level == platform.MemoryCritical {
		s.IgnoreMemoryWarning = false
	}
	if s.IndexBlockedByMemory() {
		a.stopSearchIndex()
	}
	if level == platform.MemoryCritical && s.queryCancel != nil {
		a.CancelContentSearch()
		s.QueryErr = "系统内存不足，搜索已暂停"
	}
	if runtime, ok := s.model.(*search.Runtime); ok {
		trim := runtime.SetPressure(level)
		if level != platform.MemoryNormal {
			a.Jobs.Go(func() { trim(a.Ctx) })
		}
	}
	if old != platform.MemoryNormal && level == platform.MemoryNormal && !s.Indexing {
		a.refreshSearchIndex(search.IndexOptions{})
	}
}

func (a *Browser) suspendSearchForScan() {
	s := &a.Search
	s.scanning = true
	s.stopQuery()
	a.stopSearchIndex()
}

func (a *Browser) finishSearchScan() {
	s := &a.Search
	s.scanning = false
	scope := a.Lib.PhotoSource()
	changed := scope.ID != s.source.ID || scope.Root != s.source.Root
	s.source = scope
	s.Offline = scope.ID != "" && !scope.Available()
	if changed {
		s.Index = search.IndexStatus{}
		s.IndexErr, s.QueryErr = "", ""
		s.Paused, s.IgnoreMemoryWarning = false, false
		s.Submitted, s.Phase = "", SearchIdle
		a.applyBrowseFilters()
	} else if s.Submitted != "" {
		a.searchWithFilters(false)
	}
	a.refreshSearchIndex(search.IndexOptions{})
	a.refreshSearchCacheInfo()
}

func (a *Browser) markSearchOffline() {
	s := &a.Search
	s.Offline = true
	s.stopQuery()
	a.stopSearchIndex()
	if s.Submitted != "" {
		s.Phase = SearchError
		a.setSearchResults(nil, false)
	}
}

func (a *Browser) StartSearchIndex() {
	s := &a.Search
	s.Paused = false
	if s.Pressure == platform.MemoryWarning {
		s.IgnoreMemoryWarning = true
	}
	a.refreshSearchIndex(search.IndexOptions{Enable: true})
}

func (a *Browser) PauseSearchIndex() {
	a.Search.Paused = true
	a.Search.IgnoreMemoryWarning = false
	a.stopSearchIndex()
}

func (a *Browser) RetrySearchIndex() {
	s := &a.Search
	s.Paused = false
	if s.Pressure == platform.MemoryWarning {
		s.IgnoreMemoryWarning = true
	}
	a.refreshSearchIndex(search.IndexOptions{Retry: true})
}

func (a *Browser) stopSearchIndex() {
	s := &a.Search
	s.indexEpoch++
	if s.indexCancel != nil {
		s.indexCancel()
		s.indexCancel = nil
	}
	s.Indexing = false
}

func (a *Browser) refreshSearchIndex(options search.IndexOptions) {
	s := &a.Search
	if a.Update == nil || !s.HasModel() || s.LoadingModel || s.source.ID == "" || s.Offline || s.scanning || a.Ctx.Err() != nil {
		return
	}
	a.stopSearchIndex()
	options.Inspect = s.Paused || s.IndexBlockedByMemory()
	if options.Inspect && !options.Enable {
		options.Retry = false
	}
	id, model := s.indexEpoch, s.model
	ctx, cancel := context.WithCancel(a.Ctx)
	s.indexCancel, s.Indexing, s.IndexErr = cancel, !options.Inspect && (s.Index.Enabled || options.Enable), ""
	hadPending := false
	a.Jobs.Go(func() {
		defer cancel()
		err := s.service.SyncIndex(ctx, model, options, func(status search.IndexStatus) {
			doneNow := false
			if status.Enabled && status.Total > 0 {
				if status.Ready+status.Failed < status.Total {
					hadPending = true
				} else if hadPending && status.Failed == 0 {
					doneNow = true
					hadPending = false
				}
			}
			a.Update(func() {
				if s.indexEpoch == id {
					s.Index = status
					s.Indexing = !options.Inspect && status.Enabled && (status.Total == 0 || status.Ready+status.Failed < status.Total)
					if status.Enabled && status.Total > 0 && status.Ready+status.Failed >= status.Total {
						s.IgnoreMemoryWarning = false
					}
					if doneNow {
						s.IndexCompletedSeq++
					}
				}
			})
		})
		a.Update(func() {
			if s.indexEpoch != id {
				return
			}
			s.indexCancel, s.Indexing = nil, false
			if err == nil && s.Index.Total > 0 && s.Index.Ready+s.Index.Failed >= s.Index.Total {
				s.IgnoreMemoryWarning = false
			}
			if errors.Is(err, server.ErrPhotoSourceUnavailable) {
				a.markSearchOffline()
			} else if err != nil && !errors.Is(err, context.Canceled) {
				s.IndexErr = err.Error()
			}
			a.refreshSearchCacheInfo()
		})
	})
}

func (a *Browser) ClearContentSearch() {
	a.Search.stopQuery()
	a.Search.candidates = nil
	a.Search.Draft = ""
	a.Search.Submitted, a.Search.Phase, a.Search.QueryErr = "", SearchIdle, ""
	a.ClearSelection()
	a.applyBrowseFilters()
}

func (a *Browser) SearchDraftChanged() {
	if strings.TrimSpace(a.Search.Draft) == "" {
		a.Search.stopQuery()
		a.Search.candidates = nil
		a.Search.Submitted, a.Search.Phase, a.Search.QueryErr = "", SearchIdle, ""
		a.ClearSelection()
		a.applyBrowseFilters()
	} else if a.Search.Submitted == "" {
		a.Search.QueryErr = ""
	}
}

func (a *Browser) SubmitContentSearch() {
	if a.SystemPhotos.Active {
		return
	}
	s := &a.Search
	if !s.HasModel() {
		a.OpenSearchSettings()
		return
	}
	if !s.CanSearch() {
		s.QueryErr = a.cantSearchReason()
		return
	}
	query, err := search.ValidateQuery(s.Draft)
	if err != nil {
		s.QueryErr = err.Error()
		return
	}
	s.Submitted = query
	a.searchWithFilters(false)
}

func (a *Browser) cantSearchReason() string {
	s := &a.Search
	switch {
	case s.LoadingModel:
		return "模型正在加载中，请稍候"
	case s.scanning:
		return "正在扫描照片，请稍候"
	case s.Offline:
		return "照片来源已断开，无法搜索"
	case s.Pressure == platform.MemoryCritical:
		return "系统内存不足，搜索已暂停"
	case s.Index.Ready <= 0:
		switch a.ModelIndexPhase() {
		case ModelIndexPausedMemory:
			return "系统内存紧张，建库已自动暂停，暂无可搜索引"
		case ModelIndexRunning:
			return "正在建立首批照片索引，请稍候"
		case ModelIndexPausedUser:
			return "内容索引已暂停，请先继续建库"
		case ModelIndexUnindexed:
			return "当前目录尚未建立内容索引"
		case ModelIndexError:
			return "内容索引中断，请先重试建库"
		case ModelIndexCompleteWithFailed:
			return "照片均索引失败，请先重试建库"
		default:
			return "当前暂无可搜索的照片索引"
		}
	default:
		return ""
	}
}

func (a *Browser) CancelContentSearch() {
	s := &a.Search
	s.stopQuery()
	if len(s.candidates) > 0 {
		s.Phase = SearchIncomplete
		return
	}
	s.Submitted, s.Phase = "", SearchIdle
	a.applyBrowseFilters()
}

func (s *PhotoSearch) stopQuery() {
	s.searchEpoch++
	if s.queryCancel != nil {
		s.queryCancel()
		s.queryCancel = nil
	}
	s.deferred = nil
}

func (a *Browser) searchWithFilters(retry bool) {
	s := &a.Search
	s.stopQuery()
	if s.Offline {
		s.Phase = SearchError
		return
	}
	if a.Update == nil || s.scanning || s.LoadingModel || !s.HasModel() || s.Pressure == platform.MemoryCritical || a.Ctx.Err() != nil {
		return
	}
	s.QueryErr, s.Done, s.Total = "", 0, 0
	req := search.Request{Source: s.source, Query: s.Submitted}
	if retry {
		req.Candidates = s.candidates
		s.Phase, s.Total = SearchReranking, len(req.Candidates)
	} else {
		for _, photo := range a.Photos {
			if a.matches(photo) {
				req.Eligible = append(req.Eligible, photo)
			}
		}
		s.candidates = nil
		s.Phase = SearchRecalling
		a.setSearchResults(nil, false)
	}
	id, model := s.searchEpoch, s.model
	ctx, cancel := context.WithCancel(a.Ctx)
	s.queryCancel = cancel
	a.Jobs.Go(func() {
		defer cancel()
		err := s.service.Search(ctx, model, req, func(change search.Update) {
			a.Update(func() {
				if s.searchEpoch == id {
					a.applySearchUpdate(change, retry)
				}
			})
		})
		a.Update(func() {
			if s.searchEpoch != id {
				return
			}
			s.queryCancel = nil
			switch {
			case errors.Is(err, server.ErrPhotoSourceUnavailable):
				a.markSearchOffline()
			case errors.Is(err, search.ErrIndexRequired):
				s.Index = search.IndexStatus{Total: len(a.Photos)}
				a.ClearContentSearch()
			case err != nil:
				s.QueryErr = err.Error()
				s.Phase = SearchError
				if len(s.candidates) > 0 {
					s.Phase = SearchIncomplete
				}
			}
		})
	})
}

func (a *Browser) applySearchUpdate(change search.Update, retry bool) {
	s := &a.Search
	s.Done, s.Total = change.Done, change.Total
	switch change.Stage {
	case search.Recalled:
		s.candidates = change.Photos
		if len(change.Photos) == 0 {
			s.Phase = SearchEmpty
		} else if s.model != nil && !s.model.SupportsRerank() {
			s.Phase = SearchComplete
		} else {
			s.Phase = SearchReranking
		}
		if !retry {
			a.setSearchResults(change.Photos, false)
		}
	case search.Ranked:
		if a.Gallery.Drag != nil {
			s.deferred = slices.Clone(change.Photos)
			if s.deferred == nil {
				s.deferred = []server.Photo{}
			}
		} else {
			s.Phase = SearchComplete
			a.setSearchResults(change.Photos, true)
		}
	}
}

func (a *Browser) FlushSearchResults() {
	if a.Gallery.Drag == nil && a.Search.deferred != nil {
		a.Search.Phase = SearchComplete
		a.setSearchResults(a.Search.deferred, true)
		a.Search.deferred = nil
	}
}

func (a *Browser) setSearchResults(photos []server.Photo, preserve bool) {
	old := a.Filtered
	byID := make(map[string]int, len(photos))
	for _, p := range photos {
		byID[p.ID] = -1
	}
	for i, photo := range a.Photos {
		if _, ok := byID[photo.ID]; ok {
			byID[photo.ID] = i
		}
	}
	order := make([]int, 0, len(photos))
	for _, p := range photos {
		if i := byID[p.ID]; i >= 0 {
			order = append(order, i)
		}
	}
	a.Filtered = order
	if !preserve {
		a.Gallery.Drag = nil
		a.ClosePreview()
		a.ClearSelection()
		a.Cursor, a.Anchor = -1, -1
		a.Gallery.Scroll.Y, a.Gallery.LastScrollY, a.Gallery.ScrollDir = 0, 0, 0
		return
	}
	remap := func(pos int) int {
		if pos < 0 || pos >= len(old) {
			return -1
		}
		return slices.Index(order, old[pos])
	}
	a.Cursor, a.Anchor = remap(a.Cursor), remap(a.Anchor)
	for i := range a.Selected {
		if !slices.Contains(order, i) {
			a.SetSelected(i, false)
		}
	}
	if a.Preview.Open {
		a.Preview.At = slices.Index(order, a.Preview.Photo)
		if a.Preview.At < 0 {
			a.ClosePreview()
		}
	}
	if a.Gallery.Scroll.Y > 0 && len(old) > 0 {
		grid := a.GridLayout(a.Gallery.Width, a.GalleryTopInset())
		stride := grid.RowStride()
		first := min(int(a.Gallery.Scroll.Y/stride)*grid.Cols, len(old)-1)
		if next := remap(first); next >= 0 {
			a.Gallery.Scroll.Y = max(0, a.Gallery.Scroll.Y+float32(next/grid.Cols-first/grid.Cols)*stride)
		}
	}
}

func (a *Browser) ContentResultsActive() bool {
	return !a.SystemPhotos.Active && a.Search.Submitted != ""
}
