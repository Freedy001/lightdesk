package state

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sync"
	"time"

	"lightdesk/internal/cull"
	"lightdesk/internal/server"
	"lightdesk/internal/ui/usersettings"

	"github.com/egoist/mygo/ui"
)

const (
	CullFilterAll = iota
	CullFilterBursts
	CullFilterUnpicked
)

// GalleryItem represents one card slot in the photo gallery grid.
// When Burst is non-nil and Collapsed is true, the slot renders a stacked burst card.
type GalleryItem struct {
	PhotoIdx  int
	Burst     *cull.BurstGroup
	Collapsed bool
	GroupID   string
}

// BurstReviewState holds preview-layer burst review & side-by-side compare state.
type BurstReviewState struct {
	Active       bool
	GroupID      string
	GroupIndex   int
	GroupCount   int
	PhotoIndices []int
	ActiveFrame  int
	BaseFrame    int
	CompareMode  bool
	FocusLeft    bool
	BaseImage    *ui.Bitmap
	basePhotoID  string
	baseCancel   context.CancelFunc
}

// MergeFlight animates an absorbed photo flying into its target burst stack during regrouping.
type MergeFlight struct {
	PhotoID string
	From    ui.Rect
	To      ui.Rect
	Angle   float32
}

// BurstMorph tracks an active smooth regroup animation (reflow slide, merge flight, and split fan-out).
type BurstMorph struct {
	StartAt   time.Time
	Duration  time.Duration
	LastEase  float32
	FromRects map[string]ui.Rect
	Merges    []MergeFlight
}

// CullState manages burst grouping, background sharpness/dHash analysis, and assisted selection.
type CullState struct {
	Enabled      bool
	Config       cull.Config
	configFile   string
	FilterMode   int
	Groups       []cull.BurstGroup
	DisplayItems []GalleryItem
	Expanded     map[string]bool
	Scores       map[string]cull.FrameScore
	Morph        *BurstMorph

	Analyzing    bool
	AnalyzeDone  int
	AnalyzeTotal int
	ToastText    string
	ToastUntil   time.Time
	LastPickSnap map[int]uint64

	Review BurstReviewState

	analyzeEpoch  uint64
	analyzeCancel context.CancelFunc
}

func newCullState() CullState {
	return CullState{
		Config:   cull.DefaultConfig(),
		Expanded: make(map[string]bool),
		Scores:   make(map[string]cull.FrameScore),
	}
}

func (a *Browser) loadCullConfig() error {
	if a.Cull.configFile == "" {
		a.Cull.Config = cull.DefaultConfig()
		return nil
	}
	cfg, err := cull.LoadConfig(a.Cull.configFile)
	if err != nil {
		a.Cull.Config = cull.DefaultConfig()
		return err
	}
	a.Cull.Config = cfg
	return nil
}

// SetCullConfig updates burst culling preferences, persists them, and smoothly morphs active burst groups.
func (a *Browser) SetCullConfig(cfg cull.Config) {
	cfg.Normalize()
	a.Cull.Config = cfg
	if a.Cull.configFile != "" {
		if data, err := cull.MarshalConfig(cfg); err == nil {
			if err := usersettings.WriteFile(a.Cull.configFile, data); err != nil {
				a.Status = "无法保存选片配置 · " + err.Error()
			}
		}
	}
	if a.Cull.Enabled {
		oldRects, oldCovers := a.snapshotGallerySlots()
		a.RebuildBurstGroups()
		a.beginBurstMorph(oldRects, oldCovers)
		a.StartBurstAnalysis()
	}
}

// ToggleBurstCulling toggles burst grouping mode on the gallery grid.
func (a *Browser) ToggleBurstCulling() {
	a.SetBurstCullingEnabled(!a.Cull.Enabled)
}

func (a *Browser) SetBurstCullingEnabled(enabled bool) {
	if a.Cull.Enabled == enabled {
		return
	}
	a.CancelGalleryDrag()
	oldRects, oldCovers := a.snapshotGallerySlots()
	a.Cull.Enabled = enabled
	a.Cull.FilterMode = CullFilterAll
	if !enabled {
		a.stopBurstAnalysis()
		a.Cull.DisplayItems = nil
		a.Cull.Groups = nil
		if a.Cull.Review.Active {
			a.exitBurstReview()
		}
		a.beginBurstMorph(oldRects, oldCovers)
		return
	}
	a.RebuildBurstGroups()
	a.beginBurstMorph(oldRects, oldCovers)
	a.StartBurstAnalysis()
}

func (a *Browser) SetCullFilter(mode int) {
	if a.Cull.FilterMode == mode {
		return
	}
	oldRects, oldCovers := a.snapshotGallerySlots()
	a.Cull.FilterMode = mode
	a.rebuildDisplayItems()
	a.beginBurstMorph(oldRects, oldCovers)
}

func (a *Browser) BurstModeActive() bool {
	return a.Cull.Enabled && !a.SimilarResultsActive()
}

// RebuildBurstGroups recomputes burst stacks from a.Filtered using current config and cached scores.
func (a *Browser) RebuildBurstGroups() {
	if !a.BurstModeActive() {
		a.Cull.Groups = nil
		a.Cull.DisplayItems = nil
		return
	}
	if a.Cull.Expanded == nil {
		a.Cull.Expanded = make(map[string]bool)
	}
	if a.Cull.Scores == nil {
		a.Cull.Scores = make(map[string]cull.FrameScore)
	}
	a.Cull.Groups = cull.GroupPhotos(a.Photos, a.Filtered, a.Cull.Config, a.Cull.Scores)
	a.rebuildDisplayItems()
}

func (a *Browser) rebuildDisplayItems() {
	if !a.BurstModeActive() {
		a.Cull.DisplayItems = nil
		return
	}
	items := make([]GalleryItem, 0, len(a.Cull.Groups))
	for i := range a.Cull.Groups {
		g := &a.Cull.Groups[i]
		isMulti := len(g.PhotoIndices) > 1
		switch a.Cull.FilterMode {
		case CullFilterBursts:
			if !isMulti {
				continue
			}
		case CullFilterUnpicked:
			if !isMulti || a.GroupPickedCount(g) > 0 {
				continue
			}
		}
		if !isMulti {
			items = append(items, GalleryItem{
				PhotoIdx: g.PhotoIndices[0],
				GroupID:  g.ID,
			})
			continue
		}
		if a.Cull.Expanded[g.ID] {
			for _, idx := range g.PhotoIndices {
				items = append(items, GalleryItem{
					PhotoIdx:  idx,
					Burst:     g,
					Collapsed: false,
					GroupID:   g.ID,
				})
			}
		} else {
			items = append(items, GalleryItem{
				PhotoIdx:  a.GroupCoverPhotoIdx(g),
				Burst:     g,
				Collapsed: true,
				GroupID:   g.ID,
			})
		}
	}
	a.Cull.DisplayItems = items
}

func (a *Browser) GalleryItemCount() int {
	if a.BurstModeActive() {
		return len(a.Cull.DisplayItems)
	}
	return len(a.Filtered)
}

func (a *Browser) GalleryItemAt(pos int) (GalleryItem, bool) {
	if a.BurstModeActive() {
		if pos < 0 || pos >= len(a.Cull.DisplayItems) {
			return GalleryItem{}, false
		}
		return a.Cull.DisplayItems[pos], true
	}
	if pos < 0 || pos >= len(a.Filtered) {
		return GalleryItem{}, false
	}
	return GalleryItem{PhotoIdx: a.Filtered[pos]}, true
}

func (a *Browser) BurstGroupCount() int {
	n := 0
	for i := range a.Cull.Groups {
		if len(a.Cull.Groups[i].PhotoIndices) > 1 {
			n++
		}
	}
	return n
}

func (a *Browser) UnpickedBurstGroupCount() int {
	n := 0
	for i := range a.Cull.Groups {
		g := &a.Cull.Groups[i]
		if len(g.PhotoIndices) > 1 && a.GroupPickedCount(g) == 0 {
			n++
		}
	}
	return n
}

func (a *Browser) BurstGroupByID(id string) *cull.BurstGroup {
	for i := range a.Cull.Groups {
		if a.Cull.Groups[i].ID == id {
			return &a.Cull.Groups[i]
		}
	}
	return nil
}

func (a *Browser) GroupPickedCount(g *cull.BurstGroup) int {
	if g == nil {
		return 0
	}
	n := 0
	for _, idx := range g.PhotoIndices {
		if a.IsSelected(idx) {
			n++
		}
	}
	return n
}

func (a *Browser) GroupCoverPhotoIdx(g *cull.BurstGroup) int {
	if g == nil || len(g.PhotoIndices) == 0 {
		return -1
	}
	for _, idx := range g.PhotoIndices {
		if a.IsSelected(idx) {
			return idx
		}
	}
	if g.RecommendedID != "" {
		for _, idx := range g.PhotoIndices {
			if a.Photos[idx].ID == g.RecommendedID {
				return idx
			}
		}
	}
	return g.PhotoIndices[0]
}

func (a *Browser) ToggleExpandBurstGroup(groupID string) {
	if a.Cull.Expanded == nil {
		a.Cull.Expanded = make(map[string]bool)
	}
	oldRects, oldCovers := a.snapshotGallerySlots()
	if a.Cull.Expanded[groupID] {
		delete(a.Cull.Expanded, groupID)
	} else {
		a.Cull.Expanded[groupID] = true
	}
	a.rebuildDisplayItems()
	a.beginBurstMorph(oldRects, oldCovers)
}

func (a *Browser) snapshotGallerySlots() (rects map[string]ui.Rect, covers map[string]bool) {
	w := a.Gallery.Width
	if w <= 0 {
		w = 960
	}
	h := a.Gallery.Height
	if h <= 0 {
		h = 640
	}
	topInset := a.GalleryTopInset()
	layout := a.GridLayout(w, topInset)
	count := a.GalleryItemCount()
	if count == 0 {
		return nil, nil
	}
	stride := layout.RowStride()
	y := min(a.Gallery.Scroll.Y, max(0, layout.Content-h))
	start := max(0, (max(0, int((y-topInset)/stride))-1)*layout.Cols)
	end := min(count, (max(0, int((y+h-topInset)/stride))+2)*layout.Cols)

	rects = make(map[string]ui.Rect, end-start)
	covers = make(map[string]bool, end-start)
	prevMorph := a.Cull.Morph
	for pos := start; pos < end; pos++ {
		it, ok := a.GalleryItemAt(pos)
		if !ok {
			continue
		}
		r := layout.Rect(pos)
		coverID := a.Photos[it.PhotoIdx].ID
		// Preserve mid-flight visual position when dragging slider continuously.
		if prevMorph != nil && prevMorph.LastEase < 1 {
			if from, has := prevMorph.FromRects[coverID]; has {
				e := prevMorph.LastEase
				r.X = from.X + (r.X-from.X)*e
				r.Y = from.Y + (r.Y-from.Y)*e
			}
		}
		rects[coverID] = r
		covers[coverID] = true
		if it.Collapsed && it.Burst != nil {
			for _, memberIdx := range it.Burst.PhotoIndices {
				id := a.Photos[memberIdx].ID
				if _, exists := rects[id]; !exists {
					rects[id] = r
				}
			}
		}
	}
	return rects, covers
}

func (a *Browser) beginBurstMorph(oldRects map[string]ui.Rect, oldCovers map[string]bool) {
	if len(oldRects) == 0 {
		a.Cull.Morph = nil
		return
	}
	w := a.Gallery.Width
	if w <= 0 {
		w = 960
	}
	h := a.Gallery.Height
	if h <= 0 {
		h = 640
	}
	topInset := a.GalleryTopInset()
	layout := a.GridLayout(w, topInset)
	// Keep scroll anchored inside new content bounds instead of jumping to top.
	maxScroll := max(float32(0), layout.Content-h)
	if a.Gallery.Scroll.Y > maxScroll {
		a.Gallery.Scroll.Y = maxScroll
		a.Gallery.LastScrollY = maxScroll
	}

	count := a.GalleryItemCount()
	stride := layout.RowStride()
	y := min(a.Gallery.Scroll.Y, maxScroll)
	start := max(0, (max(0, int((y-topInset)/stride))-1)*layout.Cols)
	end := min(count, (max(0, int((y+h-topInset)/stride))+2)*layout.Cols)

	fromRects := make(map[string]ui.Rect)
	var merges []MergeFlight
	const maxMerges = 28

	for pos := start; pos < end; pos++ {
		it, ok := a.GalleryItemAt(pos)
		if !ok {
			continue
		}
		newRect := layout.Rect(pos)
		coverID := a.Photos[it.PhotoIdx].ID
		if prev, ok := oldRects[coverID]; ok && rectMoved(prev, newRect) {
			fromRects[coverID] = prev
		}
		if it.Collapsed && it.Burst != nil && len(it.Burst.PhotoIndices) > 1 {
			flightIdx := 0
			for _, memberIdx := range it.Burst.PhotoIndices {
				if len(merges) >= maxMerges {
					break
				}
				id := a.Photos[memberIdx].ID
				if id == coverID || !oldCovers[id] {
					continue
				}
				if prev, ok := oldRects[id]; ok {
					angle := float32(3.8)
					if flightIdx%2 == 1 {
						angle = -4.2
					}
					merges = append(merges, MergeFlight{
						PhotoID: id,
						From:    prev,
						To:      newRect,
						Angle:   angle,
					})
					flightIdx++
				}
			}
		}
	}

	if len(fromRects) == 0 && len(merges) == 0 {
		a.Cull.Morph = nil
		return
	}
	a.Cull.Morph = &BurstMorph{
		Duration:  320 * time.Millisecond,
		FromRects: fromRects,
		Merges:    merges,
	}
}

func rectMoved(a, b ui.Rect) bool {
	dx, dy := a.X-b.X, a.Y-b.Y
	if dx < 0 {
		dx = -dx
	}
	if dy < 0 {
		dy = -dy
	}
	return dx > 1 || dy > 1
}

// BurstMorphProgress returns the current cubic-out progress [0, 1] of an active regroup animation.
func (a *Browser) BurstMorphProgress(now time.Time, reduceMotion bool) (float32, bool) {
	m := a.Cull.Morph
	if m == nil {
		return 1, false
	}
	if reduceMotion {
		a.Cull.Morph = nil
		return 1, false
	}
	if m.StartAt.IsZero() {
		m.StartAt = now
	}
	elapsed := now.Sub(m.StartAt)
	if elapsed >= m.Duration {
		a.Cull.Morph = nil
		return 1, false
	}
	t := max(float32(0), float32(elapsed)/float32(m.Duration))
	inv := 1 - t
	ease := 1 - inv*inv*inv
	m.LastEase = ease
	return ease, true
}

func (a *Browser) PickBurstRecommendedOnly(groupID string) {
	g := a.BurstGroupByID(groupID)
	if g == nil || len(g.PhotoIndices) == 0 {
		return
	}
	a.Cull.LastPickSnap = maps.Clone(a.Selected)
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
	snap := maps.Clone(a.Selected)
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
		a.Cull.LastPickSnap = snap
		a.Cull.ToastText = fmt.Sprintf("已为 %d 组待选连拍预选推荐帧", added)
		a.Cull.ToastUntil = now.Add(3500 * time.Millisecond)
		a.rebuildDisplayItems()
	} else {
		a.Cull.ToastText = "所有连拍组均已有已选照片"
		a.Cull.ToastUntil = now.Add(2200 * time.Millisecond)
	}
	return added
}

func (a *Browser) UndoBurstAutoPick() bool {
	if a.Cull.LastPickSnap == nil {
		return false
	}
	a.RestoreSelection(a.Cull.LastPickSnap)
	a.Cull.LastPickSnap = nil
	a.Cull.ToastText = ""
	a.rebuildDisplayItems()
	return true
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
	if !a.BurstModeActive() || a.Lib == nil || a.Update == nil || a.SystemPhotos.Active || a.Ctx.Err() != nil {
		return
	}
	var todo []server.Photo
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
		jobs := make(chan server.Photo, len(todo))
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

func (a *Browser) multiPhotoBurstGroups() []*cull.BurstGroup {
	var groups []*cull.BurstGroup
	for i := range a.Cull.Groups {
		if len(a.Cull.Groups[i].PhotoIndices) > 1 {
			groups = append(groups, &a.Cull.Groups[i])
		}
	}
	return groups
}

// OpenBurstReview opens the lightbox preview scoped to a specific burst group.
func (a *Browser) OpenBurstReview(groupID string, focusPhotoIdx int) {
	groups := a.multiPhotoBurstGroups()
	gIdx := -1
	var group *cull.BurstGroup
	for i, g := range groups {
		if g.ID == groupID {
			gIdx, group = i, g
			break
		}
	}
	if group == nil || len(group.PhotoIndices) == 0 {
		return
	}
	a.cancelReviewBaseLoad()

	// Pick BaseFrame: first selected frame or recommended frame or 0.
	baseFrame := 0
	coverIdx := a.GroupCoverPhotoIdx(group)
	if pos := slices.Index(group.PhotoIndices, coverIdx); pos >= 0 {
		baseFrame = pos
	}

	compareMode := a.Cull.Config.DefaultCompareMode && len(group.PhotoIndices) > 1
	activeFrame := baseFrame
	if focusPhotoIdx >= 0 {
		if pos := slices.Index(group.PhotoIndices, focusPhotoIdx); pos >= 0 {
			activeFrame = pos
		}
	} else if compareMode && len(group.PhotoIndices) > 1 {
		if baseFrame == 0 {
			activeFrame = 1
		} else {
			activeFrame = 0
		}
	}

	a.Cull.Review = BurstReviewState{
		Active:       true,
		GroupID:      group.ID,
		GroupIndex:   gIdx,
		GroupCount:   len(groups),
		PhotoIndices: slices.Clone(group.PhotoIndices),
		ActiveFrame:  activeFrame,
		BaseFrame:    baseFrame,
		CompareMode:  compareMode,
		FocusLeft:    false,
	}

	photoIdx := group.PhotoIndices[activeFrame]
	filteredPos := slices.Index(a.Filtered, photoIdx)
	if filteredPos < 0 {
		filteredPos = 0
	}
	a.Preview.Dir = 0
	a.OpenPreview(photoIdx, filteredPos)
	a.Preview.FilmstripOpen = true
	if compareMode {
		a.loadReviewBaseBitmap()
	}
}

func (a *Browser) OpenFirstUnpickedBurst() {
	groups := a.multiPhotoBurstGroups()
	if len(groups) == 0 {
		return
	}
	for _, g := range groups {
		if a.GroupPickedCount(g) == 0 {
			a.OpenBurstReview(g.ID, -1)
			return
		}
	}
	a.OpenBurstReview(groups[0].ID, -1)
}

func (a *Browser) refreshBurstReviewMeta() {
	if !a.Cull.Review.Active {
		return
	}
	groups := a.multiPhotoBurstGroups()
	for i, g := range groups {
		if g.ID == a.Cull.Review.GroupID {
			a.Cull.Review.GroupIndex = i
			a.Cull.Review.GroupCount = len(groups)
			return
		}
	}
}

func (a *Browser) exitBurstReview() {
	a.cancelReviewBaseLoad()
	a.Cull.Review = BurstReviewState{}
}

func (a *Browser) StepBurstFrame(delta int) {
	r := &a.Cull.Review
	if !r.Active || len(r.PhotoIndices) == 0 {
		return
	}
	next := r.ActiveFrame + delta
	if next < 0 || next >= len(r.PhotoIndices) {
		return
	}
	a.JumpBurstFrame(next)
}

func (a *Browser) JumpBurstFrame(frameIdx int) {
	r := &a.Cull.Review
	if !r.Active || frameIdx < 0 || frameIdx >= len(r.PhotoIndices) {
		return
	}
	if frameIdx == r.ActiveFrame && a.Preview.Photo == r.PhotoIndices[frameIdx] {
		return
	}
	dir := 1
	if frameIdx < r.ActiveFrame {
		dir = -1
	}
	r.ActiveFrame = frameIdx
	if r.CompareMode {
		r.FocusLeft = false
	}
	photoIdx := r.PhotoIndices[frameIdx]
	filteredPos := slices.Index(a.Filtered, photoIdx)
	if filteredPos < 0 {
		filteredPos = 0
	}
	keepBase := r.BaseImage
	keepBaseID := r.basePhotoID
	keepFilmstrip := a.Preview.FilmstripOpen
	a.Preview.Dir = dir
	a.OpenPreview(photoIdx, filteredPos)
	a.Preview.FilmstripOpen = keepFilmstrip
	r.BaseImage = keepBase
	r.basePhotoID = keepBaseID
	if r.CompareMode {
		a.loadReviewBaseBitmap()
	}
}

func (a *Browser) StepBurstGroup(delta int) {
	r := &a.Cull.Review
	if !r.Active {
		return
	}
	groups := a.multiPhotoBurstGroups()
	next := r.GroupIndex + delta
	if next < 0 || next >= len(groups) {
		return
	}
	wasCompare := r.CompareMode
	a.OpenBurstReview(groups[next].ID, -1)
	if a.Cull.Review.Active && a.Cull.Review.CompareMode != wasCompare && len(a.Cull.Review.PhotoIndices) > 1 {
		a.SetBurstCompareMode(wasCompare)
	}
}

func (a *Browser) ToggleBurstCompareMode() {
	if !a.Cull.Review.Active || len(a.Cull.Review.PhotoIndices) <= 1 {
		return
	}
	a.SetBurstCompareMode(!a.Cull.Review.CompareMode)
}

func (a *Browser) SetBurstCompareMode(compare bool) {
	r := &a.Cull.Review
	if !r.Active || len(r.PhotoIndices) <= 1 {
		return
	}
	r.CompareMode = compare
	r.FocusLeft = false
	if compare {
		if r.BaseFrame == r.ActiveFrame && len(r.PhotoIndices) > 1 {
			if r.ActiveFrame+1 < len(r.PhotoIndices) {
				a.JumpBurstFrame(r.ActiveFrame + 1)
			} else {
				a.JumpBurstFrame(0)
			}
		}
		a.loadReviewBaseBitmap()
	}
}

func (a *Browser) SetBurstCompareFocus(left bool) {
	if a.Cull.Review.Active && a.Cull.Review.CompareMode {
		a.Cull.Review.FocusLeft = left
	}
}

// PromoteCandidateToBase makes the right candidate frame the new base frame and advances to the next frame.
func (a *Browser) PromoteCandidateToBase(now time.Time) {
	r := &a.Cull.Review
	if !r.Active || !r.CompareMode {
		return
	}
	r.BaseFrame = r.ActiveFrame
	r.BaseImage = a.PreviewBitmap()
	if r.BaseFrame >= 0 && r.BaseFrame < len(r.PhotoIndices) {
		r.basePhotoID = a.Photos[r.PhotoIndices[r.BaseFrame]].ID
	}
	a.ShowPreviewToast("已设为新基准", now)
	if r.ActiveFrame+1 < len(r.PhotoIndices) {
		a.JumpBurstFrame(r.ActiveFrame + 1)
	} else {
		a.loadReviewBaseBitmap()
	}
}

func (a *Browser) FocusedReviewPhotoIdx() int {
	r := &a.Cull.Review
	if !r.Active || len(r.PhotoIndices) == 0 {
		return a.Preview.Photo
	}
	if r.CompareMode && r.FocusLeft && r.BaseFrame >= 0 && r.BaseFrame < len(r.PhotoIndices) {
		return r.PhotoIndices[r.BaseFrame]
	}
	if r.ActiveFrame >= 0 && r.ActiveFrame < len(r.PhotoIndices) {
		return r.PhotoIndices[r.ActiveFrame]
	}
	return a.Preview.Photo
}

func (a *Browser) ToggleReviewSelection(now time.Time) {
	idx := a.FocusedReviewPhotoIdx()
	if idx < 0 || idx >= len(a.Photos) {
		return
	}
	selected := !a.IsSelected(idx)
	a.SetSelected(idx, selected)
	if a.BurstModeActive() {
		a.rebuildDisplayItems()
	}
	if selected {
		a.ShowPreviewToast(fmt.Sprintf("已选择 · 共 %d 张", len(a.Selected)), now)
	} else {
		a.ShowPreviewToast(fmt.Sprintf("已取消选择 · 共 %d 张", len(a.Selected)), now)
	}
}

func (a *Browser) ReviewBaseBitmap() *ui.Bitmap {
	r := &a.Cull.Review
	if !r.Active || r.BaseFrame < 0 || r.BaseFrame >= len(r.PhotoIndices) {
		return nil
	}
	basePhoto := a.Photos[r.PhotoIndices[r.BaseFrame]]
	if r.BaseImage != nil && r.basePhotoID == basePhoto.ID {
		return r.BaseImage
	}
	if cached, ok := a.previewCacheGet(basePhoto.ID); ok && cached.bitmap != nil {
		return cached.bitmap
	}
	return a.Thumbnails.Bitmap(basePhoto.ID)
}

func (a *Browser) cancelReviewBaseLoad() {
	if a.Cull.Review.baseCancel != nil {
		a.Cull.Review.baseCancel()
		a.Cull.Review.baseCancel = nil
	}
}

func (a *Browser) loadReviewBaseBitmap() {
	r := &a.Cull.Review
	if !r.Active || r.BaseFrame < 0 || r.BaseFrame >= len(r.PhotoIndices) {
		return
	}
	basePhoto := a.Photos[r.PhotoIndices[r.BaseFrame]]
	if r.BaseImage != nil && r.basePhotoID == basePhoto.ID {
		return
	}
	if cached, ok := a.previewCacheGet(basePhoto.ID); ok && cached.bitmap != nil {
		r.BaseImage = cached.bitmap
		r.basePhotoID = basePhoto.ID
		return
	}
	if a.Lib == nil || a.Update == nil || basePhoto.IsVideo() {
		r.BaseImage = a.Thumbnails.Bitmap(basePhoto.ID)
		r.basePhotoID = basePhoto.ID
		return
	}
	a.cancelReviewBaseLoad()
	ctx, cancel := context.WithCancel(a.Ctx)
	r.baseCancel = cancel
	targetSide := a.previewTargetSide()
	id := basePhoto.ID
	go func() {
		defer cancel()
		bmp, err := a.readPhotoBitmap(ctx, basePhoto, targetSide)
		if err != nil || bmp == nil {
			return
		}
		a.Update(func() {
			if ctx.Err() != nil || !a.Cull.Review.Active {
				return
			}
			a.previewCachePut(id, bmp, targetSide)
			if a.Cull.Review.BaseFrame >= 0 && a.Cull.Review.BaseFrame < len(a.Cull.Review.PhotoIndices) &&
				a.Photos[a.Cull.Review.PhotoIndices[a.Cull.Review.BaseFrame]].ID == id {
				a.Cull.Review.BaseImage = bmp
				a.Cull.Review.basePhotoID = id
			}
		})
	}()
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
