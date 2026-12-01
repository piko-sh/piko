---
title: How to add a catch-all route
description: Use a content collection to capture every trailing path segment under a base URL.
nav:
  sidebar:
    section: "how-to"
    subsection: "routing"
    order: 30
---

# How to add a catch-all route

A catch-all route matches one or more trailing path segments, and Piko captures the whole remainder of the URL in a single named parameter. Use it for documentation paths, markdown-driven sites and other pages that dispatch to a content collection.

## Catch-alls require a collection directive

Piko generates a working catch-all only when the page declares a content collection through the `p-collection` template directive. When `p-collection` is present, Piko rewrites the trailing dynamic parameter from `{slug}` to `{slug:.+}`, which matches several segments.

A bare filename such as `pages/docs/{slug}*.pk` is not a stable form, because without a `p-collection` directive the trailing parameter still matches a single segment and the route parser does not understand the literal `*` suffix. Always pair a catch-all page with the directive.

## The pattern

Name the file with a single trailing parameter and declare the collection on the `<template>` element:

```text
pages/docs/{slug}.pk
```

```piko
<template p-collection="docs" p-provider="markdown">
  <piko:partial is="layout" :server.page_title="state.Title">
    <article>
      <h1 p-text="state.Title"></h1>
      <piko:content />
    </article>
  </piko:partial>
</template>

<script type="application/x-go">
package main

import (
    "piko.sh/piko"
    layout "myapp/partials/layout.pk"
)

type Doc struct {
    Title       string
    Description string
    Slug        string
}

type Response struct {
    Title string
}

func Render(r *piko.RequestData, props piko.NoProps) (Response, piko.Metadata, error) {
    doc := piko.GetData[Doc](r)

    return Response{Title: doc.Title}, piko.Metadata{
        Title:       doc.Title,
        Description: doc.Description,
    }, nil
}
</script>
```

Piko reads the `p-collection` directive at build time, looks up the named collection through the configured provider and passes the matching item to `piko.GetData[T](r)` at render time. When no item matches the URL parameter, the runtime returns a not-found error that satisfies `piko.ActionError` and resolves to a 404, so unknown paths reach the error pages without any lookup code of your own.

Because the page declares a `p-collection`, Piko promotes `{slug}` to a multi-segment match, and `r.PathParam("slug")` returns the trailing path joined by slashes:

| Request URL | `slug` |
|---|---|
| `/docs/intro` | `intro` |
| `/docs/getting-started/install` | `getting-started/install` |
| `/docs/api/reference/metadata` | `api/reference/metadata` |
| `/docs/` (no segment after prefix) | Does not match. Add `pages/docs/index.pk` for this URL. |

## Combine with static and dynamic routes

Catch-all routes have the lowest precedence, so static and single-parameter routes at the same depth win first:

```text
pages/blog/
  featured.pk        # /blog/featured          (static wins)
  {id}.pk            # /blog/42                (single-segment dynamic wins)
  {slug}.pk          # /blog/2024/january/post (catch-all matches when paired with a collection)
```

## Tune the collection lookup

Four template directives control how the page resolves a collection item from the URL:

- `p-collection="<name>"` (required) names the collection. Piko promotes the trailing parameter to a catch-all whenever this directive is present.
- `p-provider="<name>"` selects the provider that supplies the items. The default is `markdown`. The shipped providers are `markdown` and the test-only `mock_cms`, and you can register your own.
- `p-param="<name>"` chooses which path parameter the provider uses for lookup. The default is `slug`, so `pages/docs/{slug}.pk` works without any override. Set `p-param="id"` when the file is `pages/products/{id}.pk` and the collection key is `id`.
- `p-collection-source="<alias>"` points at a Go import alias whose module supplies the markdown content. Use it when the content lives in a separate Go module instead of alongside the page.

```piko
<template p-collection="products" p-provider="markdown" p-param="id">
  ...
</template>
```

## Return 404 for unknown content

When the page declares `p-collection`, the runtime returns a not-found error automatically when the lookup misses, and the error resolves to a 404 without any extra code. To force a 404 from your own logic, return one of the typed errors:

```go
return Response{}, piko.Metadata{}, &piko.NotFoundError{
    Resource: "doc",
    ID:       r.PathParam("slug"),
}
```

Do not rely on `piko.Metadata.Status` for this, because only the test harness reads it, and in production the response stays at 200.

## See also

- [Routing rules reference](../../reference/routing-rules.md).
- [About routing](../../explanation/about-routing.md) for the precedence model, in which catch-all routes come last.
- [How to add a dynamic route](dynamic-routes.md) for fixed-depth parameters.
- [Collections reference](../../reference/collections-api.md) for content-driven page generation.
- [Scenario 015: markdown blog](../../../examples/scenarios/015_markdown_blog/) uses a catch-all route with a collection.
