package state

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo"
	"lightdesk/internal/search"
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
	a.Settings.Open = true
	a.Settings.Tab = SettingsTabLocal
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
