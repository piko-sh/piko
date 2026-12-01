---
title: Events API
description: Watermill-based message bus accessors for publishing and subscribing to events.
nav:
  sidebar:
    section: "reference"
    subsection: "services"
    order: 180
---

# Events API

Piko wraps [Watermill](https://watermill.io) for typed event messaging, either in-process or distributed. Two backends ship with Piko, the in-memory GoChannel provider and NATS. The facade exposes a router, publisher and subscriber that Piko builds once and shares across the application. For task recipes, see the [background tasks how-to](../how-to/background-tasks.md).

## Accessors

| Function | Returns |
|---|---|
| `events.GetRouter() (*message.Router, error)` | The shared router. |
| `events.GetPublisher() (message.Publisher, error)` | The shared publisher. |
| `events.GetSubscriber() (message.Subscriber, error)` | The shared subscriber. |
| `events.GetProvider() (Provider, error)` | The underlying provider. |
| `events.IsRunning() bool` | Whether the router is running. |

The `message.*` types come from [`github.com/ThreeDotsLabs/watermill/message`](https://pkg.go.dev/github.com/ThreeDotsLabs/watermill/message). Piko does not re-export them.

## Types

| Type | Purpose |
|---|---|
| `Provider` | Backend-agnostic bus provider. |
| `ProviderConfig` | Settings shared by all providers. Its one field, `RouterConfig`, holds the router settings. |
| `RouterConfig` | Router settings. Its one field, `CloseTimeout` (`int64`), is the number of seconds to wait for handlers when the router closes. |

## Logger adapter

`NewWatermillLoggerAdapter` routes Watermill's log messages through a Piko logger:

```go
events.NewWatermillLoggerAdapter(l *logger.Logger) watermill.LoggerAdapter
```

Watermill's messages then reach the same structured-log pipeline as the rest of the application.

## Defaults

`events.DefaultProviderConfig()` returns a `ProviderConfig` whose `RouterConfig.CloseTimeout` is 30 seconds.

## Providers

| Sub-package | Backend |
|---|---|
| `events_provider_gochannel` | In-memory, the default. |
| `events_provider_nats` | NATS message broker. |

## Bootstrap options

| Option | Purpose |
|---|---|
| `piko.WithEventsProvider(provider)` | Replaces the default provider. |

## See also

- [How to publish and subscribe to server-side events](../how-to/events.md) for publishing a message and handling it.
- [How to run background tasks](../how-to/background-tasks.md), which uses the router for worker pools.
- [Watermill documentation](https://watermill.io) for handler signatures and middleware.
