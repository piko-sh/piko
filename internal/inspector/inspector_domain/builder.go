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
	"errors"
	"fmt"
	goast "go/ast"
	"path/filepath"
	"runtime/debug"
	"slices"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"
	"golang.org/x/tools/go/packages"
	"piko.sh/piko/internal/inspector/inspector_dto"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/workbudget"
	"piko.sh/piko/wdk/clock"
	"piko.sh/safedisk"
)

const (
	// defaultMaxWorkers is the default number of workers used to parse files at the same
	// time.
	defaultMaxWorkers = 4

	// resolveTypeRecursionGuard is the maximum depth for resolving types.
	resolveTypeRecursionGuard = 20

	// listSeparator is the separator used between items in type lists.
	listSeparator = ", "

	// defaultMaxCachedBuilds limits how many builds' type data and queriers remain in
	// memory.
	defaultMaxCachedBuilds = 4

	// logKeyCacheKey is the log field key for a build's cache key.
	logKeyCacheKey = "cacheKey"

	// cacheKeyLogPrefixLength is the number of leading cache key characters written to logs.
	cacheKeyLogPrefixLength = 8

	// noCacheKey names a build whose cache key could not be generated. Such builds are never
	// shared or persisted.
	noCacheKey = "__no_cache_key__"
)

var (
	// errMissingLoaderConfig reports a type build request without a loader configuration,
	// which would otherwise load packages from the working directory.
	errMissingLoaderConfig = errors.New("type build request has no loader configuration (empty BaseDir)")

	// errLiteStandardLibraryMissing reports lite mode enabled without the standard library
	// type data it composes every build over.
	errLiteStandardLibraryMissing = errors.New("lite mode needs standard library type data")

	// errLiteModeDisabled reports a lite build requested of a builder created without lite
	// mode.
	errLiteModeDisabled = errors.New("lite mode is not enabled")
)

// builderCacheKeyGenerator defines how to create a stable cache key.
type builderCacheKeyGenerator interface {
	// Generate creates a cache key for a type build request.
	//
	// Takes request (*inspector_dto.TypeBuildRequest) which carries the configuration,
	// universe key and overlay.
	//
	// Returns string which is the generated cache key.
	// Returns error when key generation fails.
	Generate(ctx context.Context, request *inspector_dto.TypeBuildRequest) (string, error)
}

// builderSourceParser defines the contract for parsing Go source files into ASTs.
type builderSourceParser interface {
	// Parse processes source files and returns their AST representations.
	//
	// Takes sourceContents (map[string][]byte) which maps file paths to their source code.
	// Takes maxWorkers (int) which limits the number of concurrent parsers.
	//
	// Returns map[string]*goast.File which maps file paths to their parsed ASTs.
	// Returns error when parsing fails for any source file.
	Parse(ctx context.Context, sourceContents map[string][]byte, maxWorkers int) (map[string]*goast.File, error)
}

// builderPackageLoader defines the interface for loading Go packages from source.
type builderPackageLoader interface {
	// Load loads Go packages using the given configuration and file overlays.
	//
	// Takes config (inspector_dto.Config) which specifies how packages are loaded.
	// Takes overlay (map[string][]byte) which provides in-memory file contents.
	//
	// Returns []*packages.Package which contains the loaded package data.
	// Returns error when package loading fails.
	Load(ctx context.Context, config inspector_dto.Config, overlay map[string][]byte) ([]*packages.Package, error)
}

// builderEncoder defines how package data is converted into a DTO.
type builderEncoder interface {
	// Encode converts the given packages into a type data representation.
	//
	// The context carries the build's work budget priority and held slot.
	//
	// Takes pkgs ([]*packages.Package) which contains the packages to encode.
	// Takes moduleName (string) which is the user's module path for filtering internal
	// packages from external dependencies.
	//
	// Returns *inspector_dto.TypeData which holds the encoded type information.
	// Returns error when encoding fails.
	Encode(ctx context.Context, pkgs []*packages.Package, moduleName string) (*inspector_dto.TypeData, error)
}

// TypeBuilder orchestrates the building and caching of Go source code type information.
// It supports full mode (using go/packages) and lite mode (using go/parser only), and is
// safe for concurrent use.
type TypeBuilder struct {
	// provider is the optional cache provider for loading and saving type data.
	provider TypeDataProvider

	// clock supplies the time for build and phase durations; defaults to RealClock.
	clock clock.Clock

	// parser parses source files into ASTs; defaults to defaultParser if nil.
	parser builderSourceParser

	// loader loads Go packages from source files for type checking.
	loader builderPackageLoader

	// encoder converts loaded packages into data transfer objects.
	encoder builderEncoder

	// keyGen generates cache keys for type building results.
	keyGen builderCacheKeyGenerator

	// sandboxFactory creates sandboxes with validated paths. Passed to the default
	// fingerprinter when none is supplied.
	sandboxFactory safedisk.Factory

	// fingerprinter computes the type universe key, shared with the coordinator.
	fingerprinter *UniverseFingerprinter

	// preparedByKey holds the prepared types of recent builds by cache key.
	preparedByKey map[string]*PreparedTypes

	// cachedKeyOrder lists cached build keys from least to most recently used.
	cachedKeyOrder []string

	// liteBuilder handles lite builds when enabled and successfully initialised.
	liteBuilder *LiteBuilder

	// liteBuilderErr records the initialisation error returned by PrepareLite.
	liteBuilderErr error

	// store is the external type store shared by every layered build.
	store *typeStore

	// views keeps recent base views over the store.
	views *typeViewCache

	// moduleMemo keeps module-layer package encodings for reuse.
	moduleMemo *moduleEncodeMemo

	// layerCounters counts the layered store's work.
	layerCounters *typeLayerCounters

	// sessions retains package-loading sessions for long-lived builders when set.
	sessions *typeSessionCache

	// flights shares one running build per cache key.
	flights *preparedFlights

	// storeLoads shares one read of a store's persisted segments among concurrent builds.
	storeLoads singleflight.Group

	// config holds the immutable defaults used by lite builds. Other builds use the settings
	// in their request.
	config inspector_dto.Config

	// maxCachedBuilds bounds how many builds preparedByKey keeps.
	maxCachedBuilds int

	// mu guards preparedByKey and cachedKeyOrder. It is never held across a build.
	mu sync.RWMutex

	// layerMu protects the type store, view cache and module encoding memo. Encoding and
	// persistence run outside the lock.
	layerMu sync.Mutex

	// liteMu serialises lite builds, which share one lite builder.
	liteMu sync.Mutex

	// liteMode enables a lightweight parsing mode that skips go/packages.
	liteMode bool

	// layeringDisabled makes every build encode and persist its whole closure.
	layeringDisabled bool
}

// NewTypeBuilder creates a type builder with default loaders and applies the supplied
// options.
//
// Takes config (inspector_dto.Config) which sets the configuration, including the maximum
// number of parse workers.
// Takes opts (...TypeBuilderOption) which provides optional functional options to change
// the builder's dependencies.
//
// Returns *TypeBuilder which is ready for use after applying all options and defaults.
func NewTypeBuilder(config inspector_dto.Config, opts ...TypeBuilderOption) *TypeBuilder {
	if config.MaxParseWorkers == nil {
		config.MaxParseWorkers = new(defaultMaxWorkers)
	}

	m := &TypeBuilder{}
	m.preparedByKey = make(map[string]*PreparedTypes)
	m.config = config
	m.maxCachedBuilds = defaultMaxCachedBuilds
	m.layerCounters = &typeLayerCounters{}
	m.moduleMemo = newModuleEncodeMemo(defaultModuleEncodeMemoEntries)
	m.store = newTypeStore(m.layerCounters, m.moduleMemo)
	m.sessions = newTypeSessionCache()
	m.flights = newPreparedFlights()

	for _, opt := range opts {
		opt(m)
	}

	if m.clock == nil {
		m.clock = clock.RealClock()
	}
	if m.fingerprinter == nil {
		m.fingerprinter = NewUniverseFingerprinter(m.sandboxFactory)
	}
	if m.keyGen == nil {
		m.keyGen = &defaultKeyGenerator{fingerprinter: m.fingerprinter}
	}
	if m.parser == nil {
		m.parser = &defaultParser{}
	}
	if m.loader == nil {
		m.loader = &defaultLoader{budget: nil}
	}
	if m.encoder == nil {
		m.encoder = &defaultEncoder{budget: nil}
	}
	m.views = newTypeViewCache(m.maxCachedBuilds)
	if storeProvider, ok := m.provider.(TypeStoreProvider); ok {
		m.store.provider = storeProvider
	}

	return m
}

// TypeBuilderOption is a function that configures a TypeBuilder.
type TypeBuilderOption func(*TypeBuilder)

// defaultKeyGenerator implements builderCacheKeyGenerator with default behaviour.
type defaultKeyGenerator struct {
	// fingerprinter computes the type universe key the cache key starts with.
	fingerprinter *UniverseFingerprinter
}

// Generate hashes the type universe, overlay and source digest for a build.
//
// Takes request (*inspector_dto.TypeBuildRequest) which supplies the build inputs.
//
// Returns string which is the hexadecimal cache key.
// Returns error when the universe key cannot be computed or hashing fails.
func (g *defaultKeyGenerator) Generate(ctx context.Context, request *inspector_dto.TypeBuildRequest) (string, error) {
	return generateCacheKey(ctx, request, g.fingerprinter)
}

// defaultParser implements builderSourceParser using the standard Go parser.
type defaultParser struct{}

// Parse converts source files into abstract syntax trees.
//
// Takes sources (map[string][]byte) which maps file paths to their contents.
// Takes maxWorkers (int) which limits how many workers parse files at once.
//
// Returns map[string]*goast.File which maps file paths to their parsed trees.
// Returns error when parsing fails for any source file.
func (*defaultParser) Parse(_ context.Context, sources map[string][]byte, maxWorkers int) (map[string]*goast.File, error) {
	return parseSourceContents(sources, maxWorkers)
}

// defaultLoader implements builderPackageLoader using the standard loader.
type defaultLoader struct {
	// budget supplies type-check slots, or nil to keep the loader's GOMAXPROCS limit.
	budget *workbudget.Budget
}

// Load uses the Go packages library to load and type-check packages from source.
//
// Takes config (inspector_dto.Config) which specifies the package loading settings.
// Takes overlay (map[string][]byte) which provides in-memory file contents to use instead
// of reading from disk.
//
// Returns []*packages.Package which contains the loaded and type-checked packages.
// Returns error when package loading or type-checking fails.
func (l *defaultLoader) Load(ctx context.Context, config inspector_dto.Config, overlay map[string][]byte) ([]*packages.Package, error) {
	return loadPackagesFromSource(ctx, config, overlay, l.budget)
}

// defaultEncoder implements builderEncoder with standard formatting.
type defaultEncoder struct {
	// budget supplies encoding slots, or nil to keep a GOMAXPROCS limit.
	budget *workbudget.Budget
}

// Encode converts loaded packages into a portable TypeData DTO.
//
// Takes pkgs ([]*packages.Package) which contains the parsed Go packages to process.
// Takes moduleName (string) which is the user's module path for filtering internal
// packages from external dependencies.
//
// Returns *inspector_dto.TypeData which holds the encoded type information.
// Returns error when extraction or encoding fails.
func (e *defaultEncoder) Encode(ctx context.Context, pkgs []*packages.Package, moduleName string) (*inspector_dto.TypeData, error) {
	return extractAndEncode(ctx, e.budget, pkgs, moduleName)
}

// IsLiteMode returns true if the builder is configured to use lite mode.
//
// Returns bool which indicates whether lite mode is enabled.
func (m *TypeBuilder) IsLiteMode() bool {
	return m.liteMode
}

// prepare builds or reuses the type facts for a request.
//
// Requests for the same key share a build. Different keys can build concurrently, but
// only one build at a time uses a module's session.
//
// Takes request (*inspector_dto.TypeBuildRequest) which carries the configuration,
// universe key and overlay.
// Takes origin (loadOrigin) which says whether the build may reload a session.
//
// Returns *PreparedTypes which holds the request's type facts.
// Returns error when the build fails. The builder's visible state is then unchanged,
// apart from a module session, which tracks the latest sources it was asked to load.
func (m *TypeBuilder) prepare(ctx context.Context, request *inspector_dto.TypeBuildRequest, origin loadOrigin) (*PreparedTypes, error) {
	ctx, l := logger_domain.From(ctx, log)
	ctx, span, l := l.Span(ctx, "Build", logger_domain.Int("source_file_count", len(request.Overlay)))
	defer span.End()

	BuilderBuildCount.Add(ctx, 1)
	startTime := m.clock.Now()
	defer func() { BuilderBuildDuration.Record(ctx, float64(m.clock.Now().Sub(startTime).Milliseconds())) }()

	if request.Config.BaseDir == "" {
		return nil, errMissingLoaderConfig
	}
	effective := *request
	effective.Config = withDefaultParseWorkers(effective.Config)
	m.withSessionUniverse(ctx, origin, &effective)
	request = &effective
	cacheKey := m.generateCacheKeyForBuild(ctx, request)

	var prepared *PreparedTypes
	var err error
	if cacheKey == "" {
		prepared, err = m.prepareKey(ctx, noCacheKey, request, origin)
	} else {
		prepared, err = m.flights.do(ctx, cacheKey, func(ctx context.Context) (*PreparedTypes, error) {
			return m.prepareKey(ctx, cacheKey, request, origin)
		})
	}
	if err != nil {
		l.ReportError(ctx, span, err, "Failed to prepare types")
		return nil, err
	}
	return prepared, nil
}

// prepareKey serves one cache key from memory, the persisted cache or a build from
// source, and records the result in the LRU.
//
// Takes cacheKey (string) which identifies a cached build. The noCacheKey sentinel forces
// a fresh build.
// Takes request (*inspector_dto.TypeBuildRequest) which carries the configuration,
// universe key and overlay.
// Takes origin (loadOrigin) which says whether the build may reload a session.
//
// Returns *PreparedTypes which holds the request's type facts.
// Returns error when the build from source fails.
func (m *TypeBuilder) prepareKey(ctx context.Context, cacheKey string, request *inspector_dto.TypeBuildRequest, origin loadOrigin) (*PreparedTypes, error) {
	ctx, l := logger_domain.From(ctx, log)
	if cacheKey != noCacheKey {
		if prepared, exists := m.recall(cacheKey); exists {
			l.Internal(ctx, "[INSPECTOR] Build skipped: module already cached in memory.",
				logger_domain.String(logKeyCacheKey, cacheKey[:min(cacheKeyLogPrefixLength, len(cacheKey))]))
			return prepared, nil
		}
		if prepared := m.buildFromCache(ctx, cacheKey, request); prepared != nil {
			m.remember(ctx, prepared)
			return prepared, nil
		}
	}

	prepared, err := m.buildFromSource(ctx, cacheKey, request, origin)
	if err != nil {
		BuilderBuildErrorCount.Add(ctx, 1)
		return nil, fmt.Errorf("building type data from source: %w", err)
	}
	m.keep(ctx, cacheKey, request, prepared)
	return prepared, nil
}

// keep records a build from source in the LRU and the persisted cache, unless the loader
// read user Go files other than the ones the cache key covers.
//
// Takes cacheKey (string) which identifies the build. A noCacheKey build is neither
// remembered nor persisted, because no request can recall it.
// Takes request (*inspector_dto.TypeBuildRequest) which identifies the module root.
// Takes prepared (*PreparedTypes) which is the build.
func (m *TypeBuilder) keep(ctx context.Context, cacheKey string, request *inspector_dto.TypeBuildRequest, prepared *PreparedTypes) {
	ctx, l := logger_domain.From(ctx, log)
	if cacheKey == noCacheKey {
		return
	}
	if prepared.sourcesDiverged {
		l.Internal(ctx, "[INSPECTOR] A Go source file changed while the build read it; the build is not cached.")
		return
	}
	m.remember(ctx, prepared)
	entry, err := m.cacheEntryFor(ctx, request, prepared)
	if err != nil {
		l.Warn(ctx, "Failed to collect type data for the cache.", logger_domain.Error(err))
		return
	}
	m.saveToCache(ctx, cacheKey, entry)
}

// recall returns a build held in the LRU and marks it most recently used.
//
// Takes cacheKey (string) which identifies the build.
//
// Returns *PreparedTypes which is the held build.
// Returns bool which is false when the LRU does not hold it.
//
// Concurrency: Holds the small LRU lock only.
func (m *TypeBuilder) recall(cacheKey string) (*PreparedTypes, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	prepared, exists := m.preparedByKey[cacheKey]
	if exists {
		m.touchLocked(cacheKey)
	}
	return prepared, exists
}

// remember records a build in the LRU.
//
// Takes prepared (*PreparedTypes) which is the build to keep.
//
// Concurrency: Holds the small LRU lock only.
func (m *TypeBuilder) remember(ctx context.Context, prepared *PreparedTypes) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.storeLocked(ctx, prepared)
}

// withDefaultParseWorkers fills in the parse worker limit when the configuration leaves
// it unset.
//
// Takes config (inspector_dto.Config) which is the request's configuration.
//
// Returns inspector_dto.Config which has MaxParseWorkers set.
func withDefaultParseWorkers(config inspector_dto.Config) inspector_dto.Config {
	if config.MaxParseWorkers == nil {
		config.MaxParseWorkers = new(defaultMaxWorkers)
	}
	return config
}

// generateCacheKeyForBuild generates the cache key for a request.
//
// Takes request (*inspector_dto.TypeBuildRequest) which identifies the build.
//
// Returns string which is the generated cache key, or empty if generation fails.
func (m *TypeBuilder) generateCacheKeyForBuild(ctx context.Context, request *inspector_dto.TypeBuildRequest) string {
	ctx, l := logger_domain.From(ctx, log)
	cacheKey, err := m.keyGen.Generate(ctx, request)
	if err != nil {
		l.Warn(ctx, "Failed to generate cache key, proceeding with live build.", logger_domain.Error(err))
		return ""
	}
	return cacheKey
}

// buildFromCache loads cached type data and prepares its querier.
//
// Takes cacheKey (string) which identifies the cached type data to load.
// Takes request (*inspector_dto.TypeBuildRequest) which provides the overlay to parse and
// the configuration.
//
// Returns *PreparedTypes which holds the cached build, or nil when the cache has no data
// or the persisted entry is not admitted (see admitFromCache).
func (m *TypeBuilder) buildFromCache(ctx context.Context, cacheKey string, request *inspector_dto.TypeBuildRequest) *PreparedTypes {
	ctx, l := logger_domain.From(ctx, log)
	if m.provider == nil {
		l.Internal(ctx, "[INSPECTOR] Skipping cache load (no provider).")
		return nil
	}

	l.Internal(ctx, "[INSPECTOR] Attempting to load from cache provider...", logger_domain.String(logKeyCacheKey, cacheKey))
	entry := m.admitFromCache(ctx, cacheKey, request)
	if entry == nil {
		return nil
	}
	if !m.fingerprinter.admitReplaceClosure(ctx, request.Config, request.Universe, entry.ReplaceDirectories, entry.ReplaceDirectoriesRecorded) {
		l.Internal(ctx, "[INSPECTOR] CACHE MISS: a replace-target package the entry depends on may have changed.")
		return nil
	}
	if len(entry.ExternalPackages) > 0 || len(entry.ModulePackageKeys) > 0 {
		return m.layeredFromCache(ctx, cacheKey, request, entry)
	}
	cachedData := entry.TypeData
	cachedPackages := NewPackageSet(cachedData)

	l.Internal(ctx, "[INSPECTOR] CACHE HIT. Overlay files are parsed when the querier first reads them.")
	return newPreparedTypes(cacheKey, cachedPackages, cachedData, newLazyTypeQuerier(request.Overlay, cachedPackages, request.Config),
		inspector_dto.BuildStats{
			GoListInvocations: 0, PackagesEncoded: 0, PackagesReused: 0, OverlayFilesParsed: 0,
			ParseDuration: 0, LoadDuration: 0, EncodeDuration: 0, ValidateDuration: 0, FromDiskCache: true,
			ExportDecodes: 0, PackagesTypeChecked: 0, FromSession: false,
		})
}

// loadCachedTypeData reads from the cache provider. A provider panic invalidates the
// entry, logs the panic and stack once and returns an error.
//
// Takes cacheKey (string) which identifies the cached type data to load.
//
// Returns entry (*inspector_dto.TypeCacheEntry) which is the persisted entry, not yet
// admitted.
// Returns err (error) when the provider fails or panics.
func (m *TypeBuilder) loadCachedTypeData(ctx context.Context, cacheKey string) (entry *inspector_dto.TypeCacheEntry, err error) {
	ctx, l := logger_domain.From(ctx, log)
	defer func() {
		recovered := recover()
		if recovered == nil {
			return
		}
		entry = nil
		l.Warn(ctx, "Recovered from panic while loading cached type data; invalidating the entry",
			logger_domain.String(logKeyCacheKey, cacheKey),
			logger_domain.String("recovered", fmt.Sprintf("%v", recovered)),
			logger_domain.String("stack", string(debug.Stack())),
		)
		err = fmt.Errorf("loading cached type data for key %s: %v", cacheKey, recovered)
		if invalidateErr := m.provider.InvalidateCache(ctx, cacheKey); invalidateErr != nil {
			err = errors.Join(err, fmt.Errorf("invalidating cached type data for key %s: %w", cacheKey, invalidateErr))
		}
	}()

	return m.provider.GetTypeData(ctx, cacheKey)
}

// buildFromSource loads packages and builds type data for a request.
//
// Takes cacheKey (string) which identifies the build.
// Takes request (*inspector_dto.TypeBuildRequest) which supplies the overlay and
// configuration.
// Takes origin (loadOrigin) which determines whether the loader can reuse a session.
//
// Returns *PreparedTypes which holds the new build.
// Returns error when parsing, loading, encoding or validation fails.
func (m *TypeBuilder) buildFromSource(ctx context.Context, cacheKey string, request *inspector_dto.TypeBuildRequest, origin loadOrigin) (*PreparedTypes, error) {
	ctx, l := logger_domain.From(ctx, log)
	l.Internal(ctx, "[INSPECTOR] Performing full live build.")

	phaseStart := m.clock.Now()
	overlayFilesParsed, err := m.validateOverlay(ctx, request)
	if err != nil {
		return nil, err
	}
	parseDuration := m.clock.Now().Sub(phaseStart)

	phaseStart = m.clock.Now()
	loaded, err := m.loadPackages(ctx, origin, request)
	if err != nil {
		return nil, fmt.Errorf("failed to load packages from source: %w", err)
	}
	loadedPackages := loaded.packages
	loadDuration := m.clock.Now().Sub(phaseStart)
	sourcesDiverged := goSourcesDiverged(request, loaded.stats.SourceHashes)
	replaceDirectories := replaceClosureOf(loadedPackages)
	m.fingerprinter.closures.record(request.Config.BaseDir, replaceDirectories)

	if plan, layerEncoder := m.planLayers(ctx, request, loadedPackages); plan != nil {
		prepared, err := m.buildLayeredFromSource(ctx, cacheKey, request, plan, layerEncoder,
			buildTimings{parse: parseDuration, load: loadDuration, loaded: loaded, overlayFilesParsed: overlayFilesParsed})
		if err != nil {
			return nil, err
		}
		return withLoadFacts(prepared, replaceDirectories, sourcesDiverged), nil
	}

	typeData, encodeDuration, validateDuration, err := m.encodeAndValidate(ctx, loadedPackages, request.Config.ModuleName)
	if err != nil {
		return nil, err
	}

	l.Internal(ctx, "[INSPECTOR] Inspector built successfully from live source.")
	stats := inspector_dto.BuildStats{
		GoListInvocations:   loaded.stats.GoListInvocations,
		ExportDecodes:       loaded.stats.ExportDecodes,
		PackagesTypeChecked: loaded.stats.PackagesTypeChecked,
		FromSession:         loaded.fromSession,
		PackagesEncoded:     len(typeData.Packages),
		PackagesReused:      0,
		OverlayFilesParsed:  overlayFilesParsed,
		ParseDuration:       parseDuration,
		LoadDuration:        loadDuration,
		EncodeDuration:      encodeDuration,
		ValidateDuration:    validateDuration,
		FromDiskCache:       false,
	}
	packageSet := NewPackageSet(typeData)
	prepared := newPreparedTypes(cacheKey, packageSet, typeData, newLazyTypeQuerier(request.Overlay, packageSet, request.Config), stats)
	return withLoadFacts(prepared, replaceDirectories, sourcesDiverged), nil
}

// encodeAndValidate encodes loaded packages and validates the resulting type data.
//
// Takes pkgs ([]*packages.Package) which supplies the loaded packages.
// Takes moduleName (string) which identifies the user's module.
//
// Returns typeData (*inspector_dto.TypeData) which holds the validated encoding, or nil
// on error.
// Returns encodeDuration (time.Duration) which measures encoding, or zero on error.
// Returns validateDuration (time.Duration) which measures validation, or zero on error.
// Returns err (error) which wraps any encoding or validation failure.
func (m *TypeBuilder) encodeAndValidate(
	ctx context.Context,
	pkgs []*packages.Package,
	moduleName string,
) (typeData *inspector_dto.TypeData, encodeDuration, validateDuration time.Duration, err error) {
	phaseStart := m.clock.Now()
	typeData, err = m.encoder.Encode(ctx, pkgs, moduleName)
	if err != nil {
		return nil, 0, 0, fmt.Errorf("failed to encode live package data: %w", err)
	}
	encodeDuration = m.clock.Now().Sub(phaseStart)

	phaseStart = m.clock.Now()
	if err = validate(typeData); err != nil {
		return nil, 0, 0, fmt.Errorf("encoded TypeData failed validation: %w", err)
	}
	return typeData, encodeDuration, m.clock.Now().Sub(phaseStart), nil
}

// validateOverlay checks the syntax of every overlay file without retaining the parsed
// trees.
//
// Takes request (*inspector_dto.TypeBuildRequest) which carries the overlay and the parse
// worker bound.
//
// Returns int which is the number of overlay files parsed.
// Returns error when a file does not parse.
func (m *TypeBuilder) validateOverlay(ctx context.Context, request *inspector_dto.TypeBuildRequest) (int, error) {
	parsed, err := m.parser.Parse(ctx, request.Overlay, *request.Config.MaxParseWorkers)
	if err != nil {
		return 0, fmt.Errorf("failed to parse source contents into ASTs: %w", err)
	}
	return len(parsed), nil
}

// goSourcesDiverged checks whether files read from disk differ from the request's source
// digest.
//
// A changed file or a new file in a directory covered by the digest invalidates the cache
// key. Overlay files are already covered by their contents.
//
// Takes request (*inspector_dto.TypeBuildRequest) which carries the digested hashes and
// the overlay.
// Takes parsed (map[string]uint64) which maps every file the loader parsed to the hash of
// the bytes it parsed.
//
// Returns bool which is true when a file's hashes differ or a digested directory gained a
// file.
func goSourcesDiverged(request *inspector_dto.TypeBuildRequest, parsed map[string]uint64) bool {
	if len(request.GoSourceHashes) == 0 {
		return false
	}
	digestedDirectories := make(map[string]struct{}, len(request.GoSourceHashes))
	for path, digested := range request.GoSourceHashes {
		digestedDirectories[filepath.Dir(path)] = struct{}{}
		if _, inOverlay := request.Overlay[path]; inOverlay {
			continue
		}
		if loaded, ok := parsed[path]; ok && loaded != digested {
			return true
		}
	}
	for path := range parsed {
		if _, digested := request.GoSourceHashes[path]; digested {
			continue
		}
		if _, inOverlay := request.Overlay[path]; inOverlay {
			continue
		}
		if _, known := digestedDirectories[filepath.Dir(path)]; known {
			return true
		}
	}
	return false
}

// withLoadFacts records the replacement directories and any source digest mismatch before
// sharing the build.
//
// Takes prepared (*PreparedTypes) which is the new, unshared build.
// Takes directories ([]string) which are the directories its load covered.
// Takes sourcesDiverged (bool) which is true when the loader read diverged Go sources.
//
// Returns *PreparedTypes which is prepared.
func withLoadFacts(prepared *PreparedTypes, directories []string, sourcesDiverged bool) *PreparedTypes {
	prepared.replaceDirectories = directories
	prepared.replaceDirectoriesRecorded = true
	prepared.sourcesDiverged = sourcesDiverged
	return prepared
}

// saveToCache stores the given type data in the cache.
//
// Takes cacheKey (string) which identifies the cache entry.
// Takes entry (inspector_dto.TypeCacheEntry) which holds the type data and the facts
// admission checks.
func (m *TypeBuilder) saveToCache(ctx context.Context, cacheKey string, entry inspector_dto.TypeCacheEntry) {
	ctx, l := logger_domain.From(ctx, log)
	if m.provider == nil {
		return
	}

	l.Internal(ctx, "[INSPECTOR] Saving newly generated type data to cache...", logger_domain.String(logKeyCacheKey, cacheKey))
	if err := m.provider.SaveTypeData(ctx, cacheKey, entry); err != nil {
		l.Warn(ctx, "Failed to save type data to cache.", logger_domain.Error(err))
	} else {
		l.Internal(ctx, "[INSPECTOR] Cache save successful.")
	}
}

// storeLocked records prepared types in the LRU and evicts the least recently used build
// when the cache exceeds its limit.
//
// Must be called with mu held for writing.
//
// Takes prepared (*PreparedTypes) which is the build to keep.
func (m *TypeBuilder) storeLocked(ctx context.Context, prepared *PreparedTypes) {
	m.preparedByKey[prepared.key] = prepared
	m.touchLocked(prepared.key)

	for len(m.cachedKeyOrder) > max(m.maxCachedBuilds, 1) {
		evicted := m.cachedKeyOrder[0]
		m.cachedKeyOrder = slices.Delete(m.cachedKeyOrder, 0, 1)
		delete(m.preparedByKey, evicted)

		_, l := logger_domain.From(ctx, log)
		l.Internal(ctx, "[INSPECTOR] Evicted least recently used build from memory.",
			logger_domain.String(logKeyCacheKey, evicted[:min(cacheKeyLogPrefixLength, len(evicted))]),
			logger_domain.Int("cached_builds", len(m.cachedKeyOrder)))
	}
}

// touchLocked marks a cached build as the most recently used.
//
// Takes cacheKey (string) which identifies the build.
//
// Must be called with mu held for writing.
func (m *TypeBuilder) touchLocked(cacheKey string) {
	if index := slices.Index(m.cachedKeyOrder, cacheKey); index >= 0 {
		m.cachedKeyOrder = slices.Delete(m.cachedKeyOrder, index, index+1)
	}
	m.cachedKeyOrder = append(m.cachedKeyOrder, cacheKey)
}

// WithProvider sets the provider for storing and fetching type data.
//
// Takes provider (TypeDataProvider) which handles type data storage and retrieval.
//
// Returns TypeBuilderOption which configures the TypeBuilder with the given provider.
func WithProvider(provider TypeDataProvider) TypeBuilderOption {
	return func(m *TypeBuilder) {
		m.provider = provider
	}
}

// withBuilderClock sets the clock used to time builds and their phases.
//
// Takes builderClock (clock.Clock) which supplies the current time.
//
// Returns TypeBuilderOption which configures the TypeBuilder with the clock.
func withBuilderClock(builderClock clock.Clock) TypeBuilderOption {
	return func(m *TypeBuilder) {
		m.clock = builderClock
	}
}

// WithParser sets the source code parser to use.
//
// Takes parser (builderSourceParser) which provides the logic for parsing source files.
//
// Returns TypeBuilderOption which configures the TypeBuilder to use the given parser.
func WithParser(parser builderSourceParser) TypeBuilderOption {
	return func(m *TypeBuilder) {
		m.parser = parser
	}
}

// WithBuilderPackageLoader sets the Go package loader used to build types.
//
// Takes loader (builderPackageLoader) which provides the logic to load packages for type
// resolution.
//
// Returns TypeBuilderOption which sets up a TypeBuilder with the given loader.
func WithBuilderPackageLoader(loader builderPackageLoader) TypeBuilderOption {
	return func(m *TypeBuilder) {
		m.loader = loader
	}
}

// WithEncoder sets the encoder used to convert type data.
//
// Takes encoder (builderEncoder) which provides the encoding method for type data.
//
// Returns TypeBuilderOption which configures a TypeBuilder to use the given encoder.
func WithEncoder(encoder builderEncoder) TypeBuilderOption {
	return func(m *TypeBuilder) {
		m.encoder = encoder
	}
}

// WithBuilderCacheKeyGenerator sets the cache key generator for a TypeBuilder.
//
// Takes keyGen (builderCacheKeyGenerator) which is the function used to create cache
// keys.
//
// Returns TypeBuilderOption which sets up a TypeBuilder to use the given key generator.
func WithBuilderCacheKeyGenerator(keyGen builderCacheKeyGenerator) TypeBuilderOption {
	return func(m *TypeBuilder) {
		m.keyGen = keyGen
	}
}

// WithBuilderSandboxFactory sets the sandbox factory for the TypeBuilder. The factory is
// passed to the default cache key generator so it can create sandboxes through the
// factory instead of using NewNoOpSandbox directly.
//
// Takes factory (safedisk.Factory) which creates sandboxes with validated paths.
//
// Returns TypeBuilderOption which configures the TypeBuilder with the factory.
func WithBuilderSandboxFactory(factory safedisk.Factory) TypeBuilderOption {
	return func(m *TypeBuilder) {
		m.sandboxFactory = factory
	}
}

// WithUniverseFingerprinter shares a type universe fingerprinter with the TypeBuilder, so
// its cache keys and the coordinator's keys come from one owner and one memo.
//
// Takes fingerprinter (*UniverseFingerprinter) which computes the universe key.
//
// Returns TypeBuilderOption which sets the fingerprinter.
func WithUniverseFingerprinter(fingerprinter *UniverseFingerprinter) TypeBuilderOption {
	return func(m *TypeBuilder) {
		m.fingerprinter = fingerprinter
	}
}

// WithMaxCachedBuilds limits how many builds' type data and queriers the TypeBuilder
// keeps in memory.
//
// Takes maxBuilds (int) which is the number of builds to keep; values below one leave the
// default of four in place.
//
// Returns TypeBuilderOption which sets the bound.
func WithMaxCachedBuilds(maxBuilds int) TypeBuilderOption {
	return func(m *TypeBuilder) {
		if maxBuilds > 0 {
			m.maxCachedBuilds = maxBuilds
		}
	}
}

// WithLiteMode enables AST-only builds over a shared, immutable standard library layer.
// Each distinct overlay has its own module types and can be cached in memory.
//
// Takes stdlibData (*inspector_dto.TypeData) which contains pre-made TypeData for
// standard library types.
//
// Returns TypeBuilderOption which sets up a TypeBuilder for lite mode.
func WithLiteMode(stdlibData *inspector_dto.TypeData) TypeBuilderOption {
	return func(m *TypeBuilder) {
		m.liteMode = true
		m.liteBuilder, m.liteBuilderErr = newLiteBuilder(standardLibraryPackages(stdlibData), m.config, m.layerCounters)
	}
}

// WithLiteModePackages enables AST-only builds over shared standard library packages.
//
// Takes stdlib (PackageSet) which supplies read-only package handles.
//
// Returns TypeBuilderOption which enables lite mode.
func WithLiteModePackages(stdlib PackageSet) TypeBuilderOption {
	return func(m *TypeBuilder) {
		m.liteMode = true
		m.liteBuilder, m.liteBuilderErr = newLiteBuilder(layerPackageSetOf(stdlib), m.config, m.layerCounters)
	}
}
