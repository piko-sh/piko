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

package bootstrap

// This file provides integration of the collection system into the Piko build pipeline.

import (
	"context"
	"fmt"
	"time"

	"piko.sh/piko/internal/cache/cache_domain"
	_ "piko.sh/piko/internal/collection/collection_adapters/cache_factory" // registers hybrid-collections cache blueprint
	"piko.sh/piko/internal/collection/collection_adapters/driver_asset_registrar"
	"piko.sh/piko/internal/collection/collection_adapters/driver_markdown"
	"piko.sh/piko/internal/collection/collection_adapters/driver_registry"
	"piko.sh/piko/internal/collection/collection_domain"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/markdown/markdown_domain"
	"piko.sh/piko/internal/shutdown"
	"piko.sh/safeconv"
	"piko.sh/safedisk"
)

const (
	// defaultHybridCacheMaxBytes caps the weight-based bound on the hybrid-collections
	// cache.
	defaultHybridCacheMaxBytes uint64 = 1 << 30

	// defaultHybridCacheWriteExpiration is the safety-net write expiration on the
	// hybrid-collections cache.
	defaultHybridCacheWriteExpiration = 1 * time.Hour
)

// createCollectionService creates and sets up the collection service with its providers.
// Call this once during bootstrap.
//
// The collection service handles:
//   - Processing GetCollection() calls found by the type resolver
//   - Working with collection providers (markdown, headless CMS, and others)
//   - Creating Go code annotations for the generator
//
// Takes c (*Container) which gives access to settings and dependencies.
//
// Returns collection_domain.CollectionService which is the ready service for processing
// collection requests.
// Returns error when sandbox creation fails or provider setup fails.
func createCollectionService(c *Container) (collection_domain.CollectionService, error) {
	ctx, l := logger_domain.From(c.GetAppContext(), log)
	l.Internal(ctx, "Creating collection service...")

	serverConfig := c.serverConfig

	baseDir := deref(serverConfig.Paths.BaseDir, ".")
	sandboxFactory, err := c.GetSandboxFactory()
	if err != nil {
		return nil, fmt.Errorf("failed to get sandbox factory: %w", err)
	}
	contentSandbox, err := sandboxFactory.Create("collection-content", baseDir, safedisk.ModeReadOnly)
	if err != nil {
		return nil, fmt.Errorf("failed to create content sandbox: %w", err)
	}

	shutdown.Register(c.GetAppContext(), "collection-content", func(context.Context) error { return contentSandbox.Close() })

	registry := driver_registry.NewMemoryRegistry()

	markdownParser := c.GetMarkdownParser()

	if markdownParser != nil {
		highlighter := c.GetHighlighter()
		renderer := c.GetRenderer()

		assetRegistrar := driver_asset_registrar.NewRegistryBackedRegistrar(c.GetRenderRegistry())

		mdService := markdown_domain.NewMarkdownService(markdownParser, highlighter)
		mdProvider := driver_markdown.NewMarkdownProvider(
			"markdown",
			contentSandbox,
			mdService,
			renderer,
			assetRegistrar,
		)

		if err := registry.Register(mdProvider); err != nil {
			return nil, fmt.Errorf("failed to register markdown provider: %w", err)
		}

		if highlighter != nil {
			l.Internal(ctx, "Registered markdown collection provider with syntax highlighting")
		} else {
			l.Internal(ctx, "Registered markdown collection provider")
		}
	} else {
		l.Internal(ctx, "No markdown parser configured - skipping markdown collection provider")
	}

	resolver, resolverErr := c.GetResolver()
	if resolverErr != nil {
		return nil, fmt.Errorf("failed to get resolver for collection service: %w", resolverErr)
	}

	collectionService := collection_domain.NewCollectionService(c.GetAppContext(), registry,
		collection_domain.WithDefaultSandbox(contentSandbox),
		collection_domain.WithResolver(resolver),
	)

	l.Internal(ctx, "Collection service initialised")

	return collectionService, nil
}

// initHybridCache swaps the hybrid collection cache from the startup otter instance
// (created during package init) to a service-managed instance so it appears in the dev
// widget's cache panel.
//
// Takes c (*Container) which provides access to the cache service.
func initHybridCache(c *Container) {
	ctx, l := logger_domain.From(c.GetAppContext(), log)

	cacheService, err := c.GetCacheService()
	if err != nil {
		l.Warn(ctx, "Cache service not available, hybrid cache will use startup otter instance",
			logger_domain.Error(err))
		return
	}

	hybridCache, err := cache_domain.NewCacheBuilder[string, collection_domain.HybridCacheValue](cacheService).
		FactoryBlueprint("hybrid-collections").
		Namespace("hybrid-collections").
		MaximumWeight(c.resolveHybridCacheMaxBytes()).
		Weigher(hybridCacheValueWeigher).
		WriteExpiration(c.resolveHybridCacheWriteExpiration()).
		Build(c.GetAppContext())
	if err != nil {
		l.Warn(ctx, "Failed to create service-managed hybrid cache, continuing with startup instance",
			logger_domain.Error(err))
		return
	}

	collection_domain.InitHybridCache(hybridCache)

	shutdown.Register(c.GetAppContext(), "HybridCollectionCache", func(ctx context.Context) error {
		return hybridCache.Close(ctx)
	})

	l.Internal(ctx, "Hybrid collection cache migrated to cache service")
}

// hybridCacheValueWeigher returns the byte cost of a hybrid cache entry as the sum of
// key, blob, and ETag lengths.
//
// Takes key (string) which is the cache key.
// Takes value (collection_domain.HybridCacheValue) which holds the blobs and ETag
// metadata for a hybrid collection.
//
// Returns uint32 which is the entry weight in bytes, clamped to the maximum uint32 value
// when the total would overflow.
func hybridCacheValueWeigher(key string, value collection_domain.HybridCacheValue) uint32 {
	total := len(key) + len(value.CurrentBlob) + len(value.SnapshotBlob) +
		len(value.CurrentETag) + len(value.SnapshotETag)
	return safeconv.IntToUint32(total)
}

// resolveHybridCacheMaxBytes returns the operator-supplied byte cap on the
// hybrid-collections cache.
//
// Returns uint64 which is the resolved byte cap.
func (c *Container) resolveHybridCacheMaxBytes() uint64 {
	if c.hybridCacheMaxBytesOverride > 0 {
		return c.hybridCacheMaxBytesOverride
	}
	return defaultHybridCacheMaxBytes
}

// resolveHybridCacheWriteExpiration returns the operator-supplied write expiration on the
// hybrid-collections cache.
//
// Returns time.Duration which is the resolved expiration.
func (c *Container) resolveHybridCacheWriteExpiration() time.Duration {
	if c.hybridCacheWriteExpirationOverride > 0 {
		return c.hybridCacheWriteExpirationOverride
	}
	return defaultHybridCacheWriteExpiration
}
