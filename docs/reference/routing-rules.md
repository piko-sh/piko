---
title: Routing rules
description: File-to-route mapping, parameter syntax, precedence rules, and request-parameter accessors.
nav:
  sidebar:
    section: "reference"
    subsection: "runtime"
    order: 10
---

# Routing rules

Piko routes requests by walking the `pages/` directory at build time. This page documents the mapping rules, parameter syntax, precedence, and accessor methods. For task recipes, see the how-to guides on [basic routes](../how-to/routing/basic-routes.md), [dynamic routes](../how-to/routing/dynamic-routes.md), and [catch-all routes](../how-to/routing/catch-all-routes.md).

## File-to-route mapping

Each `.pk` file in `pages/` becomes one route, as the following table shows.

| File path | URL |
|---|---|
| `pages/index.pk` | `/` |
| `pages/about.pk` | `/about` |
| `pages/blog/index.pk` | `/blog` |
| `pages/blog/{slug}.pk` | `/blog/{slug}` |
| `pages/docs/{slug}*.pk` | `/docs/{slug}*` |
| `pages/users/{userId}/posts/{postId}.pk` | `/users/{userId}/posts/{postId}` |

The build resolves routing, so changes to `pages/` require a rebuild (`go run ./cmd/generator/main.go all` or `piko dev`).

## Segment syntax

Each path segment in a page's filename uses one of the following forms:

| Syntax | Matches | Example file | Matches URL |
|---|---|---|---|
| Literal | exact segment | `pages/about.pk` | `/about` |
| `{name}` | one segment | `pages/blog/{slug}.pk` | `/blog/my-post` |
| `{name}*` | one or more segments | `pages/docs/{slug}*.pk` | `/docs/a/b/c` |
| `{name:regex}` | one or more segments matching a regex | `pages/docs/{path:.+}.pk`, `pages/docs/{path:[a-zA-Z0-9/_-]+}.pk` | `/docs/a/b/c` |
| `index.pk` | directory base | `pages/blog/index.pk` | `/blog` |

The router uses Chi route patterns end-to-end. The filename, without `.pk`, becomes the URL pattern verbatim, so `{name}` marks a single dynamic segment and `{name}*` marks a catch-all. Logs, the manifest, and the registered Chi routes all use that form. The router rewrites regex catch-alls (`{name:regex}`) to Chi's `*` capture and aliases them back to the named parameter at request time, so `r.PathParam("path")` returns the captured remainder.

Dynamic segments capture whatever segment appears in the URL, while catch-all segments capture the remainder of the path including slashes.

## Precedence

When several routes could match a URL, the router ranks them as the following diagram and list show.

<p align="center">
  <img src="../diagrams/routing-precedence-tree.svg"
       alt="Decision tree for route resolution. A URL first checks for a literal match, then for a dynamic pattern with the most segments, then for a catch-all pattern. A miss at every tier dispatches to the 404 route."
       width="760"/>
</p>

When two or more patterns match the same URL, Piko sorts the candidates by the following keys, in order:

1. Route type, with static routes (no `{`) before dynamic routes (one or more `{name}`), and dynamic routes before catch-alls (`{name}*` or `{name:regex}`).
2. Higher total path-segment count first.
3. Higher literal-segment count first (segments without `{`).
4. Alphabetical key order as the final tiebreaker.

For example, `pages/blog/featured.pk` beats `pages/blog/{id}.pk` on `/blog/featured`, and `pages/blog/{id}.pk` beats `pages/blog/{slug}*.pk` on `/blog/42`. The literal-count step breaks ties between dynamic patterns with the same number of segments, so `/blog/featured/{id}`, which has two literals, wins over `/blog/{slug}/{id}`, which has one.

## Route parameter accessors

Routes expose their captured parameters through the following `piko.RequestData` methods:

| Method | Returns | Behaviour |
|---|---|---|
| `r.PathParam(name)` | `string` | Returns the captured value or an empty string if the name is not in the route. |
| `r.PathParams()` | `map[string]string` | Returns every captured parameter. |
| `r.QueryParam(name)` | `string` | First value of the query-string parameter, or empty string. |
| `r.QueryParamValues(name)` | `[]string` | All values for a repeated query-string parameter. |

Catch-all parameters surface the full trailing path as a single string (for example `a/b/c` from `/docs/a/b/c`).

## Index routes

A file named `index.pk` handles the base path of its directory:

```
pages/
  index.pk          # /
  blog/
    index.pk        # /blog
    {id}.pk         # /blog/{id}
```

## HTTP methods

Page routes register both `GET` and `POST`, so the same handler can serve initial page loads (`GET`) and action submissions to the same URL (`POST`). The `POST` registration exists so that action calls can land on the same path that rendered the form. Page routes do not register `PUT`, `PATCH`, `DELETE` or `OPTIONS`, and [server actions](server-actions.md) handle general mutations.

## Status codes

Successful page renders write `200 OK`. Non-200 status codes come from typed errors that `Render` returns, because the response writer ignores `piko.Metadata.Status`. The following line returns a 404:

```go
return Response{}, piko.Metadata{}, &piko.NotFoundError{Message: "not found"}
```

Redirects come from `piko.Metadata.ClientRedirect`, which changes the browser URL, or `piko.Metadata.ServerRedirect`, which rewrites internally and keeps the browser URL. `ClientRedirect` takes its status from `RedirectStatus`, and the validator accepts `301`, `302`, `303`, and `307` and falls back to `302` for any other value. See the [errors reference](errors.md) for the full error-type-to-status mapping and the [metadata reference](metadata-fields.md#status-handling) for why `Metadata.Status` is not consulted.

## See also

- [About routing](../explanation/about-routing.md) for why routes derive from filenames.
- [How to add a static route](../how-to/routing/basic-routes.md).
- [How to add a dynamic route](../how-to/routing/dynamic-routes.md).
- [How to add a catch-all route](../how-to/routing/catch-all-routes.md).
- [How to apply middleware to a page](../how-to/routing/page-middleware.md) for authentication and request shaping.
- [How to enable i18n routing for a page](../how-to/routing/i18n-page-opt-in.md) for locale-prefixed routes.
- [How to control route priority](../how-to/routing/route-priority.md) for resolving overlap between dynamic routes.
- [How to serve from a URL prefix](../how-to/routing/base-path.md) for `BaseServePath` configuration.
- [Metadata reference](metadata-fields.md) for status codes and redirects.

**Used in**: [Scenario 004: product catalogue](../../examples/scenarios/004_product_catalogue/), [Scenario 005: blog with layout](../../examples/scenarios/005_blog_with_layout/), [Scenario 006: data table](../../examples/scenarios/006_data_table/).
