package ui

import (
	"bytes"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"

	"github.com/egoist/mygo/ui"
)

const (
	imageCacheDefaultEntries = 48
	imageCacheDefaultBytes   = int64(64 << 20)
)

type imageCacheEntry struct {
	bm   *ui.Bitmap
	size int64
}

// imageCache is a bounded LRU cache for decoded chat/terminal images.
// Entries are evicted when either the entry count or the estimated byte
// budget is exceeded so long conversations cannot grow memory forever.
type imageCache struct {
	maxEntries int
	maxBytes   int64
	entries    map[string]*imageCacheEntry
	order      []string // least recent first, most recent last
	bytes      int64
}

func newImageCache(maxEntries int, maxBytes int64) *imageCache {
	if maxEntries <= 0 {
		maxEntries = imageCacheDefaultEntries
	}
	if maxBytes <= 0 {
		maxBytes = imageCacheDefaultBytes
	}
	return &imageCache{
		maxEntries: maxEntries,
		maxBytes:   maxBytes,
		entries:    map[string]*imageCacheEntry{},
	}
}

func (c *imageCache) touch(key string) {
	for i, k := range c.order {
		if k == key {
			c.order = append(c.order[:i], c.order[i+1:]...)
			c.order = append(c.order, key)
			return
		}
	}
}

func (c *imageCache) get(key string) *ui.Bitmap {
	e := c.entries[key]
	if e == nil {
		return nil
	}
	c.touch(key)
	return e.bm
}

func (c *imageCache) remove(key string) {
	e := c.entries[key]
	if e == nil {
		return
	}
	delete(c.entries, key)
	c.bytes -= e.size
	if c.bytes < 0 {
		c.bytes = 0
	}
	for i, k := range c.order {
		if k == key {
			c.order = append(c.order[:i], c.order[i+1:]...)
			break
		}
	}
}

func (c *imageCache) put(key string, bm *ui.Bitmap, size int64) bool {
	if bm == nil {
		return false
	}
	if size < 1 {
		size = 1
	}
	c.remove(key)
	if size > c.maxBytes {
		return false
	}
	for len(c.entries) >= c.maxEntries || c.bytes+size > c.maxBytes {
		if len(c.order) == 0 {
			return false
		}
		c.remove(c.order[0])
	}
	c.entries[key] = &imageCacheEntry{bm: bm, size: size}
	c.order = append(c.order, key)
	c.bytes += size
	return true
}

func (c *imageCache) clear() {
	c.entries = map[string]*imageCacheEntry{}
	c.order = nil
	c.bytes = 0
}

func (c *imageCache) stats() (entries int, bytes int64) {
	return len(c.entries), c.bytes
}

// imageCacheCost estimates one bitmap's memory footprint from the encoded
// dimensions, falling back to the encoded size for formats the standard
// library cannot inspect (WebP/BMP).
func imageCacheCost(raw []byte) int64 {
	if cfg, _, err := image.DecodeConfig(bytes.NewReader(raw)); err == nil {
		cost := int64(cfg.Width) * int64(cfg.Height) * 4
		if cost > int64(len(raw)) {
			return cost
		}
	}
	if len(raw) < 1 {
		return 1
	}
	return int64(len(raw))
}
