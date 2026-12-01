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

package coordinator_adapters

import (
	"context"
	"fmt"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/cache/cache_domain"
	"piko.sh/piko/internal/coordinator/coordinator_domain"
	"piko.sh/piko/internal/logger/logger_domain"
)

const (
	// defaultCacheSize limits the build cache to the latest result and its annotated trees.
	defaultCacheSize = 1

	// EditorBuildResultCacheEntries bounds cached targeted analyses so returning to recently
	// analysed content can reuse its result.
	EditorBuildResultCacheEntries = 5
)

// buildResultCache implements BuildResultCachePort using the cache hexagon. It provides
// fast access to recent builds, useful for development servers where it can offer a quick
// undo by caching file states from moments before.
//
// Entries hold their type facts weakly, so the cache never keeps a type universe alive on
// its own. An entry whose type facts were collected is reported as a miss.
type buildResultCache struct {
	// cache is the underlying cache instance from the cache hexagon.
	cache cache_domain.Cache[string, buildResultEntry]

	// entries is the number of results kept.
	entries int
}

// BuildResultCacheOption configures a build result cache.
type BuildResultCacheOption func(*buildResultCacheOptions)

// buildResultCacheOptions holds the settings of a build result cache.
type buildResultCacheOptions struct {
	// entries is the number of results kept.
	entries int
}

// buildResultEntry holds a cached build result and a weak reference to its type facts.
type buildResultEntry struct {
	// result is the cached result with Types cleared.
	result *annotator_dto.ProjectAnnotationResult

	// types refers weakly to the result's type facts, or nil when the result had none.
	types annotator_dto.WeakTypeFacts
}

var (
	_ coordinator_domain.BuildResultCachePort = (*buildResultCache)(nil)
)

// Get retrieves a build result from the cache by its key.
//
// Takes key (string) which identifies the cached build result.
//
// Returns *annotator_dto.ProjectAnnotationResult which is the cached result.
// Returns error when the key is not found in the cache.
func (c *buildResultCache) Get(ctx context.Context, key string) (*annotator_dto.ProjectAnnotationResult, error) {
	ctx, l := logger_domain.From(ctx, log)
	ctx, span, l := l.Span(ctx, "BuildResultCache.Get",
		logger_domain.String(logKeyKey, key),
	)
	defer span.End()

	entry, found, err := c.cache.GetIfPresent(ctx, key)
	if err != nil {
		return nil, fmt.Errorf("retrieving build result cache entry for %q: %w", key, err)
	}

	if found {
		result, resolved := entry.restore()
		if !resolved {
			l.Trace(ctx, "Cache entry's type facts were collected; treating it as a miss.", logger_domain.String(logKeyKey, key))
			_ = c.cache.Invalidate(ctx, key)
			span.SetAttributes(attribute.String("cache.status", "MISS"))
			return nil, coordinator_domain.ErrCacheMiss
		}
		l.Trace(ctx, "Cache HIT.", logger_domain.String(logKeyKey, key))
		span.SetAttributes(attribute.String("cache.status", "HIT"))
		span.SetStatus(codes.Ok, "Cache hit")
		return result, nil
	}

	l.Trace(ctx, "Cache MISS.", logger_domain.String(logKeyKey, key))
	span.SetAttributes(attribute.String("cache.status", "MISS"))
	span.SetStatus(codes.Ok, "Cache miss")
	return nil, coordinator_domain.ErrCacheMiss
}

// Set stores a build result in the cache with the given key.
//
// A cache that keeps one result removes every earlier entry first, so the trees an
// earlier result holds are released at once rather than when the underlying cache next
// evicts. A longer history evicts its least recently used entries.
//
// Takes key (string) which identifies the cache entry.
// Takes result (*annotator_dto.ProjectAnnotationResult) which is the value to store.
//
// Returns error when the operation fails.
func (c *buildResultCache) Set(ctx context.Context, key string, result *annotator_dto.ProjectAnnotationResult) error {
	ctx, l := logger_domain.From(ctx, log)
	ctx, span, l := l.Span(ctx, "BuildResultCache.Set",
		logger_domain.String(logKeyKey, key),
	)
	defer span.End()

	if c.entries == 1 {
		_ = c.cache.InvalidateAll(ctx)
	}
	_ = c.cache.Set(ctx, key, newBuildResultEntry(result))

	l.Trace(ctx, "Cache entry stored.",
		logger_domain.String(logKeyKey, key),
		logger_domain.Int("current_size", c.cache.EstimatedSize()))
	span.SetStatus(codes.Ok, "Cache set successfully")
	return nil
}

// Clear removes all entries from the cache.
//
// Returns error when the operation fails.
func (c *buildResultCache) Clear(ctx context.Context) error {
	ctx, l := logger_domain.From(ctx, log)
	ctx, span, l := l.Span(ctx, "BuildResultCache.Clear")
	defer span.End()

	_ = c.cache.InvalidateAll(ctx)

	l.Internal(ctx, "Build result cache cleared successfully.")
	span.SetStatus(codes.Ok, "Cache cleared")
	return nil
}

// Close releases resources held by the cache.
func (c *buildResultCache) Close() {
	_ = c.cache.Close(context.Background())
}

// WithBuildResultCacheEntries keeps up to entries recent results instead of the last one.
//
// Takes entries (int) which is the number of results kept. Values below one keep the
// default.
//
// Returns BuildResultCacheOption which applies the setting.
func WithBuildResultCacheEntries(entries int) BuildResultCacheOption {
	return func(options *buildResultCacheOptions) {
		if entries > 0 {
			options.entries = entries
		}
	}
}

// NewBuildResultCache creates a new cache for build results, backed by the cache hexagon.
//
// Takes cacheService (cache_domain.Service) which provides the cache infrastructure.
// Takes opts (...BuildResultCacheOption) which configure the cache. By default the cache
// keeps only the last result.
//
// Returns coordinator_domain.BuildResultCachePort which provides build result caching
// with LRU eviction.
// Returns error when the cache cannot be created.
func NewBuildResultCache(ctx context.Context, cacheService cache_domain.Service, opts ...BuildResultCacheOption) (coordinator_domain.BuildResultCachePort, error) {
	options := buildResultCacheOptions{entries: defaultCacheSize}
	for _, opt := range opts {
		opt(&options)
	}
	c, err := cache_domain.NewCacheBuilder[string, buildResultEntry](cacheService).
		FactoryBlueprint(BlueprintBuildResults).
		Namespace("coordinator-build-results").
		MaximumEntries(options.entries).
		Build(ctx)
	if err != nil {
		return nil, fmt.Errorf("building build result cache: %w", err)
	}
	return &buildResultCache{cache: c, entries: options.entries}, nil
}

// newBuildResultEntry stores a result without pinning its type facts.
//
// Takes result (*annotator_dto.ProjectAnnotationResult) which is the result to cache.
//
// Returns buildResultEntry which holds a copy of the result with Types cleared and a weak
// reference to the facts.
func newBuildResultEntry(result *annotator_dto.ProjectAnnotationResult) buildResultEntry {
	if result == nil || result.Types == nil {
		return buildResultEntry{result: result, types: nil}
	}
	stored := *result
	stored.Types = nil
	return buildResultEntry{result: &stored, types: result.Types.Weaken()}
}

// restore returns the cached result with its type facts, if they are still in memory.
//
// Returns *annotator_dto.ProjectAnnotationResult which is the result to serve.
// Returns bool which is false when the result had type facts that were collected.
func (e buildResultEntry) restore() (*annotator_dto.ProjectAnnotationResult, bool) {
	if e.types == nil {
		return e.result, true
	}
	facts, ok := e.types.Strengthen()
	if !ok {
		return nil, false
	}
	served := *e.result
	served.Types = facts
	return &served, true
}
