package state

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"lightdesk/internal/cull"
	"lightdesk/internal/library"
)

func (a *Browser) PickBurstRecommendedOnly(groupID string) {
	g := a.BurstGroupByID(groupID)
	if g == nil || len(g.PhotoIndices) == 0 {
		return
	}
	a.UndoHistory.Push(a.captureBurstAutoPick())
	target := a.GroupCoverPhotoIdx(g)
	if g.RecommendedID != "" {
		for _, idx := range g.PhotoIndices {
			if a.Photos[idx].ID == g.RecommendedID {
				target = idx
				break
			}
		}
	}
	for _, idx := range g.PhotoIndices {
		a.SetSelected(idx, idx == target)
	}
	a.rebuildDisplayItems()
}

// AutoPickAllBurstRecommended selects the recommended frame for every unpicked burst group.
func (a *Browser) AutoPickAllBurstRecommended(now time.Time) int {
	if !a.BurstModeActive() {
		return 0
	}
	undo := a.captureBurstAutoPick()
	added := 0
	for i := range a.Cull.Groups {
		g := &a.Cull.Groups[i]
		if len(g.PhotoIndices) <= 1 || a.GroupPickedCount(g) > 0 {
			continue
		}
		target := g.PhotoIndices[0]
		if g.RecommendedID != "" {
			for _, idx := range g.PhotoIndices {
				if a.Photos[idx].ID == g.RecommendedID {
					target = idx
					break
				}
			}
		}
		if !a.IsSelected(target) {
			a.SetSelected(target, true)
			added++
		}
	}
	if added > 0 {
		a.UndoHistory.Push(undo)
		a.Cull.ToastText = fmt.Sprintf("已为 %d 组待选连拍预选推荐帧", added)
		a.Cull.ToastUntil = now.Add(3500 * time.Millisecond)
		a.rebuildDisplayItems()
	} else {
		a.Cull.ToastText = "所有连拍组均已有已选照片"
		a.Cull.ToastUntil = now.Add(2200 * time.Millisecond)
	}
	return added
}

func (a *Browser) stopBurstAnalysis() {
	a.Cull.analyzeEpoch++
	if a.Cull.analyzeCancel != nil {
		a.Cull.analyzeCancel()
		a.Cull.analyzeCancel = nil
	}
	a.Cull.Analyzing = false
}

// StartBurstAnalysis computes dHash, sharpness, and exposure scores in the background for all visible non-video photos.
func (a *Browser) StartBurstAnalysis() {
	if !a.BurstModeActive() || a.Lib == nil || a.Update == nil || !a.SourceCaps().SupportsBurstAnalysis || a.Ctx.Err() != nil {
		return
	}
	var todo []library.Photo
	seen := make(map[string]bool)
	for _, idx := range a.Filtered {
		if idx < 0 || idx >= len(a.Photos) {
			continue
		}
		p := a.Photos[idx]
		if (a.Cull.Config.SkipVideos && p.IsVideo()) || p.IsVideo() || seen[p.ID] {
			continue
		}
		if sc, ok := a.Cull.Scores[p.ID]; ok && sc.Analyzed {
			continue
		}
		seen[p.ID] = true
		todo = append(todo, p)
	}
	if len(todo) == 0 {
		return
	}
	a.stopBurstAnalysis()
	epoch := a.Cull.analyzeEpoch
	ctx, cancel := context.WithCancel(a.Ctx)
	a.Cull.analyzeCancel = cancel
	a.Cull.Analyzing = true
	a.Cull.AnalyzeDone = 0
	a.Cull.AnalyzeTotal = len(todo)
	scope := a.Lib.PhotoSource()

	a.Jobs.Go(func() {
		defer cancel()
		const workers = 4
		jobs := make(chan library.Photo, len(todo))
		for _, p := range todo {
			jobs <- p
		}
		close(jobs)

		var mu sync.Mutex
		batch := make([]cull.FrameScore, 0, 12)
		doneCount := 0
		flush := func(final bool) {
			mu.Lock()
			if len(batch) == 0 && !final {
				mu.Unlock()
				return
			}
			out := slices.Clone(batch)
			batch = batch[:0]
			done := doneCount
			mu.Unlock()

			a.Update(func() {
				if a.Cull.analyzeEpoch != epoch {
					return
				}
				if a.Cull.Scores == nil {
					a.Cull.Scores = make(map[string]cull.FrameScore)
				}
				for _, sc := range out {
					a.Cull.Scores[sc.PhotoID] = sc
				}
				a.Cull.AnalyzeDone = done
				if final {
					a.Cull.Analyzing = false
					a.Cull.analyzeCancel = nil
				}
				if len(out) > 0 {
					oldRects, oldCovers := a.snapshotGallerySlots()
					a.RebuildBurstGroups()
					a.beginBurstMorph(oldRects, oldCovers)
					if a.Cull.Review.Active {
						a.refreshBurstReviewMeta()
					}
				}
			})
		}

		var wg sync.WaitGroup
		for range workers {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for p := range jobs {
					if ctx.Err() != nil {
						return
					}
					jpegBytes, err := a.Lib.SearchJPEG(ctx, scope, p, 256)
					var score cull.FrameScore
					if err == nil && len(jpegBytes) > 0 {
						if sc, decErr := cull.AnalyzeJPEG(p.ID, jpegBytes); decErr == nil {
							score = sc
						}
					}
					if !score.Analyzed {
						score = cull.FrameScore{PhotoID: p.ID, Analyzed: true}
					}
					mu.Lock()
					batch = append(batch, score)
					doneCount++
					shouldFlush := len(batch) >= 12
					mu.Unlock()
					if shouldFlush {
						flush(false)
					}
				}
			}()
		}
		wg.Wait()
		if ctx.Err() == nil || !errors.Is(ctx.Err(), context.Canceled) {
			flush(true)
		}
	})
}

func (a *Browser) FrameReason(groupID, photoID string) string {
	if g := a.BurstGroupByID(groupID); g != nil {
		if reason := g.Reasons[photoID]; reason != "" {
			return reason
		}
	}
	if sc, ok := a.Cull.Scores[photoID]; ok && sc.Reason != "" {
		return sc.Reason
	}
	return ""
}

func (a *Browser) FrameSharpness(photoID string) (float64, bool) {
	sc, ok := a.Cull.Scores[photoID]
	if !ok || !sc.Analyzed {
		return 0, false
	}
	return sc.Sharpness, true
}
