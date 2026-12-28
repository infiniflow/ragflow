//
//  Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
//
//  Licensed under the Apache License, Version 2.0 (the "License");
//  you may not use this file except in compliance with the License.
//  You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
//  Unless required by applicable law or agreed to in writing, software
//  distributed under the License is distributed on an "AS IS" BASIS,
//  WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
//  See the License for the specific language governing permissions and
//  limitations under the License.
//

package util

import (
	"container/list"
	"image"
	"math"
	"sync"

	"ragflow/internal/common"
)

// pageCacheEntry pairs a page number with its rendered bitmap and a reference
// count for storage in the LRU list.
type pageCacheEntry struct {
	pn    int
	img   image.Image
	bytes int64
	ref   int
}

// PageCache is a concurrency-safe bounded LRU of rendered page bitmaps with
// reference counting. Eviction only drops ref==0 pages, so an in-flight crop
// can never lose a page it still holds a reference to. Concurrent loads of the
// same page are serialized so workers share the loaded bitmap.
type PageCache struct {
	loading  [64]sync.Mutex
	mu       sync.Mutex
	ll       *list.List // front = most-recently-used; element value = pageCacheEntry
	items    map[int]*list.Element
	cap      int
	maxBytes int64
	bytes    int64 // bitmap bytes of every retained page, in use or not
}

// NewPageCache bounds rendered PDF pages by the configured count and byte limits.
// A positive window further limits retained pages for sequential readers.
func NewPageCache(window int) *PageCache {
	capacity := pageCacheLimit()
	if window > 0 {
		capacity = min(capacity, window)
	}
	return newPageCache(capacity, pageCacheBytes())
}

// newPageCache returns a cache that retains at most capacity pages and
// maxBytes of page bitmaps. A capacity below 1 is clamped to 1. A page larger
// than maxBytes is still served to the workers that hold it, and dropped as
// soon as the last one releases it.
func newPageCache(capacity int, maxBytes int64) *PageCache {

	if capacity < 1 {
		capacity = 1
	}
	return &PageCache{
		ll:       list.New(),
		items:    make(map[int]*list.Element),
		cap:      capacity,
		maxBytes: maxBytes,
	}
}

// imageBytes returns the memory held by a rendered page bitmap, counted at 4
// bytes per pixel (the RGBA layout the page renderers produce).
func imageBytes(img image.Image) int64 {
	b := img.Bounds()
	return int64(b.Dx()) * int64(b.Dy()) * 4
}

// Acquire returns the cached or freshly rendered image for pn and marks it
// referenced. The caller must call Release(pn) once cropping from pn is done.
// render is invoked outside the lock on a miss, so the CGO pdfium render is
// never serialized by the cache mutex. Concurrent misses of the same page
// share one load. A hit is served without taking the page's load stripe, so it
// never waits for an unrelated page that hashes to the same stripe.
func (c *PageCache) Acquire(render func(int) (image.Image, bool), pn int) (image.Image, bool) {
	// Fast path: a cached page only needs the cache mutex. Taking the load
	// stripe here would make a hit wait behind an unrelated page's render.
	c.mu.Lock()
	if img, ok := c.lookupLocked(pn); ok {
		c.mu.Unlock()
		return img, true
	}
	c.mu.Unlock()

	load := &c.loading[uint(pn)%uint(len(c.loading))]
	load.Lock()
	defer load.Unlock()

	// Another worker may have loaded the page while this one waited for the
	// stripe; recheck before paying for a render.
	c.mu.Lock()
	if img, ok := c.lookupLocked(pn); ok {
		c.mu.Unlock()
		return img, true
	}
	c.mu.Unlock()

	img, ok := render(pn)
	if !ok {
		return nil, false
	}

	size := imageBytes(img)
	c.mu.Lock()
	el := c.ll.PushFront(pageCacheEntry{pn: pn, img: img, bytes: size, ref: 1})
	c.items[pn] = el
	c.bytes += size
	c.evictLocked()
	c.mu.Unlock()
	return img, true
}

// lookupLocked returns pn's bitmap and marks it referenced. Caller must hold
// c.mu.
func (c *PageCache) lookupLocked(pn int) (image.Image, bool) {
	el, ok := c.items[pn]
	if !ok {
		return nil, false
	}
	e := el.Value.(pageCacheEntry)
	e.ref++
	el.Value = e
	c.ll.MoveToFront(el)
	return e.img, true
}

// Release marks pn as no longer needed by the caller. It becomes a candidate
// for LRU eviction; an in-flight ref never drops to 0 while a worker still
// holds it.
func (c *PageCache) Release(pn int) {
	c.mu.Lock()
	if el, ok := c.items[pn]; ok {
		e := el.Value.(pageCacheEntry)
		if e.ref > 0 {
			e.ref--
		}
		el.Value = e
		c.evictLocked()
	}
	c.mu.Unlock()
}

// evictLocked drops least-recently-used pages whose ref is 0 until the cache
// is within both its page and byte caps. Caller must hold c.mu. It never
// evicts a page still referenced by an in-flight worker, so eviction stops
// early (never over-shrinks) only when every retained page is in use.
func (c *PageCache) evictLocked() {
	for c.ll.Len() > c.cap || c.bytes > c.maxBytes {
		var victim *list.Element
		for e := c.ll.Back(); e != nil; e = e.Prev() {
			if e.Value.(pageCacheEntry).ref == 0 {
				victim = e
				break
			}
		}
		if victim == nil {
			return // all retained pages are in use; cannot shrink further
		}
		e := victim.Value.(pageCacheEntry)
		c.ll.Remove(victim)
		delete(c.items, e.pn)
		c.bytes -= e.bytes
	}
}

// pageCacheLimit bounds the shared rendered-page cache so cropping a very long
// PDF does not retain every page bitmap for the whole document. 64 pages is
// enough to cover near-term reuse within a contiguous page window; override
// with RAGFLOW_PAGE_CACHE_LIMIT.
func pageCacheLimit() int {
	if n := common.GetEnvInt("RAGFLOW_PAGE_CACHE_LIMIT", 0); n > 0 {
		return n
	}
	return 64
}

// pageCacheBytes bounds the bitmap memory of the shared rendered-page cache.
// At 216 DPI an A4 page is ~18 MB but an A0 sheet is ~290 MB, so 64 A0 pages
// would retain ~18 GB under the page cap alone. 1 GiB still covers ~59 A4
// pages; override (in MiB) with RAGFLOW_PAGE_CACHE_MB.
func pageCacheBytes() int64 {
	if n := common.GetEnvInt("RAGFLOW_PAGE_CACHE_MB", 0); n > 0 && n <= math.MaxInt64>>20 {
		return int64(n) << 20
	}
	return 1 << 30
}
