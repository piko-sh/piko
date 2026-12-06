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
	"fmt"
	"time"

	"golang.org/x/tools/go/packages"
	"piko.sh/piko/internal/inspector/inspector_dto"
)

// buildModuleLayer encodes module packages whose inputs changed.
//
// The memo and store are updated under layerMu. Computing keys and encoding run outside
// the lock.
//
// Takes plan (*layerPlan) which holds the build's module-layer packages.
// Takes layerEncoder (builderLayerEncoder) which encodes the packages the memo lacks.
// Takes layerID (string) which identifies the layer, the build's cache key.
// Takes overlay (map[string][]byte) which supplies in-memory file contents for the
// content identities.
// Takes sourceHashes (map[string]uint64) which maps every file the load parsed to the
// hash of the bytes it parsed, so the keys name exactly what was encoded.
//
// Returns *TypeLayer which holds the module-layer packages.
// Returns map[string]string which maps each of the layer's packages to its memo key.
// Returns layerBuildCounts which counts encoded and reused packages.
// Returns error when a source cannot be read, or encoding or validation fails.
func (m *TypeBuilder) buildModuleLayer(
	ctx context.Context,
	plan *layerPlan,
	layerEncoder builderLayerEncoder,
	layerID string,
	overlay map[string][]byte,
	sourceHashes map[string]uint64,
) (*TypeLayer, map[string]string, layerBuildCounts, error) {
	keyBuilder := &moduleEncodeKeyBuilder{
		factory:        m.sandboxFactory,
		overlay:        overlay,
		sourceHashes:   sourceHashes,
		digests:        make(map[string]string, len(plan.modulePaths)),
		storeKey:       plan.storeKey,
		moduleName:     plan.moduleName,
		replaceTargets: plan.replaceTargets,
	}
	keys := make(map[string]string, len(plan.modulePaths))
	for _, path := range plan.modulePaths {
		key, err := keyBuilder.key(plan.allPackages[path])
		if err != nil {
			return nil, nil, layerBuildCounts{}, fmt.Errorf("computing the module encode key of %s: %w", path, err)
		}
		keys[path] = key
	}
	if err := m.ensureStoreLoaded(ctx, plan.storeKey, plan.modulePaths); err != nil {
		return nil, nil, layerBuildCounts{}, err
	}
	layerPackages, targets, reused := m.lookupModuleEncodings(plan, keys)

	encoded, err := layerEncoder.encodeLayerPackages(ctx, plan.allPackages, targets)
	if err != nil {
		return nil, nil, layerBuildCounts{}, fmt.Errorf("encoding module packages: %w", err)
	}
	validateStart := time.Now()
	if err := validateEncodedPackages(encoded); err != nil {
		return nil, nil, layerBuildCounts{}, err
	}
	validateDuration := time.Since(validateStart)

	m.recordModuleEncodings(keys, targets, encoded, layerPackages)
	m.store.save(ctx, newModuleSegment(plan.storeKey, plan.moduleRoot, encoded, keys))

	layerKeys := make(map[string]string, len(layerPackages))
	for path := range layerPackages {
		layerKeys[path] = keys[path]
	}
	return newTypeLayer(layerModule, layerID, layerPackages, m.layerCounters), layerKeys, layerBuildCounts{encoded: len(targets), reused: reused, validateDuration: validateDuration}, nil
}

// lookupModuleEncodings collects the memoised encodings of a build's module-layer
// packages.
//
// Takes plan (*layerPlan) which holds the build's module-layer packages.
// Takes keys (map[string]string) which maps each package to its memo key.
//
// Returns map[string]*inspector_dto.Package which holds the memoised encodings.
// Returns []*packages.Package which lists, in plan order, the packages to encode.
// Returns int which counts the packages the memo served.
//
// Concurrency: Holds layerMu.
func (m *TypeBuilder) lookupModuleEncodings(
	plan *layerPlan,
	keys map[string]string,
) (map[string]*inspector_dto.Package, []*packages.Package, int) {
	m.layerMu.Lock()
	defer m.layerMu.Unlock()
	m.store.shard(plan.storeKey)
	layerPackages := make(map[string]*inspector_dto.Package, len(plan.modulePaths))
	targets := make([]*packages.Package, 0)
	reused := 0
	for _, path := range plan.modulePaths {
		if encoded, ok := m.moduleMemo.get(keys[path]); ok {
			reused++
			if encoded != nil {
				layerPackages[path] = encoded
			}
			continue
		}
		targets = append(targets, plan.allPackages[path])
	}
	return layerPackages, targets, reused
}

// recordModuleEncodings memoises newly encoded module-layer packages and adds them to the
// layer, preferring an encoding another build memoised meanwhile. The caller persists
// them once layerMu is released.
//
// Takes keys (map[string]string) which maps each package to its memo key.
// Takes targets ([]*packages.Package) which lists the encoded packages.
// Takes encoded (map[string]*inspector_dto.Package) which holds their encodings.
// Takes layerPackages (map[string]*inspector_dto.Package) which receives them.
//
// Concurrency: Holds layerMu.
func (m *TypeBuilder) recordModuleEncodings(
	keys map[string]string,
	targets []*packages.Package,
	encoded map[string]*inspector_dto.Package,
	layerPackages map[string]*inspector_dto.Package,
) {
	m.layerMu.Lock()
	defer m.layerMu.Unlock()
	for _, target := range targets {
		pkg := encoded[target.PkgPath]
		if memoised, ok := m.moduleMemo.get(keys[target.PkgPath]); ok {
			pkg = memoised
		} else {
			m.moduleMemo.put(keys[target.PkgPath], pkg)
		}
		if pkg != nil {
			layerPackages[target.PkgPath] = pkg
		}
	}
}
