package state

import (
	"context"
	"errors"
	"slices"
	"strings"

	"lightdesk/internal/platform"
	"lightdesk/internal/search"
	"lightdesk/internal/library"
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

func (a *Browser) ClearContentSearch() {
	a.Search.stopQuery()
	a.Search.candidates = nil
	a.Search.Draft = ""
	a.Search.SimilarPhoto = nil
	a.Search.Submitted, a.Search.Phase, a.Search.QueryErr = "", SearchIdle, ""
	a.ClearSelection()
	a.applyBrowseFilters()
}

func (a *Browser) ClearSimilarSearch() {
	if a.Search.SimilarPhoto == nil {
		return
	}
	a.ClearContentSearch()
}

func (a *Browser) FindSimilarPhotos(photo library.Photo) {
	if !a.SourceCaps().SupportsSimilarSearch || photo.IsVideo() {
		return
	}
	s := &a.Search
	target := photo
	s.Draft = ""
	s.Submitted = ""
	s.SimilarPhoto = &target
	s.QueryErr = ""
	a.searchSimilarWithFilters()
}

func (a *Browser) searchSimilarWithFilters() {
	s := &a.Search
	if s.SimilarPhoto == nil {
		return
	}
	s.stopQuery()
	if s.Offline {
		s.Phase = SearchError
		s.QueryErr = "照片来源已断开"
		return
	}
	if a.Ctx.Err() != nil {
		return
	}
	target := *s.SimilarPhoto
	s.QueryErr, s.Done, s.Total = "", 0, 0
	s.candidates = nil
	eligible := make([]library.Photo, 0, len(a.Photos))
	for _, photo := range a.Photos {
		if a.matches(photo) && !photo.IsVideo() {
			eligible = append(eligible, photo)
		}
	}
	scope := s.source
	if scope.ID == "" && a.Lib != nil {
		scope = a.Lib.PhotoSource()
	}
	req := search.SimilarRequest{
		Source:   scope,
		Target:   target,
		Eligible: eligible,
	}
	if a.Update == nil {
		results, err := s.service.SearchSimilar(a.Ctx, s.model, req)
		if err != nil {
			s.QueryErr = err.Error()
			s.Phase = SearchError
			a.setSearchResults(nil, false)
			return
		}
		if len(results) == 0 {
			s.Phase = SearchEmpty
			a.setSearchResults(nil, false)
			return
		}
		s.Phase = SearchComplete
		a.setSearchResults(results, false)
		return
	}
	s.Phase = SearchRecalling
	a.setSearchResults(nil, false)
	id, model := s.searchEpoch, s.model
	ctx, cancel := context.WithCancel(a.Ctx)
	s.queryCancel = cancel
	a.Jobs.Go(func() {
		defer cancel()
		results, err := s.service.SearchSimilar(ctx, model, req)
		a.Update(func() {
			if s.searchEpoch != id {
				return
			}
			s.queryCancel = nil
			switch {
			case errors.Is(err, library.ErrPhotoSourceUnavailable):
				a.markSearchOffline()
			case err != nil && !errors.Is(err, context.Canceled):
				s.QueryErr = err.Error()
				s.Phase = SearchError
			case err == nil:
				if len(results) == 0 {
					s.Phase = SearchEmpty
					a.setSearchResults(nil, false)
				} else {
					s.Phase = SearchComplete
					a.setSearchResults(results, false)
				}
			}
		})
	})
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
	s := &a.Search
	if !s.HasModel() {
		a.OpenSettings()
		return
	}
	if !a.SourceCaps().AutoIndexOnLoad && a.ModelIndexPhase() == ModelIndexUnindexed {
		s.IndexPopoverOpen = true
		return
	}
	if !s.CanSearch() || a.SystemAlbumLoading() {
		s.QueryErr = a.cantSearchReason()
		return
	}
	query, err := search.ValidateQuery(s.Draft)
	if err != nil {
		s.QueryErr = err.Error()
		return
	}
	s.SimilarPhoto = nil
	s.Submitted = query
	a.searchWithFilters(false)
}

func (a *Browser) cantSearchReason() string {
	s := &a.Search
	switch {
	case a.SystemPhotos.Active && a.SystemPhotos.Error != "":
		return a.SystemPhotos.Error
	case a.SystemAlbumLoading():
		return "正在读取相簿，请稍候"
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
			return "当前照片来源尚未建立内容索引"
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
	if s.SimilarPhoto != nil {
		a.ClearSimilarSearch()
		return
	}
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
	a.runContentSearch(retry, false)
}

func (a *Browser) runContentSearch(retry, preserve bool) {
	s := &a.Search
	s.stopQuery()
	if s.Offline {
		s.Phase = SearchError
		return
	}
	if a.Update == nil || s.scanning || s.LoadingModel || !s.HasModel() || s.Pressure == platform.MemoryCritical || a.SystemAlbumLoading() || a.Ctx.Err() != nil {
		return
	}
	s.QueryErr, s.Done, s.Total = "", 0, 0
	req := search.Request{Source: s.source, Query: s.Submitted}
	if retry {
		req.Candidates = s.candidates
		s.Phase, s.Total = SearchReranking, len(req.Candidates)
	} else {
		for _, photo := range a.Photos {
			if !photo.IsVideo() && a.matches(photo) {
				req.Eligible = append(req.Eligible, photo)
			}
		}
		s.candidates = nil
		s.Phase = SearchRecalling
		if !preserve {
			a.setSearchResults(nil, false)
		}
	}
	id, model := s.searchEpoch, s.model
	ctx, cancel := context.WithCancel(a.Ctx)
	s.queryCancel = cancel
	a.Jobs.Go(func() {
		defer cancel()
		err := s.service.Search(ctx, model, req, func(change search.Update) {
			a.Update(func() {
				if s.searchEpoch == id {
					a.applySearchUpdate(change, retry, preserve)
				}
			})
		})
		a.Update(func() {
			if s.searchEpoch != id {
				return
			}
			s.queryCancel = nil
			switch {
			case errors.Is(err, library.ErrPhotoSourceUnavailable):
				a.markSearchOffline()
			case errors.Is(err, search.ErrIndexRequired):
				s.Index = search.IndexStatus{Total: s.Index.Total}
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

func (a *Browser) applySearchUpdate(change search.Update, retry, preserve bool) {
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
			a.setSearchResults(change.Photos, preserve)
		}
	case search.Ranked:
		if a.Gallery.Drag != nil {
			s.deferred = slices.Clone(change.Photos)
			if s.deferred == nil {
				s.deferred = []library.Photo{}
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

func (a *Browser) setSearchResults(photos []library.Photo, preserve bool) {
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
	a.RebuildBurstGroups()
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

func (a *Browser) SimilarResultsActive() bool {
	return a.SourceCaps().SupportsSimilarSearch && a.Search.SimilarPhoto != nil
}

func (a *Browser) ContentResultsActive() bool {
	return a.Search.Submitted != "" || a.SimilarResultsActive()
}
