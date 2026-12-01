---
title: How to emit hreflang and localised URLs in the sitemap
description: Get localised loc entries and hreflang alternates into sitemap.xml for an i18n site, kept in lockstep with the served routes.
nav:
  sidebar:
    section: "how-to"
    subsection: "metadata-seo"
    order: 40
---

# How to emit hreflang and localised URLs in the sitemap

With i18n configured and `SupportedLocales()` declared on a page, `piko.WithSEO` emits a localised `<loc>` for that page plus one hreflang alternate per locale. The sitemap builder derives every localised URL from the same helper that registers the runtime routes, so `sitemap.xml` never advertises a path that the router does not serve. This guide covers only the `sitemap.xml` side, because [how to set the i18n routing strategy](../i18n/routing-strategy.md) covers the hreflang tags in the HTML head.

## Configure i18n and the sitemap hostname

The sitemap reuses your existing i18n configuration, so this guide assumes it is already in place. Set the strategy, locales and default locale through `piko.WithWebsiteConfig(...)`, as [how to set the i18n routing strategy](../i18n/routing-strategy.md) describes, and opt individual pages into locale routing, as [how to enable i18n routing for a page](../routing/i18n-page-opt-in.md) describes.

Then enable SEO and set the canonical hostname that the builder uses to construct the localised URLs:

```go
piko.WithSEO(piko.SEOConfig{
    Sitemap: piko.SitemapConfig{
        Hostname: "https://www.example.com",
    },
})
```

You must set `Hostname`, because without it the SEO service returns an error and produces no sitemap.

## Mark a page as multi-locale

A page joins the hreflang fan-out only when it declares a `SupportedLocales()` function in its `<script type="application/x-go">` block:

```go
// SupportedLocales enrols this page in the configured locale set,
// so the sitemap emits a localised <loc> and hreflang alternates.
func SupportedLocales() []string {
    return []string{"en", "fr", "de"}
}
```

Two rules decide what the sitemap emits for a page:

- A page without `SupportedLocales()` has a single locale, so its sitemap entry is a bare `<loc>` with no `xhtml:link` alternates.
- Only the presence of the function counts. The sitemap emits an alternate for every locale configured through `piko.WithWebsiteConfig(...)`, whatever the slice inside the function body contains.

## Read the localised output

For a two-locale page (default `en`, second locale `fr`) under the `prefix_except_default` strategy, the emitted `<url>` block looks like this:

```xml
<url>
  <loc>https://www.example.com/about</loc>
  <lastmod>2026-07-09</lastmod>
  <changefreq>weekly</changefreq>
  <priority>0.5</priority>
  <xhtml:link rel="alternate" hreflang="en" href="https://www.example.com/about"></xhtml:link>
  <xhtml:link rel="alternate" hreflang="fr" href="https://www.example.com/fr/about"></xhtml:link>
  <xhtml:link rel="alternate" hreflang="x-default" href="https://www.example.com/about"></xhtml:link>
</url>
```

Check the output against these points:

- The primary `<loc>` uses the default locale's URL. Each supported locale, including the default, then gets its own `xhtml:link rel="alternate"`, and one more link with `hreflang="x-default"` points at the default-locale variant.
- The sitemap builder declares the `xmlns:xhtml="http://www.w3.org/1999/xhtml"` namespace on the `<urlset>` root only when at least one URL in the file carries alternates.
- The exact hreflang links depend on your strategy (`prefix`, `prefix_except_default`, `query-only` or `disabled`). Under `prefix` the default locale is also prefixed, while under `query-only` the paths stay bare and the locale travels in a query parameter.
- Every `<loc>` and `href` matches the route that the router registers, because the same routing helper produces both, so the sitemap and the served path cannot disagree about trailing slashes.

## Give externally sourced URLs their own hreflang

The preferred way to add localised dynamic paths is a build-time `RouteSource`, for example for a page templated over a Go registry of locations. A route source expands each parameter value against the page's real route pattern and locale set, and it percent-encodes each path segment so that the emitted URLs stay valid. Bind a page to a source with the `p-route-source` directive and register the source with `piko.WithRouteSource`. The [SEO API reference](../../reference/seo-api.md) describes the `RouteSource`, `RouteContext` and `RouteURL` types.

Sometimes the alternates for a URL are not one path repeated per locale, for example when the variants live on other hosts or you curate them by hand. In that case supply them yourself. A route source sets them on `RouteURL.Alternates`, and a URL provider or dynamic source sets them on `SitemapURLInput.Alternates`. Either way the builder emits the links exactly as given and does not repeat them across the configured locales:

```go
piko.SitemapURLInput{
    Location: "https://www.example.com/about",
    Alternates: []piko.AlternateLink{
        {Rel: "alternate", Hreflang: "en", Href: "https://www.example.com/about"},
        {Rel: "alternate", Hreflang: "fr", Href: "https://fr.example.com/a-propos"},
        {Rel: "alternate", Hreflang: "x-default", Href: "https://www.example.com/about"},
    },
}
```

`Rel` must be the literal string `"alternate"`. Keep this approach for cross-host or hand-curated alternates, and for ordinary localised pages let `SupportedLocales()` or a `RouteSource` generate the alternates for you.

## See also

- [How to set the i18n routing strategy](../i18n/routing-strategy.md) for the strategies and the HTML-head hreflang tags.
- [How to enable i18n routing for a page](../routing/i18n-page-opt-in.md) for `SupportedLocales()` opt-in.
- [SEO API reference](../../reference/seo-api.md) for `WithRouteSource`, `SitemapURLInput` and `AlternateLink`.
- [How to generate a sitemap and robots.txt](sitemap-and-robots.md) for the hostname, exclusions and robots rules.
