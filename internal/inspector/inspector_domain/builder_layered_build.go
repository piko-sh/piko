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
	"maps"
	"slices"
	"time"

	"golang.org/x/tools/go/packages"
	"piko.sh/piko/internal/inspector/inspector_dto"
	"piko.sh/piko/internal/logger/logger_domain"
)

// builderLayerEncoder encodes selected packages for layered builds. Other encoders
// process the whole package closure.
type builderLayerEncoder interface {
	// encodeLayerPackages encodes targets, resolving cross-package lookups against
	// allPackages exactly as a whole-closure encode does.
	//
	// Takes allPackages (map[string]*packages.Package) which holds every discovered package.
	// Takes targets ([]*packages.Package) which lists the packages to encode.
	//
	// Returns map[string]*inspector_dto.Package which maps each encoded path to its
	// encoding. Packages without type information are absent.
	// Returns error when encoding fails.
	encodeLayerPackages(ctx context.Context, allPackages map[string]*packages.Package, targets []*packages.Package) (map[string]*inspector_dto.Package, error)
}

// layerPlan is one build's split of its discovered packages into the external closure and
// the module layer.
type layerPlan struct {
	// allPackages holds every discovered package by import path.
	allPackages map[string]*packages.Package

	// storeKey identifies the external type store.
	storeKey string

	// closureHash identifies the external closure set.
	closureHash string

	// moduleRoot is recorded on persisted store segments.
	moduleRoot string

	// moduleName is the user module path.
	moduleName string

	// replaceTargets lists the module's local replace target directories.
	replaceTargets []string

	// externalPaths lists the external packages in sorted order.
	externalPaths []string

	// modulePaths lists the module-layer packages in sorted order.
	modulePaths []string
}

// buildTimings carries the phase durations and load counters measured before encoding.
type buildTimings struct {
	// loaded carries the load's counters.
	loaded packageLoad

	// parse is the time spent parsing the overlay.
	parse time.Duration

	// load is the time spent loading packages.
	load time.Duration

	// overlayFilesParsed counts the overlay files parsed to validate the overlay.
	overlayFilesParsed int
}

// encodeLayerPackages encodes a subset of the discovered packages with the encoder's
// budget.
//
// Takes allPackages (map[string]*packages.Package) which holds every discovered package.
// Takes targets ([]*packages.Package) which lists the packages to encode.
//
// Returns map[string]*inspector_dto.Package which maps each encoded path to its encoding.
// Returns error when encoding fails.
func (e *defaultEncoder) encodeLayerPackages(ctx context.Context, allPackages map[string]*packages.Package, targets []*packages.Package) (map[string]*inspector_dto.Package, error) {
	return encodePackages(ctx, e.budget, allPackages, targets)
}

// WithoutTypeLayers makes the builder encode and persist every build's whole closure, as
// before the layered type store. Equivalence tests use it as the reference.
//
// Returns TypeBuilderOption which disables layering.
func WithoutTypeLayers() TypeBuilderOption {
	return func(m *TypeBuilder) {
		m.layeringDisabled = true
	}
}

// planLayers decides whether a build is layered and splits its packages.
//
// Takes request (*inspector_dto.TypeBuildRequest) which carries the configuration.
// Takes loadedPackages ([]*packages.Package) which are the loaded root packages.
//
// Returns *layerPlan which is the split, or nil when the build encodes its whole closure.
// Returns builderLayerEncoder which encodes the layers, or nil with a nil plan.
func (m *TypeBuilder) planLayers(
	ctx context.Context,
	request *inspector_dto.TypeBuildRequest,
	loadedPackages []*packages.Package,
) (*layerPlan, builderLayerEncoder) {
	if m.layeringDisabled {
		return nil, nil
	}
	layerEncoder, ok := m.encoder.(builderLayerEncoder)
	if !ok {
		return nil, nil
	}
	ctx, l := logger_domain.From(ctx, log)
	moduleName := request.Config.ModuleName
	allPackages := discoverAllPackages(loadedPackages, moduleName)
	classification := classifyLayers(allPackages, moduleName)
	if classification.disabledReason != "" {
		l.Internal(ctx, "[INSPECTOR] Type layering disabled for this build; encoding the whole closure.",
			logger_domain.String("reason", classification.disabledReason),
			logger_domain.String("package", classification.disabledPackage))
		return nil, nil
	}
	storeKey, replaceTargets, err := m.storeKeyFor(ctx, request.Config)
	if err != nil {
		l.Warn(ctx, "Type layering disabled for this build; encoding the whole closure.", logger_domain.Error(err))
		return nil, nil
	}
	return &layerPlan{
		allPackages:    allPackages,
		storeKey:       storeKey,
		closureHash:    closureSetHash(classification.externalPaths),
		moduleRoot:     cacheEntryModuleRoot(request),
		moduleName:     moduleName,
		replaceTargets: replaceTargets,
		externalPaths:  classification.externalPaths,
		modulePaths:    classification.modulePaths,
	}, layerEncoder
}

// buildLayeredFromSource combines the external store view with the memoised module layer.
//
// Takes cacheKey (string) which identifies the build.
// Takes request (*inspector_dto.TypeBuildRequest) which carries the configuration and
// overlay.
// Takes plan (*layerPlan) which holds the split.
// Takes layerEncoder (builderLayerEncoder) which encodes what the store and memo lack.
// Takes timings (buildTimings) which holds the parse and load durations and the overlay
// files parsed.
//
// Returns *PreparedTypes which holds the layered build.
// Returns error when encoding or validation fails.
func (m *TypeBuilder) buildLayeredFromSource(
	ctx context.Context,
	cacheKey string,
	request *inspector_dto.TypeBuildRequest,
	plan *layerPlan,
	layerEncoder builderLayerEncoder,
	timings buildTimings,
) (*PreparedTypes, error) {
	encodeStart := m.clock.Now()
	view, viewCounts, err := m.viewFor(ctx, plan, layerEncoder)
	if err != nil {
		return nil, err
	}
	module, moduleKeys, moduleCounts, err := m.buildModuleLayer(ctx, plan, layerEncoder, cacheKey, request.Overlay, timings.loaded.stats.SourceHashes)
	if err != nil {
		return nil, err
	}
	validateDuration := viewCounts.validateDuration + moduleCounts.validateDuration
	encodeDuration := m.clock.Now().Sub(encodeStart) - validateDuration

	stacked := stackLayers(view, module)
	querier := newLazyTypeQuerier(request.Overlay, stacked, request.Config)
	querier.layers = newQuerierLayers(view, module)
	stats := inspector_dto.BuildStats{
		GoListInvocations:   timings.loaded.stats.GoListInvocations,
		ExportDecodes:       timings.loaded.stats.ExportDecodes,
		PackagesTypeChecked: timings.loaded.stats.PackagesTypeChecked,
		FromSession:         timings.loaded.fromSession,
		PackagesEncoded:     viewCounts.encoded + moduleCounts.encoded,
		PackagesReused:      viewCounts.reused + moduleCounts.reused,
		OverlayFilesParsed:  timings.overlayFilesParsed,
		ParseDuration:       timings.parse,
		LoadDuration:        timings.load,
		EncodeDuration:      encodeDuration,
		ValidateDuration:    validateDuration,
		FromDiskCache:       false,
	}
	return newLayeredPreparedTypes(cacheKey, stacked, querier, stats, preparedLayers{
		view:       view,
		module:     module,
		moduleKeys: moduleKeys,
		storeKey:   plan.storeKey,
	}), nil
}

// layeredFromCache composes a persisted layered entry with its base view from the store.
//
// Takes cacheKey (string) which identifies the build.
// Takes request (*inspector_dto.TypeBuildRequest) which supplies the overlay and
// configuration.
// Takes entry (*inspector_dto.TypeCacheEntry) which is the admitted module-layer entry.
//
// Returns *PreparedTypes which holds the build, or nil when the store lacks one of the
// entry's external packages.
func (m *TypeBuilder) layeredFromCache(ctx context.Context, cacheKey string, request *inspector_dto.TypeBuildRequest, entry *inspector_dto.TypeCacheEntry) *PreparedTypes {
	ctx, l := logger_domain.From(ctx, log)
	if err := m.ensureStoreLoaded(ctx, entry.StoreKey, slices.Collect(maps.Keys(entry.ModulePackageKeys))); err != nil {
		return nil
	}
	view, module := m.layersFromStore(cacheKey, entry)
	if view == nil {
		l.Internal(ctx, "[INSPECTOR] CACHE MISS: the external type store lacks packages the entry needs.")
		return nil
	}
	if module == nil {
		l.Internal(ctx, "[INSPECTOR] CACHE MISS: the module encode memo lacks packages the entry needs.")
		return nil
	}
	stacked := stackLayers(view, module)
	querier := newLazyTypeQuerier(request.Overlay, stacked, request.Config)
	querier.layers = newQuerierLayers(view, module)
	stats := inspector_dto.BuildStats{
		GoListInvocations: 0, PackagesEncoded: 0, PackagesReused: stacked.Len(), OverlayFilesParsed: 0,
		ParseDuration: 0, LoadDuration: 0, EncodeDuration: 0, ValidateDuration: 0, FromDiskCache: true,
		ExportDecodes: 0, PackagesTypeChecked: 0, FromSession: false,
	}
	return newLayeredPreparedTypes(cacheKey, stacked, querier, stats, preparedLayers{
		view:       view,
		module:     module,
		moduleKeys: entry.ModulePackageKeys,
		storeKey:   entry.StoreKey,
	})
}

// layersFromStore assembles a persisted entry's base view from the store and its module
// layer from the encode memo.
//
// Takes cacheKey (string) which identifies the module layer.
// Takes entry (*inspector_dto.TypeCacheEntry) which is the admitted manifest.
//
// Returns view (*TypeLayer) which is the base view, or nil when the store lacks a
// package.
// Returns module (*TypeLayer) which is the module layer, or nil when the view or the memo
// lacks a package.
//
// Concurrency: Holds layerMu.
func (m *TypeBuilder) layersFromStore(cacheKey string, entry *inspector_dto.TypeCacheEntry) (view *TypeLayer, module *TypeLayer) {
	m.layerMu.Lock()
	defer m.layerMu.Unlock()
	view = m.viewFromStore(entry.StoreKey, entry.ExternalPackages)
	if view == nil {
		return nil, nil
	}
	return view, m.moduleLayerFromMemo(cacheKey, entry)
}

// moduleLayerFromMemo assembles a persisted manifest's module layer from the encode memo.
//
// Callers must hold layerMu.
//
// Takes cacheKey (string) which identifies the layer.
// Takes entry (*inspector_dto.TypeCacheEntry) which is the admitted manifest.
//
// Returns *TypeLayer which holds the module-layer packages, or nil when the memo lacks
// one of them.
func (m *TypeBuilder) moduleLayerFromMemo(cacheKey string, entry *inspector_dto.TypeCacheEntry) *TypeLayer {
	m.store.shard(entry.StoreKey)
	layerPackages := make(map[string]*PackageHandle, len(entry.ModulePackageKeys))
	for path, key := range entry.ModulePackageKeys {
		encoded, ok := m.moduleMemo.get(key)
		if !ok || encoded == nil {
			return nil
		}
		layerPackages[path] = encoded
	}
	return newTypeLayerFromHandles(layerModule, cacheKey, layerPackages, m.layerCounters)
}

// cacheEntryFor prepares a build for the persistent cache.
//
// Layered builds backed by a type store need only the external package paths and module
// encoding keys. Other builds include all packages.
//
// Takes request (*inspector_dto.TypeBuildRequest) which identifies the module root.
// Takes prepared (*PreparedTypes) which supplies the build data.
//
// Returns inspector_dto.TypeCacheEntry which holds the entry to save.
// Returns error when the full package set cannot be materialised.
func (m *TypeBuilder) cacheEntryFor(ctx context.Context, request *inspector_dto.TypeBuildRequest, prepared *PreparedTypes) (inspector_dto.TypeCacheEntry, error) {
	storeBacked := m.store.provider != nil && prepared.layers.view != nil && prepared.layers.module != nil
	typeData := typeDataFromPackages(map[string]*inspector_dto.Package{})
	if !storeBacked {
		var err error
		typeData, err = prepared.TypeData(ctx)
		if err != nil {
			return inspector_dto.TypeCacheEntry{}, err
		}
	}
	entry := newCacheEntry(request, typeData)
	entry.ReplaceDirectories = prepared.replaceDirectories
	entry.ReplaceDirectoriesRecorded = prepared.replaceDirectoriesRecorded
	if !storeBacked {
		return entry, nil
	}
	entry.StoreKey = prepared.layers.storeKey
	entry.ExternalPackages = slices.Sorted(prepared.layers.view.packages.Paths())
	entry.ModulePackageKeys = prepared.layers.moduleKeys
	return entry, nil
}
