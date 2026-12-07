---
title: Errors
description: The safe-error type and helper functions for separating user-facing messages from internal details.
nav:
  sidebar:
    section: "reference"
    subsection: "runtime"
    order: 70
---

# Errors

Piko's error handling separates the message shown to end users from the internal detail recorded in logs. The `Error` type carries both, and the helpers `NewError` and `Errorf` construct instances. Development mode shows the internal detail, while production shows only the safe message. This page documents the API, and the source file is [`errors.go`](https://github.com/piko-sh/piko/blob/master/errors.go).

<p align="center">
  <img src="../diagrams/errors-to-http.svg"
       alt="An error returned from Call or Render feeds into the dispatcher type-switch. Nil returns 200 with the Response body. ValidationField and ValidationError return 422 with field-error payloads. UnauthorisedError returns 401. ForbiddenError returns 403. NotFoundError returns 404. Any other error returns 500 with the safe message shown to the user and the full error written to logs."
       width="600"/>
</p>

## Type

One interface carries the two messages.

### `Error`

`Error` is an interface. Any error in a wrap chain can implement it, and Piko finds it with `errors.As`.

The interface has two methods:

| Method | Returns |
|---|---|
| `Error() string` | Full internal string, which Piko logs on the server. It comes from the standard `error` interface. |
| `SafeMessage() string` | User-visible message. |

The values that `NewError` and `Errorf` return also implement `Unwrap() error`, so `errors.Is` and `errors.As` reach the wrapped cause. The interface itself does not require `Unwrap`, so any error type that adds a `SafeMessage() string` method satisfies it.

## Functions

### `NewError(safeMessage string, cause error) error`

Wraps a cause error with a message that is safe to show users:

```go
func Render(r *piko.RequestData, props piko.NoProps) (Response, piko.Metadata, error) {
    user, err := loadUser(r.Context(), id)
    if err != nil {
        return Response{}, piko.Metadata{}, piko.NewError("could not load user profile", err)
    }
    return Response{User: user}, piko.Metadata{}, nil
}
```

In production, the end user sees "could not load user profile", while the log line contains the full underlying cause.

### `Errorf(safeMessage string, internalFormat string, args ...any) error`

Works like `NewError`, but takes a `fmt.Errorf`-style internal format:

```go
return piko.Errorf("could not process order",
    "loading order %s from database: %w", orderID, err)
```

The `%w` verb still produces a wrapped error compatible with `errors.Is` and `errors.As`.

### `IsDevelopmentMode(r *RequestData) bool`

Reports whether Piko is serving the current request in development mode (`piko dev` or `piko dev-i`). It returns `false` when `r` is nil or the context has no development-mode information.

An error page's `Render` function can use it to decide whether to show internal detail:

```go
func Render(r *piko.RequestData, props piko.NoProps) (Response, piko.Metadata, error) {
    errCtx := piko.GetErrorContext(r)
    if errCtx == nil {
        return Response{Message: "Unknown error"}, piko.Metadata{}, nil
    }

    message := errCtx.Message
    if piko.IsDevelopmentMode(r) && errCtx.InternalMessage != "" {
        message = errCtx.InternalMessage
    }

    return Response{Code: errCtx.StatusCode, Message: message}, piko.Metadata{}, nil
}
```

## Typed errors for validation

Two helpers build validation errors, which both have the type `*piko.ValidationError`:

| Helper | Use | HTTP status |
|---|---|---|
| `piko.ValidationField(field, message)` | Attaches a validation message to one form field. | 422 |
| `piko.NewValidationError(fields map[string]string)` | Builds a validation error for several fields. | 422 |

They work with action forms, because the dispatch layer maps each field error to the matching input.

## HTTP status mapping

Piko maps common action and page errors to HTTP statuses:

| Error shape | HTTP status |
|---|---|
| `nil` | 200 |
| `*piko.ValidationError` (from `piko.ValidationField` or `piko.NewValidationError`) | 422 |
| `piko.BadRequestError` | 400 |
| `piko.UnauthorisedError` | 401 |
| `piko.ForbiddenError` | 403 |
| `piko.NotFoundError` | 404 |
| `piko.ConflictError` | 409 |
| `piko.TeapotError` | 418 |
| `piko.GenericPageError` | 500 |
| Other `piko.ActionError` values returned by actions | Their status from 400 to 599 |
| Any other `error` | 500. Piko logs the full detail and shows the user a generic message. |

The action dispatcher can reject invalid input before `Call` runs. See [server action error handling](server-actions.md#error-handling) for its response codes.

### Partial render errors

A partial fetched on its own uses the same status mapping when its `Render` returns an error before any output is written. In development mode Piko sends the development error page. Check the response status before inserting a partial response into the page.

## Error-page context

`GetErrorContext(r)` returns the error details that a custom error page can use:

```go
type ErrorPageContext struct {
    Message         string
    InternalMessage string
    OriginalPath    string
    StatusCode      int
}
```

The fields hold these values:

| Field | Purpose |
|---|---|
| `Message` | Human-readable error message safe for display to users. |
| `InternalMessage` | Full internal error detail, filled in only in development mode (`piko dev` or `piko dev-i`) and empty in production. |
| `OriginalPath` | Request path that triggered the error. |
| `StatusCode` | HTTP status code for the error (for example, 404 or 500). |

## See also

- [How to add custom error pages](../how-to/error-pages.md).
- [Server actions reference](server-actions.md) for validation errors.
- [Routing rules reference](routing-rules.md) for setting status codes.
- The source is [`errors.go`](https://github.com/piko-sh/piko/blob/master/errors.go).
