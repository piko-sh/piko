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
	"fmt"
	"go/token"
	"go/types"
	"os"
	"time"

	"golang.org/x/tools/go/packages"

	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/wdk/clock"
)

// LoadStats counts the work one load or one session reload did, so callers can prove what
// an incremental path saved with deterministic counters.
type LoadStats struct {
	// SourceHashes maps every source file the load parsed, from the overlay or from disk, to
	// the xxhash of exactly the bytes the parser was handed. After a session reload it
	// covers every file the session's packages were parsed from.
	SourceHashes map[string]uint64

	// GoListInvocations counts runs of the go list subprocess.
	GoListInvocations int

	// ListingsRestored counts loads that reused a persisted listing instead of running go
	// list.
	ListingsRestored int

	// ExportDecodes counts packages decoded from export data.
	ExportDecodes int

	// PackagesTypeChecked counts packages type-checked from source.
	PackagesTypeChecked int

	// PackagesListed counts the packages go list resolved, roots included, or zero for a
	// session reload, which runs no go list.
	PackagesListed int

	// PackagesCached counts the dependencies the load checked from source because their
	// export data was not cached, and wrote to the export cache.
	PackagesCached int

	// PackagesSkipped counts the listed packages a direct-imports load neither decoded nor
	// checked, because no root imports them.
	PackagesSkipped int
}

// loadedGraph holds the listed packages and shared file set for incremental reloads.
type loadedGraph struct {
	// fileSet is the file set every package was parsed or decoded into.
	fileSet *token.FileSet

	// sizes provides type size information for the target architecture.
	sizes types.Sizes

	// packagesByPath holds every listed package by import path.
	packagesByPath map[string]*loaderPkg

	// sources holds the identity of every source file the load parsed.
	sources map[string]fileIdentity

	// roots holds the root packages in listing order.
	roots []*packages.Package

	// listedAt is when the listing the graph was built from was taken.
	listedAt time.Time

	// listed holds the go list output the graph was built from.
	listed []goListPkg

	// stats counts the load's work.
	stats LoadStats

	// vanished is true when a listed source file no longer existed when it was read.
	vanished bool
}

// LoadWithStats loads Go packages and counts the work done to resolve their dependencies.
//
// Root packages are checked from source. Dependencies can use export data. Individual
// parse and type errors are recorded on the affected package.
//
// Takes config (*packages.Config) which sets the directory, environment, build flags,
// overlay and root parser. Nil uses the default configuration.
// Takes options (LoadOptions) which carries the optional settings.
// Takes patterns (...string) which select the root packages.
//
// Returns []*packages.Package which contains the loaded root packages with their full
// dependency graph.
// Returns LoadStats which counts the go list run, export decodes and type-checks.
// Returns error when the overlay cannot be prepared, the listing fails or the load is
// cancelled.
func LoadWithStats(ctx context.Context, config *packages.Config, options LoadOptions, patterns ...string) ([]*packages.Package, LoadStats, error) {
	if config == nil {
		config = &packages.Config{}
	}
	graph, err := loadGraph(ctx, config, options, patterns, false)
	if err != nil {
		return nil, LoadStats{}, err
	}
	return graph.roots, graph.stats, nil
}

// loadGraph runs go list, builds the package graph and type-checks it in dependency
// order.
//
// A load that finds a listed source file gone, because it was replaced or removed while
// the load ran, lists and loads once more, so it reports the files as they now are.
//
// Takes config (*packages.Config) which provides the loading configuration.
// Takes options (LoadOptions) which carries the optional settings.
// Takes patterns ([]string) which select the root packages.
// Takes statSources (bool) which enables recording file metadata for later session reuse.
//
// Returns *loadedGraph which holds every package, the file set and the counters.
// Returns error when the overlay cannot be prepared, the listing fails or the load is
// cancelled.
func loadGraph(ctx context.Context, config *packages.Config, options LoadOptions, patterns []string, statSources bool) (*loadedGraph, error) {
	graph, err := loadGraphOnce(ctx, config, options, patterns, statSources)
	if err != nil || !graph.vanished {
		return graph, err
	}
	_, l := logger_domain.From(ctx, log)
	l.Internal(ctx, "a listed source file vanished during the load; loading again")
	options.DisableListingCache = true
	retried, err := loadGraphOnce(ctx, config, options, patterns, statSources)
	if err != nil {
		return nil, err
	}
	retried.stats.GoListInvocations += graph.stats.GoListInvocations
	retried.stats.ListingsRestored += graph.stats.ListingsRestored
	return retried, nil
}

// loadGraphOnce lists once, from a persisted listing when it still holds or with go list,
// and loads the graph it lists.
//
// Takes config (*packages.Config) which provides the loading configuration.
// Takes options (LoadOptions) which carries the optional settings.
// Takes patterns ([]string) which select the root packages.
// Takes statSources (bool) which enables recording file metadata for later session reuse.
//
// Returns *loadedGraph which holds every package, the file set and the counters.
// Returns error when the overlay cannot be prepared, the listing fails or the load is
// cancelled.
func loadGraphOnce(ctx context.Context, config *packages.Config, options LoadOptions, patterns []string, statSources bool) (*loadedGraph, error) {
	loadClock := clock.RealClock()
	listStart := loadClock.Now()

	cache := openLoadExportCache(ctx, options)
	if cache != nil {
		defer cache.close()
	}
	listed, restored, err := listPackages(ctx, config, options, patterns, cache)
	if err != nil {
		return nil, err
	}

	refineStart := loadClock.Now()
	graph, err := graphFromListing(ctx, listed, config, options, statSources, cache)
	if err != nil {
		return nil, err
	}
	if restored {
		graph.stats.ListingsRestored = 1
	} else {
		graph.stats.GoListInvocations = 1
	}
	graph.listed = listed
	graph.listedAt = listStart

	logLoadStats(ctx, refineStart.Sub(listStart), loadClock.Now().Sub(refineStart), graph.packagesByPath)
	return graph, nil
}

// listPackages lists the packages a load needs, restoring a persisted listing when every
// input it records still matches, and otherwise running go list and persisting its
// result.
//
// Takes config (*packages.Config) which provides the loading configuration.
// Takes options (LoadOptions) which carries the optional settings.
// Takes patterns ([]string) which select the root packages.
// Takes cache (*exportCache) which holds persisted listings, or nil.
//
// Returns []goListPkg which is the listing.
// Returns bool which is true when the listing was restored.
// Returns error when the overlay cannot be prepared or go list fails.
func listPackages(ctx context.Context, config *packages.Config, options LoadOptions, patterns []string, cache *exportCache) ([]goListPkg, bool, error) {
	store := openListingStore(ctx, config, options, patterns, cache)
	if store != nil {
		if listed, restored := store.restore(ctx); restored {
			return listed, true, nil
		}
	}
	overlayFile, cleanup, err := writeOverlayJSON(config.Overlay)
	if err != nil {
		return nil, false, fmt.Errorf("quickpackages: writing overlay: %w", err)
	}
	defer cleanup()
	listStart := time.Now()
	listed, err := runGoList(ctx, config, overlayFile, patterns, options.resolvedLimits())
	if err != nil {
		return nil, false, fmt.Errorf("quickpackages: go list: %w", err)
	}
	if store != nil {
		store.persist(ctx, listed, listStart)
	}
	return listed, false, nil
}

// graphFromListing builds the dependency graph and loads the packages selected by scope.
//
// Takes listed ([]goListPkg) which is the listing.
// Takes config (*packages.Config) which supplies the file set, environment, overlay and
// parse callback.
// Takes options (LoadOptions) which carries the optional settings.
// Takes statSources (bool) which enables recording file metadata for later session reuse.
// Takes cache (*exportCache) which holds export data written by earlier loads, or nil.
//
// Returns *loadedGraph which holds every package, the file set, the counters and the
// identities of the parsed sources.
// Returns error when the context ends before every package is loaded, as the graph is
// then incomplete.
func graphFromListing(ctx context.Context, listed []goListPkg, config *packages.Config, options LoadOptions, statSources bool, cache *exportCache) (*loadedGraph, error) {
	fileSet := config.Fset
	if fileSet == nil {
		fileSet = token.NewFileSet()
	}
	packagesByPath, roots := createPackages(listed, fileSet, selectParseInitial(config.ParseFile), parseDep)
	wireImports(packagesByPath)
	targetArch := goarch(config.Env)
	workers := options.resolvedLimits().workers
	sizes := types.SizesFor("gc", targetArch)
	cached := 0
	fillVanished := false
	if cache != nil {
		assignExportKeys(ctx, packagesByPath, config.Overlay, targetArch, cache, workers)
		cached, fillVanished = fillExportCache(ctx, fillRequest{packagesByPath: packagesByPath, overlay: config.Overlay, sizes: sizes, cache: cache, options: options})
		if cached > 0 {
			cache.trimIfDue(ctx)
		}
	}
	markNeeded(packagesByPath, options.Scope)

	state := newTypeCheckState(fileSet, sizes, config.Overlay, options.typeCheckSlots(), options.RecordDefinitionsOnly)
	state.workers = workers
	if cache != nil {
		state.exports = cache.exports
	}
	if options.readSource != nil {
		state.readFile = options.readSource
	}
	if statSources {
		state.statFile = os.Stat
	}
	state.run(ctx, packagesByPath)
	if ctx.Err() != nil {
		return nil, fmt.Errorf("quickpackages: loading packages: %w", context.Cause(ctx))
	}
	explainNewerToolchain(ctx, packagesByPath)
	state.fillSkipped(packagesByPath)
	stats := state.stats()
	stats.PackagesCached = cached
	stats.PackagesListed = len(packagesByPath)
	return &loadedGraph{
		fileSet:        fileSet,
		sizes:          sizes,
		packagesByPath: packagesByPath,
		roots:          roots,
		sources:        state.sources.snapshot(),
		stats:          stats,
		listedAt:       time.Time{},
		listed:         nil,
		vanished:       fillVanished || state.vanished.Load(),
	}, nil
}

// openLoadExportCache opens the export cache for one load, logging why when it cannot be
// used.
//
// Takes options (LoadOptions) which names the directory and bounds its size.
//
// Returns *exportCache which is nil when the cache cannot be used.
func openLoadExportCache(ctx context.Context, options LoadOptions) *exportCache {
	cache, err := openExportCache(options)
	if err != nil {
		_, l := logger_domain.From(ctx, log)
		l.Warn(ctx, "export cache unavailable; checking dependencies from source", logger_domain.Error(err))
		return nil
	}
	return cache
}
