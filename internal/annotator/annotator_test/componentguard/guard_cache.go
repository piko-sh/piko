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

package componentguard

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"sync"

	"piko.sh/piko/internal/annotator/annotator_dto"
)

// componentCache is the component cache contract the guard decorates.
type componentCache interface {
	// GetOrSet returns the cached component for key, loading it on a miss.
	//
	// Takes key (string) which identifies the component.
	// Takes loader (func(ctx context.Context) (*annotator_dto.ParsedComponent, error)) which
	// parses the component on a miss.
	//
	// Returns *annotator_dto.ParsedComponent which is the shared component.
	// Returns error when the loader fails.
	GetOrSet(
		ctx context.Context,
		key string,
		loader func(ctx context.Context) (*annotator_dto.ParsedComponent, error),
	) (*annotator_dto.ParsedComponent, error)

	// Clear removes every entry.
	Clear(ctx context.Context)

	// Sweep keeps what sweep returns for each entry, removing an entry for nil.
	//
	// Takes sweep (func(key string, component *annotator_dto.ParsedComponent)
	// *annotator_dto.ParsedComponent) which receives each entry's key and component.
	Sweep(ctx context.Context, sweep func(key string, component *annotator_dto.ParsedComponent) *annotator_dto.ParsedComponent)
}

// Cache decorates a component cache and records the fingerprint of every component as it
// is inserted, so Changed can report the components written after they were shared.
type Cache struct {
	// inner is the decorated cache.
	inner componentCache

	// recorded maps each inserted component to its part fingerprints at insertion, under mu.
	recorded map[*annotator_dto.ParsedComponent]map[string]uint64

	// mu guards recorded.
	mu sync.Mutex
}

// NewCache wraps a component cache with the guard.
//
// Takes inner (componentCache) which is the cache to decorate.
//
// Returns *Cache which records every inserted component.
func NewCache(inner componentCache) *Cache {
	return &Cache{inner: inner, recorded: make(map[*annotator_dto.ParsedComponent]map[string]uint64), mu: sync.Mutex{}}
}

// GetOrSet delegates to the decorated cache and fingerprints a freshly loaded component
// before it is returned to any caller.
//
// Takes key (string) which identifies the component.
// Takes loader (func(ctx context.Context) (*annotator_dto.ParsedComponent, error)) which
// parses the component on a miss.
//
// Returns *annotator_dto.ParsedComponent which is the shared component.
// Returns error when the loader fails.
//
// Concurrency: Safe for concurrent use. The record table is guarded by a mutex.
func (c *Cache) GetOrSet(
	ctx context.Context,
	key string,
	loader func(ctx context.Context) (*annotator_dto.ParsedComponent, error),
) (*annotator_dto.ParsedComponent, error) {
	return c.inner.GetOrSet(ctx, key, func(loadCtx context.Context) (*annotator_dto.ParsedComponent, error) {
		component, err := loader(loadCtx)
		if component != nil && err == nil {
			c.record(component)
		}
		return component, err
	})
}

// Clear clears the underlying cache while keeping recorded components available for
// mutation checks.
func (c *Cache) Clear(ctx context.Context) {
	c.inner.Clear(ctx)
}

// Sweep records the replacements returned by sweep and retains earlier components for
// mutation checks.
//
// Takes sweep (func(key string, component *annotator_dto.ParsedComponent)
// *annotator_dto.ParsedComponent) which receives each entry's key and component.
//
// Concurrency: Safe for concurrent use. The record table is guarded by a mutex.
func (c *Cache) Sweep(ctx context.Context, sweep func(key string, component *annotator_dto.ParsedComponent) *annotator_dto.ParsedComponent) {
	c.inner.Sweep(ctx, func(key string, component *annotator_dto.ParsedComponent) *annotator_dto.ParsedComponent {
		kept := sweep(key, component)
		if kept != nil && kept != component {
			c.record(kept)
		}
		return kept
	})
}

// Recorded returns how many components the guard has recorded.
//
// Returns int which is the count.
//
// Concurrency: Safe for concurrent use.
func (c *Cache) Recorded() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.recorded)
}

// Changed lists the recorded components with a field written since insertion.
//
// Returns []string which lists each changed component with its source path and changed
// field paths, in sorted order.
//
// Concurrency: Safe for concurrent use.
func (c *Cache) Changed() []string {
	c.mu.Lock()
	recorded := make(map[*annotator_dto.ParsedComponent]map[string]uint64, len(c.recorded))
	maps.Copy(recorded, c.recorded)
	c.mu.Unlock()
	var changed []string
	for component, recordedParts := range recorded {
		var fields []string
		for name, fingerprint := range Parts(component) {
			if recordedParts[name] != fingerprint {
				fields = append(fields, name)
			}
		}
		if len(fields) > 0 {
			slices.Sort(fields)
			changed = append(changed, fmt.Sprintf("%s: %v", component.SourcePath, fields))
		}
	}
	slices.Sort(changed)
	return changed
}

// record saves a component's fingerprints for later mutation checks.
//
// Takes component (*annotator_dto.ParsedComponent) which is the component to record.
//
// Concurrency: Safe for concurrent use.
func (c *Cache) record(component *annotator_dto.ParsedComponent) {
	parts := Parts(component)
	c.mu.Lock()
	c.recorded[component] = parts
	c.mu.Unlock()
}
