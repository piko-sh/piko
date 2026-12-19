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

var (
	// emptyLayerPackageSet stands in for a missing layer when stacking.
	emptyLayerPackageSet = newLayerPackageSetFromTypeData(nil)
)

// stackLayers composes a module layer over a base view without copying either layer. The
// module layer takes precedence when paths or files overlap.
//
// Takes view (*TypeLayer) which is the base layer, or nil for none.
// Takes module (*TypeLayer) which takes precedence, or nil for none.
//
// Returns *stackedPackageSet which serves both layers' packages.
func stackLayers(view, module *TypeLayer) *stackedPackageSet {
	return newStackedPackageSet(layerPackagesOrEmpty(view), layerPackagesOrEmpty(module))
}

// layerPackagesOrEmpty returns a layer's package set, or an empty set for a nil layer.
//
// Takes layer (*TypeLayer) which is the layer, or nil.
//
// Returns *layerPackageSet which is never nil.
func layerPackagesOrEmpty(layer *TypeLayer) *layerPackageSet {
	if layer == nil {
		return emptyLayerPackageSet
	}
	return layer.packages
}
