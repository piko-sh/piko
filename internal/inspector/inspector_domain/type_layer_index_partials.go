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

// layerIndexPartials caches a layer's share of each derived type index once for all
// builds using the layer.
type layerIndexPartials struct {
	// counters counts partial builds, or nil to count nothing.
	counters *typeLayerCounters

	// interfaces holds the layer's interface types by qualified name.
	interfaces map[string]*interfaceSpec

	// implementations maps the layer's interfaces to the layer's implementors.
	implementations map[string][]ImplementorInfo

	// hierarchy records the embeddings of the layer's types.
	hierarchy *TypeHierarchyIndex

	// symbols lists the layer's workspace symbols in sorted order.
	symbols []inspector_dto.WorkspaceSymbol

	// interfacesOnce guards interfaces.
	interfacesOnce sync.Once

	// implementationsOnce guards implementations.
	implementationsOnce sync.Once

	// hierarchyOnce guards hierarchy.
	hierarchyOnce sync.Once

	// symbolsOnce guards symbols.
	symbolsOnce sync.Once
}

// newLayerIndexPartials creates an empty partial cache.
//
// Takes counters (*typeLayerCounters) which counts partial builds, or nil to count
// nothing.
//
// Returns *layerIndexPartials which has computed nothing yet.
func newLayerIndexPartials(counters *typeLayerCounters) *layerIndexPartials {
	return &layerIndexPartials{
		counters:            counters,
		interfaces:          nil,
		implementations:     nil,
		hierarchy:           nil,
		symbols:             nil,
		interfacesOnce:      sync.Once{},
		implementationsOnce: sync.Once{},
		hierarchyOnce:       sync.Once{},
		symbolsOnce:         sync.Once{},
	}
}

// querierLayers names the layers a layered querier composes its derived indexes from.
type querierLayers struct {
	// view holds the shared base layer for external packages or the lite standard library.
	view *TypeLayer

	// module is the build's own layer.
	module *TypeLayer
}

// newQuerierLayers names a layered querier's layers.
//
// Takes view (*TypeLayer) which is the shared base layer.
// Takes module (*TypeLayer) which is the build's own layer.
//
// Returns *querierLayers which composes the querier's indexes.
func newQuerierLayers(view, module *TypeLayer) *querierLayers {
	return &querierLayers{view: view, module: module}
}
