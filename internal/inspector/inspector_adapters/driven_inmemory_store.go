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
	"io/fs"
	"maps"
	"slices"
	"strings"
	"time"

	"piko.sh/piko/internal/inspector/inspector_domain"
	"piko.sh/piko/internal/inspector/inspector_dto"
)

var (
	_ inspector_domain.TypeStoreProvider = (*InMemoryProvider)(nil)
)

// LoadStoreSegments returns the in-memory segments of an external type store, sorted by
// name.
//
// Takes storeKey (string) which identifies the store.
//
// Returns []inspector_domain.TypeStoreSegment which holds copies of the segment entries.
// Returns error when the provider is set to fail.
//
// Concurrency: Segment reads share the provider's read lock.
func (p *InMemoryProvider) LoadStoreSegments(_ context.Context, storeKey string) ([]inspector_domain.TypeStoreSegment, error) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	if p.err != nil {
		return nil, p.err
	}
	prefix := typeStoreFilePrefix + storeKey + "-"
	segments := make([]inspector_domain.TypeStoreSegment, 0)
	for _, name := range slices.Sorted(maps.Keys(p.segments)) {
		if !strings.HasPrefix(name, prefix) {
			continue
		}
		entry := p.segments[name]
		segments = append(segments, inspector_domain.TypeStoreSegment{Entry: &entry, Packages: nil, SavedAt: time.Unix(0, p.segmentSaves[name]), Name: name})
	}
	return segments, nil
}

// SaveStoreSegment keeps a segment in memory.
//
// Takes storeKey (string) which identifies the store.
// Takes entry (inspector_dto.TypeCacheEntry) which holds the packages.
//
// Returns string which is the segment's name.
// Returns error when the provider is set to fail.
//
// Concurrency: Segment updates take the provider's write lock.
func (p *InMemoryProvider) SaveStoreSegment(_ context.Context, storeKey string, entry inspector_dto.TypeCacheEntry) (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.err != nil {
		return "", p.err
	}
	entry.StoreKey = storeKey
	name := typeStoreSegmentFileName(storeKey, entry)
	p.saves++
	p.segments[name] = entry
	p.segmentSaves[name] = p.saves
	return name, nil
}

// InvalidateStoreSegment removes a segment.
//
// Takes name (string) which identifies the segment.
//
// Returns error when the provider is set to fail.
//
// Concurrency: Segment updates take the provider's write lock.
func (p *InMemoryProvider) InvalidateStoreSegment(_ context.Context, name string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.err != nil {
		return p.err
	}
	delete(p.segments, name)
	delete(p.segmentSaves, name)
	return nil
}

// LoadStoreSegment returns one in-memory segment by name.
//
// Takes name (string) which identifies the segment.
//
// Returns inspector_domain.TypeStoreSegment which holds a copy of the segment entry.
// Returns error when the provider is set to fail or holds no segment of that name.
//
// Concurrency: Segment reads share the provider's read lock.
func (p *InMemoryProvider) LoadStoreSegment(_ context.Context, name string) (inspector_domain.TypeStoreSegment, error) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	if p.err != nil {
		return inspector_domain.TypeStoreSegment{}, p.err
	}
	entry, ok := p.segments[name]
	if !ok {
		return inspector_domain.TypeStoreSegment{}, fmt.Errorf("type store segment %s: %w", name, fs.ErrNotExist)
	}
	return inspector_domain.TypeStoreSegment{Entry: &entry, Packages: nil, SavedAt: time.Unix(0, p.segmentSaves[name]), Name: name}, nil
}

// RemoveSupersededStoreSegment removes a segment unless it was saved again since it was
// loaded.
//
// Takes segment (inspector_domain.TypeStoreSegment) which is the segment as it was
// loaded.
//
// Returns error when the provider is set to fail.
//
// Concurrency: Segment updates take the provider's write lock.
func (p *InMemoryProvider) RemoveSupersededStoreSegment(_ context.Context, segment inspector_domain.TypeStoreSegment) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.err != nil {
		return p.err
	}
	if saved, ok := p.segmentSaves[segment.Name]; !ok || saved != segment.SavedAt.UnixNano() {
		return nil
	}
	delete(p.segments, segment.Name)
	delete(p.segmentSaves, segment.Name)
	return nil
}
