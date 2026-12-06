---
title: How to mount custom HTTP handlers
description: Register raw http.Handler routes on the chi router for feeds, webhooks, OAuth callbacks, and other paths that do not fit the file-based model.
nav:
  sidebar:
    section: "how-to"
    subsection: "routing"
    order: 80
---

# How to mount custom HTTP handlers

Some paths do not fit a PK page (which renders HTML), a server action (which expects typed JSON) or a partial (which expects a fragment). XML feeds, OAuth callbacks, third-party webhooks, well-known files, machine-to-machine endpoints and reverse-proxy paths all need a raw `http.Handler`, so Piko exposes its underlying chi router for them.

## The router

`SSRServer.AppRouter` is an exported `*chi.Mux` field, so the full [chi](https://github.com/go-chi/chi) API is available without any wrapper. Register a handler on it after `piko.New`:

```go
import "piko.sh/piko"

func main() {
    ssr := piko.New(
        piko.WithWebsiteConfig(piko.WebsiteConfig{Name: "Example"}),
    )

    ssr.AppRouter.Get("/feed.xml", feedHandler)

    if err := ssr.Run(piko.RunModeProd); err != nil {
        log.Fatal(err)
    }
}
```

Register handlers before calling `ssr.Run`. Routes added after the server starts are subject to chi's usual goroutine-safety rules and may not pick up the middleware applied at startup, so do all registration during bootstrap.

## Serve an XML feed

Write a standard handler that builds the feed and sets the headers that feed readers expect:

```go
func feedHandler(w http.ResponseWriter, r *http.Request) {
    items := database.GetItemsWithContext(r.Context())

    body, err := feed.Build(items)
    if err != nil {
        http.Error(w, "feed unavailable", http.StatusInternalServerError)
        return
    }

    w.Header().Set("Content-Type", "application/xml; charset=utf-8")
    w.Header().Set("Access-Control-Allow-Origin", "*")
    w.Header().Set("Cross-Origin-Resource-Policy", "cross-origin")
    w.Write(body)
}
```

`r.Context()` carries the per-request context that the rest of the runtime uses, so pass it through to your data layer.

## Accept a webhook

Use `Post` for endpoints that receive payloads from external services:

```go
ssr.AppRouter.Post("/webhooks/stripe", func(w http.ResponseWriter, r *http.Request) {
    body, err := io.ReadAll(r.Body)
    if err != nil {
        http.Error(w, "read body", http.StatusBadRequest)
        return
    }
    defer r.Body.Close()

    if err := stripeClient.VerifySignature(r.Header.Get("Stripe-Signature"), body); err != nil {
        http.Error(w, "invalid signature", http.StatusUnauthorized)
        return
    }

    if err := stripeClient.HandleEvent(r.Context(), body); err != nil {
        http.Error(w, "process event", http.StatusInternalServerError)
        return
    }

    w.WriteHeader(http.StatusNoContent)
})
```

## Use URL parameters

chi's path parameters work directly, so read them with `chi.URLParam`:

```go
ssr.AppRouter.Get("/api/v1/properties/{id}", func(w http.ResponseWriter, r *http.Request) {
    id := chi.URLParam(r, "id")
    // ...
})
```

## Group routes with shared middleware

Use `Route` for path-prefixed groups, or `Group` plus `Use` for inline middleware:

```go
ssr.AppRouter.Route("/api/v1", func(r chi.Router) {
    r.Use(authMiddleware)
    r.Use(rateLimitMiddleware)

    r.Get("/me", meHandler)
    r.Get("/properties", listProperties)
    r.Post("/properties", createProperty)
})
```

This middleware runs on top of the global middleware that Piko already applies, such as CSRF protection, logging and request IDs.

## Mount a third-party handler

Use `Mount` to delegate a path prefix to another router or handler:

```go
ssr.AppRouter.Mount("/admin", adminApp.Router())
ssr.AppRouter.Mount("/debug", middleware.Profiler())
```

## Serve a static file

For a one-off static response such as `humans.txt`, register a handler that writes the body:

```go
ssr.AppRouter.Get("/humans.txt", func(w http.ResponseWriter, r *http.Request) {
    w.Header().Set("Content-Type", "text/plain; charset=utf-8")
    w.Write(humansBody)
})
```

`/robots.txt` and `/sitemap.xml` are not available this way, because Piko registers them as exact routes on the main router and mounts the application router beneath them, so a handler you register for either path never runs. Configure them through [`piko.WithSEO`](../metadata-seo/sitemap-and-robots.md) instead.

For a directory of static assets, such as `.well-known/`, mount an `http.FileServer` on the router:

```go
ssr.AppRouter.Mount("/.well-known/", http.StripPrefix("/.well-known/", http.FileServer(http.Dir("./well-known"))))
```

## See also

- [About routing](../../explanation/about-routing.md#mounting-raw-http-handlers) for when to use this and when not to.
- [How to apply middleware to a page](page-middleware.md) for middleware on file-based pages.
- [chi documentation](https://github.com/go-chi/chi) for the full router API.
