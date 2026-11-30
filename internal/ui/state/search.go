package state

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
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
	FilenameSearch = iota
	ContentSearch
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

type PhotoSearch struct {
	Mode               int
	Draft, Submitted   string
	Field              ui.Handle
	DetailsOpen        bool
	ModelDir, ModelErr string
	LoadingModel       bool
	Index              search.IndexStatus
	Indexing, Paused   bool
	IndexErr           string
	Offline            bool
	Phase              SearchPhase
	Done, Total        int
	QueryErr           string
	Pressure           platform.MemoryPressure

	service                  *search.Service
	model                    search.Backend
	settingsFile             string
	source                   server.PhotoSource
	scanning                 bool
	indexEpoch, searchEpoch  uint64
	indexCancel, queryCancel context.CancelFunc
	candidates, deferred     []server.Photo
}

func (s *PhotoSearch) HasModel() bool { return s.model != nil }

func (s *PhotoSearch) CanSearch() bool {
	return s.HasModel() && s.Index.Ready > 0 && !s.LoadingModel && !s.Offline && !s.scanning && s.Pressure != platform.MemoryCritical
}

func (s *PhotoSearch) IndexLabel() string {
	switch {
	case s.LoadingModel:
		return "正在校验模型包…"
	case !s.HasModel():
		return "需要模型包"
	case s.Offline:
		return "照片来源已断开"
	case s.IndexErr != "":
		return "建库未完成"
	case !s.Index.Enabled:
		return "待建库"
	case s.Pressure != platform.MemoryNormal && s.Index.Ready+s.Index.Failed < s.Index.Total:
		return fmt.Sprintf("内存压力 · 已索引 %d / %d", s.Index.Ready, s.Index.Total)
	case s.Paused:
		return fmt.Sprintf("建库已暂停 · %d / %d", s.Index.Ready, s.Index.Total)
	default:
		return fmt.Sprintf("已索引 %d / %d", s.Index.Ready, s.Index.Total)
	}
}

func (a *Browser) StartPhotoSearch() {
	s := &a.Search
	if s.settingsFile != "" {
		data, err := os.ReadFile(s.settingsFile)
		if err == nil {
			var dir string
			if err := json.Unmarshal(data, &dir); err != nil || dir == "" {
				s.ModelErr = "无法读取保存的模型包位置"
			} else {
				a.loadSearchModel(dir, false)
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			s.ModelErr = "无法读取模型包设置：" + err.Error()
		}
	}
	a.Jobs.Go(func() {
		platform.WatchMemoryPressure(a.Ctx, func(level platform.MemoryPressure) {
			a.Update(func() { a.applySearchPressure(level) })
		})
	})
	a.Jobs.Go(a.watchSearchSource)
}

func (a *Browser) ClosePhotoSearch() {
	if runtime, ok := a.Search.model.(*search.Runtime); ok {
		runtime.Close()
	}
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

func (a *Browser) PickSearchModel() {
	if a.Search.LoadingModel || a.Picking {
		return
	}
	a.Picking = true
	options := mygo.OpenDialogOptions{Parent: a.Window, Directory: true, Title: "导入照片检索模型包", DefaultPath: a.Search.ModelDir}
	a.Jobs.Go(func() {
		paths, err := mygo.Dialog.Open(options)
		a.Update(func() {
			a.Picking = false
			if err != nil {
				a.Search.ModelErr = err.Error()
				a.Search.DetailsOpen = true
			} else if len(paths) > 0 {
				a.loadSearchModel(paths[0], true)
			}
		})
	})
}

func (a *Browser) loadSearchModel(dir string, persist bool) {
	if a.Ctx.Err() != nil {
		return
	}
	s := &a.Search
	s.LoadingModel, s.ModelErr = true, ""
	a.stopSearchIndex()
	s.stopQuery()
	if s.Submitted != "" {
		s.Phase = SearchIdle
		a.setSearchResults(nil, false)
	}
	old, _ := s.model.(*search.Runtime)
	settings := s.settingsFile
	a.Jobs.Go(func() {
		model, err := search.LoadRuntime(a.Ctx, dir)
		var saveErr error
		if err == nil {
			if old != nil {
				old.Close()
			}
			if persist && settings != "" && a.Ctx.Err() == nil {
				data, _ := json.Marshal(dir)
				saveErr = usersettings.WriteFile(settings, data)
			}
		}
		a.Update(func() {
			s.LoadingModel = false
			if err != nil {
				s.ModelErr = err.Error()
				s.DetailsOpen = s.DetailsOpen || persist
			} else {
				s.model, s.ModelDir = model, dir
				s.Index = search.IndexStatus{}
				if saveErr != nil {
					s.ModelErr = "模型已导入，无法保存模型包位置：" + saveErr.Error()
					s.DetailsOpen = true
				}
			}
			if a.Ctx.Err() != nil {
				if model != nil {
					model.Close()
				}
				return
			}
			a.applySearchPressure(s.Pressure)
			a.refreshSearchIndex(search.IndexOptions{})
		})
	})
}

func (a *Browser) applySearchPressure(level platform.MemoryPressure) {
	s := &a.Search
	if a.Ctx.Err() != nil {
		return
	}
	old := s.Pressure
	s.Pressure = level
	if level != platform.MemoryNormal {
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
	if old != platform.MemoryNormal && level == platform.MemoryNormal {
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
		s.Paused = false
		s.Submitted, s.Phase = "", SearchIdle
		a.applyBrowseFilters()
	} else if s.Submitted != "" && s.Mode == ContentSearch {
		a.searchWithFilters(false)
	}
	a.refreshSearchIndex(search.IndexOptions{})
}

func (a *Browser) markSearchOffline() {
	s := &a.Search
	s.Offline = true
	s.stopQuery()
	a.stopSearchIndex()
	if s.Mode == ContentSearch && s.Submitted != "" {
		s.Phase = SearchError
		a.setSearchResults(nil, false)
	}
}

func (a *Browser) ReconnectSearchSource() { a.Scan(a.Search.source.Root) }

func (a *Browser) StartSearchIndex() {
	a.Search.Paused = false
	a.refreshSearchIndex(search.IndexOptions{Enable: true})
}

func (a *Browser) PauseSearchIndex() {
	a.Search.Paused = true
	a.stopSearchIndex()
}

func (a *Browser) RetrySearchIndex() {
	a.Search.Paused = false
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
	options.Inspect = s.Paused || s.Pressure != platform.MemoryNormal
	if options.Inspect && !options.Enable {
		options.Retry = false
	}
	id, model := s.indexEpoch, s.model
	ctx, cancel := context.WithCancel(a.Ctx)
	s.indexCancel, s.Indexing, s.IndexErr = cancel, !options.Inspect, ""
	a.Jobs.Go(func() {
		defer cancel()
		err := s.service.SyncIndex(ctx, model, options, func(status search.IndexStatus) {
			a.Update(func() {
				if s.indexEpoch == id {
					s.Index = status
				}
			})
		})
		a.Update(func() {
			if s.indexEpoch != id {
				return
			}
			s.indexCancel, s.Indexing = nil, false
			if errors.Is(err, server.ErrPhotoSourceUnavailable) {
				a.markSearchOffline()
			} else if err != nil && !errors.Is(err, context.Canceled) {
				s.IndexErr = err.Error()
			}
		})
	})
}

func (a *Browser) ChangeSearchMode() {
	a.Search.stopQuery()
	a.Search.candidates = nil
	a.Search.Submitted, a.Search.Phase, a.Search.QueryErr = "", SearchIdle, ""
	a.ClearSelection()
	a.applyBrowseFilters()
}

func (a *Browser) SearchDraftChanged() {
	if strings.TrimSpace(a.Search.Draft) == "" {
		a.ChangeSearchMode()
	}
}

func (a *Browser) SubmitContentSearch() {
	s := &a.Search
	if !s.CanSearch() || s.Mode != ContentSearch {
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

func (a *Browser) RetryContentSearch() {
	if a.Search.Submitted != "" {
		a.searchWithFilters(len(a.Search.candidates) > 0)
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

func (a *Browser) ClearSearchFilters() {
	a.SelectedDates, a.dateAnchor, a.Kind = nil, "", AllPhotos
	a.Folders.Selected = ""
	a.ApplyFilters()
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
			if a.matches(photo, "") {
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
				a.ChangeSearchMode()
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
		s.Phase = SearchReranking
		if len(change.Photos) == 0 {
			s.Phase = SearchEmpty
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
		stride := grid.H + GalleryGap
		first := min(int(a.Gallery.Scroll.Y/stride)*grid.Cols, len(old)-1)
		if next := remap(first); next >= 0 {
			a.Gallery.Scroll.Y = max(0, a.Gallery.Scroll.Y+float32(next/grid.Cols-first/grid.Cols)*stride)
		}
	}
}

func (a *Browser) contentResultsActive() bool {
	return a.Search.Mode == ContentSearch && a.Search.Submitted != ""
}
