---
title: How to cache action responses
description: Set a TTL, vary by header, and disable caching on destructive actions.
nav:
  sidebar:
    section: "how-to"
    subsection: "actions"
    order: 730
---

# How to cache action responses

Implement `Cacheable` to cache responses by action name, parsed arguments and selected request headers.

## Cache responses for a fixed TTL

To cache a list endpoint for five minutes, varying by `Accept-Language`:

```go
type ListInput struct {
    Category string `json:"category"`
}

func (a ListAction) CacheConfig() *piko.CacheConfig {
    return &piko.CacheConfig{
        VaryHeaders: []string{"Accept-Language"},
        TTL:         5 * time.Minute,
    }
}

func (a ListAction) Call(input ListInput) (ListResponse, error) {
    products, err := dal.ListProducts(a.Ctx(), input.Category)
    if err != nil {
        return ListResponse{}, fmt.Errorf("listing products: %w", err)
    }
    return ListResponse{Products: products}, nil
}
```

Each distinct value of `input.Category` and each distinct `Accept-Language` produces a separate cache entry, so make sure every variable the response depends on is a `Call` parameter. Query parameters are available on `a.Request().QueryParams`, but Piko does not bind them into the arguments, so they do not change the cache key. See [How to override an action's HTTP method](method-override.md) for the current GET support.

## Disable caching on a destructive action

To skip the cache on a mutating action that embeds a struct which already implements `Cacheable`, return a zero TTL:

```go
func (a DeleteAction) CacheConfig() *piko.CacheConfig {
    return &piko.CacheConfig{TTL: 0}
}
```

## See also

- [Server actions reference](../../reference/server-actions.md) for the action surface.
- [Cache API reference](../../reference/cache-api.md) for the underlying cache primitives.
- [About caching](../../explanation/about-caching.md) for stampede protection and tiered caching.
- [How to cache data](../cache.md) for direct cache use outside the action layer.
