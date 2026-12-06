---
title: How to serve pages from a URL prefix
description: Set baseServePath so every page route mounts under a shared prefix.
nav:
  sidebar:
    section: "how-to"
    subsection: "routing"
    order: 760
---

# How to serve pages from a URL prefix

Mount page routes under a path prefix when the site sits behind a reverse proxy that routes by path, such as `/app`, `/admin` or `/v2`. `BaseServePath` rewrites only the page routes, because action endpoints, partial endpoints and asset URLs have their own prefixes (`ActionServePath`, `PartialServePath`, `LibServePath`).

## Set the prefix in code

Pass the prefix through `piko.WithBaseServePath` in `func main`:

```go
ssr := piko.New(
    piko.WithBaseServePath("/app"),
)
```

If you need the prefix to come from an environment variable or another runtime source, read it yourself and pass the value to the option:

```go
prefix := os.Getenv("APP_BASE_PATH")
ssr := piko.New(
    piko.WithBaseServePath(prefix),
)
```

## Effect on registered routes

With `/app` as the prefix, page files map to these routes:

```text
pages/index.pk           ->  /app/
pages/about.pk           ->  /app/about
pages/blog/{slug}.pk     ->  /app/blog/{slug}
```

`BaseServePath` applies only to page routes, so action, partial and asset URLs do not inherit the prefix. Configure them separately with `WithActionServePath`, `WithPartialServePath` and `WithLibServePath`.

Locale prefixes sit in front of the base prefix, so a page at `/app/about` in the default locale becomes `/fr/app/about` in the `fr` locale. The locale segment comes first, then the base path, then the page route.

## Match the reverse proxy configuration

The prefix must match what the reverse proxy forwards. If the proxy keeps the prefix and forwards `/app/about` unchanged, set `BaseServePath` to `/app`. If the proxy strips the prefix and forwards `/about`, leave `BaseServePath` unset.

A mismatch produces a 404 on every page, because the router looks for `/app/about` while the proxy forwards `/about`.

## See also

- [Routing rules reference](../../reference/routing-rules.md) for path matching.
- [About routing](../../explanation/about-routing.md) for the routing model that the prefix layers on.
- [How to enable i18n routing for a page](i18n-page-opt-in.md) for the locale-prefix interaction.
- [Bootstrap options reference](../../reference/bootstrap-options.md) for every `With*` option.
