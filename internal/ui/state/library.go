package state

import (
	"lightdesk/internal/cull"
	"lightdesk/internal/server"
	"maps"
	"path/filepath"
	"slices"
	"sort"
)

func (a *Browser) SetLibrary(result server.Result) {
	if result.Root == "" {
		a.stopLocalWatch()
	}
	a.ClosePreview()
	a.CopyFailures = 0
	a.ResetPreviewCache()
	a.Thumbnails.Reset(a.Ctx)
	a.replaceLibrary(result)
}

func (a *Browser) replaceLibrary(result server.Result) {
	a.UndoStack = nil
	a.Gallery.Drag = nil
	a.stopBurstAnalysis()
	a.Cull.Scores = make(map[string]cull.FrameScore)
	a.Cull.Expanded = make(map[string]bool)
	a.Cull.Groups = nil
	a.Cull.DisplayItems = nil
	a.Cull.LastPickSnap = nil
	a.Root, a.Warnings = result.Root, result.Warnings
	a.Photos, a.ScanWaiting = nil, nil
	a.ScanTotal = 0
	a.Folders = NewFolderNavigation(result.Root, result.Directories)
	a.SelectedDates, a.dateAnchor = nil, ""
	a.Dates = a.Dates[:0]
	a.dateCounts = make(map[string]int)
	a.TotalBytes = 0
	a.Selected = make(map[int]uint64)
	a.SelectedBytes = 0
	a.Gallery.Dates.Y = 0
	a.Filtered = a.Filtered[:0]
	a.Cursor, a.Anchor = -1, -1
	a.Gallery.Scroll.Y = 0
	a.Gallery.LastScrollY = 0
	a.Gallery.ScrollDir = 0
	a.AppendScanPhotos(result.Photos)
}

func (a *Browser) matches(p server.Photo) bool {
	if a.SidebarTab == FoldersTab {
		if folder := a.Folders.Selected; folder != "" && filepath.Dir(p.Path) != folder {
			return false
		}
	} else if len(a.SelectedDates) > 0 && !a.SelectedDates[p.Date] {
		return false
	}
	return a.Kind == AllPhotos || a.Kind == RawPhotos && p.Kind == "RAW" ||
		a.Kind == NonRawPhotos && p.Kind != "RAW" && !p.IsVideo() ||
		a.Kind == Videos && p.IsVideo()
}

func (a *Browser) compareFiltered(i, j int) int {
	order := server.ComparePhotos(a.Photos[i], a.Photos[j])
	if a.Order == "最早优先" {
		return -order
	}
	return order
}

func (a *Browser) ApplyFilters() {
	if a.SimilarResultsActive() {
		a.searchSimilarWithFilters()
		return
	}
	if a.ContentResultsActive() {
		a.searchWithFilters(false)
		return
	}
	a.applyBrowseFilters()
}

func (a *Browser) applyBrowseFilters() {
	a.Filtered = a.Filtered[:0]
	for i, p := range a.Photos {
		if a.matches(p) {
			a.Filtered = append(a.Filtered, i)
		}
	}
	slices.SortFunc(a.Filtered, a.compareFiltered)
	a.Cursor, a.Anchor = -1, -1
	a.Gallery.Scroll.Y = 0
	a.Gallery.LastScrollY = 0
	a.Gallery.ScrollDir = 0
	if a.BurstModeActive() {
		a.RebuildBurstGroups()
		a.StartBurstAnalysis()
	}
}

func (a *Browser) AppendScanPhotos(photos []server.Photo) {
	if len(photos) == 0 {
		return
	}
	if a.Gallery.Drag != nil {
		a.ScanWaiting = append(a.ScanWaiting, photos...)
		return
	}
	start := len(a.Photos)
	a.Photos = append(a.Photos, photos...)
	var matches []int
	contentResults := a.ContentResultsActive()
	for i, p := range photos {
		a.dateCounts[p.Date]++
		if p.Path != "" {
			a.Folders.Counts[filepath.Dir(p.Path)]++
		}
		a.TotalBytes += p.Size
		if !contentResults && a.matches(p) {
			matches = append(matches, start+i)
		}
	}
	a.Dates = a.Dates[:0]
	for day, count := range a.dateCounts {
		a.Dates = append(a.Dates, DateGroup{day, count})
	}
	sort.Slice(a.Dates, func(i, j int) bool { return a.Dates[i].Date > a.Dates[j].Date })

	if len(matches) == 0 {
		return
	}
	slices.SortFunc(matches, a.compareFiltered)
	old := a.Filtered
	if len(old) == 0 || a.compareFiltered(old[len(old)-1], matches[0]) <= 0 {
		a.Filtered = append(old, matches...)
		if a.BurstModeActive() {
			a.RebuildBurstGroups()
			a.StartBurstAnalysis()
		}
		return
	}
	out := a.filterScratch[:0]
	i, j := 0, 0
	for i < len(old) && j < len(matches) {
		if a.compareFiltered(old[i], matches[j]) <= 0 {
			out = append(out, old[i])
			i++
		} else {
			out = append(out, matches[j])
			j++
		}
	}
	out = append(out, old[i:]...)
	out = append(out, matches[j:]...)
	if a.Cursor >= 0 {
		a.Cursor = slices.Index(out, old[a.Cursor])
	}
	if a.Anchor >= 0 {
		a.Anchor = slices.Index(out, old[a.Anchor])
	}
	if a.Preview.Open {
		a.Preview.At = slices.Index(out, a.Preview.Photo)
	}
	if a.Gallery.Scroll.Y > 0 && len(old) > 0 {
		grid := a.GridLayout(a.Gallery.Width, a.GalleryTopInset())
		stride := grid.RowStride()
		first := max(0, int((a.Gallery.Scroll.Y-grid.Top)/stride)) * grid.Cols
		if first < len(old) {
			pos := slices.Index(out, old[first])
			a.Gallery.Scroll.Y += float32(pos/grid.Cols-first/grid.Cols) * stride
		}
	}
	a.Filtered, a.filterScratch = out, old[:0]
	if a.BurstModeActive() {
		a.RebuildBurstGroups()
		a.StartBurstAnalysis()
	}
}

func (a *Browser) SnapshotLibrary() func() {
	previous := server.Result{Root: a.Root, Photos: a.Photos, Warnings: a.Warnings}
	folders := a.Folders
	dates, anchor, chosen := maps.Clone(a.SelectedDates), a.dateAnchor, maps.Clone(a.Selected)
	bytes := a.SelectedBytes
	scroll, datesScroll := a.Gallery.Scroll.Y, a.Gallery.Dates.Y
	return func() {
		a.SetLibrary(previous)
		a.Folders = folders
		a.SelectedDates, a.dateAnchor = dates, anchor
		a.Selected, a.SelectedBytes = chosen, bytes
		a.ApplyFilters()
		a.Gallery.Scroll.Y, a.Gallery.Dates.Y = scroll, datesScroll
	}
}

func (a *Browser) GalleryCount() int {
	if a.SystemAlbumLoading() {
		return 0
	}
	if a.BurstModeActive() {
		return len(a.Cull.DisplayItems)
	}
	if !a.ContentResultsActive() && !a.HasSidebarFilter() && a.Kind == AllPhotos {
		return max(a.ScanTotal, len(a.Filtered))
	}
	return len(a.Filtered)
}
