---
title: About routing
description: Why Piko derives routes from the filesystem, and the trade-offs of that choice.
nav:
  sidebar:
    section: "explanation"
    subsection: "architecture"
    order: 40
---

# About routing

Piko derives routes from files in the `pages/` directory. A file at `pages/blog/{slug}.pk` serves `/blog/{slug}`, a file at `pages/{category}/index.pk` serves `/{category}`, and a file at `pages/docs/{slug}*.pk` serves `/docs/{slug}*` (a catch-all, which matches every path beneath it). Piko needs no routing table, registration code or decorators.

## File-based routing is a trade

Code-based routing, such as Express-style `app.get("/blog/:slug", handler)` or `r.Get("/blog/{slug}", handler)` in chi, puts the URL and the handler together in source, where they can reference any shared state. File-based routing keeps them apart, because the URL lives in the filesystem and the handler lives inside the file it names. Piko makes the second trade for three reasons.

The first reason is visibility. A project's list of routes should be visible without running the program, and `ls pages/blog/` is faster than searching through registration code. For a docs site, marketing site, or product catalogue, this matters more than the flexibility of programmatic registration.

The second reason is hierarchy, which the filesystem already expresses. A page at `pages/admin/users/{id}.pk` serves a URL under `/admin/users`, so it sits beneath the pages in `pages/admin/` without a separate nested-router abstraction. A model that everyone already knows, the directory tree, carries the route structure for free.

The third reason is determinism, because tests, deployments and incident response all benefit when each URL maps to exactly one file. If a request to `/blog/hello-world` returns a 500 error, the responsible file is `pages/blog/{slug}.pk`, and there is no middleware chain or nested router to trace backwards.

## Precedence

<p align="center">
  <img src="../diagrams/routing-precedence.svg"
       alt="Three-tier precedence ladder. Tier 1 matches literal paths like pages/about.pk. Tier 2 matches dynamic segments like pages/blog/{slug}.pk. Tier 3 matches catch-alls like pages/api/{path}*.pk where the asterisk after the parameter is the variadic marker. A request falls through the tiers until one matches."
       width="600"/>
</p>

When two files could serve the same URL, Piko picks the more specific one. Static segments win over parameters, more segments win over fewer, and exact file-name matches win over both dynamic and catch-all routes. The full [routing rules reference](../reference/routing-rules.md) lists every tiebreaker. The design goal is that reading the filenames makes the precedence predictable.

This predictability matters in practice. It lets `pages/api/{path}*.pk` act as a catch-all backstop that real static files can shadow once they exist. It lets `pages/{category}/index.pk` render a category landing page without interfering with `pages/about/index.pk`. It lets `pages/!404.pk` hook the 404 flow at the root and `pages/admin/!404.pk` override it for the admin section.

## The error-page convention

The `!` prefix is the routing system's one deliberate departure from "files name URLs". `pages/!404.pk` does not serve `/` or `/404`, and instead the router turns to it when it needs an error page. `pages/admin/!404.pk` overrides the root error page for admin routes.

## Rendering happens server-side by default

A route in Piko is a page, and a page is a `Render` function that returns typed data. The template fills in the data and emits HTML, so the browser runs no hydration step and no client-side router.

Client-side navigation sits on top of that. `<piko:a>` links intercept clicks, fetch the next page's HTML, and swap the body without a full reload. Where the browser supports View Transitions, the swap runs inside one, so a page change can animate without any client-side router. While a transition runs, the browser sends clicks to the `<html>` element, so Piko ends the transition at the first press and passes the click on to the new page. [Bootstrap options](../reference/bootstrap-options.md#frontend) describes how to turn transitions off. The server still decides which HTML each URL returns, and the browser only displays it. This is deliberate, and [about SSR](about-ssr.md) gives the reasoning.

## When to reach past the filesystem

The file-based system covers most needs, and when it does not, the first tool to reach for is page-level middleware. A `Middlewares()` function in any PK file returns a chain of `func(http.Handler) http.Handler` wrappers, which handles authentication, logging, header changes, redirects, rewrites and anything else that would live in code-based routing. Middleware wraps the file-based route that the page already declares, so it cannot mount unrelated handlers.

### Mounting raw HTTP handlers

Some paths do not fit a page or an action, such as XML feeds, OAuth callbacks, third-party webhooks, well-known files or custom proxies. For those, Piko exposes its underlying [chi](https://github.com/go-chi/chi) router as the public `SSRServer.AppRouter` field. Handlers registered on it sit alongside the file-based pages and share the same middleware stack, and [how to mount custom HTTP handlers](../how-to/routing/custom-handlers.md) shows the patterns. When an `AppRouter` pattern overlaps a file-based page, Piko applies chi's precedence, so the more specific pattern wins (static segments beat parameters, and parameters beat catch-alls). When the two patterns are identical, the file-based page wins.

Keep `AppRouter` for the few paths that need it, because the Piko model favours typed routes that the compiler understands, which means PK pages for HTML, actions for typed RPC and partials for fragments. A handler mounted on `AppRouter` is invisible to the manifest, the language server and the type checker, because it is plain Go that returns plain bytes. Reach for it when typing the response would add ceremony and nothing else, as with an RSS feed, a sitemap, a robots file or a webhook endpoint that accepts an opaque payload, and use actions or pages for everything else.

## See also

- [Routing rules reference](../reference/routing-rules.md) for the full precedence and mapping rules.
- [How to static routes](../how-to/routing/basic-routes.md), [dynamic routes](../how-to/routing/dynamic-routes.md), [catch-all routes](../how-to/routing/catch-all-routes.md).
- [How to apply middleware to a page](../how-to/routing/page-middleware.md), [how to set a cache policy on a page](../how-to/routing/cache-policy.md), and [how to serve from a URL prefix](../how-to/routing/base-path.md).
- [How to mount custom HTTP handlers](../how-to/routing/custom-handlers.md) for paths that do not fit a PK page or action.
- [About SSR](about-ssr.md) for the rendering model routes plug into.
