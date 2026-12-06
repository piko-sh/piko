---
title: How to set the i18n routing strategy
description: Configure the query-only (default), prefix_except_default or prefix strategy for multi-locale URLs, and read the active locale.
nav:
  sidebar:
    section: "how-to"
    subsection: "i18n"
    order: 20
---

# How to set the i18n routing strategy

Piko offers three URL strategies for multi-locale sites, plus `disabled`, which turns locale routing off. The strategy decides how a URL carries the locale, which affects SEO, bookmarking and how complex your reverse-proxy configuration needs to be. This guide shows how to configure each strategy, and the [i18n API reference](../../reference/i18n-api.md) describes the surrounding API.

## `query-only` (default)

Each page has a single path, and the URL stays bare unless a query parameter names the locale:

| Locale | URL |
|---|---|
| `en` (default) | `/about` |
| `fr` | `/about?locale=fr`, or detected from the request |
| `de` | `/about?locale=de` |

Piko reads the locale from the `locale` query parameter first, then the `piko_locale` cookie, then the `Accept-Language` header, and otherwise uses the default locale.

Configure the strategy in `func main`. It is also the default when you omit `Strategy`:

```go
ssr := piko.New(
    piko.WithWebsiteConfig(piko.WebsiteConfig{
        I18n: piko.I18nConfig{
            DefaultLocale: "en",
            Strategy:      "query-only",
            Locales:       []string{"en", "fr", "de"},
        },
    }),
)
```

This strategy keeps the URL space simple, so it suits sites where search ranking per locale matters little, or where a CDN serves per-locale variants without changing the URL.

## `prefix_except_default`

The default locale uses bare URLs, and every other locale adds its code as a path prefix:

| Locale | URL |
|---|---|
| `en` (default) | `/about` |
| `fr` | `/fr/about` |
| `de` | `/de/about` |

Set `Strategy` to `"prefix_except_default"`:

```go
piko.WithWebsiteConfig(piko.WebsiteConfig{
    I18n: piko.I18nConfig{
        DefaultLocale: "en",
        Strategy:      "prefix_except_default",
        Locales:       []string{"en", "fr", "de"},
    },
})
```

This strategy suits sites with a clear primary language, where the default locale is also the main target for search engines.

## `prefix`

Every locale, including the default, adds its code as a path prefix:

| Locale | URL |
|---|---|
| `en` | `/en/about` |
| `fr` | `/fr/about` |
| `de` | `/de/about` |

Set `Strategy` to `"prefix"`:

```go
piko.WithWebsiteConfig(piko.WebsiteConfig{
    I18n: piko.I18nConfig{
        DefaultLocale: "en",
        Strategy:      "prefix",
        Locales:       []string{"en", "fr", "de"},
    },
})
```

This strategy suits sites where the locales carry similar weight and no single language is the main one.

> **Note:** Piko routes pages per locale only when the page declares `SupportedLocales()` in its Go script block. A page that omits that function emits a single route under the default locale regardless of the configured strategy. See [how to enable i18n routing for a page](../routing/i18n-page-opt-in.md).

## Emit hreflang and canonical links

Piko emits the canonical URL and the `hreflang` alternate links automatically. When a page declares `SupportedLocales()`, Piko derives `Metadata.Language`, `Metadata.CanonicalURL` and `Metadata.AlternateLinks` from the page's per-locale routes, so the page needs no SEO code of its own:

```go
import "piko.sh/piko"

func SupportedLocales() []string { return []string{"en", "fr", "de"} }

func Render(r *piko.RequestData, props Props) (Response, piko.Metadata, error) {
    // CanonicalURL and AlternateLinks are derived from the page's locale routes.
    return Response{}, piko.Metadata{Title: props.PageTitle}, nil
}
```

The canonical origin comes from the configured site URL (the SEO sitemap hostname) when you set one, and otherwise from the request host. A page can still set `Metadata.CanonicalURL` or `Metadata.AlternateLinks` explicitly to override the derived values. Search engines use the alternate links to work out which pages are translations of each other. To list the same alternates in `sitemap.xml` as well, follow [How to emit hreflang and localised URLs in the sitemap](../metadata-seo/multilingual-sitemap.md).

> **Note:** `Strategy` is a plain string, and Piko defines no constants such as `piko.StrategyPrefixExceptDefault`. Use the literal `"prefix_except_default"`, `"prefix"`, `"query-only"` or `"disabled"`.

## Detect the active locale

Whichever strategy you choose, read the resolved locale from the request data in any `Render` function or action:

```go
locale := r.Locale()              // e.g. "fr"
defaultLocale := r.DefaultLocale() // e.g. "en"
```

## Serve locale-aware pages from a partial

The compiler resolves the `is` attribute on `<piko:partial>` at compile time, so it must be a static literal, and Piko rejects a dynamic expression such as `:is="'hero-' + state.Locale"`. Branch with `p-if` instead to pick a literal partial for each locale, and put the locale-specific content inside each partial:

```piko
<template>
  <piko:partial p-if="state.Locale == 'fr'" is="hero-fr" />
  <piko:partial p-else-if="state.Locale == 'es'" is="hero-es" />
  <piko:partial p-else is="hero-en" />
</template>

<script type="application/x-go">
package main

import "piko.sh/piko"

type Response struct {
    Locale string
}

func Render(r *piko.RequestData, props piko.NoProps) (Response, piko.Metadata, error) {
    return Response{Locale: r.Locale()}, piko.Metadata{}, nil
}
</script>
```

With partials named `hero-en`, `hero-fr` and `hero-es`, Piko selects the matching one for each request.

## See also

- [i18n API reference](../../reference/i18n-api.md).
- [How to add translations to a site](basic-setup.md).
- [How to enable i18n routing for a page](../routing/i18n-page-opt-in.md).
- [How to format dates and times for a locale](date-time-formatting.md).
- [Metadata reference](../../reference/metadata-fields.md) for `AlternateLinks`.
