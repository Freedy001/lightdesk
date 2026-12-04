package thumbnails

import (
	"context"
	"io"
	"sync"

	"github.com/egoist/mygo/ui"
	_ "golang.org/x/image/tiff" // Register TIFF for the MyGo bitmap decoder.
	"lightdesk/internal/platform"
	"lightdesk/internal/library"
)

const (
	// DefaultMaxBytes bounds total decoded RGBA pixel memory retained in RAM.
	// At 256px (~175KB/img) this holds ~1,500 thumbnails; at 384px ~680; at 512px ~380.
	DefaultMaxBytes int64 = 256 << 20
	// DefaultMaxItems caps cache entries even for tiny images or failed markers.
	DefaultMaxItems = 2500
	// DefaultGridSide is the default longest-edge target when callers omit a size.
	DefaultGridSide = library.GridThumbnailCacheSide
)

// Item holds a decoded thumbnail bitmap (nil if decoding failed).
type Item struct {
	Bitmap *ui.Bitmap
}

type cacheEntry struct {
	id      string
	item    Item
	bytes   int64
	maxSide int
	prev    *cacheEntry
	next    *cacheEntry
}

type thumbJob struct {
	photo   library.Photo
	maxSide int
}

type thumbResult struct {
	id      string
	bitmap  *ui.Bitmap
	maxSide int
}

type inFlightJob struct {
	cancel   context.CancelFunc
	maxSide  int
	seq      uint64
	canceled bool
}

type runState struct {
	ctx    context.Context
	cancel context.CancelFunc

	mu           sync.Mutex
	queue        []thumbJob
	inFlight     map[string]inFlightJob
	completed    []thumbResult
	flushPending bool
	workers      int
	jobSeq       uint64
	lib          *library.Library
	update       func(func())
	notify       chan struct{}
}

func (r *runState) wakeAllLocked() {
	close(r.notify)
	r.notify = make(chan struct{})
}

// Cache loads and caches grid thumbnails using an independent concurrent worker
// pool, viewport-first priority queue, per-request cancellation, coalesced UI
// commits, and an O(1) memory-budgeted LRU cache.
type Cache struct {
	MaxBytes int64
	MaxItems int

	// UI-thread-only LRU state (accessed without locks during view rendering).
	items      map[string]*cacheEntry
	head, tail *cacheEntry
	totalBytes int64
	pinned     map[string]struct{}

	run *runState
}

// Reset cancels in-flight loads, stops old workers, and clears all cached thumbnails.
func (c *Cache) Reset(parent context.Context) {
	if c.run != nil && c.run.cancel != nil {
		c.run.cancel()
	}
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithCancel(parent)
	c.run = &runState{
		ctx:      ctx,
		cancel:   cancel,
		inFlight: make(map[string]inFlightJob),
		notify:   make(chan struct{}),
	}
	c.items = make(map[string]*cacheEntry)
	c.pinned = make(map[string]struct{})
	c.head, c.tail = nil, nil
	c.totalBytes = 0
}

// Lookup returns the cached thumbnail item for photo ID, if ready.
func (c *Cache) Lookup(id string) (Item, bool) {
	if e, ok := c.items[id]; ok {
		return e.item, true
	}
	return Item{}, false
}

// Bitmap returns the cached bitmap for photo ID, or nil if absent/failed.
func (c *Cache) Bitmap(id string) *ui.Bitmap {
	if e, ok := c.items[id]; ok {
		return e.item.Bitmap
	}
	return nil
}

// Put stores a pre-decoded bitmap for id (used by tests and in-app file moves).
func (c *Cache) Put(id string, bitmap *ui.Bitmap) {
	if c.items == nil {
		c.items = make(map[string]*cacheEntry)
	}
	side := DefaultGridSide
	if bitmap != nil {
		w, h := bitmap.Size()
		side = max(side, max(w, h))
	}
	c.putEntry(id, bitmap, side)
	c.evict()
}

// Retry removes a failed marker so a visible tile is requested on the next frame.
func (c *Cache) Retry(id string) {
	if entry := c.items[id]; entry != nil && entry.item.Bitmap == nil {
		c.removeEntry(entry)
	}
}

// Flush synchronously commits any background-decoded thumbnails already waiting
// in the completed batch onto the UI-thread map so the current frame sees them
// without waiting an extra display refresh.
func (c *Cache) Flush() {
	run := c.run
	if run == nil {
		return
	}
	run.mu.Lock()
	if len(run.completed) == 0 {
		run.mu.Unlock()
		return
	}
	batch := run.completed
	run.completed = nil
	run.mu.Unlock()

	if run.ctx.Err() != nil {
		return
	}
	for _, res := range batch {
		c.putEntry(res.id, res.bitmap, res.maxSide)
	}
	c.evict()
}

// Request ensures visible photos have thumbnails queued up to workers concurrency.
func (c *Cache) Request(visible []library.Photo, workers int, lib *library.Library, update func(func())) {
	c.RequestGrid(visible, nil, DefaultGridSide, workers, lib, update)
}

// RequestGrid queues visible photos at highest priority followed by prefetch photos
// at target maxSide, cancels in-flight loads outside the active window, and drives
// an independent background worker pool decoupled from display VSync.
func (c *Cache) RequestGrid(visible, prefetch []library.Photo, maxSide, workers int, lib *library.Library, update func(func())) {
	run := c.run
	if run == nil || run.ctx.Err() != nil || lib == nil || update == nil {
		return
	}
	// Commit anything already finished before checking hits and building the queue.
	c.Flush()

	if maxSide <= 0 {
		maxSide = DefaultGridSide
	}
	if workers < 1 {
		workers = 1
	}

	if c.pinned == nil {
		c.pinned = make(map[string]struct{}, len(visible))
	} else {
		clear(c.pinned)
	}

	// Touch prefetch hits first so visible hits always end up newest at the LRU head.
	active := make(map[string]int, len(visible)+len(prefetch))
	desired := make([]thumbJob, 0, len(visible)+len(prefetch))

	for _, photo := range visible {
		id := photo.ID
		c.pinned[id] = struct{}{}
		if _, dup := active[id]; dup {
			continue
		}
		active[id] = maxSide
		if e, ok := c.items[id]; ok && e.maxSide >= maxSide {
			continue
		}
		desired = append(desired, thumbJob{photo: photo, maxSide: maxSide})
	}
	for _, photo := range prefetch {
		id := photo.ID
		if _, dup := active[id]; dup {
			continue
		}
		active[id] = maxSide
		if e, ok := c.items[id]; ok {
			c.moveToFront(e)
			if e.maxSide >= maxSide {
				continue
			}
		}
		desired = append(desired, thumbJob{photo: photo, maxSide: maxSide})
	}
	for _, photo := range visible {
		if e, ok := c.items[photo.ID]; ok {
			c.moveToFront(e)
		}
	}
	c.evict()

	run.mu.Lock()
	run.lib = lib
	run.update = update

	// Cancel any in-flight decode that scrolled out of visible+prefetch or needs higher resolution.
	for id, task := range run.inFlight {
		needSide, keep := active[id]
		if (!keep || task.maxSide < needSide) && !task.canceled {
			task.canceled = true
			run.inFlight[id] = task
			task.cancel()
		}
	}

	// Build freshly prioritized queue (visible first, then prefetch), skipping active
	// in-flight work or items that just landed in run.completed before we acquired mu.
	if len(desired) == 0 {
		run.queue = nil
		run.mu.Unlock()
		return
	}
	var pendingDone map[string]int
	if len(run.completed) > 0 {
		pendingDone = make(map[string]int, len(run.completed))
		for _, res := range run.completed {
			if res.maxSide > pendingDone[res.id] {
				pendingDone[res.id] = res.maxSide
			}
		}
	}
	queue := make([]thumbJob, 0, len(desired))
	for _, job := range desired {
		if cur, busy := run.inFlight[job.photo.ID]; busy && !cur.canceled && cur.maxSide >= job.maxSide {
			continue
		}
		if doneSide := pendingDone[job.photo.ID]; doneSide >= job.maxSide {
			continue
		}
		queue = append(queue, job)
	}
	run.queue = queue

	if len(run.queue) > 0 {
		needWorkers := min(workers, len(run.queue)+len(run.inFlight))
		for run.workers < needWorkers {
			run.workers++
			go c.workerLoop(run)
		}
		run.wakeAllLocked()
	}
	run.mu.Unlock()
}

func (c *Cache) workerLoop(run *runState) {
	for {
		run.mu.Lock()
		if run.ctx.Err() != nil {
			run.workers--
			run.mu.Unlock()
			return
		}

		var job thumbJob
		found := false
		for len(run.queue) > 0 {
			cand := run.queue[0]
			run.queue[0] = thumbJob{}
			run.queue = run.queue[1:]
			if cur, busy := run.inFlight[cand.photo.ID]; busy && !cur.canceled && cur.maxSide >= cand.maxSide {
				continue
			}
			job = cand
			found = true
			break
		}
		if !found {
			run.queue = nil
			waitCh := run.notify
			run.mu.Unlock()
			select {
			case <-waitCh:
			case <-run.ctx.Done():
				run.mu.Lock()
				run.workers--
				run.mu.Unlock()
				return
			}
			continue
		}

		jobCtx, jobCancel := context.WithCancel(run.ctx)
		run.jobSeq++
		seq := run.jobSeq
		run.inFlight[job.photo.ID] = inFlightJob{
			cancel:  jobCancel,
			maxSide: job.maxSide,
			seq:     seq,
		}
		lib := run.lib
		update := run.update
		run.mu.Unlock()

		bitmap, _ := ReadGridSized(jobCtx, lib, job.photo, job.maxSide)
		canceled := jobCtx.Err() != nil
		jobCancel()

		run.mu.Lock()
		cur, current := run.inFlight[job.photo.ID]
		current = current && cur.seq == seq
		if current {
			delete(run.inFlight, job.photo.ID)
		}
		triggerFlush := false
		if current && !cur.canceled && !canceled && run.ctx.Err() == nil {
			run.completed = append(run.completed, thumbResult{
				id:      job.photo.ID,
				bitmap:  bitmap,
				maxSide: job.maxSide,
			})
			if !run.flushPending && update != nil {
				run.flushPending = true
				triggerFlush = true
			}
		}
		run.mu.Unlock()

		if triggerFlush {
			update(func() {
				c.drainCompleted(run)
			})
		}
	}
}

func (c *Cache) drainCompleted(run *runState) {
	run.mu.Lock()
	batch := run.completed
	run.completed = nil
	run.flushPending = false
	run.mu.Unlock()

	if c.run != run || run.ctx.Err() != nil {
		return
	}
	for _, res := range batch {
		c.putEntry(res.id, res.bitmap, res.maxSide)
	}
	c.evict()
}

func (c *Cache) maxBytesLimit() int64 {
	if c.MaxBytes > 0 {
		return c.MaxBytes
	}
	return DefaultMaxBytes
}

func (c *Cache) maxItemsLimit() int {
	if c.MaxItems > 0 {
		return c.MaxItems
	}
	return DefaultMaxItems
}

func bitmapBytes(bmp *ui.Bitmap) int64 {
	if bmp == nil {
		return 64
	}
	w, h := bmp.Size()
	if w <= 0 || h <= 0 {
		return 64
	}
	return int64(w) * int64(h) * 4
}

func (c *Cache) putEntry(id string, bmp *ui.Bitmap, maxSide int) {
	if c.items == nil {
		c.items = make(map[string]*cacheEntry)
	}
	size := bitmapBytes(bmp)
	if e, ok := c.items[id]; ok {
		// Never downgrade an already-decoded higher-resolution bitmap.
		if e.item.Bitmap != nil && (bmp == nil || maxSide < e.maxSide) {
			c.moveToFront(e)
			return
		}
		c.totalBytes += size - e.bytes
		e.item.Bitmap = bmp
		e.bytes = size
		e.maxSide = maxSide
		c.moveToFront(e)
		return
	}
	e := &cacheEntry{
		id:      id,
		item:    Item{Bitmap: bmp},
		bytes:   size,
		maxSide: maxSide,
	}
	c.items[id] = e
	c.totalBytes += size
	c.pushFront(e)
}

func (c *Cache) pushFront(e *cacheEntry) {
	e.prev = nil
	e.next = c.head
	if c.head != nil {
		c.head.prev = e
	} else {
		c.tail = e
	}
	c.head = e
}

func (c *Cache) moveToFront(e *cacheEntry) {
	if e == c.head {
		return
	}
	if e.prev != nil {
		e.prev.next = e.next
	}
	if e.next != nil {
		e.next.prev = e.prev
	} else {
		c.tail = e.prev
	}
	c.pushFront(e)
}

func (c *Cache) removeEntry(e *cacheEntry) {
	if e.prev != nil {
		e.prev.next = e.next
	} else {
		c.head = e.next
	}
	if e.next != nil {
		e.next.prev = e.prev
	} else {
		c.tail = e.prev
	}
	e.prev, e.next = nil, nil
	c.totalBytes -= e.bytes
	delete(c.items, e.id)
}

func (c *Cache) evict() {
	maxBytes := c.maxBytesLimit()
	maxItems := c.maxItemsLimit()
	for e := c.tail; e != nil && (c.totalBytes > maxBytes || len(c.items) > maxItems); {
		prev := e.prev
		if _, pinned := c.pinned[e.id]; !pinned {
			c.removeEntry(e)
		}
		e = prev
	}
}

// ReadGrid loads a grid-sized thumbnail bitmap for photo at DefaultGridSide.
func ReadGrid(ctx context.Context, lib *library.Library, photo library.Photo) (*ui.Bitmap, error) {
	return ReadGridSized(ctx, lib, photo, DefaultGridSide)
}

// ReadGridSized loads a grid thumbnail bitmap bounded by maxSide using the
// unified disk-cached native decode path.
func ReadGridSized(ctx context.Context, lib *library.Library, photo library.Photo, maxSide int) (*ui.Bitmap, error) {
	if maxSide <= 0 {
		maxSide = DefaultGridSide
	}
	if photo.AssetID != "" {
		return ReadSystemBitmap(ctx, photo.AssetID, maxSide, nil)
	}
	rgba, err := lib.GridThumbnail(ctx, photo.ID, maxSide)
	if err != nil {
		return nil, err
	}
	return ui.NewBitmap(rgba), nil
}

// ReadBitmap loads and scales a preview bitmap from lib.
func ReadBitmap(ctx context.Context, lib *library.Library, id string, maxSide int) (*ui.Bitmap, error) {
	if rgba, err := lib.DecodePreview(ctx, id, maxSide); err != nil {
		return nil, err
	} else if rgba != nil {
		return ui.NewBitmap(rgba), nil
	}
	f, err := lib.OpenPreview(ctx, id)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(f)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return ui.DecodeBitmapScaled(data, maxSide)
}

// ReadSystemBitmap decodes a PhotoKit result without writing it to the disk cache.
func ReadSystemBitmap(ctx context.Context, assetID string, maxSide int, progress func(float64)) (*ui.Bitmap, error) {
	data, err := platform.SystemPhotoImage(ctx, assetID, maxSide, progress)
	if err != nil {
		return nil, err
	}
	return ui.DecodeBitmapScaled(data, maxSide)
}
