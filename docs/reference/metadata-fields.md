---
title: Metadata fields
description: Every field on the Metadata struct and how Piko renders it.
nav:
  sidebar:
    section: "reference"
    subsection: "runtime"
    order: 20
---

# Metadata fields

`piko.Metadata` is the struct returned as the second value from a page's `Render` function. Its fields control `<title>`, `<meta>`, social-sharing tags, canonical URLs, the render cache key and redirects, and this page lists every one of them. For task recipes, see the how-to guides on [title and OG tags](../how-to/metadata-seo/title-and-og.md) and [structured data](../how-to/metadata-seo/structured-data.md).

## Schema

The struct has the following fields:

```go
type Metadata struct {
    Title          string
    Description    string
    Keywords       string
    Language       string
    CanonicalURL   string
    RobotsRule     string
    Status         int
    StatusText     string
    ClientRedirect string
    ServerRedirect string
    RedirectStatus int
    LastModified   *time.Time
    CacheKey       string
    OGTags         []OGTag
    MetaTags       []MetaTag
    TwitterCards   []MetaTag
    StructuredData []string
    AlternateLinks []map[string]string
}
```

Caching is not set on `Metadata`. A page declares its cache settings in a separate `CachePolicy()` function that returns `piko.CachePolicy`, which has the fields `Key`, `MaxAgeSeconds`, `Enabled`, `OnRender`, `Static`, `MustRevalidate` and `NoStore`. The [PK file format reference](pk-file-format.md#optional-functions) describes that function.

## Field reference

| Field | Type | Renders |
|---|---|---|
| `Title` | `string` | `<title>` element |
| `Description` | `string` | `<meta name="description">` |
| `Keywords` | `string` | `<meta name="keywords">` |
| `Language` | `string` | `lang` attribute on `<html>` |
| `CanonicalURL` | `string` | `<link rel="canonical" href="...">` |
| `RobotsRule` | `string` | `<meta name="robots">` and the `X-Robots-Tag` response header (for example `"noindex,nofollow"`). Empty omits both. Also drops the page from the sitemap when it contains `noindex`. |
| `Status` | `int` | Not consulted by the response writer. See [Status handling](#status-handling). |
| `StatusText` | `string` | Not consulted by the response writer. See [Status handling](#status-handling). |
| `ClientRedirect` | `string` | URL for a browser redirect, which changes the visible URL |
| `ServerRedirect` | `string` | URL for an internal rewrite, which keeps the visible URL |
| `RedirectStatus` | `int` | Redirect status for `ClientRedirect`. Accepts `301` (permanent), `302` (temporary, the default), `303` (see other) or `307` (temporary, keeping the method). |
| `LastModified` | `*time.Time` | `<lastmod>` entry in `sitemap.xml` and Schema.org `dateModified`. Falls back to the source file's modification time when `nil`. Does not set the `Last-Modified` HTTP header. |
| `CacheKey` | `string` | Overrides the automatic cache key used by the render cache |
| `OGTags` | `[]OGTag` | Open Graph tags (`<meta property="og:..." content="...">`) |
| `MetaTags` | `[]MetaTag` | Generic `<meta name="..." content="...">` |
| `TwitterCards` | `[]MetaTag` | Twitter Card meta tags, such as `twitter:card`, `twitter:site` and `twitter:title`. Reuses `MetaTag` with its `Name` and `Content` fields. |
| `StructuredData` | `[]string` | Raw JSON-LD blocks rendered as `<script type="application/ld+json">`. The renderer drops invalid JSON entries with a warning log. |
| `AlternateLinks` | `[]map[string]string` | `<link rel="alternate">` entries. Each map carries the link attributes, typically `hreflang` and `href`, and optionally `media` or `type`. |

### `OGTag`

Each entry in `OGTags` has the following shape:

```go
type OGTag struct {
    Property string
    Content  string
}
```

Common properties include `og:title`, `og:description`, `og:type`, `og:url`, `og:image` and `og:site_name`.

### `MetaTag`

Each entry in `MetaTags` and `TwitterCards` has the following shape:

```go
type MetaTag struct {
    Name    string
    Content string
}
```

### `AlternateLinks` entries

Each entry is a `map[string]string` whose keys are the rendered attribute names. The renderer does not fix a schema, so any combination of attributes works, as in the following example:

```go
metadata.AlternateLinks = []map[string]string{
    {"hreflang": "en-GB", "href": "https://example.com/en-gb/"},
    {"hreflang": "fr",    "href": "https://example.com/fr/"},
    {"media": "only screen and (max-width: 640px)", "href": "https://m.example.com/"},
}
```

The `piko.AlternateLink` struct belongs to sitemap generation and is not the type used here.

## Status handling

Pages can write `Metadata.Status` and `Metadata.StatusText`, but the response writer does not read them, so a successful render always writes `200 OK`. Status codes other than 200 come from typed errors that `Render` returns. The pikotest harness still reads `Metadata.Status`, so `AssertStatusCode` passes on a value that production ignores.

A typed error from `Render`, such as `&piko.NotFoundError{Message: "..."}` or `&piko.GenericPageError{Status: 503, Message: "..."}`, sets a status other than 200. The [errors reference](errors.md) maps each error type to its status. Redirects use `ClientRedirect` or `ServerRedirect` together with `RedirectStatus`, not `Status`.

## Redirects

The two redirect fields behave differently from the browser's point of view. `ClientRedirect` sends an HTTP redirect response, so the browser's address bar changes. `ServerRedirect` rewrites the response in-process, so the browser's address bar does not change.

When both `ServerRedirect` and `ClientRedirect` carry values, `ServerRedirect` takes precedence.

`RedirectStatus` applies to `ClientRedirect`. Piko uses `302` (Found) when `RedirectStatus` is unset or holds an unsupported value, and ignores `RedirectStatus` entirely when `ClientRedirect` is empty. `ServerRedirect` is an internal rewrite, so the inner page's response writer controls the status code and Piko does not read `RedirectStatus`.

## Cache response headers

Piko sets the following `Cache-Control` values when neither the app nor a page middleware has set one, and it keeps a `Cache-Control` header that is already set.

| Response | `Cache-Control` |
|---|---|
| Page served from the static page cache | `public, max-age=0, s-maxage=N, must-revalidate`, where `N` is `MaxAgeSeconds` |
| Page whose policy sets `NoStore` | `no-store` |
| Any other page, SPA fragment (`?_f=1`), partial, error page or redirect | `private, no-cache` |
| Action | `no-store` |

The static page cache and the response headers also follow these rules:

- Static page cache responses carry an `ETag`. A matching `If-None-Match` gets `304 Not Modified`.
- Only `GET` and `HEAD` requests use the static page cache. A `HEAD` response has the same status and headers as `GET` and no body. Other methods always reach the page, and their responses are not cached.
- A response other than `200 OK` is sent as the page wrote it and is not cached.
- Requests that arrive while a page renders share its response. Only the request that rendered it gets its `Set-Cookie` headers.
- The page's own `Link` headers are stored with the cached page and sent on each hit.
- Piko adds `Accept-Encoding` to `Vary`, and `Accept-Language` on a localised route. A `Vary` that is already set is kept, with no token listed twice.
- Under a Content Security Policy with per-request tokens, such as `piko.WithStrictCSP()`, the static page cache is off. Pages with `Static: true` render for each request with `private, no-cache`, and Piko logs this once at start-up.

[About caching](../explanation/about-caching.md#why-browsers-revalidate-cached-pages) discusses why browsers revalidate.

## See also

- [Title and OG tags how-to](../how-to/metadata-seo/title-and-og.md).
- [Structured data how-to](../how-to/metadata-seo/structured-data.md).
- [Routing rules reference](routing-rules.md) for status codes returned via typed errors.
- [Errors reference](errors.md).

**Used in.** Every page with custom metadata, including scenarios [001](../../examples/scenarios/001_hello_world/) through [020](../../examples/scenarios/020_m3e_recipe_app/).
