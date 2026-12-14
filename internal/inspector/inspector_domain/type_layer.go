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
	"piko.sh/piko/internal/inspector/inspector_dto"
)

// typeLayerKind names what a type layer holds.
type typeLayerKind uint8

const (
	// layerBaseView holds the immutable external packages shared by builds with the same
	// store key and closure.
	layerBaseView typeLayerKind = iota

	// layerModule holds one build's user module and local replacement packages.
	layerModule

	// layerLiteStandardLibrary is the lite builder's embedded standard library, shared by
	// every lite build.
	layerLiteStandardLibrary

	// layerLiteOverlay holds one lite build's packages parsed from its overlay.
	layerLiteOverlay
)

// TypeLayer holds immutable package encodings shared by builds. Derived indexes are
// computed once per layer.
type TypeLayer struct {
	// packages holds the layer's package handles and file mapping.
	packages *layerPackageSet

	// partials caches the layer's own share of the derived querier indexes.
	partials *layerIndexPartials

	// id identifies a base view by store key and closure hash, or a module layer by build
	// cache key.
	id string

	// kind names what the layer holds.
	kind typeLayerKind
}

// newTypeLayer builds a layer from encoded packages, mapping every file with imports to
// its package.
//
// Takes kind (typeLayerKind) which names what the layer holds.
// Takes id (string) which identifies the layer.
// Takes encoded (map[string]*inspector_dto.Package) which holds the packages. The layer
// takes ownership.
// Takes counters (*typeLayerCounters) which counts index partial builds, or nil to count
// nothing.
//
// Returns *TypeLayer which holds the packages.
func newTypeLayer(kind typeLayerKind, id string, encoded map[string]*inspector_dto.Package, counters *typeLayerCounters) *TypeLayer {
	return newTypeLayerFromPackageSet(kind, id, newLayerPackageSet(encoded), counters)
}

// newTypeLayerFromHandles builds a layer over package handles without materialising them,
// mapping every file a package records to that package.
//
// Takes kind (typeLayerKind) which names what the layer holds.
// Takes id (string) which identifies the layer.
// Takes handles (map[string]*PackageHandle) which maps import paths to non-nil handles.
// The layer takes ownership.
// Takes counters (*typeLayerCounters) which counts index partial builds, or nil to count
// nothing.
//
// Returns *TypeLayer which holds the packages.
func newTypeLayerFromHandles(kind typeLayerKind, id string, handles map[string]*PackageHandle, counters *typeLayerCounters) *TypeLayer {
	return newTypeLayerFromPackageSet(kind, id, newLayerPackageSetFromHandleMap(handles), counters)
}

// newTypeLayerFromPackageSet wraps a layer package set in a layer without copying it.
//
// Takes kind (typeLayerKind) which names what the layer holds.
// Takes id (string) which identifies the layer.
// Takes packages (*layerPackageSet) which holds the packages. The layer shares it.
// Takes counters (*typeLayerCounters) which counts index partial builds, or nil to count
// nothing.
//
// Returns *TypeLayer which holds the packages.
func newTypeLayerFromPackageSet(kind typeLayerKind, id string, packages *layerPackageSet, counters *typeLayerCounters) *TypeLayer {
	return &TypeLayer{
		packages: packages,
		partials: newLayerIndexPartials(counters),
		id:       id,
		kind:     kind,
	}
}

// ID returns the layer's identity.
//
// Returns string which identifies the layer.
func (l *TypeLayer) ID() string {
	return l.id
}

// Packages returns the layer's packages by import path. Callers must not modify the
// packages.
//
// Returns PackageSet which holds the layer's packages.
func (l *TypeLayer) Packages() PackageSet {
	return l.packages
}
