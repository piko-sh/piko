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
)

// interfaceSpecs returns the layer's interface types, collected once.
//
// Returns map[string]*interfaceSpec which must not be modified.
func (l *TypeLayer) interfaceSpecs() map[string]*interfaceSpec {
	l.partials.interfacesOnce.Do(func() {
		l.partials.interfaces = collectInterfaceSpecs(l.packages)
	})
	return l.partials.interfaces
}

// selfImplementations returns, once per layer, which of the layer's types implement which
// of the layer's interfaces.
//
// Returns map[string][]ImplementorInfo which must not be modified.
func (l *TypeLayer) selfImplementations() map[string][]ImplementorInfo {
	l.partials.implementationsOnce.Do(func() {
		implementors := make(map[string][]ImplementorInfo)
		collectImplementors(implementors, l.packages, l.interfaceSpecs())
		l.partials.implementations = implementors
		l.partials.counters.countPartialBuild(l.kind)
	})
	return l.partials.implementations
}

// implementationIndex finds interface implementations within and across the view and
// module layers. Each implementor list is sorted.
//
// Returns *ImplementationIndex which answers implementation lookups.
func (q *querierLayers) implementationIndex() *ImplementationIndex {
	implementors := make(map[string][]ImplementorInfo)
	for _, part := range []map[string][]ImplementorInfo{q.view.selfImplementations(), q.module.selfImplementations()} {
		for key, list := range part {
			implementors[key] = append(implementors[key], list...)
		}
	}
	collectImplementors(implementors, q.module.packages, q.view.interfaceSpecs())
	collectImplementors(implementors, q.view.packages, q.module.interfaceSpecs())
	sortImplementorLists(implementors)
	return &ImplementationIndex{interfaceToImplementors: implementors, mu: sync.RWMutex{}}
}
