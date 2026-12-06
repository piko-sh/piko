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

package cache_provider_valkey_cluster

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"reflect"
	"sync"

	"golang.org/x/sync/singleflight"
	"piko.sh/piko/internal/cache/cache_domain"
	"piko.sh/piko/wdk/cache"
	"piko.sh/piko/wdk/logger"
)

var (
	// typedFactories holds the namespace constructors for K/V pairs registered through
	// RegisterTypes.
	typedFactories cache_domain.TypedNamespaceFactories[*ValkeyClusterProvider]

	// errUnsupportedCacheType is returned when a cache is created for a key and value pair
	// that is neither built in nor registered through RegisterTypes.
	errUnsupportedCacheType = errors.New("unsupported cache type")
)

// RegisterTypes enables Valkey Cluster caches with key type K and value type V.
//
// Call RegisterTypes before creating a cache with a custom type pair. Repeated calls
// for the same pair have no effect. String keys support []byte, string, int, int64 and
// any values without registration. Int keys support string, int and any values without
// registration.
func RegisterTypes[K comparable, V any]() {
	cache_domain.RegisterTypedNamespaceFactory(&typedFactories, createNamespaceGeneric[K, V])
}

// createValkeyClusterCache opens a namespace for a built-in or registered key and value
// type pair. An empty namespace selects "default".
//
// Takes p (*ValkeyClusterProvider) which owns the namespace.
// Takes namespace (string) which names the cache.
// Takes optionsAny (any) which supplies the typed cache options.
//
// Returns any which holds the new or existing cache.
// Returns error when the type pair is unsupported or an existing namespace uses
// different types.
func createValkeyClusterCache(p *ValkeyClusterProvider, namespace string, optionsAny any) (any, error) {
	switch opts := optionsAny.(type) {
	case cache.Options[string, []byte]:
		return createNamespaceGeneric(p, namespace, opts)
	case cache.Options[string, string]:
		return createNamespaceGeneric(p, namespace, opts)
	case cache.Options[string, int]:
		return createNamespaceGeneric(p, namespace, opts)
	case cache.Options[string, int64]:
		return createNamespaceGeneric(p, namespace, opts)
	case cache.Options[int, string]:
		return createNamespaceGeneric(p, namespace, opts)
	case cache.Options[string, any]:
		return createNamespaceGeneric(p, namespace, opts)
	case cache.Options[int, int]:
		return createNamespaceGeneric(p, namespace, opts)
	case cache.Options[int, any]:
		return createNamespaceGeneric(p, namespace, opts)
	}
	if created, found, err := typedFactories.Create(p, namespace, optionsAny); found {
		return created, err
	}
	return nil, fmt.Errorf(
		"%w %v for the valkey cluster provider: call "+
			"cache_provider_valkey_cluster.RegisterTypes[K, V]() for the key and value types before creating the cache",
		errUnsupportedCacheType, reflect.TypeOf(optionsAny),
	)
}

// createNamespaceGeneric is a helper that handles the type-specific Valkey Cluster cache
// creation.
//
// Takes p (*ValkeyClusterProvider) which supplies the cluster client and configuration.
// Takes namespace (string) which identifies the cache namespace to create or reuse.
// Takes options (cache.Options[K, V]) which provides per-namespace settings such as
// expiry and search schema.
//
// Returns cache.Cache[K, V] which is the created or reused cache instance.
// Returns error when the namespace already exists with incompatible types.
//
// Safe for concurrent use. Access is serialised by the provider mutex.
func createNamespaceGeneric[K comparable, V any](p *ValkeyClusterProvider, namespace string, options cache.Options[K, V]) (cache.Cache[K, V], error) {
	ctx, l := logger.From(context.Background(), log)

	namespace = cmp.Or(namespace, "default")

	p.mu.Lock()
	defer p.mu.Unlock()

	if existing, exists := p.caches[namespace]; exists {
		if cachedEntry, ok := existing.(cache.Cache[K, V]); ok {
			l.Internal(ctx, "Reusing existing Valkey Cluster namespace",
				logger.String("namespace", namespace))
			return cachedEntry, nil
		}
		return nil, fmt.Errorf("namespace '%s' already exists with different key/value types", namespace)
	}

	formattedNamespace := namespace
	if formattedNamespace[len(formattedNamespace)-1] != ':' {
		formattedNamespace = formattedNamespace + ":"
	}

	indexName := p.config.IndexPrefix + namespace

	adapter := &ValkeyClusterAdapter[K, V]{
		expiryCalculator:       options.ExpiryCalculator,
		refreshCalculator:      options.RefreshCalculator,
		sf:                     singleflight.Group{},
		registry:               p.config.Registry,
		client:                 p.client,
		listNodes:              nil,
		keyRegistry:            p.config.KeyRegistry,
		namespace:              formattedNamespace,
		ttl:                    p.config.DefaultTTL,
		operationTimeout:       p.config.OperationTimeout,
		atomicOperationTimeout: p.config.AtomicOperationTimeout,
		bulkOperationTimeout:   p.config.BulkOperationTimeout,
		flushTimeout:           p.config.FlushTimeout,
		searchTimeout:          p.config.SearchTimeout,
		maxComputeRetries:      p.config.MaxComputeRetries,
		allowUnsafeFLUSHDB:     p.config.AllowUnsafeFLUSHDB,
		schema:                 options.SearchSchema,
		indexName:              indexName,
		indexMu:                sync.Mutex{},
		indexCreated:           false,
		perEntry:               cache_domain.IsPerEntryExpiry(options.ExpiryCalculator),
	}

	p.caches[namespace] = adapter

	l.Internal(ctx, "Created new Valkey Cluster namespace",
		logger.String("namespace", namespace),
		logger.String("prefix", formattedNamespace))

	return adapter, nil
}
