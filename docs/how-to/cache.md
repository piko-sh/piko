---
title: How to cache data
description: Register a cache provider, create a typed cache, swap adapters, tag entries for group invalidation, run searches, and chain compression with encryption.
nav:
  sidebar:
    section: "how-to"
    subsection: "services"
    order: 50
---

# How to cache data

This guide shows how to register a cache backend, create a typed cache, read through it, invalidate entries, search indexed values and chain transformers.

## Register a provider at bootstrap

The Otter provider is an in-memory cache that uses the TinyLFU eviction policy, which makes it a good default for a server that runs as a single instance:

```go
package main

import (
    "log"

    "piko.sh/piko"
    "piko.sh/piko/wdk/cache/cache_provider_otter"
)

func main() {
    ssr := piko.New(
        piko.WithCacheProvider("memory", cache_provider_otter.NewOtterProvider()),
        piko.WithDefaultCacheProvider("memory"),
    )
    if err := ssr.Run(piko.RunModeProd); err != nil {
        log.Fatal(err)
    }
}
```

`cache_provider_otter.NewOtterProvider()` takes no arguments, so you set size and eviction limits for each namespace through `cache.Options[K, V]` when you call `cache.CreateNamespace`.

## Swap in a distributed adapter

When the application runs as several instances, they need a shared cache, so move to Redis or Valkey:

```go
import (
    "log"
    "os"

    "piko.sh/piko"
    "piko.sh/piko/wdk/cache"
    "piko.sh/piko/wdk/cache/cache_provider_redis"
)

registry := cache.NewEncodingRegistry(nil)

redisProvider, err := cache_provider_redis.NewRedisProvider(cache_provider_redis.Config{
    Address:  os.Getenv("REDIS_ADDR"), // host:port, for example localhost:6379
    Password: os.Getenv("REDIS_PASSWORD"),
    Registry: registry,
})
if err != nil {
    log.Fatal(err)
}

ssr := piko.New(
    piko.WithCacheProvider("redis", redisProvider),
    piko.WithDefaultCacheProvider("redis"),
)
```

`NewRedisProvider` pings the server while it is being constructed and returns an error if the server is unreachable. The `Config.Registry` field is required, because it is the `EncodingRegistry` that Redis uses to encode and decode cache values. You configure the Redis cluster (`cache_provider_redis_cluster`), Valkey (`cache_provider_valkey`) and Valkey cluster (`cache_provider_valkey_cluster`) providers in the same way.

The Redis and Valkey providers handle only a few common key and value pairs on their own, such as `[string, []byte]`, `[string, string]` and `[string, int64]`. For any other pair, such as a struct value, register the types with the provider package once before you create the cache:

```go
cache_provider_redis.RegisterTypes[string, Customer]()
```

Each of these provider packages has its own `RegisterTypes`, so call it from the package whose provider you registered. Otherwise, creating the cache returns an error that names the missing pair. The Otter provider needs no registration, because `cache.CreateNamespace`, `cache.NewCache` and `cache.NewCacheBuilder` register the types for it.

## Chain a local level-1 cache with a distributed level-2 cache

`cache_provider_multilevel` wraps two cache instances with the same key and value types. Reads check L1 first and fall through to L2 on a miss, while writes populate both. The adapter is generic over `[K, V]`, so the L1 and L2 caches must already share those types:

```go
import (
    "piko.sh/piko/wdk/cache"
    "piko.sh/piko/wdk/cache/cache_provider_multilevel"
)

tiered := cache_provider_multilevel.NewMultiLevelAdapter[string, Customer](
    ctx,
    "customer-tiered",
    l1Cache,
    l2Cache,
    cache_provider_multilevel.Config{
        MaxConsecutiveFailures: 5,
        OpenStateTimeout:       30 * time.Second,
    },
)

_ = tiered
```

`l1Cache` and `l2Cache` are `cache.ProviderPort[K, V]` instances. The circuit-breaker `Config` protects L2 from cascading failures, because it stops calling L2 for a while after several consecutive errors. The local L1 cache keeps hot reads fast, while L2 shares state across instances.

If you registered both providers with the cache service, use the builder to create the tiers instead. This example uses the `memory` and `redis` registrations from the earlier sections:

```go
builder, err := cache.NewCacheBuilderFromDefault[string, Customer]()
if err != nil {
    return err
}
tiered, err := builder.
    Namespace("customers").
    MultiLevel("memory", "redis").
    MaximumEntries(10_000).
    L2CircuitBreaker(5, 30*time.Second).
    Build(ctx)
```

`Namespace` separates customer keys from other caches at both levels, and `MaximumEntries` limits L1 to 10,000 entries. Check the error from `Build` before you use the cache, because the [multi-level configuration reference](../reference/cache-api.md#multi-level-configuration) lists builder options that cannot be combined.

## Create a typed cache

Each value type lives in its own namespace. Declare the cache once at package scope, so that every caller shares the same instance:

```go
package customer

import (
    "context"

    "piko.sh/piko/wdk/cache"
)

type Customer struct {
    ID       int64
    TenantID string
    Region   string
    Name     string
    Email    string
}

var customerCache cache.Cache[string, Customer]

func InitCache(ctx context.Context) error {
    service, err := cache.GetDefaultService()
    if err != nil {
        return err
    }

    customerCache, err = cache.CreateNamespace[string, Customer](
        ctx, service, "memory", "customer",
        cache.Options[string, Customer]{MaximumEntries: 10000},
    )
    return err
}
```

## Read through the cache

When a miss should fetch the value from the source, pass a loader to `Get`. `cache.LoaderFunc` turns an ordinary function into a loader:

```go
func GetCustomer(ctx context.Context, id string) (Customer, error) {
    return customerCache.Get(ctx, id, cache.LoaderFunc[string, Customer](
        func(ctx context.Context, k string) (Customer, error) {
            return loadCustomerFromDB(ctx, k)
        },
    ))
}
```

The loader runs at most once at a time for each key, so parallel callers for the same key wait for the first loader, which prevents a stampede of loads when a popular key expires. When a miss should not trigger a load, use `GetIfPresent(ctx, key)` instead.

## Compute atomically

When you need to read a value, change it and write it back as one step, use `Compute`:

```go
customerCache.Compute(ctx, id, func(current Customer, found bool) (Customer, cache.ComputeAction) {
    if !found {
        return Customer{}, cache.ComputeActionNoop
    }
    current.Name = strings.ToUpper(current.Name)
    return current, cache.ComputeActionSet
})
```

Return `ComputeActionDelete` to evict the entry, or `ComputeActionNoop` to leave it untouched. To compute a value only when the key is absent or only when it is present, use `ComputeIfAbsent` or `ComputeIfPresent`, and to set a TTL on the call, use `ComputeWithTTL`.

## Tag entries for group invalidation

`Set` accepts any number of tags after the value, and `InvalidateByTags` later removes every entry that carries any of the given tags and returns how many it removed. Tag each entry as you store it:

```go
customerCache.Set(ctx, strconv.FormatInt(customer.ID, 10), customer, "tenant:"+customer.TenantID, "region:"+customer.Region)
```

When a tenant changes subscription tier, invalidate every cached entry for that tenant in one call, so that you neither scan the whole cache nor track key lists in application code:

```go
removed, _ := customerCache.InvalidateByTags(ctx, "tenant:"+tenantID)
```

## Set a TTL

To expire an entry after a fixed time, call `SetWithTTL`:

```go
customerCache.SetWithTTL(ctx, id, customer, 10*time.Minute, "tenant:"+tenantID)
```

When entries need their own TTLs, build the cache with `PerEntryExpiration()` and then use `SetWithTTL`, `ComputeWithTTL` or `SetExpiresAfter`. If the cache has no expiration option, the in-memory provider ignores per-entry TTLs and logs a warning.

Use `cache.NoExpiry` to remove an entry's expiry. Under `PerEntryExpiration()`, a later `Set` keeps the existing expiry. For background refresh, set `Options.RefreshCalculator`. The [cache API reference](../reference/cache-api.md#ttl-contract) gives the full TTL rules.

## Search cached values

When the provider supports a search index, declare the schema as you create the cache:

```go
schema := cache.NewSearchSchema(
    cache.TextField("name"),
    cache.TagField("region"),
    cache.SortableNumericField("createdAt"),
)

opts := cache.Options[string, Customer]{
    MaximumEntries: 10000,
    SearchSchema:   schema,
}
```

For full-text queries, call `Search` with the query text and options, or pass `nil` for the options to accept the defaults:

```go
results, err := customerCache.Search(ctx, "alice", &cache.SearchOptions{
    Filters: []cache.Filter{
        cache.Eq("region", "EU"),
    },
    SortBy:    "createdAt",
    SortOrder: cache.SortDesc,
    Limit:     20,
})
```

For structured filtering without a text query, call `Query(ctx, opts)`:

```go
results, err := customerCache.Query(ctx, &cache.QueryOptions{
    Filters: []cache.Filter{
        cache.Eq("region", "EU"),
        cache.Gt("createdAt", startTimestamp),
    },
    SortBy:    "createdAt",
    SortOrder: cache.SortDesc,
    Limit:     20,
})
```

Providers that have no search support return `ErrSearchNotSupported` from both calls.

## Compress and encrypt cached values

To compress and encrypt values before they reach the provider, use the cache builder's `Compression()` and `Encryption()` helpers. The blank imports register the `zstd` and `crypto-service` transformers that those helpers use:

```go
import (
    _ "piko.sh/piko/wdk/cache/cache_transformer_crypto"
    _ "piko.sh/piko/wdk/cache/cache_transformer_zstd"
    "piko.sh/piko/wdk/cache"
)

builder, err := cache.NewCacheBuilderFromDefault[string, Customer]()
if err != nil {
    return err
}

customerCache, err := builder.
    Provider("memory").
    Namespace("customer").
    MaximumEntries(10000).
    Compression().
    Encryption().
    Build(ctx)
```

To configure zstd yourself, pass a config to `Transformer("zstd", config)`:

```go
import (
    "piko.sh/piko/wdk/cache"
    "piko.sh/piko/wdk/cache/cache_transformer_zstd"
)

zstdConfig := cache_transformer_zstd.DefaultConfig()

customerCache, err := builder.
    Provider("memory").
    Namespace("customer").
    MaximumEntries(10000).
    Transformer("zstd", zstdConfig).
    Transformer("crypto-service").
    Build(ctx)
```

`Encryption()` uses the crypto service registered through `WithCryptoService`, and `EncryptionWithService(service)` lets you pass a different one. [About caching](../explanation/about-caching.md) explains why the transformers run in this order.

## Invalidate a single entry

To remove one entry, call `Invalidate` with its key:

```go
customerCache.Invalidate(ctx, id)
```

To clear everything, call `customerCache.InvalidateAll(ctx)`. Piko has no call that invalidates a list of keys at once, so loop over `Invalidate`, or tag the entries and remove them with `InvalidateByTags`.

## Observe cache behaviour

To see how well a cache performs, call `customerCache.Stats()`, which returns hits, misses, evictions, loads and the current size. You can log these figures, or pass a `cache.StatsRecorder` to the builder's `.StatsRecorder(recorder)` to send them somewhere else.

To audit removals, register a callback with the builder's `OnDeletion`, or with `OnAtomicDeletion` when you need stricter ordering:

```go
myCache, err := builder.
    Provider("memory").
    Namespace("customers").
    OnDeletion(func(event cache.DeletionEvent[string, Customer]) {
        metrics.Inc("cache.eviction", "cause", strconv.Itoa(int(event.Cause)))
    }).
    Build(ctx)
```

## See also

The following pages cover caching in more depth:

- [Cache API reference](../reference/cache-api.md) for every method, constructor, and constant.
- [About caching](../explanation/about-caching.md) for stampede protection, tiered caching, and transformer chain rationale.
- [Scenario 016: cached API](../../examples/scenarios/016_cached_api/) for an action-level cache example.
