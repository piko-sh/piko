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

package inspector_adapters

import (
	"context"
	"fmt"
	"sync"

	"piko.sh/piko/internal/inspector/inspector_domain"
	"piko.sh/piko/internal/inspector/inspector_dto"
)

// InMemoryProvider is a TypeData cache that stores data in memory. It is primarily used
// for testing and development purposes.
type InMemoryProvider struct {
	// err is an optional error returned by all operations; used in tests to simulate error
	// conditions.
	err error

	// data holds cached entries, keyed by cache key string.
	data map[string]inspector_dto.TypeCacheEntry

	// segments holds external type store segments by segment name.
	segments map[string]inspector_dto.TypeCacheEntry

	// segmentSaves holds each segment's save order, standing in for a save time.
	segmentSaves map[string]int64

	// saves counts segment saves.
	saves int64

	// mu guards the provider's entries, segments, save order and configured error.
	mu sync.RWMutex
}

var (
	_ inspector_domain.TypeDataProvider = (*InMemoryProvider)(nil)
)

// NewInMemoryProvider uses initialData as its backing map, allocating an empty map when
// initialData is nil.
//
// Takes initialData (map[string]inspector_dto.TypeCacheEntry) which provides the initial
// entries to populate the provider.
//
// Returns *InMemoryProvider which is ready for use.
func NewInMemoryProvider(initialData map[string]inspector_dto.TypeCacheEntry) *InMemoryProvider {
	if initialData == nil {
		initialData = make(map[string]inspector_dto.TypeCacheEntry)
	}
	return &InMemoryProvider{
		err:          nil,
		data:         initialData,
		segments:     make(map[string]inspector_dto.TypeCacheEntry),
		segmentSaves: make(map[string]int64),
		saves:        0,
		mu:           sync.RWMutex{},
	}
}

// GetTypeData returns a shallow copy of a cached entry. Nested maps, slices and
// referenced type data remain shared.
//
// Takes cacheKey (string) which identifies the cached entry to retrieve.
//
// Returns *inspector_dto.TypeCacheEntry which holds a copy of the stored entry.
// Returns error when a test error is set or the key is not found.
//
// Concurrency: Safe for concurrent use.
func (p *InMemoryProvider) GetTypeData(_ context.Context, cacheKey string) (*inspector_dto.TypeCacheEntry, error) {
	p.mu.RLock()
	defer p.mu.RUnlock()

	if p.err != nil {
		return nil, p.err
	}

	if entry, ok := p.data[cacheKey]; ok {
		return &entry, nil
	}

	return nil, fmt.Errorf("in-memory cache miss for key: %s", cacheKey)
}

// SaveTypeData stores a shallow copy of the entry under its cache key.
//
// Takes cacheKey (string) which identifies the cache entry.
// Takes entry (inspector_dto.TypeCacheEntry) which is the entry to store.
//
// Returns error when a simulated error has been set on the provider.
//
// Concurrency: Safe for concurrent use.
func (p *InMemoryProvider) SaveTypeData(_ context.Context, cacheKey string, entry inspector_dto.TypeCacheEntry) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.err != nil {
		return p.err
	}

	p.data[cacheKey] = entry
	return nil
}

// InvalidateCache removes the cached TypeData for the given key.
//
// Takes cacheKey (string) which identifies the cache entry to remove.
//
// Returns error when a simulated error is set on the provider.
//
// Safe for concurrent use.
func (p *InMemoryProvider) InvalidateCache(_ context.Context, cacheKey string) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.err != nil {
		return p.err
	}

	delete(p.data, cacheKey)
	return nil
}

// ClearCache removes all cached data from the provider.
//
// Returns error when a test error has been set on the provider.
//
// Safe for concurrent use.
func (p *InMemoryProvider) ClearCache(_ context.Context) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.err != nil {
		return p.err
	}

	p.data = make(map[string]inspector_dto.TypeCacheEntry)
	p.segments = make(map[string]inspector_dto.TypeCacheEntry)
	return nil
}
