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
	"sync"

	"piko.sh/piko/internal/inspector/inspector_dto"
)

// selfHierarchy resolves a layer's type embeddings once against the supplied lookup.
// External layers share their result across builds.
//
// Takes lookup (*inspector_dto.TypeData) which resolves embedded types' definitions. The
// first call's lookup is used for the layer's lifetime.
//
// Returns *TypeHierarchyIndex which must not be modified.
func (l *TypeLayer) selfHierarchy(lookup *inspector_dto.TypeData) *TypeHierarchyIndex {
	l.partials.hierarchyOnce.Do(func() {
		index := newEmptyTypeHierarchyIndex()
		index.addPackages(l.packages, lookup)
		l.partials.hierarchy = index
		l.partials.counters.countPartialBuild(l.kind)
	})
	return l.partials.hierarchy
}

// typeHierarchyIndex combines supertype and subtype relationships from the view and
// module layers, sorting merged subtype lists.
//
// Takes merged (*inspector_dto.TypeData) which resolves the module layer's embedded
// types.
//
// Returns *TypeHierarchyIndex which answers hierarchy lookups.
func (q *querierLayers) typeHierarchyIndex(merged *inspector_dto.TypeData) *TypeHierarchyIndex {
	composed := newEmptyTypeHierarchyIndex()
	for _, part := range []*TypeHierarchyIndex{q.view.selfHierarchy(q.view.typeData()), q.module.selfHierarchy(merged)} {
		for key, embedded := range part.typeToEmbedded {
			composed.typeToEmbedded[key] = append(composed.typeToEmbedded[key], embedded...)
		}
		for key, embedders := range part.embeddedToTypes {
			composed.embeddedToTypes[key] = append(composed.embeddedToTypes[key], embedders...)
		}
	}
	composed.sortSubtypes()
	return composed
}

// newEmptyTypeHierarchyIndex creates an index with no embeddings.
//
// Returns *TypeHierarchyIndex which is empty.
func newEmptyTypeHierarchyIndex() *TypeHierarchyIndex {
	return &TypeHierarchyIndex{
		typeToEmbedded:  make(map[string][]EmbeddedTypeInfo),
		embeddedToTypes: make(map[string][]EmbedderInfo),
		mu:              sync.RWMutex{},
	}
}
