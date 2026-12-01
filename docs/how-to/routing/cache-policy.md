---
title: How to set a cache policy on a page
description: Cache rendered pages, key per-user variants, and disable caching on sensitive pages.
nav:
  sidebar:
    section: "how-to"
    subsection: "routing"
    order: 740
---

# How to set a cache policy on a page

A page sets its cache policy by exporting a `CachePolicy` function from its Go script block. The policy controls server-side AST caching, optional full-page HTML caching and the `Cache-Control` header on the response.

## Cache a static marketing page aggressively

To cache the rendered HTML for an hour and serve hits without running `Render` again, enable a static policy:

```piko
<script type="application/x-go">
package main

import "piko.sh/piko"

func Render(r *piko.RequestData, props piko.NoProps) (piko.NoResponse, piko.Metadata, error) {
    return piko.NoResponse{}, piko.Metadata{Title: "About Us"}, nil
}

func CachePolicy() piko.CachePolicy {
    return piko.CachePolicy{
        Enabled:       true,
        MaxAgeSeconds: 3600,
        Static:        true,
    }
}
</script>
```

`Static: true` skips `Render` entirely on a hit. Use it only when the output does not vary per user.

Under a Content Security Policy with per-request tokens, such as `piko.WithStrictCSP()`, the static page cache is off and Piko renders these pages for each request.

`MaxAgeSeconds` sets how long a shared cache such as a CDN may keep the page, while browsers always revalidate it. Because the CDN keeps its copy, purge it on every deploy, and [about caching](../../explanation/about-caching.md#why-browsers-revalidate-cached-pages) explains why.

To send a different `Cache-Control`, set it in a page or app middleware before it calls the next handler, because Piko keeps a header that is already set. [Cache response headers](../../reference/metadata-fields.md#cache-response-headers) lists the headers Piko sends by default.

## Partition the cache key with `policy.Key`

Piko mixes `CachePolicy.Key` into the cache entry's ID alongside the URL and locale. Use it to partition the cache between deploys, A/B variants or any other namespace that the URL alone does not capture:

```go
func CachePolicy() piko.CachePolicy {
    return piko.CachePolicy{
        Enabled:       true,
        MaxAgeSeconds: 300,
        Key:           "v2",
    }
}
```

`Key` is fixed at build time, because `CachePolicy()` takes no arguments and never sees the request. You therefore cannot key the page cache per user, cookie or header.

For pages that vary per user, do not enable full-page caching. Leave `Enabled: false` and let the AST cache, which keys on the shape of the rendered AST rather than on the request, speed up rendering without storing the user-specific HTML:

```go
func Render(r *piko.RequestData, props piko.NoProps) (Response, piko.Metadata, error) {
    user := auth.UserFromContext(r.Context())
    return Response{User: user}, piko.Metadata{Title: "My Profile"}, nil
}

func CachePolicy() piko.CachePolicy {
    return piko.CachePolicy{
        Enabled: false,
        NoStore: true,
    }
}
```

Partition with `CachePolicy.Key` rather than `Metadata.CacheKey`, because production responses do not read `Metadata.CacheKey`. The [metadata fields reference](../../reference/metadata-fields.md) shows which fields each path reads.

## Disable caching on a sensitive page

To bypass server-side caching entirely, disable the policy and set `NoStore`:

```go
func CachePolicy() piko.CachePolicy {
    return piko.CachePolicy{
        Enabled: false,
        NoStore: true,
    }
}
```

`NoStore: true` skips server-side caching, so the page renders fresh on every request. It also sends `Cache-Control: no-store`, so neither a browser nor a shared cache keeps a copy.

## See also

- [Metadata fields reference](../../reference/metadata-fields.md) for every field on `CachePolicy` and on `Metadata`.
- [Routing rules reference](../../reference/routing-rules.md) for path matching.
- [About caching](../../explanation/about-caching.md) for the reasoning behind the cache tiers.
- [Cache API reference](../../reference/cache-api.md) for the underlying cache primitives.
- [How to cache action responses](../actions/caching.md) for the action-level equivalent.
