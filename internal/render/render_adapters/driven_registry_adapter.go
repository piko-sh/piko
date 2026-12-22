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

package render_adapters

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"path"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/maypok86/otter/v2"
	"github.com/maypok86/otter/v2/stats"
	"go.opentelemetry.io/otel/metric"
	"golang.org/x/sync/errgroup"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/daemon/daemon_frontend"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/registry/registry_domain"
	"piko.sh/piko/internal/registry/registry_dto"
	"piko.sh/piko/internal/render/render_domain"
	"piko.sh/piko/internal/render/render_dto"
	"piko.sh/piko/internal/svgasset"
	"piko.sh/piko/wdk/clock"
	"piko.sh/piko/wdk/contextaware"
	"piko.sh/safeconv"
)

const (
	// defaultComponentCacheCapacity is the default capacity for the component cache when no
	// value is specified in configuration.
	defaultComponentCacheCapacity = 100

	// defaultComponentCacheTTLMinutes is the default time-to-live for cached components in
	// minutes.
	defaultComponentCacheTTLMinutes = 5

	// defaultSVGCacheCapacity is the default number of SVG entries to store in the cache.
	defaultSVGCacheCapacity = 200

	// defaultSVGCacheTTLMinutes is the default time-to-live in minutes for cached SVG data.
	defaultSVGCacheTTLMinutes = 30

	// cacheRefreshTTLMultiplier is the fraction of the cache TTL at which a background
	// refresh is triggered.
	cacheRefreshTTLMultiplier = 0.9

	// defaultSVGBufferCapacity is the initial buffer size in bytes for SVG data.
	defaultSVGBufferCapacity = 4096

	// maxPooledSVGBufferCapacity limits the capacity retained when recycling SVG buffers.
	maxPooledSVGBufferCapacity = 64 * 1024

	// sequentialSVGThreshold is the batch size at or below which SVGs are loaded one at a
	// time rather than in parallel. Small batches run faster without the extra cost of
	// starting goroutines.
	sequentialSVGThreshold = 5

	// sequentialComponentScanThreshold is the batch size at or below which component
	// JavaScript is read one blob at a time. Below it the coordination costs more than the
	// overlap saves.
	sequentialComponentScanThreshold = 3

	// minifiedVariantID names the variant served once subresource integrity is enabled.
	minifiedVariantID = "minified"

	// logFieldArtefactID is the structured log key for an artefact identifier.
	logFieldArtefactID = "artefactID"

	// svgSnapshotMaxEntries caps the read-through SVG snapshot.
	//
	// Each new entry copies the whole map, so the cap also limits that copy cost. It is set
	// well above the number of icons a real app uses; past it, reads go to the otter cache.
	svgSnapshotMaxEntries = 4096
)

var (
	// errVariantTooLarge reports a variant whose blob exceeds the scan limit, so callers can
	// tell a refusal apart from a read failure instead of parsing a truncated file.
	errVariantTooLarge = errors.New("variant is too large to scan")

	// svgBufferPool reuses byte-slice buffers to reduce allocation pressure during SVG
	// content assembly.
	svgBufferPool = sync.Pool{
		New: func() any {
			return new(make([]byte, 0, defaultSVGBufferCapacity))
		},
	}
)

// DataLoaderAdapterConfig holds configuration for DataLoaderRegistryAdapter. It specifies
// cache capacities and TTLs for both component and SVG caches.
type DataLoaderAdapterConfig struct {
	// FrameworkAssets holds the server's SRI configuration and hashes; nil leaves component
	// scripts without integrity attributes.
	FrameworkAssets *daemon_frontend.FrameworkAssets

	// Clock provides the current time for SVG snapshot expiry checks; nil uses the real
	// system clock.
	Clock clock.Clock

	// ComponentCacheCapacity is the maximum number of entries in the component cache; 0 uses
	// the default capacity.
	ComponentCacheCapacity int

	// ComponentCacheTTL is the time-to-live for cached components; 0 uses the default.
	ComponentCacheTTL time.Duration

	// SVGCacheCapacity is the maximum number of parsed SVG entries to cache. Zero uses the
	// default value.
	SVGCacheCapacity int

	// SVGCacheTTL is how long SVG cache entries are kept; 0 uses the default.
	SVGCacheTTL time.Duration
}

// DataLoaderRegistryAdapter implements the RegistryPort and RenderRegistryCachePort
// interfaces using Otter v2 caches. It loads and caches component metadata and SVG assets
// in batches.
type DataLoaderRegistryAdapter struct {
	// registryService provides the underlying registry operations.
	registryService registry_domain.RegistryService

	// clock provides the current time for SVG snapshot expiry checks.
	clock clock.Clock

	// componentBulkLoader fetches component metadata in batches on cache miss.
	componentBulkLoader otter.BulkLoader[string, *render_dto.ComponentMetadata]

	// svgBulkLoader loads and parses SVG data for multiple assets in one call.
	svgBulkLoader otter.BulkLoader[string, *render_domain.ParsedSvgData]

	// componentCache stores component metadata, keyed by component type.
	componentCache *otter.Cache[string, *render_dto.ComponentMetadata]

	// svgCache stores parsed SVG data with the asset ID as the key.
	svgCache *otter.Cache[string, *render_domain.ParsedSvgData]

	// svgSnapshot is a copy-on-write map read before svgCache.
	//
	// A heavy page reads hundreds of icons per request, and each otter lookup hashes the
	// key, updates its read buffers and checks expiry. An entry is only served from the
	// snapshot until otter would refresh or expire it, so a read past that time goes to
	// otter (and its loader) and the result is copied into a new snapshot. ClearSvgCache
	// drops entries, and the map is capped at svgSnapshotMaxEntries.
	svgSnapshot atomic.Pointer[map[string]svgSnapshotEntry]

	// artefactServePathCache caches resolved serve paths for artefacts.
	artefactServePathCache sync.Map

	// artefactServePath is the base URL path for serving artefacts.
	artefactServePath string

	// svgSnapshotGeneration goes up each time an entry is dropped from svgSnapshot. A load
	// that started before a drop sees a different value when it finishes, so it does not put
	// stale data back into the snapshot.
	svgSnapshotGeneration atomic.Uint64

	// svgSnapshotMu makes svgSnapshot rebuilds happen one at a time. Reads never take it.
	svgSnapshotMu sync.Mutex
}

// svgSnapshotEntry is one SVG held in the read-through snapshot.
type svgSnapshotEntry struct {
	// data is the parsed SVG that otter held when the entry was stored.
	data *render_domain.ParsedSvgData

	// validUntilNano is the unix time in nanoseconds at which otter would refresh or expire
	// the entry; the snapshot stops serving it from then on.
	validUntilNano int64
}

// cacheMetrics groups the three metric counters used by the cache fast path.
type cacheMetrics struct {
	// ErrorCounter records empty-key and load errors.
	ErrorCounter metric.Int64Counter

	// HitCounter records cache hits.
	HitCounter metric.Int64Counter

	// MissCounter records cache misses.
	MissCounter metric.Int64Counter
}

// cacheSlowConfig holds settings for tracking cache slow path operations.
type cacheSlowConfig struct {
	// spanName is the name used for tracing spans.
	spanName string

	// durationHist records the time taken for cache operations in milliseconds.
	durationHist metric.Float64Histogram

	// errorCounter records the number of cache lookup failures.
	errorCounter metric.Int64Counter

	// errorMessage is the message used when reporting cache lookup errors.
	errorMessage string
}

// BulkGetComponentMetadata retrieves metadata for multiple component types in a single
// batch operation. Cache hits are returned immediately; cache misses are fetched together
// via the bulk loader.
//
// Takes componentTypes ([]string) which lists the component types to look up.
//
// Returns map[string]*render_dto.ComponentMetadata which maps each component type to its
// metadata.
// Returns error when the batch retrieval fails.
func (r *DataLoaderRegistryAdapter) BulkGetComponentMetadata(ctx context.Context, componentTypes []string) (map[string]*render_dto.ComponentMetadata, error) {
	ctx, l := logger_domain.From(ctx, log)
	ctx, span, _ := l.Span(ctx, "DataLoaderRegistryAdapter.BulkGetComponentMetadata")
	defer span.End()

	return r.componentCache.BulkGet(ctx, componentTypes, r.componentBulkLoader)
}

// GetComponentMetadata retrieves component metadata from the cache or loads it if not
// present. Uses a fast path for cache hits to avoid tracing and loader allocation
// overhead.
//
// Takes componentType (string) which specifies the type of component to load.
//
// Returns *render_dto.ComponentMetadata which contains the loaded metadata.
// Returns error when componentType is empty or loading fails.
func (r *DataLoaderRegistryAdapter) GetComponentMetadata(ctx context.Context, componentType string) (*render_dto.ComponentMetadata, error) {
	return getCacheWithFastPath(ctx, componentType, "cannot load component: empty componentType", r.componentCache, r.componentBulkLoader,
		cacheMetrics{
			ErrorCounter: componentLoaderErrorCount,
			HitCounter:   componentLoaderCacheHitCount,
			MissCounter:  componentLoaderCacheMissCount,
		},
		cacheSlowConfig{
			spanName:     "DataLoaderRegistryAdapter.GetComponentMetadata",
			durationHist: componentLoadDuration,
			errorCounter: componentLoaderErrorCount,
			errorMessage: "Failed to get component metadata",
		})
}

// GetAssetRawSVG retrieves parsed SVG data from the cache or loads it if not present.
//
// It reads the copy-on-write snapshot first (one atomic load and a map lookup) and falls
// back to the otter cache fast path, and then its loader, on a miss. A snapshot hit
// counts as a cache hit, as the otter fast path does.
//
// Takes assetID (string) which identifies the SVG asset to retrieve.
//
// Returns *render_domain.ParsedSvgData which contains the parsed SVG content.
// Returns error when the assetID is empty or the asset cannot be loaded.
func (r *DataLoaderRegistryAdapter) GetAssetRawSVG(ctx context.Context, assetID string) (*render_domain.ParsedSvgData, error) {
	if snapshot := r.svgSnapshot.Load(); snapshot != nil {
		if entry, ok := (*snapshot)[assetID]; ok && r.nowNano() < entry.validUntilNano {
			svgLoaderCacheHitCount.Add(ctx, 1)
			return entry.data, nil
		}
	}
	generation := r.svgSnapshotGeneration.Load()
	data, err := getCacheWithFastPath(ctx, assetID, "cannot load SVG: empty assetID", r.svgCache, r.svgBulkLoader,
		cacheMetrics{
			ErrorCounter: svgLoaderErrorCount,
			HitCounter:   svgLoaderCacheHitCount,
			MissCounter:  svgLoaderCacheMissCount,
		},
		cacheSlowConfig{
			spanName:     "DataLoaderRegistryAdapter.GetAssetRawSVG",
			durationHist: svgLoadDuration,
			errorCounter: svgLoaderErrorCount,
			errorMessage: "Failed to get SVG asset",
		})
	if err != nil {
		return nil, err
	}
	if data != nil {
		r.storeSVGSnapshotEntry(assetID, data, generation)
	}
	return data, nil
}

// BulkGetAssetRawSVG retrieves multiple SVG assets efficiently using bulk loading.
//
// Takes assetIDs ([]string) which specifies the asset identifiers to retrieve.
//
// Returns map[string]*render_domain.ParsedSvgData which maps asset IDs to their parsed
// SVG data.
// Returns error when the bulk retrieval fails.
func (r *DataLoaderRegistryAdapter) BulkGetAssetRawSVG(ctx context.Context, assetIDs []string) (map[string]*render_domain.ParsedSvgData, error) {
	ctx, l := logger_domain.From(ctx, log)
	ctx, span, _ := l.Span(ctx, "DataLoaderRegistryAdapter.BulkGetAssetRawSVG")
	defer span.End()

	return r.svgCache.BulkGet(ctx, assetIDs, r.svgBulkLoader)
}

// Close releases all resources held by the component and SVG caches.
//
// Concurrency: Close stops cache workers and clears the SVG snapshot under its lock.
func (r *DataLoaderRegistryAdapter) Close() {
	if r.componentCache != nil {
		r.componentCache.StopAllGoroutines()
	}
	if r.svgCache != nil {
		r.svgCache.StopAllGoroutines()
	}
	r.svgSnapshotMu.Lock()
	r.svgSnapshotGeneration.Add(1)
	r.svgSnapshot.Store(nil)
	r.svgSnapshotMu.Unlock()
}

// GetStats returns statistics about the cache sizes.
//
// Returns render_domain.RegistryAdapterStats which contains the estimated sizes of the
// component and SVG caches.
func (r *DataLoaderRegistryAdapter) GetStats() render_domain.RegistryAdapterStats {
	return render_domain.RegistryAdapterStats{
		ComponentCacheSize: r.componentCache.EstimatedSize(),
		SVGCacheSize:       r.svgCache.EstimatedSize(),
	}
}

// GetComponentCacheSize returns the estimated number of entries in the component metadata
// cache.
//
// Returns int which is the current estimated cache size.
func (r *DataLoaderRegistryAdapter) GetComponentCacheSize() int {
	return r.componentCache.EstimatedSize()
}

// GetSVGCacheSize returns the estimated number of entries in the SVG asset cache.
//
// Returns int which is the current estimated cache size.
func (r *DataLoaderRegistryAdapter) GetSVGCacheSize() int {
	return r.svgCache.EstimatedSize()
}

// ClearComponentCache removes a specific component type from the cache.
//
// Takes componentType (string) which specifies the component type to remove.
func (r *DataLoaderRegistryAdapter) ClearComponentCache(_ context.Context, componentType string) {
	if r.componentCache != nil {
		r.componentCache.Invalidate(componentType)
	}
}

// ClearSvgCache removes a specific SVG from both the otter cache and the read-through
// snapshot, so the next read loads it again from the registry.
//
// Takes svgID (string) which identifies the SVG to remove from the cache.
func (r *DataLoaderRegistryAdapter) ClearSvgCache(_ context.Context, svgID string) {
	if r.svgCache != nil {
		r.svgCache.Invalidate(svgID)
	}
	r.dropSVGSnapshotEntry(svgID)
	render_domain.InvalidateSpriteSheetCache()
}

// InvalidateArtefact clears an artefact's cached serve path, parsed SVG data, and
// assembled sprite sheets.
//
// Takes artefactID (string) which identifies the artefact whose cached data is dropped.
func (r *DataLoaderRegistryAdapter) InvalidateArtefact(ctx context.Context, artefactID string) {
	r.artefactServePathCache.Delete(artefactID)
	if strings.EqualFold(path.Ext(artefactID), ".svg") {
		r.ClearSvgCache(ctx, artefactID)
	}
}

// GetArtefactServePath returns the cache-busted URL serve path for an artefact,
// preferring the minified variant and caching results in a sync.Map to avoid repeated
// registry lookups.
//
// Takes artefactID (string) which identifies the artefact to look up.
//
// Returns string which is the serve path, or empty if not found.
func (r *DataLoaderRegistryAdapter) GetArtefactServePath(ctx context.Context, artefactID string) string {
	if cached, ok := r.artefactServePathCache.Load(artefactID); ok {
		if s, isString := cached.(string); isString {
			return s
		}
	}

	ctx, l := logger_domain.From(ctx, log)

	artefact, err := r.registryService.GetArtefact(ctx, artefactID)
	if err != nil {
		l.Warn(ctx, "Failed to resolve artefact serve path",
			logger_domain.String(logFieldArtefactID, artefactID),
			logger_domain.Error(err))
		return ""
	}
	if artefact == nil {
		return ""
	}

	variant := findServableVariant(artefact)
	if variant == nil {
		l.Warn(ctx, "Artefact has no servable variant",
			logger_domain.String(logFieldArtefactID, artefactID))
		return ""
	}

	servePath := path.Join(r.artefactServePath, variant.StorageKey)
	r.artefactServePathCache.Store(artefactID, servePath)

	return servePath
}

// findServableVariant prefers a ready minified variant of the served source over the
// source itself (see selectMinifiedOrSource).
//
// Takes artefact (*registry_dto.ArtefactMeta) which contains the variants to search.
//
// Returns *registry_dto.Variant which is the servable variant, or nil if none exists.
func findServableVariant(artefact *registry_dto.ArtefactMeta) *registry_dto.Variant {
	return selectMinifiedOrSource(artefact, func(variant *registry_dto.Variant) bool {
		return variant.VariantID == minifiedVariantID
	})
}

// selectMinifiedOrSource returns an asset's ready minified variant derived from its
// served source, or that source while no such minified variant exists.
//
// The source is the registry's servable source (registry_dto.ArtefactMeta
// .ServableVariantMatching on the source tag), and the minified variant must derive from
// it (registry_dto.ArtefactMeta.SelectDescendant), so after a source is replaced, for
// example by a dev-mode edit, the earlier minified bytes are never served in its place.
// An artefact without a source falls back to its servable ready minified variant.
//
// Takes artefact (*registry_dto.ArtefactMeta) which contains the variants to search.
// Takes isMinified (func(*registry_dto.Variant) bool) which recognises the minified
// variant.
//
// Returns *registry_dto.Variant which is the variant to serve, or nil if none exists.
func selectMinifiedOrSource(artefact *registry_dto.ArtefactMeta, isMinified func(*registry_dto.Variant) bool) *registry_dto.Variant {
	isReadyMinified := func(variant *registry_dto.Variant) bool {
		return isMinified(variant) && variant.Status == registry_dto.VariantStatusReady
	}
	source := findServedSourceVariant(artefact)
	if source == nil {
		return artefact.ServableVariantMatching(isReadyMinified, "")
	}
	if minified := artefact.SelectDescendant(source, isReadyMinified); minified != nil {
		return minified
	}
	return source
}

// findServedSourceVariant returns the source variant the registry serves for an asset.
//
// Takes artefact (*registry_dto.ArtefactMeta) which contains the variants to search.
//
// Returns *registry_dto.Variant which is the servable source-tagged variant, or nil.
func findServedSourceVariant(artefact *registry_dto.ArtefactMeta) *registry_dto.Variant {
	return artefact.ServableVariantMatching(func(variant *registry_dto.Variant) bool {
		return variant.MetadataTags.Get(registry_dto.TagType) == "source"
	}, "")
}

// UpsertArtefact registers a dynamic asset with metadata-only profiles. This delegates to
// the underlying registry service for metadata-only registration, then drops the cached
// serve path so the next GetArtefactServePath reflects the upserted variants.
//
// The profiles are merged into the artefact's existing ones, never replacing them. The
// same image is often rendered with different sizes by different pages and partials, and
// the build registers its own profiles for it; replacing would drop profiles whose
// compilation tasks are already queued, and those tasks would then fail and retry.
//
// Takes artefactID (string) which identifies the artefact to register.
// Takes sourcePath (string) which specifies the path to the source file.
// Takes sourceData (io.Reader) which provides the artefact content.
// Takes storageBackendID (string) which identifies the storage backend to use.
// Takes desiredProfiles ([]registry_dto.NamedProfile) which specifies the profiles to
// apply.
//
// Returns *registry_dto.ArtefactMeta which contains the registered artefact metadata.
// Returns error when registration fails.
func (r *DataLoaderRegistryAdapter) UpsertArtefact(
	ctx context.Context,
	artefactID string,
	sourcePath string,
	sourceData io.Reader,
	storageBackendID string,
	desiredProfiles []registry_dto.NamedProfile,
) (*registry_dto.ArtefactMeta, error) {
	artefact, err := r.registryService.UpsertArtefact(ctx, artefactID, sourcePath, sourceData, storageBackendID, desiredProfiles,
		registry_domain.WithProfileMerge())
	r.artefactServePathCache.Delete(artefactID)
	return artefact, err
}

// storeSVGSnapshotEntry copies the snapshot with one more entry and publishes it.
//
// The entry is valid until otter would refresh or expire the cached value, read from
// otter's own entry. It does nothing when an entry was dropped since the load began, when
// otter no longer holds this data, when the same entry is already stored, or when the
// snapshot is full.
//
// Takes assetID (string) which identifies the SVG asset.
// Takes data (*render_domain.ParsedSvgData) which is the loaded asset to publish.
// Takes generation (uint64) which is the svgSnapshotGeneration value read before the
// load.
//
// Safe for concurrent use. Holds svgSnapshotMu while checking the generation and
// publishing a replacement map. Snapshot readers do not acquire the mutex.
func (r *DataLoaderRegistryAdapter) storeSVGSnapshotEntry(assetID string, data *render_domain.ParsedSvgData, generation uint64) {
	if r.svgCache == nil {
		return
	}
	cached, ok := r.svgCache.GetEntryQuietly(assetID)
	if !ok || cached.Value != data {
		return
	}
	entry := svgSnapshotEntry{data: data, validUntilNano: min(cached.RefreshableAtNano, cached.ExpiresAtNano)}

	r.svgSnapshotMu.Lock()
	defer r.svgSnapshotMu.Unlock()
	if r.svgSnapshotGeneration.Load() != generation {
		return
	}
	previous := r.svgSnapshot.Load()
	if previous == nil {
		next := make(map[string]svgSnapshotEntry, 1)
		next[assetID] = entry
		r.svgSnapshot.Store(&next)
		return
	}
	existing, exists := (*previous)[assetID]
	if exists && existing == entry {
		return
	}
	if !exists && len(*previous) >= svgSnapshotMaxEntries {
		return
	}
	next := make(map[string]svgSnapshotEntry, len(*previous)+1)
	maps.Copy(next, *previous)
	next[assetID] = entry
	r.svgSnapshot.Store(&next)
}

// dropSVGSnapshotEntry copies the snapshot without one entry and publishes it, so the
// next read loads the asset again through otter.
//
// It always moves the generation on, so a load already running cannot put the old data
// back.
//
// Takes svgID (string) which identifies the SVG asset to drop.
//
// Safe for concurrent use. Holds svgSnapshotMu while advancing the generation and
// publishing a replacement map. Existing readers may finish using an earlier snapshot.
func (r *DataLoaderRegistryAdapter) dropSVGSnapshotEntry(svgID string) {
	r.svgSnapshotMu.Lock()
	defer r.svgSnapshotMu.Unlock()
	r.svgSnapshotGeneration.Add(1)
	previous := r.svgSnapshot.Load()
	if previous == nil {
		return
	}
	if _, ok := (*previous)[svgID]; !ok {
		return
	}
	next := maps.Clone(*previous)
	delete(next, svgID)
	r.svgSnapshot.Store(&next)
}

// nowNano returns the current Unix timestamp in nanoseconds using the adapter's clock.
//
// Returns int64 which is the current time in nanoseconds since the Unix epoch.
func (r *DataLoaderRegistryAdapter) nowNano() int64 {
	if r.clock != nil {
		return r.clock.Now().UnixNano()
	}
	return clock.RealClock().Now().UnixNano()
}

// NewDataLoaderRegistryAdapter creates a new DataLoaderRegistryAdapter with the specified
// configuration. It initialises caches and bulk loaders for component metadata and SVG
// assets.
//
// Takes registryService (registry_domain.RegistryService) which provides access to the
// component registry.
// Takes config (*DataLoaderAdapterConfig) which specifies cache and loader settings.
// Takes artefactServePath (string) which specifies the base path for serving component
// artefacts.
//
// Returns render_domain.RegistryPort which is the configured adapter ready for use.
func NewDataLoaderRegistryAdapter(
	registryService registry_domain.RegistryService,
	config *DataLoaderAdapterConfig,
	artefactServePath string,
) render_domain.RegistryPort {
	config = applyConfigDefaults(config)

	adapter := &DataLoaderRegistryAdapter{
		registryService:        registryService,
		clock:                  config.Clock,
		artefactServePath:      artefactServePath,
		componentBulkLoader:    nil,
		svgBulkLoader:          nil,
		componentCache:         nil,
		svgCache:               nil,
		artefactServePathCache: sync.Map{},
		svgSnapshot:            atomic.Pointer[map[string]svgSnapshotEntry]{},
		svgSnapshotGeneration:  atomic.Uint64{},
		svgSnapshotMu:          sync.Mutex{},
	}

	adapter.componentBulkLoader = createComponentBulkLoader(registryService, artefactServePath, daemon_frontend.OrDefault(config.FrameworkAssets))
	adapter.svgBulkLoader = createSVGBulkLoader(registryService)
	adapter.componentCache, adapter.svgCache = createCaches(config)

	return adapter
}

// applyConfigDefaults sets default values for nil or zero-valued fields.
//
// Takes config (*DataLoaderAdapterConfig) which is the configuration to update, or nil to
// create a new configuration with all defaults.
//
// Returns *DataLoaderAdapterConfig which is the configuration with defaults set.
func applyConfigDefaults(config *DataLoaderAdapterConfig) *DataLoaderAdapterConfig {
	if config == nil {
		config = &DataLoaderAdapterConfig{}
	}
	if config.Clock == nil {
		config.Clock = clock.RealClock()
	}
	if config.ComponentCacheCapacity == 0 {
		config.ComponentCacheCapacity = defaultComponentCacheCapacity
	}
	if config.ComponentCacheTTL == 0 {
		config.ComponentCacheTTL = defaultComponentCacheTTLMinutes * time.Minute
	}
	if config.SVGCacheCapacity == 0 {
		config.SVGCacheCapacity = defaultSVGCacheCapacity
	}
	if config.SVGCacheTTL == 0 {
		config.SVGCacheTTL = defaultSVGCacheTTLMinutes * time.Minute
	}
	return config
}

// createComponentBulkLoader creates an Otter bulk loader for component metadata.
//
// Takes registryService (registry_domain.RegistryService) which provides access to
// artefact data.
// Takes artefactServePath (string) which is the base path for serving component
// artefacts.
//
// Returns otter.BulkLoader[string, *render_dto.ComponentMetadata] which fetches component
// metadata in batches.
func createComponentBulkLoader(
	registryService registry_domain.RegistryService,
	artefactServePath string,
	assets *daemon_frontend.FrameworkAssets,
) otter.BulkLoader[string, *render_dto.ComponentMetadata] {
	return otter.BulkLoaderFunc[string, *render_dto.ComponentMetadata](
		func(ctx context.Context, componentTypes []string) (map[string]*render_dto.ComponentMetadata, error) {
			componentLoaderBatchCount.Add(ctx, 1)

			if len(componentTypes) == 0 {
				return map[string]*render_dto.ComponentMetadata{}, nil
			}

			artefacts, err := registryService.SearchArtefactsByTagValues(ctx, "tagName", componentTypes)
			if err != nil {
				return nil, fmt.Errorf("searching artefacts by tag name: %w", err)
			}

			requestedTypes := buildLookupSet(componentTypes)
			results := buildComponentResults(artefacts, requestedTypes, artefactServePath, assets)
			attachRequiredModules(ctx, registryService, artefacts, results, assets)

			return results, nil
		},
	)
}

// attachRequiredModules fills in each component's library imports by reading its compiled
// JavaScript.
//
// Takes registryService (registry_domain.RegistryService) which provides variant data.
// Takes artefacts ([]*registry_dto.ArtefactMeta) which supply the component JavaScript.
// Takes results (map[string]*render_dto.ComponentMetadata) which receive the module
// lists.
func attachRequiredModules(
	ctx context.Context,
	registryService registry_domain.RegistryService,
	artefacts []*registry_dto.ArtefactMeta,
	results map[string]*render_dto.ComponentMetadata,
	assets *daemon_frontend.FrameworkAssets,
) {
	scans := collectComponentModuleScans(artefacts, results, assets)
	if len(scans) == 0 {
		return
	}

	var failures int
	if len(scans) <= sequentialComponentScanThreshold {
		failures = scanComponentModulesSequentially(ctx, registryService, scans)
	} else {
		failures = scanComponentModulesConcurrently(ctx, registryService, scans)
	}

	if failures > 0 {
		ctx, l := logger_domain.From(ctx, log)
		componentModuleScanFailureCount.Add(ctx, int64(failures))
		l.Warn(ctx, "Some components could not be scanned for module preloads",
			logger_domain.Int("failed_count", failures),
			logger_domain.Int("total_requested", len(scans)))
	}
}

// collectComponentModuleScans pairs each requested component with the variant whose bytes
// the browser will receive, discarding artefacts nobody asked for.
//
// Takes artefacts ([]*registry_dto.ArtefactMeta) which supply the variants.
// Takes results (map[string]*render_dto.ComponentMetadata) which say which are wanted.
//
// Returns []componentModuleScan which contains one entry per component worth reading.
func collectComponentModuleScans(
	artefacts []*registry_dto.ArtefactMeta,
	results map[string]*render_dto.ComponentMetadata,
	assets *daemon_frontend.FrameworkAssets,
) []componentModuleScan {
	scans := make([]componentModuleScan, 0, len(artefacts))

	for _, artefact := range artefacts {
		jsVariant := findJSVariant(artefact)
		if jsVariant == nil {
			continue
		}

		meta, wanted := results[jsVariant.MetadataTags.Get(registry_dto.TagTagName)]
		if !wanted || meta == nil {
			continue
		}

		serveVariant := selectComponentServeVariant(artefact, jsVariant, assets)
		if serveVariant == nil {
			continue
		}

		scans = append(scans, componentModuleScan{
			artefactID: artefact.ID,
			variant:    serveVariant,
			meta:       meta,
		})
	}

	return scans
}

// scanComponentModulesSequentially reads each component in turn, which is cheaper than
// coordinating workers for the handful of components a typical page uses.
//
// Takes registryService (registry_domain.RegistryService) which provides variant data.
// Takes scans ([]componentModuleScan) which name the components to read.
//
// Returns int which counts the components that could not be scanned.
func scanComponentModulesSequentially(
	ctx context.Context,
	registryService registry_domain.RegistryService,
	scans []componentModuleScan,
) int {
	var failures int

	for _, scan := range scans {
		if ctx.Err() != nil {
			break
		}

		if !scanComponentModules(ctx, registryService, scan) {
			failures++
		}
	}

	return failures
}

// scanComponentModulesConcurrently reads the components through a bounded worker pool.
//
// Takes registryService (registry_domain.RegistryService) which provides variant data.
// Takes scans ([]componentModuleScan) which name the components to read.
//
// Returns int which counts the components that could not be scanned.
func scanComponentModulesConcurrently(
	ctx context.Context,
	registryService registry_domain.RegistryService,
	scans []componentModuleScan,
) int {
	var failures atomic.Int64

	group := new(errgroup.Group)
	group.SetLimit(runtime.GOMAXPROCS(0))

	for _, scan := range scans {
		group.Go(func() error {
			if ctx.Err() != nil {
				return nil
			}

			if !scanComponentModules(ctx, registryService, scan) {
				failures.Add(1)
			}

			return nil
		})
	}

	_ = group.Wait()

	return safeconv.Int64ToInt(failures.Load())
}

// scanComponentModules reads one component's served JavaScript and records the library
// modules it imports.
//
// Takes registryService (registry_domain.RegistryService) which provides variant data.
// Takes scan (componentModuleScan) which names the component and its served variant.
//
// Returns bool which is false when the component could not be read.
func scanComponentModules(
	ctx context.Context,
	registryService registry_domain.RegistryService,
	scan componentModuleScan,
) bool {
	componentJS, err := readVariantString(ctx, registryService, scan.variant, maxComponentJSBytes)
	if err != nil {
		logComponentModuleReadFailure(ctx, scan.artefactID, err)

		return false
	}

	scan.meta.RequiredModules = extractRequiredModules(ctx, componentJS)
	scan.meta.ChildTags = extractChildTags(componentJS, scan.meta.TagName)

	return true
}

// selectComponentServeVariant returns the variant whose bytes the browser will actually
// receive for a component.
//
// With SRI enabled this is the minified variant derived from jsVariant, resolved through
// the registry's lineage rule (registry_dto.ArtefactMeta.SelectDescendant), so the page
// never pairs the entrypoint with a minified module from another chain of the artefact,
// such as the previous build's while a dev-mode edit is served. Without one, or with SRI
// disabled, it is jsVariant itself.
//
// Takes artefact (*registry_dto.ArtefactMeta) which owns the variants.
// Takes jsVariant (*registry_dto.Variant) which is the component entrypoint.
//
// Returns *registry_dto.Variant which is the variant served to the browser.
func selectComponentServeVariant(
	artefact *registry_dto.ArtefactMeta,
	jsVariant *registry_dto.Variant,
	assets *daemon_frontend.FrameworkAssets,
) *registry_dto.Variant {
	if !assets.IsSRIEnabled() {
		return jsVariant
	}

	minified := artefact.SelectDescendant(jsVariant, func(candidate *registry_dto.Variant) bool {
		return candidate.VariantID == minifiedVariantID
	})
	if minified != nil {
		return minified
	}

	return jsVariant
}

// logComponentModuleReadFailure reports why a component's modules could not be read.
//
// Takes artefactID (string) which names the component.
// Takes err (error) which is the read failure.
func logComponentModuleReadFailure(ctx context.Context, artefactID string, err error) {
	_, l := logger_domain.From(ctx, log)

	if errors.Is(err, registry_domain.ErrBlobNotFound) {
		l.Trace(ctx, "Component JavaScript not written yet, skipping module preloads",
			logger_domain.String("artefactId", artefactID))

		return
	}

	l.Warn(ctx, "Could not read component JavaScript for module preloading",
		logger_domain.String("artefactId", artefactID),
		logger_domain.Error(err))
}

// readVariantString reads a variant's blob into a string, refusing anything larger than
// the given limit.
//
// Takes registryService (registry_domain.RegistryService) which provides the data stream.
// Takes variant (*registry_dto.Variant) which identifies the blob to read.
// Takes limit (int) which is the largest blob that will be accepted.
//
// Returns string which is the variant's content.
// Returns error when the blob cannot be opened, read, or is over the limit.
func readVariantString(
	ctx context.Context,
	registryService registry_domain.RegistryService,
	variant *registry_dto.Variant,
	limit int,
) (string, error) {
	stream, err := registryService.GetVariantData(ctx, variant)
	if err != nil {
		return "", fmt.Errorf("opening variant data: %w", err)
	}
	defer func() { _ = stream.Close() }()

	bounded := io.LimitReader(contextaware.NewReader(ctx, stream), int64(limit)+1)

	content, err := io.ReadAll(bounded)
	if err != nil {
		return "", fmt.Errorf("reading variant data: %w", err)
	}

	if len(content) > limit {
		return "", fmt.Errorf("%w: variant exceeds %d bytes", errVariantTooLarge, limit)
	}

	return string(content), nil
}

// componentModuleScan pairs a component's metadata with the variant whose imports
// describe it, so the read and the write can be handed to a worker as one unit.
type componentModuleScan struct {
	// meta receives the module list once the variant has been read.
	meta *render_dto.ComponentMetadata

	// variant is the blob the browser will download for this component.
	variant *registry_dto.Variant

	// artefactID names the component in failure reports.
	artefactID string
}

// buildLookupSet creates a set for fast membership checks.
//
// Takes items ([]string) which contains the strings to include in the set.
//
// Returns map[string]struct{} which allows checking if a string is present.
func buildLookupSet(items []string) map[string]struct{} {
	set := make(map[string]struct{}, len(items))
	for _, item := range items {
		set[item] = struct{}{}
	}
	return set
}

// buildComponentResults processes artefacts and builds the component metadata results
// map.
//
// Takes artefacts ([]*registry_dto.ArtefactMeta) which provides the source artefact
// metadata to process.
// Takes requestedTypes (map[string]struct{}) which specifies which component types to
// include in the results.
// Takes artefactServePath (string) which is the base path for serving artefacts.
//
// Returns map[string]*render_dto.ComponentMetadata which maps tag names to their
// component metadata.
func buildComponentResults(
	artefacts []*registry_dto.ArtefactMeta,
	requestedTypes map[string]struct{},
	artefactServePath string,
	assets *daemon_frontend.FrameworkAssets,
) map[string]*render_dto.ComponentMetadata {
	results := make(map[string]*render_dto.ComponentMetadata, len(artefacts))

	for _, artefact := range artefacts {
		if meta := extractComponentMetadata(artefact, requestedTypes, artefactServePath, assets); meta != nil {
			results[meta.TagName] = meta
		}
	}

	return results
}

// extractComponentMetadata extracts component metadata from an artefact if it matches
// requested types.
//
// Takes artefact (*registry_dto.ArtefactMeta) which contains the artefact to extract
// metadata from.
// Takes requestedTypes (map[string]struct{}) which specifies the tag names to include.
// Takes artefactServePath (string) which is the base path for serving assets.
//
// Returns *render_dto.ComponentMetadata which contains the extracted metadata, or nil if
// the artefact has no JS variant, no tag name, or is not requested.
func extractComponentMetadata(
	artefact *registry_dto.ArtefactMeta,
	requestedTypes map[string]struct{},
	artefactServePath string,
	assets *daemon_frontend.FrameworkAssets,
) *render_dto.ComponentMetadata {
	jsVariant := findJSVariant(artefact)
	if jsVariant == nil {
		return nil
	}

	tagName := jsVariant.MetadataTags.Get(registry_dto.TagTagName)
	if tagName == "" {
		return nil
	}

	if _, requested := requestedTypes[tagName]; !requested {
		return nil
	}

	serveVariant := selectComponentServeVariant(artefact, jsVariant, assets)

	return &render_dto.ComponentMetadata{
		TagName:         tagName,
		BaseJSPath:      path.Join(artefactServePath, serveVariant.StorageKey),
		DefaultCSS:      "",
		SRIHash:         assets.FilterSRIHash(serveVariant.SRIHash),
		RequiredModules: nil,
		ChildTags:       nil,
	}
}

// createSVGBulkLoader builds a batch loader that omits missing or unreadable SVGs. A
// registry lookup error or cancellation of the batch returns an error.
//
// Takes registryService (registry_domain.RegistryService) which provides access to SVG
// artefact data.
//
// Returns otter.BulkLoader[string, *render_domain.ParsedSvgData] which fetches and parses
// SVGs in batches.
func createSVGBulkLoader(
	registryService registry_domain.RegistryService,
) otter.BulkLoader[string, *render_domain.ParsedSvgData] {
	return otter.BulkLoaderFunc[string, *render_domain.ParsedSvgData](
		func(ctx context.Context, artefactIDs []string) (map[string]*render_domain.ParsedSvgData, error) {
			ctx, l := logger_domain.From(ctx, log)

			svgLoaderBatchCount.Add(ctx, 1)

			artefacts, err := registryService.GetMultipleArtefacts(ctx, artefactIDs)
			if err != nil {
				if !isContextCancellation(ctx, err) {
					svgLoaderErrorCount.Add(ctx, 1)
				}
				return nil, fmt.Errorf("fetching SVG artefacts: %w", err)
			}

			artefactMap := make(map[string]*registry_dto.ArtefactMeta, len(artefacts))
			for _, artefact := range artefacts {
				artefactMap[artefact.ID] = artefact
			}

			results := make(map[string]*render_domain.ParsedSvgData, len(artefactIDs))

			var failedIDs []string
			if len(artefactIDs) <= sequentialSVGThreshold {
				failedIDs = processSVGsSequential(ctx, artefactIDs, artefactMap, results, registryService)
			} else {
				failedIDs = processSVGsParallel(ctx, artefactIDs, artefactMap, results, registryService)
			}

			if ctx.Err() != nil {
				return nil, fmt.Errorf("loading SVG artefacts cancelled: %w", context.Cause(ctx))
			}

			if len(failedIDs) > 0 {
				svgLoaderItemFailureCount.Add(ctx, int64(len(failedIDs)))
				l.Warn(ctx, "Some SVG assets failed to load",
					logger_domain.Int("failed_count", len(failedIDs)),
					logger_domain.Strings("failed_ids", failedIDs),
					logger_domain.Int("total_requested", len(artefactIDs)),
				)
			}

			return results, nil
		},
	)
}

// processSVGsSequential loads a batch one SVG at a time.
//
// Takes artefactIDs ([]string) which lists the IDs to process.
// Takes artefactMap (map[string]*registry_dto.ArtefactMeta) which maps IDs to their
// artefact metadata.
// Takes results (map[string]*render_domain.ParsedSvgData) which receives the parsed SVG
// data.
// Takes registryService (registry_domain.RegistryService) which provides variant data
// access.
//
// Returns []string which contains IDs of failed SVG loads, or nil if none failed.
func processSVGsSequential(
	ctx context.Context,
	artefactIDs []string,
	artefactMap map[string]*registry_dto.ArtefactMeta,
	results map[string]*render_domain.ParsedSvgData,
	registryService registry_domain.RegistryService,
) []string {
	var failedIDs []string
	for _, artefactID := range artefactIDs {
		if ctx.Err() != nil {
			break
		}

		artefact, found := artefactMap[artefactID]
		if !found {
			continue
		}

		parsedData, failed := loadAndParseSVG(ctx, registryService, artefactID, artefact)
		if failed {
			failedIDs = append(failedIDs, artefactID)
			continue
		}
		if parsedData != nil {
			results[artefactID] = parsedData
		}
	}
	return failedIDs
}

// processSVGsParallel loads a batch with up to GOMAXPROCS workers. Callers must grant
// exclusive access to results until all workers finish and the call returns.
//
// Takes artefactIDs ([]string) which lists the IDs to process.
// Takes artefactMap (map[string]*registry_dto.ArtefactMeta) which maps IDs to their
// artefact metadata.
// Takes results (map[string]*render_domain.ParsedSvgData) which receives the parsed SVG
// data.
// Takes registryService (registry_domain.RegistryService) which provides variant data
// access.
//
// Returns []string which lists failed reads in unspecified order, or nil if none failed.
func processSVGsParallel(
	ctx context.Context,
	artefactIDs []string,
	artefactMap map[string]*registry_dto.ArtefactMeta,
	results map[string]*render_domain.ParsedSvgData,
	registryService registry_domain.RegistryService,
) []string {
	var mu sync.Mutex
	var failedIDs []string

	g := new(errgroup.Group)
	g.SetLimit(runtime.GOMAXPROCS(0))

	for _, artefactID := range artefactIDs {
		if ctx.Err() != nil {
			break
		}
		artefact, found := artefactMap[artefactID]
		if !found {
			continue
		}
		g.Go(func() error {
			if ctx.Err() != nil {
				return nil
			}
			parsedData, failed := loadAndParseSVG(ctx, registryService, artefactID, artefact)
			recordSVGLoadResult(&mu, artefactID, parsedData, failed, results, &failedIDs)
			return nil
		})
	}

	_ = g.Wait()
	return failedIDs
}

// recordSVGLoadResult stores a parallel SVG load outcome under mu.
//
// Takes mu (*sync.Mutex) which guards results and failedIDs.
// Takes artefactID (string) which identifies the SVG asset.
// Takes parsedData (*render_domain.ParsedSvgData) which holds the parsed SVG, or nil.
// Takes failed (bool) which reports whether loading failed.
// Takes results (map[string]*render_domain.ParsedSvgData) which receives successful
// loads.
// Takes failedIDs (*[]string) which receives failed artefact IDs.
//
// Concurrency: Workers sharing results or failedIDs must use the same mutex.
func recordSVGLoadResult(
	mu *sync.Mutex,
	artefactID string,
	parsedData *render_domain.ParsedSvgData,
	failed bool,
	results map[string]*render_domain.ParsedSvgData,
	failedIDs *[]string,
) {
	if failed {
		mu.Lock()
		*failedIDs = append(*failedIDs, artefactID)
		mu.Unlock()
		return
	}
	if parsedData != nil {
		mu.Lock()
		results[artefactID] = parsedData
		mu.Unlock()
	}
}

// loadAndParseSVG reads an SVG and builds a cache entry independent of the pooled input
// buffer.
//
// Takes registryService (registry_domain.RegistryService) which provides variant streams.
// Takes artefactID (string) which identifies the SVG asset.
// Takes artefact (*registry_dto.ArtefactMeta) which provides variant metadata.
//
// Returns *render_domain.ParsedSvgData which is the parsed SVG, or nil on error or
// cancellation.
// Returns bool which is true when loading failed for a non-cancellation reason.
func loadAndParseSVG(
	ctx context.Context,
	registryService registry_domain.RegistryService,
	artefactID string,
	artefact *registry_dto.ArtefactMeta,
) (*render_domain.ParsedSvgData, bool) {
	buffer, err := readRawSVGFromArtefact(ctx, registryService, artefact)
	if err != nil {
		if isContextCancellation(ctx, err) {
			return nil, false
		}
		ctx, l := logger_domain.From(ctx, log)
		l.Warn(ctx, "Failed to read SVG asset",
			logger_domain.String(logFieldArtefactID, artefactID),
			logger_domain.Error(err))
		return nil, true
	}
	parsedData := parseRawSVGData(ctx, artefactID, *buffer)
	putSVGBuffer(buffer)
	return parsedData, false
}

// createCaches initialises both component and SVG caches with the specified
// configuration.
//
// Takes config (*DataLoaderAdapterConfig) which provides cache capacity and TTL settings.
//
// Returns *otter.Cache[string, *render_dto.ComponentMetadata] which is the component
// metadata cache.
// Returns *otter.Cache[string, *render_domain.ParsedSvgData] which is the SVG data cache.
func createCaches(
	config *DataLoaderAdapterConfig,
) (*otter.Cache[string, *render_dto.ComponentMetadata], *otter.Cache[string, *render_domain.ParsedSvgData]) {
	componentRefreshTTL := time.Duration(float64(config.ComponentCacheTTL) * cacheRefreshTTLMultiplier)
	svgRefreshTTL := time.Duration(float64(config.SVGCacheTTL) * cacheRefreshTTLMultiplier)

	componentCache := otter.Must(&otter.Options[string, *render_dto.ComponentMetadata]{
		MaximumSize:       config.ComponentCacheCapacity,
		ExpiryCalculator:  otter.ExpiryWriting[string, *render_dto.ComponentMetadata](config.ComponentCacheTTL),
		RefreshCalculator: otter.RefreshWriting[string, *render_dto.ComponentMetadata](componentRefreshTTL),
		StatsRecorder:     stats.NewCounter(),
		MaximumWeight:     0,
		InitialCapacity:   0,
		Weigher:           nil,
		OnDeletion:        nil,
		OnAtomicDeletion:  nil,
		Executor:          nil,
		Clock:             nil,
		Logger:            nil,
	})

	svgCache := otter.Must(&otter.Options[string, *render_domain.ParsedSvgData]{
		MaximumSize:       config.SVGCacheCapacity,
		ExpiryCalculator:  otter.ExpiryWriting[string, *render_domain.ParsedSvgData](config.SVGCacheTTL),
		RefreshCalculator: otter.RefreshWriting[string, *render_domain.ParsedSvgData](svgRefreshTTL),
		StatsRecorder:     stats.NewCounter(),
		MaximumWeight:     0,
		InitialCapacity:   0,
		Weigher:           nil,
		OnDeletion:        nil,
		OnAtomicDeletion:  nil,
		Executor:          nil,
		Clock:             nil,
		Logger:            nil,
	})

	return componentCache, svgCache
}

// isContextCancellation reports whether err reflects the caller's context ending rather
// than a genuine loader failure.
//
// Takes err (error) which is the error to classify.
//
// Returns bool which is true only when the caller's own context ended and err reflects
// it.
func isContextCancellation(ctx context.Context, err error) bool {
	if ctx.Err() == nil {
		return false
	}
	return errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}

// getCacheWithFastPath combines an empty-key guard, a cache fast path, and the slow path
// into a single generic helper. It avoids tracing and loader allocation overhead on cache
// hits.
//
// Takes key (string) which identifies the cache entry to retrieve.
// Takes emptyKeyError (string) which is the error message returned when key is empty.
// Takes cache (*otter.Cache) which stores the cached values.
// Takes bulkLoader (otter.BulkLoader) which fetches values on cache miss.
// Takes counters (cacheMetrics) which holds the error, hit, and miss counters.
// Takes slowConfig (cacheSlowConfig) which configures span name, duration histogram, and
// error reporting for the slow path.
//
// Returns *T which is the cached or freshly loaded value.
// Returns error when key is empty or the slow path fails.
func getCacheWithFastPath[T any](
	ctx context.Context,
	key string,
	emptyKeyError string,
	cache *otter.Cache[string, *T],
	bulkLoader otter.BulkLoader[string, *T],
	counters cacheMetrics,
	slowConfig cacheSlowConfig,
) (*T, error) {
	if key == "" {
		counters.ErrorCounter.Add(ctx, 1)
		return nil, errors.New(emptyKeyError)
	}

	if result, ok := cache.GetIfPresent(key); ok {
		counters.HitCounter.Add(ctx, 1)
		return result, nil
	}

	counters.MissCounter.Add(ctx, 1)
	return getCacheSlow(ctx, key, cache, bulkLoader, slowConfig)
}

// getCacheSlow is a generic helper for cache miss handling with full tracing. It creates
// a span, records duration metrics, and handles errors consistently.
//
// Takes key (string) which identifies the cache entry to retrieve.
// Takes cache (*otter.Cache) which stores the cached values.
// Takes bulkLoader (otter.BulkLoader) which fetches values on cache miss.
// Takes config (cacheSlowConfig) which provides span name, metrics, and error message
// configuration.
//
// Returns T which is the cached or freshly loaded value.
// Returns error when the bulk loader fails or the key is not found.
func getCacheSlow[T any](
	ctx context.Context,
	key string,
	cache *otter.Cache[string, T],
	bulkLoader otter.BulkLoader[string, T],
	config cacheSlowConfig,
) (T, error) {
	ctx, l := logger_domain.From(ctx, log)
	ctx, span, l := l.Span(ctx, config.spanName)
	defer span.End()

	startTime := time.Now()

	loader := otter.LoaderFunc[string, T](func(ctx context.Context, k string) (T, error) {
		results, err := bulkLoader.BulkLoad(ctx, []string{k})
		if err != nil {
			var zero T
			return zero, err
		}
		if value, ok := results[k]; ok {
			return value, nil
		}
		var zero T
		return zero, otter.ErrNotFound
	})

	result, err := cache.Get(ctx, key, loader)

	duration := time.Since(startTime).Milliseconds()
	config.durationHist.Record(ctx, float64(duration))

	if err != nil {
		var zero T
		switch {
		case errors.Is(err, otter.ErrNotFound):
		case isContextCancellation(ctx, err):
			l.Trace(ctx, "Cache load cancelled", logger_domain.Error(err))
		default:
			l.ReportError(ctx, span, err, config.errorMessage)
			config.errorCounter.Add(ctx, 1)
		}
		return zero, err
	}

	return result, nil
}

// findJSVariant returns the component entrypoint variant to serve.
//
// Several entrypoints can coexist, for example the previous build's and the one the dev
// server compiled after an edit, so the choice is the registry's servable variant
// (registry_dto.ArtefactMeta.ServableVariantMatching) rather than the first listed.
//
// Takes artefact (*registry_dto.ArtefactMeta) which holds the variants to search.
//
// Returns *registry_dto.Variant which is the entrypoint to serve, or nil if none exists.
func findJSVariant(artefact *registry_dto.ArtefactMeta) *registry_dto.Variant {
	return artefact.ServableVariantMatching(isComponentEntrypoint, "")
}

// isComponentEntrypoint reports whether a variant is a component's JavaScript entrypoint.
//
// Takes variant (*registry_dto.Variant) which is the variant to check.
//
// Returns bool which is true for a component-js variant with the entrypoint role.
func isComponentEntrypoint(variant *registry_dto.Variant) bool {
	return variant.MetadataTags.Get(registry_dto.TagType) == "component-js" &&
		variant.MetadataTags.Get(registry_dto.TagRole) == "entrypoint"
}

// openSVGVariantStream opens the data stream for the preferred SVG variant.
//
// It falls back to the source variant when the preferred variant's blob is transiently
// missing during a cold-start build. The source blob is materialised before any derived
// (minified) variant, so it is the reliable fallback; falling back only on a missing blob
// keeps genuine read failures and parse errors surfaced.
//
// Takes registryService (registry_domain.RegistryService) which provides access to
// variant data.
// Takes artefact (*registry_dto.ArtefactMeta) which owns the variants.
// Takes preferred (*registry_dto.Variant) which is the preferred variant to load first.
//
// Returns io.ReadCloser which streams the SVG bytes; the caller must close it.
// Returns error when the preferred stream fails for any reason other than a missing blob,
// or when both the preferred and source blobs are missing.
func openSVGVariantStream(
	ctx context.Context,
	registryService registry_domain.RegistryService,
	artefact *registry_dto.ArtefactMeta,
	preferred *registry_dto.Variant,
) (io.ReadCloser, error) {
	svgStream, err := registryService.GetVariantData(ctx, preferred)
	if err == nil {
		return svgStream, nil
	}
	if !errors.Is(err, registry_domain.ErrBlobNotFound) {
		return nil, fmt.Errorf("failed to get stream for SVG '%s': %w", artefact.ID, err)
	}

	sourceVariant := findServedSourceVariant(artefact)
	if sourceVariant == nil || sourceVariant == preferred {
		return nil, fmt.Errorf("failed to get stream for SVG '%s': %w", artefact.ID, err)
	}

	sourceStream, sourceErr := registryService.GetVariantData(ctx, sourceVariant)
	if sourceErr != nil {
		return nil, fmt.Errorf("failed to get source fallback stream for SVG '%s': %w", artefact.ID, sourceErr)
	}
	return sourceStream, nil
}

// putSVGBuffer resets buffer and returns it to svgBufferPool unless its capacity grew
// beyond maxPooledSVGBufferCapacity.
//
// Takes buffer (*[]byte) which is the pooled byte slice to recycle.
func putSVGBuffer(buffer *[]byte) {
	if buffer == nil || cap(*buffer) > maxPooledSVGBufferCapacity {
		return
	}
	*buffer = (*buffer)[:0]
	svgBufferPool.Put(buffer)
}

// readRawSVGFromArtefact reads the preferred SVG variant into a pooled buffer. The caller
// must return a successful result to putSVGBuffer after use.
//
// Takes registryService (registry_domain.RegistryService) which opens variant streams.
// Takes artefact (*registry_dto.ArtefactMeta) which supplies the available variants.
//
// Returns *[]byte which holds the SVG bytes on success or is nil on error.
// Returns error when the artefact or variant is missing, opening or reading fails, or the
// input exceeds svgasset.DefaultMaxInputBytes.
func readRawSVGFromArtefact(
	ctx context.Context,
	registryService registry_domain.RegistryService,
	artefact *registry_dto.ArtefactMeta,
) (*[]byte, error) {
	if artefact == nil {
		return nil, errors.New("cannot get SVG from a nil artefact")
	}

	bestVariant := findSVGVariant(artefact)
	if bestVariant == nil {
		return nil, fmt.Errorf("no suitable variant (minified or source) found for SVG artefact '%s'", artefact.ID)
	}

	svgStream, err := openSVGVariantStream(ctx, registryService, artefact, bestVariant)
	if err != nil {
		return nil, err
	}
	defer func() { _ = svgStream.Close() }()

	buffer, ok := svgBufferPool.Get().(*[]byte)
	if !ok {
		buffer = new(make([]byte, 0, defaultSVGBufferCapacity))
	}

	limited := io.LimitReader(contextaware.NewReader(ctx, svgStream), int64(svgasset.DefaultMaxInputBytes)+1)
	bytesBuffer := bytes.NewBuffer((*buffer)[:0])
	_, err = bytesBuffer.ReadFrom(limited)
	*buffer = bytesBuffer.Bytes()
	if err != nil {
		putSVGBuffer(buffer)
		return nil, fmt.Errorf("failed to read from SVG stream for '%s': %w", artefact.ID, err)
	}
	if len(*buffer) > svgasset.DefaultMaxInputBytes {
		putSVGBuffer(buffer)
		return nil, fmt.Errorf("SVG '%s' exceeds %d bytes: %w", artefact.ID, svgasset.DefaultMaxInputBytes, svgasset.ErrInputTooLarge)
	}

	return buffer, nil
}

// parseRawSVGData builds a cache entry from SVG markup.
//
// For malformed markup, the entry owns a copy of the original bytes to use verbatim.
// Exceeding a parser limit logs a warning and leaves the entry empty.
//
// Takes artefactID (string) which identifies the SVG asset.
// Takes rawBytes ([]byte) which contains the original SVG markup.
//
// Returns *render_domain.ParsedSvgData which contains the parsed sprite data or the
// fallback representation.
func parseRawSVGData(ctx context.Context, artefactID string, rawBytes []byte) *render_domain.ParsedSvgData {
	parsed, err := svgasset.Parse(rawBytes)
	if err != nil {
		if isSVGLimitError(err) {
			ctx, l := logger_domain.From(ctx, log)
			l.Warn(ctx, "SVG asset exceeds a parser limit; rendering an empty symbol instead of embedding it",
				logger_domain.String(logFieldArtefactID, artefactID),
				logger_domain.Error(err))
			return buildParsedSVGData(ctx, artefactID, nil, "")
		}
		return buildParsedSVGData(ctx, artefactID, nil, string(rawBytes))
	}

	attributes := make([]ast_domain.HTMLAttribute, len(parsed.RootAttributes))
	for index, attribute := range parsed.RootAttributes {
		attributes[index] = ast_domain.HTMLAttribute{
			Name:           attribute.Name,
			Value:          attribute.Value,
			Location:       ast_domain.Location{},
			NameLocation:   ast_domain.Location{},
			AttributeRange: ast_domain.Range{},
		}
	}

	symbolResult := svgasset.BuildSymbolAndDefs(artefactID, parsed)
	if symbolResult.FellBack {
		warnSVGSpriteFallback(ctx, artefactID)
	}

	return &render_domain.ParsedSvgData{
		Attributes:        attributes,
		InnerHTML:         parsed.InnerHTML,
		CachedSymbol:      symbolResult.Symbol,
		CachedDefs:        symbolResult.Defs,
		EscapedArtefactID: symbolResult.EscapedArtefactID,
	}
}

// buildParsedSVGData creates a ParsedSvgData with all fields populated, pre-computing the
// symbol string at load time to avoid per-request allocation overhead.
//
// When the sprite transform falls back to a verbatim copy (oversized or unparseable
// content), it records a metric and warns so the degradation is observable.
//
// Takes artefactID (string) which identifies the SVG artefact.
// Takes attributes ([]ast_domain.HTMLAttribute) which contains the SVG element
// attributes.
// Takes innerHTML (string) which holds the SVG content.
//
// Returns *render_domain.ParsedSvgData which is the fully populated SVG data with cached
// symbol.
func buildParsedSVGData(ctx context.Context, artefactID string, attributes []ast_domain.HTMLAttribute, innerHTML string) *render_domain.ParsedSvgData {
	data := &render_domain.ParsedSvgData{
		Attributes:        attributes,
		InnerHTML:         innerHTML,
		CachedSymbol:      "",
		CachedDefs:        "",
		EscapedArtefactID: svgasset.FormatEscapedArtefactID(artefactID),
	}

	var fellBack bool
	data.CachedSymbol, data.CachedDefs, fellBack = render_domain.ComputeSymbolAndDefs(artefactID, data)
	if fellBack {
		warnSVGSpriteFallback(ctx, artefactID)
	}
	return data
}

// warnSVGSpriteFallback records the sprite fallback metric and logs a warning once.
//
// Takes artefactID (string) which identifies the SVG asset.
func warnSVGSpriteFallback(ctx context.Context, artefactID string) {
	ctx, l := logger_domain.From(ctx, log)
	svgTransformFallbackCount.Add(ctx, 1)
	l.Warn(ctx, "SVG sprite transform fell back to a verbatim copy; gradients may not paint and identifiers are not namespaced",
		logger_domain.String(logFieldArtefactID, artefactID))
}

// findSVGVariant selects the ready minified SVG variant derived from the served source,
// falling back to that source (see selectMinifiedOrSource).
//
// Takes artefact (*registry_dto.ArtefactMeta) which contains the variants to search.
//
// Returns *registry_dto.Variant which is the ready minified-svg variant if found,
// otherwise the source variant, or nil if neither exists.
func findSVGVariant(artefact *registry_dto.ArtefactMeta) *registry_dto.Variant {
	return selectMinifiedOrSource(artefact, func(variant *registry_dto.Variant) bool {
		return variant.MetadataTags.Get(registry_dto.TagType) == "minified-svg"
	})
}

// isSVGLimitError reports whether err is one of svgasset's resource limit errors, as
// opposed to malformed markup.
//
// Takes err (error) which is the parse error.
//
// Returns bool which is true for a size, token, depth or identifier limit.
func isSVGLimitError(err error) bool {
	return errors.Is(err, svgasset.ErrInputTooLarge) ||
		errors.Is(err, svgasset.ErrTooManyTokens) ||
		errors.Is(err, svgasset.ErrNestingTooDeep) ||
		errors.Is(err, svgasset.ErrTooManyIDs)
}
