---
title: Secrets API
description: Types and functions for lazy-loaded, scoped access to secret configuration values.
nav:
  sidebar:
    section: "reference"
    subsection: "bootstrap"
    order: 30
---

# Secrets API

`Secret[T]` provides lazy-loaded, scoped access to secret configuration values such as API keys, tokens and signing secrets. Secrets resolve on the first `Acquire()` instead of at startup, track their own reference count, and release their memory when the last holder closes its handle. This page documents the types, functions and errors. For task recipes, see the [secrets how-to](../how-to/secrets.md), and for the source, see [`secrets.go`](https://github.com/piko-sh/piko/blob/master/secrets.go).

## Types

The `piko` package exports four secret types, which the following sections describe.

### `Secret[T any]`

`Secret[T any]` holds a reference to a resolver and resolves the value on demand. It has the following methods:

| Method | Behaviour |
|---|---|
| `Acquire(ctx context.Context) (*SecretHandle[T], error)` | Resolves the secret if it is not already cached and returns a handle. Returns `ErrSecretNotSet`, `ErrSecretClosed` or a resolution error on failure. |
| `Refresh(ctx context.Context)` | Clears the cached value so the next `Acquire()` resolves again. Piko skips the refresh and logs a warning while handles are active. |
| `IsSet() bool` | Reports whether the secret has a value to resolve. |
| `Close() error` | Releases every resource the secret holds, after which `Acquire()` returns `ErrSecretClosed`. |

The type parameter decides how Piko stores the resolved value:

| `T` | Storage characteristics |
|---|---|
| `string` | Memory zeroing is best-effort, because Go's garbage collector may retain copies. |
| `[]byte` | Stored in `SecureBytes`, which `mmap` and `mlock` back, so the garbage collector makes no copies. |

Secrets have the following security properties:

| Property | Behaviour |
|---|---|
| Lazy loading | The value does not enter memory until the caller invokes `Acquire()`. |
| Explicit lifecycle | Every `Acquire()` call pairs with a `Release()` call, or the holder closes the handle. |
| Reference counting | Concurrent `Acquire()` calls are safe, and the value stays in memory while any handle is active. |
| Automatic registration | Every `Secret[T]` registers with the global `SecretManager` for coordinated shutdown. |
| Finaliser safety net | If a holder leaks a handle, the garbage collector's finaliser releases it. |

### `SecretHandle[T any]`

`SecretHandle[T any]` is a scoped accessor to a resolved secret value, which `Acquire()` returns. It behaves as follows:

- `Value() (T, error)` returns the resolved value, or an error wrapping `ErrSecretHandleClosed` after release. It wraps errors in a sanitised error, so an HTTP response never shows the underlying message.
- `TryValue() (T, error)` returns the same value as `Value()`, but returns its errors unwrapped, so a released handle gives `ErrSecretHandleClosed` itself.
- `Release()` frees the handle and lowers the secret's reference count. Calling it more than once is safe.
- `Close() error` calls `Release()` and always returns `nil`, so the handle implements `io.Closer` and suits `defer handle.Close()`.

### `SecretManager`

`SecretManager` is a singleton that coordinates the lifecycle of every `Secret[T]` instance. It has the following methods:

| Method | Behaviour |
|---|---|
| `Stats() SecretStats` | Returns the current counts of registered and resolved secrets. |
| `Count() int` | Returns the number of registered secrets. |
| `Shutdown(ctx context.Context) error` | Closes every registered secret. |

`GetSecretManager()` returns the singleton, as in the following example, where `log` is a `*logger.Logger`:

```go
stats := piko.GetSecretManager().Stats()
log.Info(ctx, "active secrets", logger.Int("count", stats.TotalSecrets))
```

### `SecretStats`

`SecretManager.Stats()` returns a `SecretStats` value, which has the following fields:

| Field | Meaning |
|---|---|
| `TotalSecrets int` | The number of secrets that have registered. |
| `ActiveSecrets int` | The number of secrets that have resolved. |

## Functions

### `GetSecretManager() *SecretManager`

Returns the singleton secret manager, which gives access to statistics and to manual shutdown.

## Errors

| Error | Returned when |
|---|---|
| `ErrSecretNotSet` | A caller invokes `Acquire()` on a secret that never received a value. |
| `ErrSecretClosed` | A caller invokes `Acquire()` on a secret that has already closed. |
| `ErrSecretResolutionFailed` | A resolver returns an error. |
| `ErrSecretHandleClosed` | A caller accesses an already-released handle. |
| `ErrNoResolver` | Piko finds no resolver for the secret's prefix. |

## Resolver registration

The `env:`, `file:` and `base64:` resolvers are built in and always available to `Secret[T]`. Applications register further resolvers through the [`WithConfigResolvers`](bootstrap-options.md#security) bootstrap option, which adds them to the global resolver registry that `Secret[T]` consults, or through `config.RegisterResolver` from `piko.sh/piko/wdk/config`. A resolver matches a prefix (for example `env:`, `vault:` or `aws-secret:`) and returns the raw value on demand. A registered resolver takes precedence over a built-in one with the same prefix, both for `Secret[T]` and for placeholders that Piko expands in `With*` option values at bootstrap.

## See also

- [Secrets how-to](../how-to/secrets.md) for usage recipes.
- [Bootstrap options reference](bootstrap-options.md) for `WithConfigResolvers`.
- Source: [`secrets.go`](https://github.com/piko-sh/piko/blob/master/secrets.go).
