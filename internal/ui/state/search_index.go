package state

import (
	"cmp"
	"context"
	"errors"
	"slices"

	"lightdesk/internal/search"
	"lightdesk/internal/server"
	"lightdesk/internal/server/platform"
)

type BackgroundIndex struct {
	Source string
	Status search.IndexStatus
	Paused bool
}

func (b BackgroundIndex) Fraction() float64 {
	return progressFraction(b.Status.Ready+b.Status.Failed, b.Status.Total)
}

type photoIndexState struct {
	Index            search.IndexStatus
	Indexing, Paused bool
	IndexErr         string
	Offline          bool

	run    *photoIndexRun
	resume *photoIndexRequest
}

type photoIndexRequest struct {
	scope   server.PhotoSource
	photos  []server.Photo
	options search.IndexOptions
}

type photoIndexRun struct {
	request photoIndexRequest
	cancel  context.CancelFunc
	inspect bool
}

func (s *PhotoSearch) BackgroundIndexes() []BackgroundIndex {
	var jobs []BackgroundIndex
	for _, index := range s.indexSources {
		if index == s.photoIndexState && !s.scanning {
			continue
		}
		request := index.resume
		if index.Indexing && index.run != nil {
			request = &index.run.request
		}
		if request == nil {
			continue
		}
		source := request.scope.Root
		if request.scope.IsSystemPhotos() {
			source = SystemPhotosName
		}
		jobs = append(jobs, BackgroundIndex{Source: source, Status: index.Index, Paused: !index.Indexing})
	}
	slices.SortFunc(jobs, func(a, b BackgroundIndex) int { return cmp.Compare(a.Source, b.Source) })
	return jobs
}

func (s *PhotoSearch) setIndexSource(scope server.PhotoSource) {
	s.source = scope
	if scope.ID == "" {
		s.photoIndexState = &photoIndexState{}
		return
	}
	index := s.indexSources[scope.ID]
	if index == nil {
		index = &photoIndexState{}
		s.indexSources[scope.ID] = index
	}
	s.photoIndexState = index
}

func (index *photoIndexState) stop() {
	if index.run != nil {
		index.run.cancel()
		index.run = nil
	}
	index.resume = nil
	index.Indexing = false
}

func (a *Browser) applyIndexPressure(index *photoIndexState, old platform.MemoryPressure) {
	s := &a.Search
	if index.blockedByMemory(s.Pressure) && (index.run == nil || !index.run.inspect) {
		request := index.pendingRequest()
		index.stop()
		index.resume = request
	}
	if old != platform.MemoryNormal && s.Pressure == platform.MemoryNormal && index.resume != nil && !index.Paused && !index.Offline {
		a.runSearchIndex(index, *index.resume)
	}
}

func (index *photoIndexState) pendingRequest() *photoIndexRequest {
	if index.run != nil {
		return &index.run.request
	}
	return index.resume
}

func (index *photoIndexState) blockedByMemory(level platform.MemoryPressure) bool {
	request := index.pendingRequest()
	return level != platform.MemoryNormal && (request == nil || !request.options.Manual)
}

func (a *Browser) refreshSearchIndex(options search.IndexOptions) {
	s := &a.Search
	if a.Update == nil || !s.HasModel() || s.LoadingModel || s.source.ID == "" || s.Offline || s.scanning || a.Ctx.Err() != nil {
		return
	}
	scope, photos := a.Lib.SearchSnapshot()
	if scope != s.source {
		return
	}
	index := s.photoIndexState
	if pending := index.pendingRequest(); pending != nil {
		if !options.Enable && !options.Retry && scope == pending.scope && slices.Equal(photos, pending.photos) {
			return
		}
		options.Enable = options.Enable || (pending.options.Enable && !index.Index.Enabled)
		options.Retry = options.Retry || pending.options.Retry
		options.Manual = options.Manual || pending.options.Manual
	}
	a.runSearchIndex(index, photoIndexRequest{scope: scope, photos: photos, options: options})
}

func (a *Browser) runSearchIndex(index *photoIndexState, request photoIndexRequest) {
	s := &a.Search
	index.stop()
	options := request.options
	options.Inspect = index.Paused || (s.Pressure != platform.MemoryNormal && !options.Manual)
	if options.Inspect {
		options.Retry = false
		if !index.Paused && (index.Index.Enabled || options.Enable) {
			index.resume = &request
		}
	}
	model := s.model
	ctx, cancel := context.WithCancel(a.Ctx)
	run := &photoIndexRun{request: request, cancel: cancel, inspect: options.Inspect}
	index.run, index.IndexErr = run, ""
	index.Indexing = !options.Inspect && (index.Index.Enabled || options.Enable)
	a.Jobs.Go(func() {
		defer cancel()
		readyAtStart := -1
		hadPending := false
		err := s.service.SyncIndexSnapshot(ctx, model, request.scope, request.photos, options, func(status search.IndexStatus) {
			if readyAtStart < 0 {
				readyAtStart = status.Ready
			}
			var doneNow bool
			if status.Enabled && status.Total > 0 {
				doneNow = hadPending && status.Ready+status.Failed >= status.Total && status.Failed == 0
				hadPending = status.Ready+status.Failed < status.Total
			}
			a.Update(func() {
				if index.run != run {
					return
				}
				index.Index = status
				pending := status.Enabled && (status.Total == 0 || status.Ready+status.Failed < status.Total)
				index.Indexing = !options.Inspect && pending
				if options.Inspect && !index.Paused {
					if pending && status.Total > 0 {
						index.resume = &request
					} else {
						index.resume = nil
					}
				}
				if doneNow && index == s.photoIndexState && !s.scanning {
					s.IndexCompletedSeq++
				}
			})
		})
		a.Update(func() {
			if index.run != run {
				return
			}
			index.run, index.Indexing = nil, false
			current := index == s.photoIndexState && !s.scanning
			if errors.Is(err, server.ErrPhotoSourceUnavailable) {
				index.Offline, index.resume = true, nil
				if current {
					a.markSearchOffline()
				}
			} else if err != nil && !errors.Is(err, context.Canceled) {
				index.IndexErr = err.Error()
			}
			if current {
				if err == nil && request.scope.IsSystemPhotos() && readyAtStart >= 0 && index.Index.Ready > readyAtStart && s.Submitted != "" && !a.SystemAlbumLoading() {
					a.runContentSearch(false, true)
				}
				a.refreshSearchCacheInfo()
			}
		})
	})
}
