---
title: About the action protocol
description: "How server actions work under the hood: RPC over HTTP with typed requests, typed responses, and SSE streaming."
nav:
  sidebar:
    section: "explanation"
    subsection: "architecture"
    order: 30
---

# About the action protocol

Server actions are the standard way for client code to call server code in Piko, so most form submissions, button clicks that touch the database and progress updates use the action protocol. This page explains how that protocol is designed and the reasoning behind it.

## The surface

The diagram below follows one action call from the browser, through Piko's dispatch layer and back.

<p align="center">
  <img src="../diagrams/action-protocol-sequence.svg"
       alt="Browser on the left posts to the Piko dispatch layer in the centre, which performs CSRF, binding, cache, and rate-limit checks before inspecting the Accept header. The dispatch then forks horizontally. The default branch goes to the Call method (top right), which returns a JSON body, and the text/event-stream branch goes to StreamProgress (bottom right), which returns an SSE stream of progress events plus a complete event. Two return paths along the bottom of the diagram carry the JSON response and the SSE events back to the browser."
       width="800"/>
</p>

A server action is a Go struct that embeds `piko.ActionMetadata` and implements a `Call` method. The generator discovers the struct, mounts it under a conventional path, `/_piko/actions/<package>.<name>` by default, where `<name>` is the struct name without its `Action` suffix, and writes the dispatch code that binds an HTTP request to the `Call` method's parameters. The `_piko` prefix keeps Piko's own routes in a separate namespace, so they do not collide with application URLs.

From the browser, you call the generated TypeScript function as `action.<namespace>.<function>({...}).call()`, as in this example:

```typescript
const result = await action.customer.Upsert({ name: 'Alice', email: 'a@example.com' }).call();
```

The browser posts JSON to `/_piko/actions/customer.Upsert`, or `multipart/form-data` when the call carries file uploads. The dispatch layer parses the body, validates it against the Go parameter types, runs `Call` and returns the response as JSON. Piko does not accept `application/x-www-form-urlencoded` bodies.

## Why RPC, not REST

Most Go web frameworks expose an `http.Handler`, which takes a request and writes a response, and actions could have worked the same way. Piko chose remote procedure calls (RPC) instead for three reasons.

First, **types flow both ways**. An action's `Call` method declares typed parameters and a typed return value. The generator emits TypeScript wrappers that mirror those types on the client, so renaming a field in the Go response struct updates the TypeScript interface, and code that relied on the old field name fails to compile. Keeping both sides in step like that would take a lot of manual work with REST handlers.

Second, **Piko generates the dispatch code, so nobody writes it by hand**. Piko handles parameter binding, CSRF validation, rate limiting, caching and building the response, and application code writes only the body of `Call`. Without that, every action would need hand-written decoders for each field, a validator, a response writer and a JSON encoder, which adds ten lines of boilerplate to each action, with every copy slightly different.

Third, **the URL convention is easy to discover**. `/_piko/actions/customer.Upsert` reads plainly, because the `customer` package has an `Upsert` action, and Piko builds the URL from the package name and the struct name without its `Action` suffix, so there is no route registration file or list of URLs to maintain.

## The trade-offs of RPC

RPC actions suit a project's own frontend better than outside consumers. An RPC endpoint exposes operations modelled on Go functions rather than the resource-oriented URLs that a generic HTTP client would recognise, so a project that needs a public API should add standard REST handlers alongside its actions.

RPC actions also tie the client and server to the same generator. A project that wants to call its actions from a mobile app in a different language has to reproduce the RPC calls by hand or generate OpenAPI schemas separately. For a project's own web frontend this does not matter, but for a wider set of API clients it is a real cost.

## Errors are first-class

An action returns a response and an error, and the kind of error determines the HTTP status:

- `nil` gives 200 with the response body.
- `piko.ValidationField(field, message)` gives 422 with the field error attached, and the client renders it inline next to the matching input.
- `piko.NewValidationError(fields)` gives 422 with several field errors at once.
- Typed action errors set their own status, so `piko.BadRequest` gives 400, `piko.Unauthorised` 401, `piko.Forbidden` 403, `piko.NotFound` 404 and `piko.Conflict` 409.
- Any other `error` gives 500. The dispatch layer logs the full detail, and the client sees a generic failure message.

This design makes application code tell apart mistakes the user can correct and internal failures. Piko's [safe-error type](../reference/errors.md) formalises the same pattern for render functions.

## SSE for long-running actions

An action that takes more than a second or two should stream its progress over server-sent events (SSE) instead of making the user wait. To do that, it implements the optional `SSECapable` interface with a `StreamProgress(stream *piko.SSEStream) error` method. The dispatch layer runs `StreamProgress` when the client sends `Accept: text/event-stream`, and otherwise calls `Call` as normal, as in this example:

```go
func (a *ProcessAction) StreamProgress(stream *piko.SSEStream) error {
    for i := 0; i <= 100; i += 10 {
        if err := stream.Send("progress", map[string]any{"progress": i}); err != nil {
            return err
        }
        time.Sleep(500 * time.Millisecond)
    }
    return stream.SendComplete(ProcessResponse{Status: "done"})
}
```

Read the decoded action arguments inside `StreamProgress` with `piko.ActionInput[T](&a.ActionMetadata)`.

The client receives a stream of named events and a final `complete` event that carries the typed response. The SSE transport sits on top of the same RPC routing, and the dispatch layer decides for each request whether to run `Call` or `StreamProgress`.

## Caching and rate limiting as structural concerns

Actions opt in to caching and rate limiting by implementing optional interfaces:

- `Cacheable` with `CacheConfig() *CacheConfig` attaches a time to live (TTL), with optional vary headers or a custom key function, so repeated calls with the same arguments return cached responses.
- `RateLimitable` with `RateLimit() *RateLimit` attaches a token bucket, so calls over the budget return HTTP 429.

These interfaces only declare the behaviour, and Piko implements it. Application code says "this action caches for 60 seconds", and the cache layer handles the rest.

## Parameters or an input struct

`Call` can accept either individual parameters (`Call(id int64, name string)`) or a single input struct (`Call(input UpsertInput)`). The generator treats both the same way, because it emits a TypeScript call that mirrors the Go parameters and the dispatch layer binds the request body to match. Which form fits best depends on what the action does.

Individual parameters fit small, action-style calls that take one to three scalar arguments. `Delete(id int64)`, `ToggleFavourite(itemID int64)` and `Rename(id int64, newName string)` read naturally without a struct definition, and the call site stays short. For anything that reads like a command on a known entity, individual parameters match the operation.

An input struct fits form submissions and any call with four or more fields, optional fields or validation rules. Keeping `validate` tags next to the data they guard makes validation visible in the type definition, and the TypeScript type on the client matches the form's fields exactly, which helps when the client binds form data to the call. When an action grows to take more fields, adding them to a struct is easier to maintain than a growing parameter list.

Either form is correct, and the choice should follow what the action does rather than a project-wide convention.

## What the protocol does not do

The protocol leaves out a few things that a general HTTP handler would offer, and the sections below describe them.

### HTTP method override

Actions use POST by default. To select another method, return a `piko.HTTPMethod` constant from `Method()`. The generator reads the constant at build time so the route and client agree. GET and HEAD actions read arguments from the query string. See [HTTP method overrides](../how-to/actions/method-override.md).

### Other absences

A streaming action can also opt in to a GET route on the same path, so that the browser's `EventSource` can connect, by implementing `SSEGetAlias()`. That route skips the CSRF check, so only actions that change no state should implement it.

Actions do not support path parameters, so parameters always travel in the JSON body, the query string or, for uploads, the multipart form. Application code normally works only with the decoded arguments, and reaches the raw `*http.Request` through `a.Request().RawRequest` only when it needs an escape hatch. Actions are deliberately narrower than `http.Handler`.

To navigate after a successful action, call `a.Response().AddHelper("redirect", "/dashboard")`. The client handles navigation when it receives the helper in the response.

## See also

- [Server actions reference](../reference/server-actions.md) for the full API.
- [How to forms](../how-to/actions/forms.md) for the form-submission recipe.
- [How to streaming with SSE](../how-to/actions/streaming-with-sse.md).
- [How to cache action responses](../how-to/actions/caching.md) and [how to rate-limit an action](../how-to/actions/rate-limiting.md).
- [About reactivity](about-reactivity.md) for where actions fit in the PK/PKC split.
