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

package inspector_domain

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"time"

	"golang.org/x/tools/go/packages"
	"piko.sh/piko/internal/inspector/inspector_dto"
)

// typeViewCache retains immutable views by store key and closure hash.
//
// Views share package pointers with the store. The builder's layerMu protects the cache.
type typeViewCache struct {
	// views maps view keys to views.
	views map[string]*TypeLayer

	// order lists view keys from least to most recently used.
	order []string

	// maxViews bounds the resident views.
	maxViews int
}

// layerBuildCounts counts the work one layer assembly did.
type layerBuildCounts struct {
	// encoded counts packages encoded for the layer.
	encoded int

	// reused counts packages taken from the store, a cached view or the module memo.
	reused int

	// validateDuration is the time spent validating the newly encoded packages.
	validateDuration time.Duration
}

// newTypeViewCache creates an empty view cache.
//
// Takes maxViews (int) which bounds the resident views.
//
// Returns *typeViewCache which holds no views.
func newTypeViewCache(maxViews int) *typeViewCache {
	return &typeViewCache{views: make(map[string]*TypeLayer), order: nil, maxViews: maxViews}
}

// get returns a cached view and marks it most recently used.
//
// Takes key (string) which identifies the view.
//
// Returns *TypeLayer which is the view.
// Returns bool which is false when the view is not cached.
func (c *typeViewCache) get(key string) (*TypeLayer, bool) {
	view, ok := c.views[key]
	if ok {
		c.touch(key)
	}
	return view, ok
}

// put caches a view and evicts the least recently used views beyond the bound.
//
// Takes key (string) which identifies the view.
// Takes view (*TypeLayer) which is the view to keep.
func (c *typeViewCache) put(key string, view *TypeLayer) {
	c.views[key] = view
	c.touch(key)
	for len(c.order) > max(c.maxViews, 1) {
		evicted := c.order[0]
		c.order = slices.Delete(c.order, 0, 1)
		delete(c.views, evicted)
	}
}

// touch marks a view key most recently used.
//
// Takes key (string) which identifies the view.
func (c *typeViewCache) touch(key string) {
	if index := slices.Index(c.order, key); index >= 0 {
		c.order = slices.Delete(c.order, index, index+1)
	}
	c.order = append(c.order, key)
}

// viewKey identifies a base view.
//
// Takes storeKey (string) which identifies the store.
// Takes closureHash (string) which identifies the closure set.
//
// Returns string which is the view key.
func viewKey(storeKey, closureHash string) string {
	return storeKey + "\x1f" + closureHash
}

// viewFor assembles a type view from the store and cached package encodings.
//
// The store and view cache use layerMu. Different modules can encode concurrently. When
// two builds encode the same package, both views share the first stored encoding.
//
// Takes plan (*layerPlan) which holds the build's external closure.
// Takes layerEncoder (builderLayerEncoder) which encodes missing packages.
//
// Returns *TypeLayer which is the immutable view.
// Returns layerBuildCounts which counts encoded and reused packages.
// Returns error when encoding or validation fails.
func (m *TypeBuilder) viewFor(ctx context.Context, plan *layerPlan, layerEncoder builderLayerEncoder) (*TypeLayer, layerBuildCounts, error) {
	key := viewKey(plan.storeKey, plan.closureHash)
	if err := m.ensureStoreLoaded(ctx, plan.storeKey, plan.modulePaths); err != nil {
		return nil, layerBuildCounts{}, err
	}
	view, found, missing := m.lookupView(key, plan)
	if view != nil {
		return view, layerBuildCounts{encoded: 0, reused: len(plan.externalPaths), validateDuration: 0}, nil
	}

	targets := make([]*packages.Package, 0, len(missing))
	for _, path := range missing {
		targets = append(targets, plan.allPackages[path])
	}
	encoded, err := layerEncoder.encodeLayerPackages(ctx, plan.allPackages, targets)
	if err != nil {
		return nil, layerBuildCounts{}, fmt.Errorf("encoding external packages: %w", err)
	}
	validateStart := time.Now()
	if err := validateEncodedPackages(encoded); err != nil {
		return nil, layerBuildCounts{}, err
	}
	validateDuration := time.Since(validateStart)

	absent := make([]string, 0)
	for _, path := range missing {
		if _, ok := encoded[path]; !ok {
			absent = append(absent, path)
		}
	}

	viewPackages := make(map[string]*inspector_dto.Package, len(plan.externalPaths))
	for path, pkg := range found {
		if pkg != nil {
			viewPackages[path] = pkg
		}
	}
	view, segment := m.addToStore(key, plan, encoded, absent, viewPackages)
	m.store.save(ctx, segment)
	return view, layerBuildCounts{encoded: len(targets), reused: len(found), validateDuration: validateDuration}, nil
}

// lookupView returns a cached view, or what the store holds of the view's packages.
//
// Takes key (string) which identifies the view.
// Takes plan (*layerPlan) which holds the build's external closure.
//
// Returns *TypeLayer which is the cached view, or nil.
// Returns map[string]*inspector_dto.Package which maps the held paths to their encodings
// when the view is not cached.
// Returns []string which lists the paths the store lacks.
//
// Concurrency: Holds layerMu.
func (m *TypeBuilder) lookupView(key string, plan *layerPlan) (*TypeLayer, map[string]*inspector_dto.Package, []string) {
	m.layerMu.Lock()
	defer m.layerMu.Unlock()
	if view, ok := m.views.get(key); ok {
		return view, nil, nil
	}
	found, missing := m.store.lookup(plan.storeKey, plan.externalPaths)
	return nil, found, missing
}

// addToStore adds newly encoded external packages to the store and caches the view made
// of the held packages and the store's encodings of the new ones.
//
// Takes key (string) which identifies the view.
// Takes plan (*layerPlan) which holds the build's store key and module root.
// Takes encoded (map[string]*inspector_dto.Package) which holds the new encodings.
// Takes absent ([]string) which lists packages that encoded to nothing.
// Takes viewPackages (map[string]*inspector_dto.Package) which holds the packages the
// store already held, and receives the new ones.
//
// Returns *TypeLayer which is the cached view.
// Returns pendingSegment which holds the newly stored packages, to save once layerMu is
// released.
//
// Concurrency: Holds layerMu.
func (m *TypeBuilder) addToStore(
	key string,
	plan *layerPlan,
	encoded map[string]*inspector_dto.Package,
	absent []string,
	viewPackages map[string]*inspector_dto.Package,
) (*TypeLayer, pendingSegment) {
	m.layerMu.Lock()
	defer m.layerMu.Unlock()
	segment := m.store.add(plan.storeKey, plan.moduleRoot, encoded, absent)
	held, _ := m.store.lookup(plan.storeKey, slices.Collect(maps.Keys(encoded)))
	for path, pkg := range encoded {
		if canonical := held[path]; canonical != nil {
			pkg = canonical
		}
		viewPackages[path] = pkg
	}
	view := newTypeLayer(layerBaseView, key, viewPackages, m.layerCounters)
	m.views.put(key, view)
	return view, segment
}

// viewFromStore assembles the base view a persisted module entry names, from the store
// alone.
//
// Callers must hold layerMu.
//
// Takes storeKey (string) which identifies the store.
// Takes sortedPaths ([]string) which lists the view's packages in sorted order.
//
// Returns *TypeLayer which is the view, or nil when the store lacks any of the packages
// (the entry is then treated as a cache miss).
func (m *TypeBuilder) viewFromStore(storeKey string, sortedPaths []string) *TypeLayer {
	key := viewKey(storeKey, closureSetHash(sortedPaths))
	if view, ok := m.views.get(key); ok {
		return view
	}
	found, missing := m.store.lookup(storeKey, sortedPaths)
	if len(missing) > 0 {
		return nil
	}
	viewPackages := make(map[string]*inspector_dto.Package, len(found))
	for path, pkg := range found {
		if pkg == nil {
			return nil
		}
		viewPackages[path] = pkg
	}
	view := newTypeLayer(layerBaseView, key, viewPackages, m.layerCounters)
	m.views.put(key, view)
	return view
}
