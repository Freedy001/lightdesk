package state

import (
	"context"
	"errors"
	"fmt"

	"lightdesk/internal/search"
	"lightdesk/internal/library"
)

func (s *PhotoSearch) ModelsDir() string { return s.defaultModelsDir }

func (s *PhotoSearch) RuntimeDir(lib *library.Library) string {
	if lib == nil {
		return ""
	}
	return search.DefaultRuntimeDir(lib.CacheDir())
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

func modelReferences(configs ...search.Config) []string {
	var names []string
	for _, cfg := range configs {
		names = append(names, cfg.Embed.Filename, cfg.Embed.Projector, cfg.Rerank.Filename, cfg.Rerank.Projector)
	}
	return names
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
		if rt, ok := s.model.(search.RerankReconfigurable); ok && !localEmbedChanged(s.Config, cfg) {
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

func (a *Browser) reconfigureSearchRerank(rt search.RerankReconfigurable, cfg search.Config) {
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
				a.Settings.Open = a.Settings.Open || persist
				a.flushPendingSearchApply()
				return
			}
			s.photoIndexState.stop()
			for _, index := range s.indexSources {
				index.stop()
				if model == nil || model.IndexVersion() != activeVersion {
					*index = photoIndexState{Offline: index.Offline}
				}
			}
			s.stopQuery()
			s.model = model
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
			a.refreshSearchIndex(search.IndexOptions{Enable: enableIndex && a.SourceCaps().AutoIndexOnLoad})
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
		a.Settings.Open = true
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
	return search.WriteConfig(a.Search.configFile, cfg)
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
