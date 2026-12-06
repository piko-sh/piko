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
	"sync/atomic"
)

// TypeLayerStats counts the layered type store's resident state and work, so tests and
// gates can prove sharing without timings.
type TypeLayerStats struct {
	// Stores counts the resident external type stores, one per store key.
	Stores int

	// StorePackages counts the external packages resident across every store.
	StorePackages int

	// Views counts the resident base views.
	Views int

	// ModuleMemoEntries counts the resident module-layer encodings.
	ModuleMemoEntries int

	// ViewIndexPartialBuilds counts index partials (implementations, type hierarchy,
	// workspace symbols) built over a base view. Each view builds each partial once.
	ViewIndexPartialBuilds int64

	// ModuleIndexPartialBuilds counts index partials built for a build's module layer.
	ModuleIndexPartialBuilds int64

	// StoreSegmentsLoaded counts persisted store segments admitted from the provider.
	StoreSegmentsLoaded int64

	// StoreSegmentsSaved counts store segments handed to the provider.
	StoreSegmentsSaved int64

	// ModuleSegmentCompactions counts compactions of superseded module segments.
	ModuleSegmentCompactions int64
}

// typeLayerCounters holds the atomic counters behind TypeLayerStats.
type typeLayerCounters struct {
	// viewPartialBuilds counts index partials built over base views.
	viewPartialBuilds atomic.Int64

	// modulePartialBuilds counts index partials built over module layers.
	modulePartialBuilds atomic.Int64

	// segmentsLoaded counts admitted persisted store segments.
	segmentsLoaded atomic.Int64

	// segmentsSaved counts store segments handed to the provider.
	segmentsSaved atomic.Int64

	// segmentsCompacted counts module segment compactions.
	segmentsCompacted atomic.Int64
}

// countPartialBuild records one index partial built over a layer of the given kind.
//
// Takes kind (typeLayerKind) which is the kind of the layer the partial covers.
func (c *typeLayerCounters) countPartialBuild(kind typeLayerKind) {
	if c == nil {
		return
	}
	if kind == layerBaseView || kind == layerLiteStandardLibrary {
		c.viewPartialBuilds.Add(1)
		return
	}
	c.modulePartialBuilds.Add(1)
}

// LayerStats returns the layered type store's counters.
//
// Returns TypeLayerStats which holds the counts so far.
//
// Concurrency: Holds layerMu while reading the store, views and module memo.
func (m *TypeBuilder) LayerStats() TypeLayerStats {
	m.layerMu.Lock()
	defer m.layerMu.Unlock()
	return TypeLayerStats{
		Stores:                   len(m.store.shards),
		StorePackages:            m.store.packageCount(),
		Views:                    len(m.views.views),
		ModuleMemoEntries:        m.moduleMemo.len(),
		ViewIndexPartialBuilds:   m.layerCounters.viewPartialBuilds.Load(),
		ModuleIndexPartialBuilds: m.layerCounters.modulePartialBuilds.Load(),
		StoreSegmentsLoaded:      m.layerCounters.segmentsLoaded.Load(),
		StoreSegmentsSaved:       m.layerCounters.segmentsSaved.Load(),
		ModuleSegmentCompactions: m.layerCounters.segmentsCompacted.Load(),
	}
}
