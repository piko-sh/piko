---
title: How to enable i18n routing for a page
description: Define SupportedLocales on a page so the router generates a route per locale under the active i18n strategy.
nav:
  sidebar:
    section: "how-to"
    subsection: "i18n"
    order: 15
---

# How to enable i18n routing for a page

Pages opt into i18n routing one at a time. Without `SupportedLocales`, a page receives a single route under the default locale, even when the global i18n configuration enables multi-locale routing.

> **Note:** Multi-locale routing applies page by page, not to the whole project. Setting `I18n.Locales` through `piko.WithWebsiteConfig(...)` enables the strategy, and adding `SupportedLocales()` to a page makes that page emit one route per locale.

## Declare the page's supported locales

Add a `SupportedLocales` function to the page's `<script type="application/x-go">` block:

```go
// SupportedLocales opts this page into i18n routing. Piko registers one route
// for each locale in the site configuration and uses this list at runtime
// to decide which locales the page serves.
func SupportedLocales() []string {
    return []string{"en", "fr", "de"}
}
```

As soon as the page declares `SupportedLocales`, the build registers one route for every locale in `I18n.Locales`, following the global routing strategy that [how to set the i18n routing strategy](../i18n/routing-strategy.md) describes. At request time Piko checks the requested locale against the list the function returns.

## Resulting routes under `prefix_except_default`

For a page at `pages/about.pk` with English as the default locale, the build registers three routes:

- `en` (default): `/about`
- `fr`: `/fr/about`
- `de`: `/de/about`

Switching the strategy to `prefix` adds the prefix to every locale, including the default. Switching to `query-only`, the Piko default, keeps a single bare path and reads the locale from a query parameter or from the request. `disabled` turns multi-locale routing off entirely.

## Combine with dynamic segments

Dynamic segments combine with locale prefixes in the same way:

```go
// pages/blog/{slug}.pk
func SupportedLocales() []string {
    return []string{"en", "fr"}
}
```

This generates `/blog/{slug}` and `/fr/blog/{slug}`. The locale resolves before parameter binding, so `r.PathParam("slug")` returns the same value in every locale.

## See also

- [Routing rules reference](../../reference/routing-rules.md) for path patterns and priority.
- [I18n API reference](../../reference/i18n-api.md) for the global strategy options.
- [About i18n](../../explanation/about-i18n.md) for the reasoning behind the design.
- [How to set the i18n routing strategy](../i18n/routing-strategy.md) for configuring `query-only` (default), `prefix`, `prefix_except_default` or `disabled`.
