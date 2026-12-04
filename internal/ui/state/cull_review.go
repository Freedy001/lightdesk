package state

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/egoist/mygo/ui"
	"lightdesk/internal/cull"
)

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
