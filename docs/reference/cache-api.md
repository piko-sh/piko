---
title: Cache API
description: Cache service, typed cache instances, search, and provider registration.
nav:
  sidebar:
    section: "reference"
    subsection: "services"
    order: 130
---

# Cache API

Piko's cache provides in-memory, distributed and multi-level caching with optional compression, encryption and full-text search. Each cache instance carries generic key and value parameters and sits inside a namespace. For the design rationale, see [About caching](../explanation/about-caching.md), and for task recipes, see [How to cache data](../how-to/cache.md).

## Service

| Function | Returns |
|---|---|
| `cache.NewService(defaultProviderName string) Service` | Constructs a new service. |
| `cache.GetDefaultService() (Service, error)` | Returns the service the bootstrap built. |
| `cache.RegisterProviderFactory(name, factory)` | Registers a domain-specific factory. It is usually called from `init()`. |

## Cache construction

```go
func CreateNamespace[K comparable, V any](ctx context.Context, service Service, providerName, namespace string, options Options[K, V]) (Cache[K, V], error)
func NewCache[K comparable, V any](service Service, options Options[K, V]) (Cache[K, V], error)
func NewCacheFromDefault[K comparable, V any](options Options[K, V]) (Cache[K, V], error)
func NewCacheBuilder[K comparable, V any](service Service) (*Builder[K, V], error)
func NewCacheBuilderFromDefault[K comparable, V any]() (*Builder[K, V], error)
```

`CreateNamespace` is the recommended entry point. It maps one namespace to each value type, which isolates entries and keeps key spaces from colliding. `NewCacheBuilderFromDefault` is the fluent shortcut once Piko has bootstrapped.

> **Note:** Treat one namespace as one value type. Sharing a namespace across `User` and `Product` causes their key spaces to overlap, so a `User{ID:42}` collides with a `Product{ID:42}`.

### Builder fluent API

The builder that `NewCacheBuilder` returns chains configuration before `Build(ctx)`. Its method names have **no `With` prefix**, as this example shows:

```go
myCache, err := builder.
    Provider("otter").
    Namespace("products").
    MaximumEntries(10000).
    Compression().
    Build(ctx)
```

The builder's methods fall into these groups:

| Group | Methods |
|---|---|
| Provider / source | `Provider(name)`, `Namespace(ns)`, `FactoryBlueprint(name)`, `MultiLevel(l1, l2)`, `L1Options(any)`, `L2Options(any)`, `L2CircuitBreaker(maxFailures, openTimeout)`, `Options(any)` |
| Capacity | `MaximumEntries(int)`, `MaximumWeight(uint64)`, `MaxEntryWeight(uint32)`, `InitialCapacity(int)`, `Weigher(func(K, V) uint32)` |
| Transformers | `Transformer(name, configs...)`, `Compression()`, `Encryption()`, `EncryptionWithService(any)` |
| Encoders | `Encoder(AnyEncoder)`, `TypedEncoder(EncoderPort[V])`, `DefaultEncoder(AnyEncoder)` |
| Time | `Expiration(time.Duration)`, `WriteExpiration(time.Duration)`, `AccessExpiration(time.Duration)`, `PerEntryExpiration()`, `ExpiryCalculator(...)`, `RefreshCalculator(...)` |
| Hooks | `OnDeletion(func(DeletionEvent[K, V]))`, `OnAtomicDeletion(func(DeletionEvent[K, V]))` |
| Stats / observability | `StatsRecorder(StatsRecorder)`, `Logger(Logger)` |
| Other | `Executor(func(operation func()))`, `Clock(Clock)`, `Searchable(*SearchSchema)` |

`Build(ctx)` creates the cache and returns any configuration error.

`Expiration` sets a fixed time to live (TTL) on writes. `AccessExpiration`
resets the TTL on each access. `PerEntryExpiration` turns on per-entry TTLs
without a default expiry.

The in-memory provider needs an expiration option to track per-entry TTLs. Without one, it ignores TTLs supplied to `SetWithTTL`, `ComputeWithTTL` and `SetExpiresAfter` and logs a warning.

#### TTL contract

Providers use these TTL rules:

| TTL | `SetWithTTL` and `ComputeWithTTL` | `SetExpiresAfter` |
|---|---|---|
| Positive | Expires after the TTL. Remote providers round values below one millisecond up to one millisecond. | Updates an existing entry's expiry. |
| Zero or negative, except `NoExpiry` | Writes as `Set` does. Under `PerEntryExpiration`, an existing entry keeps its expiry and a new entry has none. | Does nothing. |
| `NoExpiry` | Removes any expiry. | Removes any expiry. |

`ComputeWithTTL` applies its TTL only for `ComputeActionSet`. Remote
providers ignore `DefaultTTL` under `PerEntryExpiration`, but without that
option they use `DefaultTTL` for writes that carry no TTL. If persistence
is enabled, in-memory entries keep their expiry across restarts.

### Multi-level configuration

`MultiLevel(l1, l2)` selects both providers and stores values without builder-level encoding or transformation.

Computes run on L2 and then remove the key from L1. The next read copies the value and its remaining TTL from L2. A remote L2 may call the compute function more than once, so the function must be free of side effects. If L2 is unavailable, the compute runs on L1 alone. The table shows how each builder setting behaves in a multi-level cache:

| Setting | Behaviour in a multi-level cache |
|---|---|
| `Namespace` | Applies to both levels, keeping keys separate across namespaces in L2. |
| `MaximumEntries`, `MaximumWeight`, `InitialCapacity` | Apply to L1. |
| `Weigher` | Calculates entry weights for L1 and the combined cache's admission checks. |
| `MaxEntryWeight` | Applies to the combined cache. Oversized values reach neither level. |
| `Provider`, `FactoryBlueprint` | Conflict with `MultiLevel`. `Build` returns an error. |
| `Transformer`, `Compression`, `Encryption`, `EncryptionWithService` | Unsupported with `MultiLevel`. `Build` returns an error. |
| `Encoder`, `TypedEncoder`, `DefaultEncoder` | Unsupported with `MultiLevel`. `Build` returns an error. |

## The `Cache` interface

`Cache[K, V]` mirrors the [maypok86/otter v2](https://github.com/maypok86/otter) API. The sections below group its methods by purpose.

### Read

| Method | Purpose |
|---|---|
| `GetIfPresent(ctx, key) (V, bool, error)` | Returns the value if it is present and unexpired, or `(zero, false, nil)` on a miss. It does not call a loader. |
| `Get(ctx, key, loader) (V, error)` | Returns the value, calling `loader` on a miss. Concurrent misses for one key share a single load, which protects the data source from a stampede. |
| `GetEntry(ctx, key) (Entry[K, V], bool, error)` | Returns an entry snapshot with metadata and resets the access timer. |
| `ProbeEntry(ctx, key) (Entry[K, V], bool, error)` | Works like `GetEntry` but does not reset the access timer, which suits monitoring. |
| `All() iter.Seq2[K, V]` | Returns an iterator over every key-value pair. |
| `Keys() iter.Seq[K]` | Returns an iterator over keys. |
| `Values() iter.Seq[V]` | Returns an iterator over values. |

### Write

| Method | Purpose |
|---|---|
| `Set(ctx, key, value, tags...) error` | Stores a value with optional tag groups. |
| `SetWithTTL(ctx, key, value, ttl, tags...) error` | Stores a value with its own TTL. See the TTL contract above. |
| `Compute(ctx, key, fn) (V, bool, error)` | Updates an entry atomically. `fn` receives `(oldValue, found)` and returns `(newValue, ComputeAction)`. |
| `ComputeIfAbsent(ctx, key, fn) (V, bool, error)` | Computes only when the key is missing. |
| `ComputeIfPresent(ctx, key, fn) (V, bool, error)` | Computes only when the key exists. |
| `ComputeWithTTL(ctx, key, fn) (V, bool, error)` | Computes with a per-call TTL that `fn` returns in `ComputeResult[V]`. |
| `BulkGet(ctx, keys, bulkLoader) (map[K]V, error)` | Retrieves a batch of keys, and `bulkLoader` fills any misses. |
| `BulkSet(ctx, items, tags...) error` | Stores a batch of values. On Redis and Valkey it uses a pipeline and the multi-set (`MSET`) command. |

### Invalidate

| Method | Purpose |
|---|---|
| `Invalidate(ctx, key) error` | Removes a single entry. |
| `InvalidateByTags(ctx, tags...) (int, error)` | Removes every entry tagged with any of `tags` and returns the number removed. |
| `InvalidateAll(ctx) error` | Removes every entry. |

### Refresh

| Method | Purpose |
|---|---|
| `Refresh(ctx, key, loader) <-chan LoadResult[V]` | Reloads one key in the background. The cache serves the old value until the refresh completes. |
| `BulkRefresh(ctx, keys, bulkLoader)` | Starts a batched refresh without waiting for it to finish. |

### Time

| Method | Purpose |
|---|---|
| `SetExpiresAfter(ctx, key, duration) error` | Updates an existing entry's expiry. |
| `SetRefreshableAfter(ctx, key, duration) error` | Updates the refresh window on an existing entry. |

### Capacity, stats and lifecycle

| Method | Purpose |
|---|---|
| `EstimatedSize() int` | Approximate entry count. |
| `WeightedSize() uint64` | Total weight, or the same value as `EstimatedSize` when weights are off. |
| `GetMaximum() uint64` / `SetMaximum(size)` | Read or change the cache's maximum capacity. |
| `Stats() Stats` | Snapshot of the counters (hits, misses, evictions, load successes, load failures and total load time). `EstimatedSize()` and `WeightedSize()` report entry and weight totals. |
| `Close(ctx) error` | Releases resources. |

### Search

`Cache[K, V]` also exposes search when you configure the cache with a `SearchSchema`:

| Method | Purpose |
|---|---|
| `Search(ctx, query, *SearchOptions) (SearchResult[K, V], error)` | Full-text search across `TEXT` fields. |
| `Query(ctx, *QueryOptions) (SearchResult[K, V], error)` | Structured filtering, sorting and pagination without full-text search. |
| `SupportsSearch() bool` | Reports whether the provider supports search. |
| `GetSchema() *SearchSchema` | Returns the configured schema, or `nil`. |

`Search` and `Query` return `ErrSearchNotSupported` on providers without
search support. With a populated vector index, the in-memory provider
returns `ErrInvalidQueryVector` when a query vector has the wrong
dimension or zero magnitude on a cosine index. An entry with an invalid
vector remains cached but does not appear in vector search.

### Transactional providers

The fallback journal applies writes immediately and restores their previous values and remaining lifetimes on rollback. Asynchronous refreshes bypass the journal. Tag-based and whole-cache invalidation return errors. Use the journal from one goroutine.

Call `cache.BeginTransaction(ctx, c, opts...)` and finish with `Commit` or `Rollback`. A provider that implements `Transactional` supplies its own transaction. Otherwise the cache uses the fallback journal. Pass `cache.WithTransactionClock(clock)` when the cache uses a custom clock.

### Deletion-event hook

The builder's `OnDeletion(func(DeletionEvent[K, V]))` registers a callback for cache evictions, replacements and explicit invalidations, and `OnAtomicDeletion(...)` does the same with stricter ordering guarantees. The event's `Cause` field is one of the `Cause*` constants below.

### Search performance

Not every operation uses an index. The table below covers the otter provider, while a remote provider delegates to its own engine.

| Operation | Answered from |
|---|---|
| `Search` with a non-empty query | Inverted index |
| `Search` with an empty query | Full enumeration of live keys |
| `Query` | Full enumeration, then narrowed |
| `Eq`, `In`, `Gt`, `Ge`, `Lt`, `Le`, `Between` on a `Sortable` field | B-tree seek |
| The same operations on a field that is not `Sortable` | Linear pass |
| `Ne`, `Prefix` | Linear pass |
| Vector search | HNSW index |

Each query uses at most one index, for a filter that the index can serve, and the remaining filters then run linearly over the narrowed set.

Sorting on a `Sortable` field walks that field's whole B-tree, so it costs the size of the index, not the size of the result. For a small result set in a large cache, sorting on a non-indexed field is cheaper.

`Limit` defaults to 10 when unset. `cache.NoLimit` returns every match instead of paging through repeated scans.

For vector search, `TopK` caps the ranked candidates and `Limit` sets the page size.
`cache.NoLimit` returns all eligible hits after `Offset` within that candidate set.
`SearchResult.Candidates` reports the ranked candidate count. Redis and Valkey
apply `MinScore` to the returned page, so the count can include candidates below
the threshold outside that page.

## Options and builders

| Type | Purpose |
|---|---|
| `Options[K, V]` | Settings struct holding the provider, namespace, maximum size, TTL, encoder, transformers and stats recorder. |
| `Builder[K, V]` | Fluent configurator that returns a `Cache[K, V]` from `Build(ctx)`. |
| `Entry[K, V]` | Immutable snapshot with key, value, TTL and metadata. |
| `DeletionEvent[K, V]` | Payload for `OnDeletion` and `OnAtomicDeletion` callbacks. |
| `Loader[K, V]` | Interface with `Load(ctx, key) (V, error)`, which `Get(ctx, key, loader)` calls on a miss. |
| `LoaderFunc[K, V]` | Function adapter implementing `Loader`. |
| `BulkLoader[K, V]` | Batch variant of `Loader`. |
| `BulkLoaderFunc[K, V]` | Function adapter implementing `BulkLoader`. |
| `LoadResult[V]` | Outcome of a background load or refresh. |
| `ComputeResult[V]` | Compute outcome with optional TTL override. |
| `ExpiryCalculator[K, V]` | Custom TTL resolver per entry. |
| `RefreshCalculator[K, V]` | Custom refresh window per entry. |
| `Clock` | Injectable time source for tests. |
| `Logger` | Logger port. |
| `Stats` | Snapshot of hits, misses, evictions, loads, load failures and size. |
| `StatsRecorder` | Sink for stats events. |

## Search

Callers declare searchable fields with `SearchSchema` and `FieldSchema`, attach the schema to a cache through a builder option or provider configuration, and query with `SearchOptions` or `QueryOptions`, as in this example:

```go
schema := cache.NewSearchSchema(
    cache.TextField("title"),
    cache.TagField("category"),
    cache.SortableNumericField("price"),
)
```

### Field constructors

| Function | Type | Purpose |
|---|---|---|
| `TextField(name)` | `TEXT` | Tokenised full-text. |
| `TagField(name)` | `TAG` | Exact match. |
| `NumericField(name)` | `NUMERIC` | Range queries. |
| `SortableNumericField(name)` | `NUMERIC` sortable | Range queries and sorting. |
| `SortableTextField(name)` | `TEXT` sortable | Full-text search and sorting. |
| `GeoField(name)` | `GEO` | Coordinate-based queries. |
| `VectorField(name, dimension)` | `VECTOR` | Cosine similarity. |
| `VectorFieldWithMetric(name, dimension, metric)` | `VECTOR` | Custom distance metric. |
| `NewSearchSchema(fields...)` | (constructor) | Bundles fields. |
| `NewSearchSchemaWithAnalyser(analyser, fields...)` | (constructor) | Bundles fields with a `TextAnalyseFunc` for stemming, stop words and normalisation. |

### Field type constants

The field types are `FieldTypeText`, `FieldTypeTag`, `FieldTypeNumeric`, `FieldTypeGeo` and `FieldTypeVector`.

### Filter constructors

| Function | Operation |
|---|---|
| `Eq(field, value)` | Field equals value. |
| `Ne(field, value)` | Field does not equal value. |
| `Gt(field, value)` | Greater than. |
| `Ge(field, value)` | Greater than or equal. |
| `Lt(field, value)` | Less than. |
| `Le(field, value)` | Less than or equal. |
| `In(field, values...)` | Field value in set. |
| `Between(field, min, max)` | Inclusive range. |
| `Prefix(field, prefix)` | Prefix match on a `TAG` field. |

### Filter op constants

The filter operations are `FilterOpEq`, `FilterOpNe`, `FilterOpGt`, `FilterOpGe`, `FilterOpLt`, `FilterOpLe`, `FilterOpIn`, `FilterOpBetween` and `FilterOpPrefix`.

### Sort order

The sort orders are `SortAsc` and `SortDesc`.

### Search types

| Type | Purpose |
|---|---|
| `SearchOptions` | Full-text search configuration. |
| `QueryOptions` | Structured query without full-text. |
| `SearchResult[K, V]` | Result set with total count, hits and, for a vector search, the ranked candidate count. |
| `SearchHit[K, V]` | Single hit, with key, value, score and matched fields. |
| `Filter` | Filter condition, built with the filter constructors. |
| `TextAnalyseFunc` | Text analyser for stemming and tokenisation. |

A provider without search returns `ErrSearchNotSupported`.

## Transformers

Transformers apply compression or encryption to cached values. They chain, so the cache can compress a value and then encrypt it before storage. These constants name the transformer kinds:

| Constant | Meaning |
|---|---|
| `TransformerCompression` | Compression transformer. |
| `TransformerEncryption` | Encryption transformer. |
| `TransformerCustom` | User-supplied transformer. |

| Type | Purpose |
|---|---|
| `TransformerPort` | Interface with `Transform` and `Reverse` methods. |
| `TransformerType` | Enum of the constants above. |
| `TransformConfig` | The ordered set of enabled transformers and their settings, assembled by the builder from `Compression()`, `Encryption()` and `Transformer()`. |

Piko ships these implementations:

| Sub-package | Role |
|---|---|
| `cache_transformer_zstd` | Zstandard compression. |
| `cache_transformer_crypto` | AES-GCM encryption. |

In the chain `Compression().Encryption()`, the cache compresses first and then encrypts.

## Deletion causes and compute actions

| Constant | Meaning |
|---|---|
| `CauseInvalidation` | Explicit delete or tag invalidation. |
| `CauseReplacement` | Value overwritten by a later `Set`. |
| `CauseOverflow` | Evicted because the cache was full. |
| `CauseExpiration` | TTL elapsed. |
| `ComputeActionSet` | `Compute` (or one of its variants) returned a value to store. |
| `ComputeActionDelete` | The handler asked for the entry to be deleted. |
| `ComputeActionNoop` | The handler asked for no change. |
| `NoExpiry` | A TTL that removes any expiry from an entry. |

## Providers

| Sub-package | Role |
|---|---|
| `cache_provider_otter` | In-memory, generational, uses the TinyLFU eviction policy. Default. |
| `cache_provider_redis` | Redis via `go-redis`. |
| `cache_provider_redis_cluster` | Redis Cluster. |
| `cache_provider_valkey` | Valkey. |
| `cache_provider_valkey_cluster` | Valkey Cluster. |
| `cache_provider_multilevel` | L1 plus L2 composition. |
| `cache_provider_mock` | In-memory test double. |
| `cache_encoder_gob`, `cache_encoder_json` | Value encoders. |
| `cache_transformer_crypto`, `cache_transformer_zstd` | Stream transformers. |
| `cache_linguistics` | Text analyser used by search. |

### Key and value types

The Otter provider accepts any comparable key type and any value type. The Redis, Redis Cluster, Valkey and Valkey Cluster providers accept these pairs without registration:

- `[string, []byte]`, `[string, string]`, `[string, int]`, `[string, int64]` and `[string, any]`
- `[int, string]`, `[int, int]` and `[int, any]`

For any other pair, call `RegisterTypes[K, V]()` from the provider package, for example `cache_provider_valkey.RegisterTypes[string, Customer]()`, before you create the cache. Repeated calls for the same pair have no further effect. Creating a cache with an unregistered pair returns an error that names the pair and the function to call.

## Encoding

Some providers, such as Redis and Valkey, need values serialised. The encoding registry accepts a default encoder and type-specific overrides:

```go
registry := cache.NewEncodingRegistry(defaultEncoder)
```

The encoding API uses three types, `EncoderPort[V]`, `AnyEncoder` and `EncodingRegistry`.

## Counters

These helpers treat a `Cache[K, int64]` as a set of counters:

```go
func IncrementWithExpiry[K comparable](ctx context.Context, c Cache[K, int64], key K, delta int64, ttl time.Duration) (int64, bool, error)
func GetCounter[K comparable](ctx context.Context, c Cache[K, int64], key K) (int64, bool, error)
func ResetCounter[K comparable](ctx context.Context, c Cache[K, int64], key K) error
```

`IncrementWithExpiry` adds `delta` to a counter atomically and returns the new value. It sets `ttl` only when it creates the counter, so a cache built with `PerEntryExpiration` keeps the first expiry across later increments. A cache with a default TTL restarts the window on every increment, and a cache without expiry never resets the counter. `GetCounter` returns the current value and whether the counter exists, and `ResetCounter` removes the counter.

## Bootstrap options

| Option | Purpose |
|---|---|
| `piko.WithCacheProvider(name, provider)` | Registers a provider under a name. |
| `piko.WithDefaultCacheProvider(name)` | Marks a registered provider as default. |
| `piko.WithCacheService(service)` | Registers a fully configured service. |

## Errors

A `Loader` returns `ErrNotFound` when a value is missing from the data source.

## See also

- [About caching](../explanation/about-caching.md) for stampede protection, tiered caching and the reasoning behind transformer chains.
- [How to cache data](../how-to/cache.md) for adapter swapping, tag-based invalidation, search and transformer recipes.
- [Scenario 016: cached API](../../examples/scenarios/016_cached_api/) for an action-level cache example.
