---
title: About caching
description: Stampede protection, tiered caching, compute patterns and why tag-based invalidation sits alongside key-based.
nav:
  sidebar:
    section: "explanation"
    subsection: "operations"
    order: 60
---

# About caching

Caching looks simple from the outside, because a cache stores a value under a key and returns it faster next time. A cache that survives production traffic has to do more, though. It must stop many callers loading the same value at once, share values between server instances, update values atomically and invalidate related entries together. Piko's cache API follows the design of the Otter library (`maypok86/otter/v2`) and adds the hooks that multi-instance deployments need, and this page explains the reasoning behind each part.

## Stampede protection through loaders

A cache miss that triggers an expensive load is easy to get wrong. If ten concurrent requests hit the same missing key, a naive cache runs the loader ten times, the database receives ten identical queries, and under modest load the service can fail in a cascade. This pile-up is called a cache stampede.

Piko's `Get(ctx, key, loader)` prevents this by serialising concurrent loads for the same key. The first caller runs the loader while every other caller waiting for that key blocks on its result, and when the loader finishes, all callers receive the value, so that process runs only one database query.

The serialisation comes from the underlying Otter cache, which acts as the local first level (L1). It applies cleanly to single-process deployments and to multilevel deployments where every instance has its own L1, but it is not a distributed lock. An L2-only deployment that bypasses the local Otter layer and talks straight to Redis or Valkey (the shared second level) merges loads within each instance at best, so it may still see one loader run per instance under contention. Merging loads across instances needs either the multilevel wrapper in front of L2 or a provider-side feature such as a Redis lock.

For the same reason, application code should prefer `Get` (the form that takes a loader) over calling `GetIfPresent` and then populating the cache by hand. The manual pattern works, but the caller has to re-implement the serialisation, whereas `Get` provides it wherever the Otter layer is present.

## Compute patterns as atomic updates

Sometimes the caller wants to update a value rather than fetch it, and the cache should not introduce race conditions when it does. The compute family of methods reads and updates an entry as one atomic step, as this increment on a `counters` cache shows:

```go
counter, _, err := counters.Compute(ctx, key, func(current Counter, found bool) (Counter, cache.ComputeAction) {
    current.Value++
    return current, cache.ComputeActionSet
})
```

The callback runs under a lock for that key, so concurrent `Compute` calls for the same key run one after another. The cache then works as a coordination tool as well as a store, which suits rate limiters, counters and any value that several goroutines read, modify and write back.

`ComputeIfAbsent`, `ComputeIfPresent` and `ComputeWithTTL` are variants for cases where the callback should run only when the entry is absent or present, or where the new entry needs its own TTL.

`ComputeAction` lets the callback decide what happens after it computes, with three options that store the new value, delete the entry or make no change. Because the choice is explicit, a callback that produces a zero value returns `ComputeActionNoop` instead of accidentally filling the cache with zeros.

## Tiered caching for multi-instance deployments

A local cache works well while the application runs as a single process, but multi-instance deployments face a choice. A purely distributed cache (Redis, Valkey) gives every instance the same view but adds a network hop to every read. A purely local cache is fast, but each instance has its own misses, and a value loaded by instance A is not visible to instance B.

Piko's `cache_provider_multilevel` is the compromise, with the local Otter cache in each instance as level 1 and the shared Redis or Valkey cache as level 2. A read checks L1 first and falls back to L2 on a miss. If L2 has the value, the cache populates L1 and returns it, and if L2 misses too, the loader runs and both levels receive the new value.

The trade-off is staleness, because an instance that holds a value in L1 does not see an L2 invalidation. The L1 TTL therefore sets how stale a multilevel read can be. Short L1 TTLs give near-fresh reads at the cost of more L2 round-trips, while long L1 TTLs give faster reads with a larger staleness window, so the right bound depends on how much staleness the application can tolerate.

Data that must be strictly consistent across instances belongs in L2 directly, without the multilevel wrapper. For data where a minute or two of staleness is acceptable, such as a product catalogue or configuration, the multilevel cache is the better fit.

## Transformer chains

Transformers change the stored bytes of a value on write and reverse the change on read, so each transformer is a pair of matching functions. A compression transformer writes zstd-compressed bytes and decompresses them on read, and an encryption transformer encrypts on write and decrypts on read.

Transformers can be chained. The builder assembles an ordered list of registered transformer names from the `Compression()`, `Encryption()` and `Transformer()` calls, and writes run forwards through the list while reads run backwards. A natural chain puts compression first and encryption second. Compressing first keeps the ciphertext small, whereas encrypting first is pointless because encrypted output does not compress.

Chaining keeps each transformer small, because `cache_transformer_zstd` only compresses with zstd and `cache_transformer_crypto` only encrypts with AES-GCM. A custom transformer for domain-specific serialisation (for example, FlatBuffers) joins the same chain without either built-in transformer knowing about it.

## Why tag-based invalidation exists alongside key-based

The cache stores key and value pairs, so invalidating by key is the natural operation. Real applications often need to invalidate a group of entries together, though. When a tenant switches plans, every cached entry for that tenant goes stale, and walking the cache to find those entries is slow, while tracking which keys belong to which tenant in application code invites mistakes.

Tags solve this problem, because an entry can carry a list of tags when it is written:

```go
cache.Set(ctx, key, value, "tenant:42", "region:eu")
```

`InvalidateByTags(ctx, "tenant:42")` then removes every entry that carries the tag in one call, and it accepts several tags at once and returns the number of entries removed. The cache maintains the index from tags to keys itself, so applications describe the group an entry belongs to and invalidate by group instead of tracking keys.

Tags do not replace keys, because a value still has exactly one key. They act as a secondary index that makes group invalidation efficient.

## Why search sits inside the cache

Most caches only store and fetch by key. Piko's cache supports an optional search index as well, because some data needs both kinds of access. A product catalogue cache benefits from a free-text query over `title` alongside the ability to fetch a single product by ID, and splitting the two into a cache for reads by ID and a separate search index would duplicate both the data and the invalidation logic.

Providers that ship a search index (the in-memory Otter provider, Redis with RediSearch and Valkey with its search module) expose it through `Search` for free-text queries and `Query` for structured filtering, and providers without one return `ErrSearchNotSupported`. Callers declare the schema when they create the cache, and the provider indexes entries on write, including values loaded through `Get`. Typed helpers such as `Eq`, `Gt` and `Between` build filters instead of raw query strings, which keeps the query vocabulary small and lets the compiler check it. The [cache API reference](../reference/cache-api.md) lists the options and filter helpers.

## Why typed namespaces

A cache for `[]byte` values is awkward in an application that caches `User`, `Product` and `Order` types, because each caller has to serialise and deserialise, and every miss path repeats the same boilerplate.

Go generics let Piko give each domain its own typed cache:

```go
userCache    cache.Cache[string, User]
productCache cache.Cache[string, Product]
```

A namespace isolates the key space, so user ID `42` does not collide with product ID `42`, and the generic parameters make every call type-safe, which means `productCache.GetIfPresent(ctx, "42")` returns a `Product` rather than `any`.

The trade-off is that domain packages usually create their caches at start-up rather than inline at the call site. The cost is worth paying, because the alternative puts the type-checking burden back on every caller.

## Stats and observation

Every cache counts hits, misses, evictions and loads, and a production deployment can stream those counters into its metrics pipeline through a `StatsRecorder`. The [cache API reference](../reference/cache-api.md) lists the statistics methods. Hit ratio matters more than size, because a cache with a 100 per cent hit ratio at 10 MB does more useful work than a cache with a 30 per cent hit ratio at 10 GB.

Eviction events carry a cause (`CauseOverflow`, `CauseExpiration`, `CauseInvalidation` or `CauseReplacement`), which tells you what to adjust. Sustained `CauseOverflow` evictions mean the cache is too small, and sustained `CauseExpiration` evictions on values that should be long-lived mean the TTL is too tight.

## Why browsers revalidate cached pages

Piko also caches whole rendered pages for HTTP clients, which is separate from the cache library that the rest of this page describes. A page opts in through its `CachePolicy()` function, and the `MaxAgeSeconds` field of that policy sets how long a shared cache, such as a CDN, may keep the page.

Browsers, however, revalidate a cached page on every visit, because each page names the URLs of the framework scripts from the build that rendered it. Each runtime version has its own URLs, so after a deploy that changes the runtime, the old URLs answer `404`, and a browser that kept the old page would load no runtime at all. The `ETag` header keeps that revalidation cheap, since an unchanged page costs only a short `304` response. A CDN copy can still outlive a deploy, which is why the CDN needs a purge on each deploy.

The same reasoning turns the page cache off under a strict Content Security Policy (CSP), such as the one `piko.WithStrictCSP()` sets. That policy gives each response a nonce, which is a one-time token that the page's scripts and styles must carry, so a stored page would carry the nonce of an earlier response and fail the policy of the next one. Under such a policy, Piko renders cached pages for each request instead.

## See also

- [Cache API reference](../reference/cache-api.md) for the full surface.
- [How to set a cache policy on a page](../how-to/routing/cache-policy.md) for caching rendered pages.
- [How to cache data](../how-to/cache.md) for swapping providers, tag-based invalidation, search and transformer recipes.
- [Scenario 016: cached API](../../examples/scenarios/016_cached_api/) for a runnable example.
- [About swappable providers](about-the-hexagonal-architecture.md) for how the provider pattern fits the rest of Piko.
