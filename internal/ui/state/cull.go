package state

import (
	"context"
	"time"

	"lightdesk/internal/cull"
	"lightdesk/internal/ui/usersettings"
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

// SetCullConfig updates burst culling preferences, persists them, and smoothly morphs active burst groups.
func (a *Browser) SetCullConfig(cfg cull.Config) {
	cfg.Normalize()
	a.Cull.Config = cfg
	if a.Cull.configFile != "" {
		if err := usersettings.WriteJSON(a.Cull.configFile, cfg, "  "); err != nil {
			a.Status = "无法保存选片配置 · " + err.Error()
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
