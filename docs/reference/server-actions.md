---
title: Server actions
description: Action types, dispatch surface, response helpers, cookie helpers, and error semantics.
nav:
  sidebar:
    section: "reference"
    subsection: "runtime"
    order: 30
---

# Server actions

An action is a Go struct that handles a client-triggered operation such as a form submission or an RPC call. The struct embeds `piko.ActionMetadata` and implements a `Call` method with typed parameters and a typed return value. The generator registers every action struct it finds and mounts it at a conventional URL. This page describes the types and the dispatch surface. For task recipes, see the how-to guides on [forms](../how-to/actions/forms.md) and [streaming with SSE](../how-to/actions/streaming-with-sse.md).

[About the action protocol](../explanation/about-the-action-protocol.md) walks through the dispatch sequence, including CSRF, parameter binding, rate limiting, and the fork between `Call` and `StreamProgress`.

## Action struct

An action is any exported struct that embeds `piko.ActionMetadata`:

```go
package actions

import "piko.sh/piko"

type ContactSubmitAction struct {
    piko.ActionMetadata
}

func (a ContactSubmitAction) Call(name string, email string, message string) (ContactResponse, error) {
    return ContactResponse{OK: true}, nil
}
```

The generated dispatch code binds incoming fields to `Call` arguments, validates them against the parameter types, and returns the response value as JSON.

The generator detects the dispatch method by the exact name `Call`, so a struct that defines `Handle` or `Run` instead still compiles, but the generator does not mount it.

## `ActionMetadata`

`piko.ActionMetadata` is an embedded field whose methods read the current request:

| Method | Type | Purpose |
|---|---|---|
| `a.Ctx()` | `context.Context` | Request context. Cancellation propagates to any downstream I/O. |
| `a.Request()` | `*piko.RequestMetadata` | URL, method, headers, query parameters, form data, session, cookies. |
| `a.Response()` | `*piko.ResponseWriter` | Set cookies, attach headers, add client-side helpers, queue field errors. |
| `a.ClientIP()` | `string` | The client IP address that the trusted proxy chain resolved, or an empty string before the request is set up. |
| `a.RequestID()` | `string` | The unique identifier for the request, or an empty string before the request is set up. |
| `a.Auth()` | `piko.AuthContext` | The authentication state, or `nil` when no auth provider is configured or the request is unauthenticated. |

The dispatch layer validates CSRF tokens before `Call` runs.

## `Call` signature

`Call` accepts either of two equivalent parameter shapes, which the following examples show.

**Individual parameters**:

```go
func (a *CustomerUpsertAction) Call(id *int64, name string, email string) (UpsertResponse, error) {
    return UpsertResponse{}, nil
}
```

**Input struct** (the usual choice for actions with three or more fields or with struct-level validation):

```go
type SignupInput struct {
    Username string  `json:"username" validate:"required,min=3"`
    Email    string  `json:"email"    validate:"required,email"`
    Password string  `json:"password" validate:"required,min=10"`
    Age      int     `json:"age"`
    Website  *string `json:"website"`
}

func (a *SignupAction) Call(input SignupInput) (SignupResponse, error) {
    return SignupResponse{UserID: 42}, nil
}
```

The two are equivalent from the dispatch layer's perspective. Whether the generator sees `Call(name string, email string)` or `Call(input SignupInput)`, it emits a TypeScript call shape on the client that mirrors the Go parameters. For guidance on when each form fits best, see [about the action protocol](../explanation/about-the-action-protocol.md).

The generator maps every Go parameter to a client argument position one for one. `Call` signatures cannot include `context.Context`, because such a parameter would shift the index of every other argument relative to the generated client. The embedded `piko.ActionMetadata` exposes the request context through `a.Ctx()` instead.

The dispatch layer parses the request body and maps fields to parameters or struct fields by their JSON tag (or by Go field name, for unnamed parameters). It applies `validate` rules and rejects requests whose fields fail conversion or validation before calling the method body.

Pointer parameters (`*int64`, `*string`) mark a value as optional. A pointer parameter is `nil` when the request leaves its key out or sends `null`, and a pointer to an input struct is `nil` when the request carries none of its fields. A value type with a zero value still counts as set.

## Typed responses

The first return value is the action's own response struct, which Piko serialises to JSON without a generic wrapper type, as in the following example.

```go
type SignupResponse struct {
    UserID int    `json:"user_id"`
    Name   string `json:"name"`
}
```

The second return value, `error`, signals failure, as [Error handling](#error-handling) describes.

## `Response()` helpers

`a.Response()` returns the action's `*piko.ResponseWriter`, which queues client-side effects onto the response:

| Method | Arguments | Effect |
|---|---|---|
| `AddHelper(name, args...)` | helper name and its arguments | Queues a helper call the frontend runtime dispatches. |
| `SetCookie(cookie)` | `*http.Cookie` | Attaches a `Set-Cookie` header. |
| `AddHeader(key, value)` | header name and value | Appends a response header (allows duplicates). |
| `SetHeader(key, value)` | header name and value | Replaces an existing response header. |

### Built-in helpers

The frontend runtime ships the following helpers, and some of them need a frontend module:

| Helper | Arguments | Effect | Requires |
|---|---|---|---|
| `showToast` | `message, level, [durationMs]` | Displays a toast notification (`success`, `error`, `warning`, `info`) | `piko.ModuleToasts` |
| `closeModal` | none | Closes the current modal | `piko.ModuleModals` |
| `reloadPartial` | `alias or selector` | Refetches and re-renders a partial | `piko.ModuleModals` |
| `redirect` | `url` | Client-side navigation | always enabled |

Modules are enabled at bootstrap:

```go
ssr := piko.New(
    piko.WithFrontendModule(piko.ModuleToasts),
    piko.WithFrontendModule(piko.ModuleModals),
)
```

## Cookie helpers

The `piko` package provides the following functions for building and clearing cookies:

| Function | Description |
|---|---|
| `piko.SessionCookie(name, value, expires)` | Secure session cookie with `HttpOnly`, `Secure` and `SameSite=Lax`. |
| `piko.SessionCookieInsecure(name, value, expires)` | Session cookie without the `Secure` flag, for local development over HTTP. |
| `piko.SmartSessionCookie(name, value, expires)` | Session cookie that sets the `Secure` flag automatically based on the runtime environment (secure in production, insecure in development). |
| `piko.ClearCookie(name)` | Expires the named cookie. |
| `piko.ClearCookieInsecure(name)` | Clear-cookie variant without the `Secure` flag. |
| `piko.SmartClearCookie(name)` | Clear-cookie that adapts the `Secure` flag to the runtime environment. |
| `piko.Cookie(name, value string, maxAge time.Duration, opts ...CookieOption)` | Customisable cookie with functional options. |

### Cookie options

The `piko.Cookie` constructor accepts functional options:

| Option | Effect |
|---|---|
| `piko.WithPath(path)` | Sets the cookie path. |
| `piko.WithDomain(domain)` | Sets the cookie domain. |
| `piko.WithInsecure()` | Drops the `Secure` flag. |
| `piko.WithJavaScriptAccess()` | Drops the `HttpOnly` flag. |
| `piko.WithSameSiteStrict()` | Sets `SameSite=Strict`. |
| `piko.WithSameSiteNone()` | Sets `SameSite=None` (implies `Secure`). |

## Error handling

`Call` returns an `error`, and the dispatch layer responds according to the error's shape, as the following table shows.

| Error shape | HTTP status | Behaviour |
|---|---|---|
| `nil` | 200 | Response body is the typed response, JSON-encoded. |
| `*piko.ValidationError`, built with `piko.ValidationField(field, message)` for one field or `piko.NewValidationError(fields)` for several | 422 | Field-level validation errors rendered into the form. |
| Other `piko.ActionError` values | Their status from 400 to 599 | Piko uses the error's status and code. |
| Any other `error` | 500 | Piko logs the error with full detail, and the client sees a generic failure message. |

Piko never sends an internal error's text to the client, and it logs the full error chain.

The dispatcher rejects invalid input before `Call` runs, with the following responses:

| Request problem | HTTP status | Code | Behaviour |
|---|---|---|---|
| A field cannot convert to its Go type, or a `validate:"..."` tag rejects it | 422 | `VALIDATION_FAILED` | The `errors` map has a message for each affected field and does not repeat submitted values. |
| The body, field count or slice element count exceeds a limit | 413 | `PAYLOAD_TOO_LARGE` | Applies to single calls and batches. |
| The body is malformed or exceeds the nesting limit | 400 | | The request cannot be parsed. |

An action error with a status outside 400 to 599 returns 500. If a 4xx error also wraps a server failure, Piko reports that failure, and it logs recovered panics with a stack trace.

If the client disconnects, Piko sends no response. Piko reports a server timeout as a server error, and it includes any response helpers that the action set before returning an error in the error response.

## HTTP method override

An action can define a `Method()` that names an HTTP method:

```go
func (a CustomerListAction) Method() piko.HTTPMethod { return piko.MethodGet }
```

The generator reads the returned constant at build time. The action then mounts under that method only, and the generated client sends it. `Method()` must be a single `return` of a `piko.Method*` constant or an HTTP method string literal, and any other body fails the build with a `T147` error. GET and HEAD actions take their arguments from the query string. See [How to override an action's HTTP method](../how-to/actions/method-override.md).

## Discovery and routing

The generator scans `actions/**/*.go` at build time and registers every exported struct that embeds `piko.ActionMetadata`. Actions follow this routing convention:

```
action package     URL
-----------------  --------------------------------
actions/customer   /_piko/actions/customer.Upsert
actions/auth       /_piko/actions/auth.Login
```

The package name becomes the URL segment, and the action struct name (without the `Action` suffix) becomes the method name. `piko.WithActionServePath(...)` changes the `_piko` prefix. Running the project generator (`go run ./cmd/generator/main.go all`) regenerates the dispatch code after you add or rename an action.

## Client invocation

Generated TypeScript bindings expose every action through the global `action` namespace. Each action is a builder that takes its arguments and resolves through `.call()`, as in the following example.

```ts
const result = await action.customer.Upsert({
  id:    42,
  name:  "Acme",
  email: "team@acme.example",
}).call();
```

The argument object's keys mirror the Go parameter names (or struct field JSON tags). The builder returns a thenable, so an `await` on `.call()` resolves to the typed response or throws on failure. The runtime imports the bindings automatically.

## Batch endpoint

The runtime exposes a single batch endpoint at `/_piko/actions/_batch` (also under the configured `ActionServePath`) that runs multiple actions in one round-trip. The request body is JSON of the shape `{ "actions": [ { "name": "<pkg>.<Method>", "args": { … } }, … ], "_csrf_ephemeral_token": "…" }`. The endpoint has the following limits and behaviour:

- A batch holds at most **100 actions**, and a larger batch returns HTTP 400.
- The endpoint accepts an empty `actions` array and returns an empty results list.
- Every action in a batch runs even when an earlier one fails, and the response reports each failure.
- The response is `{ "results": [ { "name", "data", "error", "code", "status" }, … ], "success": <bool> }`, where `success` is true only when every entry has a non-error status.
- The endpoint validates the ephemeral CSRF token once for the entire batch.

The batch endpoint is an internal transport for the generated client, which uses it when callers request batching.

## See also

- [How to handle form submissions with actions](../how-to/actions/forms.md) for end-to-end form-submission recipes.
- [How to stream action responses with SSE](../how-to/actions/streaming-with-sse.md) for long-lived streaming responses.
- [How to override an action's HTTP method](../how-to/actions/method-override.md) for `GET`, `PUT`, `PATCH`, `DELETE`, `HEAD`, `OPTIONS`.
- [How to cache action responses](../how-to/actions/caching.md) for TTL, vary-by-header, custom keys.
- [How to rate-limit an action](../how-to/actions/rate-limiting.md) for per-IP, per-user, per-session.
- [How to set resource limits on an action](../how-to/actions/resource-limits.md) for body-size, timeout, concurrency, SSE duration.
- [How to test pages, components, and actions](../how-to/testing.md) for unit-testing actions with `pikotest`.

**Used in**: [Scenario 002: contact form](../../examples/scenarios/002_contact_form/), [Scenario 010: progress tracker](../../examples/scenarios/010_progress_tracker/), [Scenario 016: cached API](../../examples/scenarios/016_cached_api/), [Scenario 017: rate-limited API](../../examples/scenarios/017_rate_limited_api/).

**Integration tests**: [`tests/integration/e2e_browser/actions_test.go`](https://github.com/piko-sh/piko/blob/master/tests/integration/e2e_browser/actions_test.go), [`tests/integration/cache_rendering/`](https://github.com/piko-sh/piko/tree/master/tests/integration/cache_rendering).
