---
title: How to add custom error pages
description: Register 404, 500, range, and catch-all error pages using the ! prefix convention.
nav:
  sidebar:
    section: "how-to"
    subsection: "templates"
    order: 780
---

# How to add custom error pages

To serve a custom response for an error status code, add a `.pk` file whose name starts with `!`.

## Name the error page file

An error page is a `.pk` file whose name starts with `!`, and the rest of the name says which status codes it handles. Piko accepts three formats:

| Format | Example | Description |
|--------|---------|-------------|
| `!NNN.pk` | `!404.pk` | Exact status code |
| `!NNN-NNN.pk` | `!400-499.pk` | Status code range |
| `!error.pk` | `!error.pk` | Catch-all (any error code) |

```text
pages/
├── index.pk          -> /
├── !404.pk           -> Custom "Not Found" page
├── !500.pk           -> Custom "Internal Server Error" page
├── !400-499.pk       -> Handles any 4xx client error
├── !error.pk         -> Catch-all for any error code
├── app/
│   ├── dashboard.pk  -> /app/dashboard
│   └── !404.pk       -> Custom 404 for /app/* routes
└── admin/
    └── !403.pk       -> Custom "Forbidden" for /admin/* routes
```

Error pages are **not** routable, because they create no URL routes and Piko renders them only when an error occurs. Only the three formats above are valid, so any other `.pk` file whose name starts with `!` causes a build error.

## Create a custom 404 page

To replace the default "not found" response, create `pages/!404.pk`:

```piko
<template>
  <div class="error-page">
    <h1>Page Not Found</h1>
    <p>The page you are looking for does not exist.</p>
    <a href="/">Go home</a>
  </div>
</template>

<script type="application/x-go">
package main

import "piko.sh/piko"

type Response struct {
    Message string
}

func Render(r *piko.RequestData, props piko.NoProps) (Response, piko.Metadata, error) {
    return Response{
        Message: "The page you are looking for does not exist.",
    }, piko.Metadata{Title: "Page Not Found"}, nil
}
</script>

<style>
.error-page { text-align: center; padding: 4rem 2rem; }
.error-page h1 { font-size: 3rem; margin-bottom: 1rem; }
.error-page a { color: #3b82f6; text-decoration: underline; }
</style>
```

When a visitor navigates to a URL that does not match any route, Piko renders this page with HTTP status 404.

## Show details of the error

An error page can read details about the error that triggered it with `piko.GetErrorContext()`. The following `Render` function reads the status code, message and original path, so its `Response` struct needs a field for each:

```go
type Response struct {
    StatusCode int
    Message    string
    Path       string
}

func Render(r *piko.RequestData, props piko.NoProps) (Response, piko.Metadata, error) {
    statusCode := 404
    message := "The page you are looking for does not exist."
    path := r.URL().Path

    if errCtx := piko.GetErrorContext(r); errCtx != nil {
        statusCode = errCtx.StatusCode
        path = errCtx.OriginalPath
        if errCtx.Message != "" {
            message = errCtx.Message
        }
    }

    return Response{
        StatusCode: statusCode,
        Message:    message,
        Path:       path,
    }, piko.Metadata{Title: "Error"}, nil
}
```

The [error-page context reference](../reference/errors.md#error-page-context) describes every field of the returned `ErrorPageContext`. Its `InternalMessage` field holds the full internal error details, but Piko fills it in only in development mode (`dev` or `dev-i`), so show it only behind a check such as `piko.IsDevelopmentMode(r)`.

`piko.GetErrorContext()` returns `nil` when Piko does not render the page as an error page, so always give the page sensible defaults for that case, as the example does.

## Check which error page Piko picks

When several error pages could handle an error, Piko chooses between them in three tiers. Within each tier, the page in the deepest matching directory wins:

1. An exact match such as `!404.pk`, which handles only status 404.
2. A range match such as `!400-499.pk`, which handles any status in that range.
3. The catch-all `!error.pk`, which handles any error status code.

For example, if a 404 occurs at `/app/missing` and these error pages exist:

```text
pages/
├── !error.pk         -> 3rd priority (catch-all)
├── !400-499.pk       -> 2nd priority (range)
├── !404.pk           -> 1st priority (exact match - wins)
└── app/
    └── !404.pk       -> 1st priority + more specific scope - wins over root !404.pk
```

Piko picks `pages/app/!404.pk`, because it is an exact match **and** has the most specific scope.

## Scope an error page to a section

An error page handles errors for its own directory and every directory below it, so you can give a section its own page by placing one in that section's directory. Piko tries the most specific error page first and falls back to broader scopes:

```text
pages/
├── !404.pk               -> Handles 404s for all routes
├── app/
│   ├── !404.pk           -> Handles 404s for /app/* routes
│   └── settings/
│       └── !404.pk       -> Handles 404s for /app/settings/* routes
└── admin/
    └── !404.pk           -> Handles 404s for /admin/* routes
```

For a request to `/app/settings/nonexistent`, Piko works through the following steps:

1. Piko checks for `pages/app/settings/!404.pk` and renders it if it exists.
2. Otherwise it checks `pages/app/!404.pk`.
3. Otherwise it checks `pages/!404.pk`.
4. If no custom page exists, Piko returns the default plain-text response.

Because Piko picks the closest error page, each section of your application can have its own, such as a branded page for the marketing site and a plainer one for the dashboard.

## Add a catch-all error page

To handle **any** error status code with a single page, create `pages/!error.pk`:

```piko
<!-- pages/!error.pk -->
<template>
  <div class="error-page">
    <h1>{{ state.StatusCode }}</h1>
    <p>{{ state.Message }}</p>
    <a href="/">Go home</a>
  </div>
</template>

<script type="application/x-go">
package main

import "piko.sh/piko"

type Response struct {
    StatusCode int
    Message    string
}

func Render(r *piko.RequestData, props piko.NoProps) (Response, piko.Metadata, error) {
    statusCode := 500
    message := "Something went wrong."

    if errCtx := piko.GetErrorContext(r); errCtx != nil {
        statusCode = errCtx.StatusCode
        if errCtx.Message != "" {
            message = errCtx.Message
        }
    }

    return Response{
        StatusCode: statusCode,
        Message:    message,
    }, piko.Metadata{Title: "Error"}, nil
}
</script>
```

Exact matches such as `!404.pk` and ranges such as `!400-499.pk` still take priority over the catch-all, so you can add specific pages later without removing it.

## Handle a range of status codes

When a whole class of errors should look the same, create `pages/!NNN-NNN.pk` to handle that range of status codes:

```text
pages/
├── !400-499.pk       -> All client errors (400, 401, 403, 404, 422, etc.)
├── !500-599.pk       -> All server errors
└── !404.pk           -> Exact 404 (takes priority over range)
```

Both bounds are inclusive. They must be valid HTTP status codes from 100 to 599, with the lower bound first.

## Show a 404 for a missing collection item

Collection pages need no extra code for this case. When you use `p-collection` with a dynamic route such as `pages/blog/{slug}.pk`, a request for a slug that does not exist in the collection triggers a 404 error, and Piko renders the matching `!404.pk` page.

## Return a typed error from Render

When your page's `Render` function returns an error, Piko inspects the error type to choose the HTTP status code and then renders the matching error page.

### Use a built-in error helper

To return a specific status code, return one of Piko's typed error helpers:

```go
import "piko.sh/piko"

func Render(r *piko.RequestData, props piko.NoProps) (Response, piko.Metadata, error) {
    user, err := getUser(r.PathParam("id"))
    if err != nil {
        // Returns 404 and renders !404.pk
        return Response{}, piko.Metadata{}, piko.NotFound("user", r.PathParam("id"))
    }

    if !user.CanViewDashboard {
        // Returns 403 and renders !403.pk
        return Response{}, piko.Metadata{}, piko.Forbidden("you do not have dashboard access")
    }

    return Response{User: user}, piko.Metadata{}, nil
}
```

The following helpers are available:

| Helper | Status Code | Use Case |
|--------|-------------|----------|
| `piko.NotFound(resource, id)` | 404 | Resource does not exist |
| `piko.NotFoundResource(resource)` | 404 | Resource type not found (no specific ID) |
| `piko.Forbidden(message)` | 403 | Authenticated but lacks permission |
| `piko.Unauthorised(message)` | 401 | Authentication required |
| `piko.BadRequest(message)` | 400 | Malformed request |
| `piko.Conflict(message)` | 409 | State conflict |
| `piko.ConflictWithCode(message, code)` | 409 | Conflict with machine-readable code |
| `piko.NewValidationError(fields)` | 422 | Field validation failures |
| `piko.ValidationField(field, message)` | 422 | Single field validation failure |
| `piko.PageError(statusCode, message)` | *any* | Arbitrary status code |
| `piko.Teapot(message)` | 418 | Teapot response (RFC 2324) |

### Return any other status code

For status codes that have no dedicated helper, use `piko.PageError()`:

```go
func Render(r *piko.RequestData, props piko.NoProps) (Response, piko.Metadata, error) {
    if isOverLimit(r.Context()) {
        return Response{}, piko.Metadata{}, piko.PageError(429, "too many requests")
    }
    return Response{}, piko.Metadata{}, nil
}
```

### Let plain errors become a 500

When you return a plain `error`, or any error that does not implement `ActionError`, Piko responds with HTTP 500 and renders `!500.pk`:

```go
func Render(r *piko.RequestData, props piko.NoProps) (Response, piko.Metadata, error) {
    data, err := fetchData(r.Context())
    if err != nil {
        // Plain error -> 500, renders !500.pk
        return Response{}, piko.Metadata{}, fmt.Errorf("fetching data: %w", err)
    }
    return Response{Data: data}, piko.Metadata{}, nil
}
```

### Wrap typed errors

Piko uses `errors.As()` to unwrap errors, so you can add context to a typed error with `%w` and it still chooses the right status:

```go
// This still resolves to a 404 because errors.As unwraps the chain
return Response{}, piko.Metadata{}, fmt.Errorf("loading profile: %w", piko.NotFound("user", id))
```

## Know the default responses

Custom error pages are optional. When no custom error page exists for a status code and scope, Piko returns a plain-text response:

| Status | Response |
|--------|----------|
| 404 | `404 page not found` |
| 500 | `Internal Server Error` |
| Other codes | The matching HTTP status with a plain-text message |

## Start from the scaffolded 404 page

When you create a new Piko project with `piko new`, the scaffold includes a `pages/!404.pk`, which is a styled 404 page that uses `piko.GetErrorContext()` to show the error details. You can customise it or delete it.

## See also

The following reference pages cover the errors and rules this guide relies on:

- [Errors reference](../reference/errors.md) for the typed error constructors that trigger error pages.
- [Routing rules reference](../reference/routing-rules.md) for how the router finds the right `!` page.
- [Metadata reference](../reference/metadata-fields.md) for HTTP status codes and redirects.
