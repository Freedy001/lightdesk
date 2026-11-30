package thumbnails

import (
	"context"
	"io"

	"github.com/egoist/mygo/ui"
	_ "golang.org/x/image/tiff" // Register TIFF for the MyGo bitmap decoder.
	"lightdesk/internal/server"
)

// Item holds a decoded thumbnail bitmap (nil if decoding failed) and LRU stamp.
type Item struct {
	Bitmap *ui.Bitmap
	used   uint64
}

// Cache loads and caches grid thumbnails with bounded concurrency and LRU eviction.
type Cache struct {
	ctx     context.Context
	cancel  context.CancelFunc
	items   map[string]Item
	loading map[string]bool
	frame   uint64
}

// Reset cancels in-flight loads and clears all cached thumbnails.
func (c *Cache) Reset(parent context.Context) {
	if c.cancel != nil {
		c.cancel()
	}
	c.ctx, c.cancel = context.WithCancel(parent)
	c.items = make(map[string]Item)
	c.loading = make(map[string]bool)
}

// Lookup returns the cached thumbnail item for photo ID, if ready.
func (c *Cache) Lookup(id string) (Item, bool) {
	item, ok := c.items[id]
	return item, ok
}

// Bitmap returns the cached bitmap for photo ID, or nil if absent/failed.
func (c *Cache) Bitmap(id string) *ui.Bitmap {
	return c.items[id].Bitmap
}

// Put stores a pre-decoded bitmap for id (useful in tests).
func (c *Cache) Put(id string, bitmap *ui.Bitmap) {
	if c.items == nil {
		c.items = make(map[string]Item)
	}
	c.items[id] = Item{Bitmap: bitmap, used: c.frame}
}

// Request ensures visible photos have thumbnails queued up to workers concurrency
// and evicts least-recently-used entries beyond the cache limit.
func (c *Cache) Request(visible []server.Photo, workers int, lib *server.Library, update func(func())) {
	if c.ctx == nil {
		return
	}
	c.frame++
	for _, photo := range visible {
		id := photo.ID
		if item, ok := c.items[id]; ok {
			item.used = c.frame
			c.items[id] = item
			continue
		}
		// Limit background work to thumbnails around the viewport.
		if len(c.loading) >= workers || c.loading[id] {
			continue
		}
		c.loading[id] = true
		ctx := c.ctx
		go func() {
			bitmap, _ := ReadGrid(ctx, lib, photo)
			update(func() {
				if ctx.Err() == nil {
					delete(c.loading, id)
					c.items[id] = Item{Bitmap: bitmap, used: c.frame}
				}
			})
		}()
	}
	for limit := max(96, len(visible)*2); len(c.items) > limit; {
		var oldest string
		for id, item := range c.items {
			if oldest == "" || item.used < c.items[oldest].used {
				oldest = id
			}
		}
		delete(c.items, oldest)
	}
}

// ReadGrid loads a grid-sized thumbnail bitmap for photo.
func ReadGrid(ctx context.Context, lib *server.Library, photo server.Photo) (*ui.Bitmap, error) {
	const maxSide = 512
	if photo.Kind != "JPEG" {
		return ReadBitmap(ctx, lib, photo.ID, maxSide)
	}
	thumbnail, err := lib.JPEGThumbnail(ctx, photo.ID, maxSide)
	if err != nil {
		return nil, err
	}
	return ui.NewBitmap(thumbnail), nil
}

// ReadBitmap loads and scales a preview bitmap from lib.
func ReadBitmap(ctx context.Context, lib *server.Library, id string, maxSide int) (*ui.Bitmap, error) {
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
