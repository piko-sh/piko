// Copyright 2026 PolitePixels Limited
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

// This project stands against fascism, authoritarianism, and all forms of
// oppression. We built this to empower people, not to enable those who would
// strip others of their rights and dignity.

package coordinator_domain

import (
	"container/list"
	"sync"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
)

const (
	// defaultEntryResultCacheLimit bounds the number of per-entry annotation results kept.
	defaultEntryResultCacheLimit = 4096

	// DefaultEntryResultCacheBytes limits the estimated memory used by cached annotation
	// results.
	DefaultEntryResultCacheBytes = 1 << 30

	// EditorEntryResultCacheBytes limits the estimated memory used by an editor's cached
	// annotation results, which the language server keeps alongside its open documents.
	EditorEntryResultCacheBytes = 256 << 20

	// entryResultBaseBytes estimates the memory of an entry and its annotation result before
	// their trees, strings and maps.
	entryResultBaseBytes = 1 << 10

	// templateNodeBytes estimates the memory of one annotated template node with its
	// attributes, expressions and annotations.
	templateNodeBytes = 1 << 10

	// diagnosticBytes estimates the memory of one diagnostic.
	diagnosticBytes = 256

	// entryResultVersionsKept retains the current and previous results per component so an
	// undo can reuse the previous result.
	entryResultVersionsKept = 2
)

// entryResult holds an immutable annotation for reuse by full builds with the same type
// surface.
//
// The key identifies the type surface. The entry retains neither editor scopes nor type
// facts.
type entryResult struct {
	// result is the component's final annotation result, shared read-only.
	result *annotator_dto.AnnotationResult

	// styleDigests maps each stylesheet the component imported through CSS @import to the
	// content hash it was built from.
	styleDigests map[string]string

	// assetIdentities maps each static asset file the component's annotation checked to the
	// identity it had then, so a missing or added asset invalidates the entry.
	assetIdentities map[string]string

	// shortScopeID is the deterministic short scope token assigned to this component.
	shortScopeID string

	// closureFingerprint digests the short scope tokens of this component's import closure.
	closureFingerprint string

	// diagnostics holds the component's own annotation diagnostics, shared read-only.
	diagnostics []*ast_domain.Diagnostic

	// pureRenderSummary holds a bounded syntactic pure-value expression summary of the
	// component's side-effect-free Render Response fields, or nil when unavailable.
	pureRenderSummary *annotator_dto.PureRenderSummary

	// renderPurity holds strictly syntactic purity facts for the component's Render
	// function.
	renderPurity annotator_dto.RenderPurityFacts

	// clientRuntimeActive reports whether the project activated the client runtime when this
	// entry was annotated.
	clientRuntimeActive bool
}

// entryResultCacheItem is one list element of the cache.
type entryResultCacheItem struct {
	// entry is the cached result.
	entry *entryResult

	// key is the entry-result key the item is stored under.
	key string

	// size is the entry's estimated memory in bytes.
	size int64
}

// entryResultCache is a bounded LRU of per-entry annotation results keyed by
// entryResultKeys.
type entryResultCache struct {
	// entries maps keys to their list elements under mu.
	entries map[string]*list.Element

	// order lists the items, most recently used first, under mu.
	order *list.List

	// surfaces keeps the module package surfaces of recent type builds for the keys.
	surfaces *packageSurfaceMemo

	// projectComponents maps each project's root to the component count of its last full
	// build, under mu.
	projectComponents map[string]int

	// limit is the largest number of entries kept.
	limit int

	// ceiling is the limit the cache was created with. The fitted limit never exceeds it.
	ceiling int

	// maxBytes bounds the estimated memory of the entries kept.
	maxBytes int64

	// totalBytes tracks the estimated memory of cached entries under mu.
	totalBytes int64

	// mu guards entries, order, projectComponents, limit and totalBytes.
	mu sync.Mutex
}

// newEntryResultCache creates an empty cache.
//
// Takes limit (int) which bounds the number of entries. A value below one uses the
// default.
// Takes maxBytes (int64) which bounds the estimated memory of the entries. A value below
// one uses DefaultEntryResultCacheBytes.
//
// Returns *entryResultCache which is ready for use.
func newEntryResultCache(limit int, maxBytes int64) *entryResultCache {
	if limit < 1 {
		limit = defaultEntryResultCacheLimit
	}
	if maxBytes < 1 {
		maxBytes = DefaultEntryResultCacheBytes
	}
	return &entryResultCache{
		entries:           make(map[string]*list.Element),
		order:             list.New(),
		surfaces:          newPackageSurfaceMemo(),
		projectComponents: make(map[string]int),
		limit:             limit,
		ceiling:           limit,
		maxBytes:          maxBytes,
		totalBytes:        0,
		mu:                sync.Mutex{},
	}
}

// fitToProject bounds the cache to entryResultVersionsKept results per component of every
// project built, recording a project's component count from its full build and evicting
// the least recently used entries beyond the new limit.
//
// A full build reads every entry it serves, so the current results are the most recently
// used and survive the eviction. Older results go first.
//
// Takes projectRoot (string) which identifies the project.
// Takes components (int) which is the project's component count. Zero or less is ignored.
//
// Concurrency: Safe for concurrent use.
func (c *entryResultCache) fitToProject(projectRoot string, components int) {
	if c == nil || components < 1 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.projectComponents[projectRoot] = components
	total := 0
	for _, count := range c.projectComponents {
		total += count
	}
	c.limit = min(max(total*entryResultVersionsKept, 1), c.ceiling)
	c.evictBeyondBoundsLocked()
}

// get returns the entry stored under key.
//
// Takes key (string) which is the entry-result key.
//
// Returns *entryResult which is the cached entry on a hit.
// Returns bool which is false on a miss.
//
// Concurrency: Safe for concurrent use.
func (c *entryResultCache) get(key string) (*entryResult, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	element, ok := c.entries[key]
	if !ok {
		return nil, false
	}
	item, ok := element.Value.(*entryResultCacheItem)
	if !ok || item.entry == nil {
		c.removeLocked(element)
		return nil, false
	}
	c.order.MoveToFront(element)
	return item.entry, true
}

// contains reports whether an entry is stored under key, without changing its recency.
//
// Takes key (string) which is the entry-result key.
//
// Returns bool which is true when the cache holds the key.
//
// Concurrency: Safe for concurrent use.
func (c *entryResultCache) contains(key string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	_, ok := c.entries[key]
	return ok
}

// put caches an entry and evicts the least recently used entries until both limits hold.
//
// If the entry alone exceeds the byte limit, the key is removed from the cache.
//
// Takes key (string) which is the entry-result key.
// Takes entry (*entryResult) which must not be written to afterwards.
//
// Concurrency: Safe for concurrent use. The entry is measured outside the lock.
func (c *entryResultCache) put(key string, entry *entryResult) {
	size := entryResultBytes(key, entry)
	c.mu.Lock()
	defer c.mu.Unlock()
	if element, ok := c.entries[key]; ok {
		c.removeLocked(element)
	}
	if size > c.maxBytes {
		return
	}
	c.entries[key] = c.order.PushFront(&entryResultCacheItem{entry: entry, key: key, size: size})
	c.totalBytes += size
	c.evictBeyondBoundsLocked()
}

// clear removes every entry. A nil cache is a no-op.
//
// Concurrency: Safe for concurrent use.
func (c *entryResultCache) clear() {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.entries = make(map[string]*list.Element)
	c.order.Init()
	c.projectComponents = make(map[string]int)
	c.limit = c.ceiling
	c.totalBytes = 0
}

// size returns the number of entries.
//
// Returns int which is the entry count.
//
// Concurrency: Safe for concurrent use.
func (c *entryResultCache) size() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.order.Len()
}

// evictBeyondBoundsLocked removes the least recently used entries until both the entry
// and byte limits hold. The caller holds mu.
func (c *entryResultCache) evictBeyondBoundsLocked() {
	for c.order.Len() > 0 && (c.order.Len() > c.limit || c.totalBytes > c.maxBytes) {
		c.removeLocked(c.order.Back())
	}
}

// removeLocked removes one element. The caller holds mu.
//
// Takes element (*list.Element) which is removed.
func (c *entryResultCache) removeLocked(element *list.Element) {
	if element == nil {
		return
	}
	if item, ok := element.Value.(*entryResultCacheItem); ok {
		delete(c.entries, item.key)
		c.totalBytes -= item.size
	}
	c.order.Remove(element)
}

// WithEntryResultCacheBytes limits the estimated memory used by cached annotation
// results.
//
// Takes limit (int64) which sets the byte limit when positive.
//
// Returns CoordinatorOption which sets the bound.
func WithEntryResultCacheBytes(limit int64) CoordinatorOption {
	return func(o *coordinatorOptions) {
		if limit > 0 {
			o.entryResultCacheBytes = limit
		}
	}
}

// entryResultBytes estimates the memory used by a cached entry, including its template
// nodes.
//
// Takes key (string) which is the entry-result key.
// Takes entry (*entryResult) which is measured, never written.
//
// Returns int64 which is the estimate in bytes.
func entryResultBytes(key string, entry *entryResult) int64 {
	size := int64(entryResultBaseBytes + len(key))
	if entry == nil {
		return size
	}
	if result := entry.result; result != nil {
		for range result.AnnotatedAST.Nodes() {
			size += templateNodeBytes
		}
		size += int64(len(result.StyleBlock) + len(result.ClientScript))
	}
	for path, digest := range entry.styleDigests {
		size += int64(len(path) + len(digest))
	}
	for path, identity := range entry.assetIdentities {
		size += int64(len(path) + len(identity))
	}
	return size + int64(len(entry.diagnostics))*diagnosticBytes
}
