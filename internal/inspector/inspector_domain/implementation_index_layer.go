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

// interfaceSpecs returns the layer's interface types, collected once.
//
// Returns map[string]*interfaceSpec which must not be modified.
// Returns error when the context ends before every package is scanned.
func (l *TypeLayer) interfaceSpecs(ctx context.Context) (map[string]*interfaceSpec, error) {
	return l.partials.interfaces.get(ctx, func(ctx context.Context) (map[string]*interfaceSpec, error) {
		interfaces := collectInterfaceSpecs(l.packages.All(ctx))
		if err := materialisationCause(ctx); err != nil {
			return nil, err
		}
		return interfaces, nil
	})
}

// selfImplementations finds types that implement interfaces in the same layer.
//
// Returns map[string][]ImplementorInfo which is shared and must not be modified.
// Returns error when the scan or wait for a shared result fails.
func (l *TypeLayer) selfImplementations(ctx context.Context) (map[string][]ImplementorInfo, error) {
	return l.partials.implementations.get(ctx, func(ctx context.Context) (map[string][]ImplementorInfo, error) {
		interfaces, err := l.interfaceSpecs(ctx)
		if err != nil {
			return nil, err
		}
		implementors := make(map[string][]ImplementorInfo)
		collectImplementors(implementors, l.packages.All(ctx), interfaces)
		if err := materialisationCause(ctx); err != nil {
			return nil, err
		}
		l.partials.counters.countPartialBuild(l.kind)
		return implementors, nil
	})
}

// implementationIndex finds interface implementations within and across the view and
// module layers. Each implementor list is sorted.
//
// Returns *ImplementationIndex which answers implementation lookups.
// Returns error when the context ends before every package is scanned.
func (q *querierLayers) implementationIndex(ctx context.Context) (*ImplementationIndex, error) {
	viewImplementations, err := q.view.selfImplementations(ctx)
	if err != nil {
		return nil, err
	}
	moduleImplementations, err := q.module.selfImplementations(ctx)
	if err != nil {
		return nil, err
	}
	viewInterfaces, err := q.view.interfaceSpecs(ctx)
	if err != nil {
		return nil, err
	}
	moduleInterfaces, err := q.module.interfaceSpecs(ctx)
	if err != nil {
		return nil, err
	}
	implementors := make(map[string][]ImplementorInfo)
	for _, part := range []map[string][]ImplementorInfo{viewImplementations, moduleImplementations} {
		for key, list := range part {
			implementors[key] = append(implementors[key], list...)
		}
	}
	collectImplementors(implementors, q.module.packages.All(ctx), viewInterfaces)
	collectImplementors(implementors, q.view.packages.All(ctx), moduleInterfaces)
	if err := materialisationCause(ctx); err != nil {
		return nil, err
	}
	sortImplementorLists(implementors)
	return &ImplementationIndex{interfaceToImplementors: implementors, mu: sync.RWMutex{}}, nil
}
