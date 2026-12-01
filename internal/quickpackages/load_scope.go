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

package quickpackages

import (
	"context"
)

// LoadScope selects which dependency packages a load decodes from export data.
type LoadScope uint8

const (
	// LoadScopeDirectImports decodes the root packages' direct imports.
	//
	// Indirect packages contain only declarations referenced by those exports.
	// CompletePackages loads the full declarations on demand.
	LoadScopeDirectImports LoadScope = iota

	// LoadScopeFullClosure decodes every package in the dependency graph returned by go
	// list.
	LoadScopeFullClosure
)

// markNeeded selects the packages to decode or check.
//
// Full-closure loads select every package. Other loads select roots and packages without
// export data, then follow the direct imports of each package that needs a source check.
//
// Takes packagesByPath (map[string]*loaderPkg) which holds every listed package.
// Takes scope (LoadScope) which selects the packages decoded.
func markNeeded(packagesByPath map[string]*loaderPkg, scope LoadScope) {
	seeds := make([]*loaderPkg, 0, len(packagesByPath))
	for _, loader := range packagesByPath {
		if scope == LoadScopeFullClosure || loader.initial || loader.exportFile == "" {
			seeds = append(seeds, loader)
		}
	}
	markNeededFrom(seeds)
}

// markNeededFrom marks packages needed, with the imports of every needed package that is
// checked from source, transitively.
//
// Takes seeds ([]*loaderPkg) which are needed whatever they import.
func markNeededFrom(seeds []*loaderPkg) {
	pending := seeds
	for len(pending) > 0 {
		loader := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		if loader.needed {
			continue
		}
		loader.needed = true
		if loader.initial || loader.exportFile == "" {
			pending = append(pending, loader.dependencies...)
		}
	}
}

// materialiseImports loads previously skipped imports before a source check.
//
// Each such import loads at most once, even when multiple packages request it.
//
// Takes loader (*loaderPkg) which is the package about to be checked from source.
func (st *typeCheckState) materialiseImports(ctx context.Context, loader *loaderPkg) {
	for _, dependency := range loader.dependencies {
		if dependency.needed {
			continue
		}
		dependency.materialise.Do(func() {
			st.guard(ctx, dependency, func() { st.loadPackage(ctx, dependency) })
		})
	}
}

// fillSkipped assigns each skipped import path its shared types.Package.
//
// The package may contain only declarations referenced by decoded export data.
//
// Takes packagesByPath (map[string]*loaderPkg) which holds every listed package.
func (st *typeCheckState) fillSkipped(packagesByPath map[string]*loaderPkg) {
	for path, loader := range packagesByPath {
		if loader.needed || loader.Types != nil {
			continue
		}
		loader.Types = st.exportImports[path]
		loader.TypesSizes = st.sizes
		st.skipped.Add(1)
	}
}
