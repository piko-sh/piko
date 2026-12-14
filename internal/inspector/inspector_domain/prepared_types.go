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

	"piko.sh/piko/internal/inspector/inspector_dto"
)

// PreparedTypes holds the immutable type data and querier for one build. Layered builds
// share their external packages and keep their module packages in a separate layer.
type PreparedTypes struct {
	// packages serves the build's packages, stacked over the layers for a layered build.
	packages PackageSet

	// typeData holds the build's complete type data, given at creation or materialised
	// from packages on first use.
	typeData lazyValue[*inspector_dto.TypeData]

	// querier answers type queries over packages.
	querier *TypeQuerier

	// layers holds the build's layers, or empty for a build of its whole closure.
	layers preparedLayers

	// key is the cache key the build was stored under.
	key string

	// replaceDirectories lists the directories of the replace-target packages a build from
	// source loaded, for the persisted entry.
	replaceDirectories []string

	// stats counts the work the build did.
	stats inspector_dto.BuildStats

	// replaceDirectoriesRecorded is true for a build from source, whose replaceDirectories
	// are known.
	replaceDirectoriesRecorded bool

	// sourcesDiverged is true when the loader read a user Go file from disk with content
	// other than the request's Go source digest covers, so the build answers its request but
	// must not be cached under that digest's key.
	sourcesDiverged bool
}

// newPreparedTypes bundles a build's outputs.
//
// Takes key (string) which is the build's cache key.
// Takes packages (PackageSet) which serves the build's packages.
// Takes typeData (*inspector_dto.TypeData) which is the encoded type data packages was
// built from, or nil to materialise it from packages on first use.
// Takes querier (*TypeQuerier) which queries it.
// Takes stats (inspector_dto.BuildStats) which counts the work the build did.
//
// Returns *PreparedTypes which must not be modified after it is shared.
func newPreparedTypes(key string, packages PackageSet, typeData *inspector_dto.TypeData, querier *TypeQuerier, stats inspector_dto.BuildStats) *PreparedTypes {
	prepared := &PreparedTypes{
		packages:                   packages,
		typeData:                   lazyValue[*inspector_dto.TypeData]{},
		layers:                     preparedLayers{view: nil, module: nil, moduleKeys: nil, storeKey: ""},
		querier:                    querier,
		key:                        key,
		replaceDirectories:         nil,
		stats:                      stats,
		replaceDirectoriesRecorded: false,
		sourcesDiverged:            false,
	}
	if typeData != nil {
		prepared.typeData.preset(typeData)
	}
	return prepared
}

// preparedLayers names a layered build's layers.
type preparedLayers struct {
	// view is the shared base view of the external closure.
	view *TypeLayer

	// module is the build's own module layer.
	module *TypeLayer

	// moduleKeys maps the module layer's packages to their encode memo keys, or nil for a
	// lite build.
	moduleKeys map[string]string

	// storeKey identifies the external type store the view was taken from, or empty for a
	// view that is not backed by the store (the lite standard library).
	storeKey string
}

// newLayeredPreparedTypes bundles a layered build's outputs.
//
// Takes key (string) which is the build's cache key.
// Takes stacked (PackageSet) which composes the layers.
// Takes querier (*TypeQuerier) which queries it.
// Takes stats (inspector_dto.BuildStats) which counts the work the build did.
// Takes layers (preparedLayers) which names the layers.
//
// Returns *PreparedTypes which must not be modified after it is shared.
func newLayeredPreparedTypes(key string, stacked PackageSet, querier *TypeQuerier, stats inspector_dto.BuildStats, layers preparedLayers) *PreparedTypes {
	prepared := newPreparedTypes(key, stacked, nil, querier, stats)
	prepared.layers = layers
	return prepared
}

// Layers returns the build's layers, base view first, or empty for a build of its whole
// closure.
//
// Returns []*TypeLayer which holds the layers. Callers must not modify them.
func (p *PreparedTypes) Layers() []*TypeLayer {
	if p.layers.view == nil || p.layers.module == nil {
		return nil
	}
	return []*TypeLayer{p.layers.view, p.layers.module}
}

// Stats returns the counters of the build that produced these types. A later request
// served from the builder's memory receives the same PreparedTypes and so the same
// counters.
//
// Returns inspector_dto.BuildStats which counts the build's work.
func (p *PreparedTypes) Stats() inspector_dto.BuildStats {
	return p.stats
}

// Key returns the cache key the build was stored under.
//
// Returns string which identifies the build.
func (p *PreparedTypes) Key() string {
	return p.key
}

// Querier returns the querier over the build's type data.
//
// Returns *TypeQuerier which answers type queries.
func (p *PreparedTypes) Querier() *TypeQuerier {
	return p.querier
}

// Packages returns the build's package set, which callers must treat as read-only.
//
// Returns PackageSet which serves the build's packages.
func (p *PreparedTypes) Packages() PackageSet {
	return p.packages
}

// TypeData returns the build's type data and dependencies.
//
// A layered build materialises its packages on demand. Failed attempts can be retried.
//
// Returns *inspector_dto.TypeData which is shared across calls and must not be modified.
// Returns error when materialisation or the wait for a shared result fails.
func (p *PreparedTypes) TypeData(ctx context.Context) (*inspector_dto.TypeData, error) {
	return p.typeData.get(ctx, func(ctx context.Context) (*inspector_dto.TypeData, error) {
		return MaterialiseTypeData(ctx, p.packages)
	})
}
