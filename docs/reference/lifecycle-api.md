---
title: Lifecycle API
description: Interfaces for components that participate in managed startup and shutdown.
nav:
  sidebar:
    section: "reference"
    subsection: "bootstrap"
    order: 40
---

# Lifecycle API

Components that need managed start-up or graceful shutdown implement one or more of the lifecycle interfaces. Piko starts registered components in registration order before it accepts HTTP traffic, and stops them in reverse order during shutdown. This page documents the interfaces. For task recipes, see the [lifecycle how-to](../how-to/lifecycle.md), and the source file is [`lifecycle.go`](https://github.com/piko-sh/piko/blob/master/lifecycle.go).

<p align="center">
  <img src="../diagrams/lifecycle-sequence.svg"
       alt="The top track shows startup, where components A, B, C run OnStart in order and the server becomes ready. A failure at C unwinds by calling OnStop on B and A in reverse before exit. The bottom track shows shutdown, where SIGTERM triggers a drain delay, then OnStop runs on C, B, A in reverse before clean exit."
       width="600"/>
</p>

## Registering a component

A component registers with this method on the server:

```go
func (s *SSRServer) RegisterLifecycle(component LifecycleComponent)
```

Defined in [`piko.go`](https://github.com/piko-sh/piko/blob/master/piko.go). Call before `Run` or `Start` (see the [SSR server API](ssr-server-api.md)):

```go
ssr := piko.New()
ssr.RegisterLifecycle(myDatabaseComponent)
ssr.RegisterLifecycle(myCacheComponent)
if err := ssr.Run(piko.RunModeDev); err != nil {
    log.Fatal(err)
}
```

To tear down a resource without writing a full component, see [Function-style shutdown hooks](#function-style-shutdown-hooks).

## Interfaces

A component implements the base interface and, optionally, the others.

### `LifecycleComponent`

The base interface, which every lifecycle-managed component implements:

```go
type LifecycleComponent interface {
    OnStart(ctx context.Context) error
    OnStop(ctx context.Context) error
    Name() string
}
```

Its methods behave as follows:

| Method | Behaviour |
|---|---|
| `OnStart(ctx)` | Runs during start-up, before the server accepts traffic. Returning an error stops the server from starting. The context carries a timeout, which defaults to 30 seconds. |
| `OnStop(ctx)` | Runs during graceful shutdown. The context carries a timeout. Piko logs any returned error but does not halt shutdown. |
| `Name()` | Returns a readable name used in logs and health-endpoint output. |

Components start in registration order and stop in reverse order. A component may depend on any component registered before it.

### `LifecycleStartTimeout`

An optional interface that overrides the default 30-second start-up timeout for the component that implements it:

```go
type LifecycleStartTimeout interface {
    StartTimeout() time.Duration
}
```

### `LifecycleHealthProbe`

An optional interface. Components that implement it register as health probes for the `/live` and `/ready` endpoints.

```go
type LifecycleHealthProbe interface {
    HealthProbe
}
```

`HealthProbe` requires a `Name()` method and a `Check(ctx, checkType)` method that returns a `HealthStatus`. See the [health API reference](health-api.md).

### `LifecycleWithHealth`

Combines `LifecycleComponent` and `LifecycleHealthProbe`:

```go
type LifecycleWithHealth interface {
    LifecycleComponent
    LifecycleHealthProbe
}
```

## Default health behaviour

A component that implements `LifecycleComponent` but not `LifecycleHealthProbe` still produces a probe. The default probe reports:

| Check | State |
|---|---|
| Liveness | `Healthy` with message "Component is running (no custom health check provided)". |
| Readiness | `Degraded` with message "Component does not provide readiness check". |

A component that implements `LifecycleHealthProbe` replaces this default.

## Startup failure handling

If any `OnStart` returns an error, Piko takes these steps:

1. Piko logs the error with the component name.
2. Piko calls `OnStop` on every component that has already started, in reverse order.
3. `Run` returns an error that wraps the cause, and the server never accepts traffic.

## Shutdown sequence

On `SIGTERM` or `SIGINT`, shutdown runs in this order:

1. The server stops accepting new connections.
2. The configured shutdown drain delay elapses (see [`WithShutdownDrainDelay`](bootstrap-options.md#server)).
3. Every registered `LifecycleComponent`'s `OnStop` runs in reverse order.
4. The process exits.

## Function-style shutdown hooks

`wdk/lifecycle.Register` adds a teardown function without a full `LifecycleComponent`:

```go
import "piko.sh/piko/wdk/lifecycle"

lifecycle.Register(ctx, "flush-buffer", func(ctx context.Context) error {
    return buffer.Flush(ctx)
})
```

Its signature is `Register(ctx context.Context, name string, cleanupFunction func(context.Context) error)`. Hooks run during graceful shutdown alongside `LifecycleComponent.OnStop`, and the `name` argument labels the hook in shutdown logs.

## See also

- [How to register a lifecycle component](../how-to/lifecycle.md).
- [Health API reference](health-api.md).
- [Bootstrap options reference](bootstrap-options.md).
- The source is [`lifecycle.go`](https://github.com/piko-sh/piko/blob/master/lifecycle.go).
