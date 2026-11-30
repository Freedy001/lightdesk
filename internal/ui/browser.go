package ui

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"a7c-browser/internal/server"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

const (
	defaultSource = "/Volumes/Untitled"
	copyTask      = "复制照片"
)

const (
	allPhotos = iota
	rawPhotos
	jpegPhotos
	otherPhotos
)

type dateGroup struct {
	date  string
	count int
}

type browser struct {
	ctx    context.Context
	lib    *server.Library
	window *mygo.Window
	update func(func())
	jobs   sync.WaitGroup

	root       string
	photos     []server.Photo
	dates      []dateGroup
	dateCounts map[string]int
	totalBytes int64
	warnings   []string
	exiftool   bool
	status     string

	query          string
	selectedDates  map[string]bool
	dateAnchor     string
	kind           int
	order          string
	tileWidth      float64
	filtered       []int
	filterScratch  []int
	scanWaiting    []server.Photo
	scanTotal      int
	selected       map[int]uint64
	selectionSeq   uint64
	selectedBytes  int64
	cursor, anchor int
	gallery        galleryState

	picking  bool
	task     string
	progress server.Progress
	cancel   context.CancelFunc
	stopping bool

	copyQueue   *copyQueue
	resultsOpen bool
	destination string
	byDate      bool
	copyResult  string

	previewOpen   bool
	previewPhoto  int
	previewAt     int
	previewDir    int
	previewImage  *ui.Bitmap
	previewFailed bool
	previewCancel context.CancelFunc
	previewSlot   chan struct{}

	theme      themeMode
	thumbnails thumbnailCache
}

func newBrowser(ctx context.Context, lib *server.Library) *browser {
	return &browser{
		ctx: ctx, lib: lib, exiftool: server.Exiftool() != "",
		tileWidth: 190, order: "最新优先", byDate: true,
		selected: make(map[int]uint64), cursor: -1, anchor: -1,
		previewSlot: make(chan struct{}, 1),
	}
}

func (a *browser) setLibrary(result server.Result) {
	a.closePreview()
	a.gallery.drag = nil
	a.root, a.warnings = result.Root, result.Warnings
	a.photos, a.scanWaiting = nil, nil
	a.scanTotal = 0
	a.selectedDates, a.dateAnchor = nil, ""
	a.dates = a.dates[:0]
	a.dateCounts = make(map[string]int)
	a.totalBytes = 0
	a.selected = make(map[int]uint64)
	a.selectedBytes = 0
	a.gallery.dates.Y = 0
	a.filtered = a.filtered[:0]
	a.cursor, a.anchor = -1, -1
	a.gallery.scroll.Y = 0
	a.thumbnails.reset(a.ctx)
	a.appendScanPhotos(result.Photos)
}

func (a *browser) matches(p server.Photo, query string) bool {
	return (len(a.selectedDates) == 0 || a.selectedDates[p.Date]) &&
		(a.kind == allPhotos || a.kind == rawPhotos && p.Kind == "RAW" ||
			a.kind == jpegPhotos && p.Kind == "JPEG" ||
			a.kind == otherPhotos && p.Kind != "RAW" && p.Kind != "JPEG") &&
		(query == "" || strings.Contains(strings.ToLower(p.Name), query))
}

func (a *browser) compareFiltered(i, j int) int {
	order := server.ComparePhotos(a.photos[i], a.photos[j])
	if a.order == "最早优先" {
		return -order
	}
	return order
}

func (a *browser) applyFilters() {
	a.filtered = a.filtered[:0]
	query := strings.ToLower(strings.TrimSpace(a.query))
	for i, p := range a.photos {
		if a.matches(p, query) {
			a.filtered = append(a.filtered, i)
		}
	}
	slices.SortFunc(a.filtered, a.compareFiltered)
	a.cursor, a.anchor = -1, -1
	a.gallery.scroll.Y = 0
}

func (a *browser) appendScanPhotos(photos []server.Photo) {
	if len(photos) == 0 {
		return
	}
	if a.gallery.drag != nil {
		a.scanWaiting = append(a.scanWaiting, photos...)
		return
	}
	start := len(a.photos)
	a.photos = append(a.photos, photos...)
	var matches []int
	query := strings.ToLower(strings.TrimSpace(a.query))
	for i, p := range photos {
		a.dateCounts[p.Date]++
		a.totalBytes += p.Size
		if a.matches(p, query) {
			matches = append(matches, start+i)
		}
	}
	a.dates = a.dates[:0]
	for day, count := range a.dateCounts {
		a.dates = append(a.dates, dateGroup{day, count})
	}
	sort.Slice(a.dates, func(i, j int) bool { return a.dates[i].date > a.dates[j].date })

	if len(matches) == 0 {
		return
	}
	slices.SortFunc(matches, a.compareFiltered)
	old := a.filtered
	if len(old) == 0 || a.compareFiltered(old[len(old)-1], matches[0]) <= 0 {
		a.filtered = append(old, matches...)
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
	if a.cursor >= 0 {
		a.cursor = slices.Index(out, old[a.cursor])
	}
	if a.anchor >= 0 {
		a.anchor = slices.Index(out, old[a.anchor])
	}
	if a.previewOpen {
		a.previewAt = slices.Index(out, a.previewPhoto)
	}
	if a.gallery.scroll.Y > 0 && len(old) > 0 {
		grid := a.gridLayout(a.gallery.width, a.galleryTopInset())
		stride := grid.h + galleryGap
		first := max(0, int((a.gallery.scroll.Y-grid.top)/stride)) * grid.cols
		if first < len(old) {
			pos := slices.Index(out, old[first])
			a.gallery.scroll.Y += float32(pos/grid.cols-first/grid.cols) * stride
		}
	}
	a.filtered, a.filterScratch = out, old[:0]
}

func (a *browser) selectDate(date string, mods ui.Modifiers) {
	multi := mods&(ui.Cmd|ui.Ctrl) != 0
	switch {
	case date == "":
		a.selectedDates, a.dateAnchor = nil, ""
	case mods&ui.Shift != 0 && a.dateAnchor != "":
		if !multi || a.selectedDates == nil {
			a.selectedDates = make(map[string]bool)
		}
		start, end := min(date, a.dateAnchor), max(date, a.dateAnchor)
		for _, group := range a.dates {
			if group.date >= start && group.date <= end {
				a.selectedDates[group.date] = true
			}
		}
	case multi:
		if a.selectedDates[date] {
			delete(a.selectedDates, date)
		} else {
			if a.selectedDates == nil {
				a.selectedDates = make(map[string]bool)
			}
			a.selectedDates[date] = true
		}
		a.dateAnchor = date
	default:
		a.selectedDates, a.dateAnchor = map[string]bool{date: true}, date
	}
	a.applyFilters()
}

func (a *browser) clearSelection() {
	clear(a.selected)
	a.selectedBytes = 0
}

func (a *browser) isSelected(i int) bool { return a.selected[i] != 0 }

func (a *browser) setSelected(i int, on bool) {
	if a.isSelected(i) == on {
		return
	}
	if on {
		a.selectionSeq++
		a.selected[i] = a.selectionSeq
		a.selectedBytes += a.photos[i].Size
	} else {
		delete(a.selected, i)
		a.selectedBytes -= a.photos[i].Size
	}
}

func (a *browser) selectAll() {
	for _, i := range a.filtered {
		a.setSelected(i, true)
	}
}

func (a *browser) selectPhoto(i int, mods ui.Modifiers) {
	multi := mods&(ui.Cmd|ui.Ctrl) != 0
	switch {
	case mods&ui.Shift != 0 && a.anchor >= 0:
		if !multi {
			a.clearSelection()
		}
		for j := min(a.anchor, i); j <= max(a.anchor, i); j++ {
			a.setSelected(a.filtered[j], true)
		}
	case multi:
		id := a.filtered[i]
		a.setSelected(id, !a.isSelected(id))
		a.anchor = i
	default:
		a.clearSelection()
		a.setSelected(a.filtered[i], true)
		a.anchor = i
	}
	a.cursor = i
}

func (a *browser) openSelection() {
	var first uint64
	var photo int
	for i, seq := range a.selected {
		if first == 0 || seq < first {
			first, photo = seq, i
		}
	}
	if first != 0 {
		a.openPreview(photo, slices.Index(a.filtered, photo))
	}
}

func (a *browser) pickFolder(source bool, onDestination func()) {
	if a.task != "" || a.picking {
		return
	}
	a.picking = true
	win := a.window
	options := mygo.OpenDialogOptions{Parent: win, Directory: true}
	if source {
		options.Title, options.DefaultPath = "选择相机磁盘或照片文件夹", "/Volumes"
		if a.root != "" {
			options.DefaultPath = a.root
		}
	} else {
		options.Title, options.DefaultPath = "选择复制目标文件夹", a.destination
		options.CreateDirectories = true
	}
	go func() {
		paths, err := mygo.Dialog.Open(options)
		a.update(func() {
			a.picking = false
			switch {
			case err != nil:
				a.status = err.Error()
			case len(paths) > 0 && source:
				a.scan(paths[0])
			case len(paths) > 0:
				a.destination = paths[0]
				if onDestination != nil {
					onDestination()
				}
			}
		})
	}()
}

func (a *browser) scan(root string) {
	if root == "" {
		a.pickFolder(true, nil)
		return
	}
	var pending struct {
		sync.Mutex
		photos []server.Photo
		total  int
		posted bool
	}
	var rollback func()
	publish := func(update server.ScanUpdate) {
		pending.Lock()
		pending.photos = append(pending.photos, update.Photos...)
		pending.total = update.Total
		post := !pending.posted
		pending.posted = true
		pending.Unlock()
		if !post {
			return
		}
		a.update(func() {
			pending.Lock()
			batch, total := pending.photos, pending.total
			pending.photos, pending.posted = nil, false
			pending.Unlock()
			if a.stopping {
				return
			}
			if rollback == nil {
				rollback = a.snapshotLibrary()
				a.setLibrary(server.Result{Root: update.Root})
			}
			a.scanTotal = max(0, total)
			a.appendScanPhotos(batch)
			if total >= 0 {
				a.progress = server.Progress{Phase: "读取拍摄日期", Done: len(a.photos) + len(a.scanWaiting), Total: total}
			}
		})
	}
	a.runTask("扫描照片", func(ctx context.Context, report func(server.Progress)) func() {
		result, err := a.lib.ScanWithUpdates(ctx, root, func(p server.Progress) {
			if p.Total == 0 {
				report(p)
			}
		}, publish)
		return func() {
			a.scanTotal = 0
			if err != nil {
				if rollback != nil {
					rollback()
				}
				a.status = errorText(err)
				return
			}
			if rollback == nil || len(a.photos)+len(a.scanWaiting) != len(result.Photos) {
				a.setLibrary(result)
			} else {
				a.warnings = result.Warnings
			}
			a.status = fmt.Sprintf("扫描完成 · %d 张照片", len(result.Photos))
			if result.CacheHits > 0 {
				a.status += fmt.Sprintf(" · 复用 %d 张缓存", result.CacheHits)
			}
		}
	})
}

func (a *browser) snapshotLibrary() func() {
	previous := server.Result{Root: a.root, Photos: a.photos, Warnings: a.warnings}
	dates, anchor, chosen := maps.Clone(a.selectedDates), a.dateAnchor, maps.Clone(a.selected)
	bytes := a.selectedBytes
	scroll, datesScroll := a.gallery.scroll.Y, a.gallery.dates.Y
	return func() {
		a.setLibrary(previous)
		a.selectedDates, a.dateAnchor = dates, anchor
		a.selected, a.selectedBytes = chosen, bytes
		a.applyFilters()
		a.gallery.scroll.Y, a.gallery.dates.Y = scroll, datesScroll
	}
}

func (a *browser) runTask(phase string, run func(context.Context, func(server.Progress)) func()) {
	if a.task != "" || a.picking {
		return
	}
	ctx, cancel := context.WithCancel(a.ctx)
	a.task, a.cancel, a.stopping = phase, cancel, false
	a.progress, a.status = server.Progress{Phase: phase}, ""
	a.jobs.Go(func() {
		defer cancel()
		var last time.Time
		finish := run(ctx, func(p server.Progress) {
			now := time.Now()
			if now.Sub(last) >= 60*time.Millisecond {
				last = now
				a.update(func() { a.progress = p })
			}
		})
		a.update(func() {
			a.task, a.cancel, a.stopping = "", nil, false
			finish()
		})
	})
}

func (a *browser) cancelTask() {
	if a.cancel != nil {
		a.cancel()
		a.stopping = true
	}
}

func errorText(err error) string {
	if errors.Is(err, context.Canceled) {
		return "操作已取消"
	}
	return err.Error()
}

func formatBytes(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.2f GB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	default:
		return fmt.Sprintf("%.0f KB", float64(n)/(1<<10))
	}
}
