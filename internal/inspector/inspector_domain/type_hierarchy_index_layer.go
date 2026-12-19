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
	"sync"
)

// selfHierarchy resolves and caches the embedded types in a layer.
//
// The first successful lookup fixes the index for the layer's lifetime. External layers
// share the index across builds.
//
// Takes lookup (PackageSet) which resolves the definitions of embedded types.
//
// Returns *TypeHierarchyIndex which is shared and must not be modified.
// Returns error when the scan or wait for a shared result fails.
func (l *TypeLayer) selfHierarchy(ctx context.Context, lookup PackageSet) (*TypeHierarchyIndex, error) {
	return l.partials.hierarchy.get(ctx, func(ctx context.Context) (*TypeHierarchyIndex, error) {
		index := newEmptyTypeHierarchyIndex()
		index.addPackages(l.packages.All(ctx), lookupInSet(ctx, lookup))
		if err := materialisationCause(ctx); err != nil {
			return nil, err
		}
		l.partials.counters.countPartialBuild(l.kind)
		return index, nil
	})
}

// typeHierarchyIndex combines supertype and subtype relationships from the view and
// module layers, sorting merged subtype lists.
//
// Takes merged (PackageSet) which resolves the module layer's embedded types.
//
// Returns *TypeHierarchyIndex which answers hierarchy lookups.
// Returns error when the context ends before every package is scanned.
func (q *querierLayers) typeHierarchyIndex(ctx context.Context, merged PackageSet) (*TypeHierarchyIndex, error) {
	viewHierarchy, err := q.view.selfHierarchy(ctx, q.view.packages)
	if err != nil {
		return nil, err
	}
	moduleHierarchy, err := q.module.selfHierarchy(ctx, merged)
	if err != nil {
		return nil, err
	}
	composed := newEmptyTypeHierarchyIndex()
	for _, part := range []*TypeHierarchyIndex{viewHierarchy, moduleHierarchy} {
		for key, embedded := range part.typeToEmbedded {
			composed.typeToEmbedded[key] = append(composed.typeToEmbedded[key], embedded...)
		}
		for key, embedders := range part.embeddedToTypes {
			composed.embeddedToTypes[key] = append(composed.embeddedToTypes[key], embedders...)
		}
	}
	composed.sortSubtypes()
	return composed, nil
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
