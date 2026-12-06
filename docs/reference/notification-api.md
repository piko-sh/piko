---
title: Notification API
description: Notification service, builder, dispatcher, and provider registration.
nav:
  sidebar:
    section: "reference"
    subsection: "services"
    order: 160
---

# Notification API

Piko's notification service sends messages to chat platforms, incident tools and ad hoc webhooks. Callers send notifications synchronously, or queue them through a dispatcher that retries with backoff and moves undeliverable messages to a dead-letter queue. For task recipes, see [how to send out-of-band notifications](../how-to/notifications.md).

## Service

The service manages providers, and the package provides two ways to obtain one.

| Function | Returns |
|---|---|
| `notification.NewService() Service` | Constructs a new service. |
| `notification.GetDefaultService() (Service, error)` | Returns the bootstrap-configured service. |

## Builder

Notifications are built with a fluent builder, which the package constructs from an explicit service or from the default one:

```go
func NewNotificationBuilder(service Service) (*NotificationBuilder, error)
func NewNotificationBuilderFromDefault() (*NotificationBuilder, error)
```

The builder provides the fluent methods `.Title(...)`, `.Message(...)`, `.Field(key, value)`, `.Fields(map)`, `.Image(url)`, `.Priority(...)`, `.Type(...)`, `.Source(...)`, `.Environment(...)`, `.Service(...)`, `.TraceID(...)`, `.Provider(name)`, `.ToProviders(names...)`, `.ProviderOption(key, value)`, `.ProviderOptions(map)` and `.Immediate()`, and the terminal method `.Do(ctx)`.

When the service has a dispatcher (the bootstrap-configured service always does), `.Do(ctx)` checks that every target provider is registered and then queues the notification. The dispatcher flushes its queue every second by default, retries failed providers with exponential backoff and moves notifications that exhaust their retries to the dead-letter queue. `.Do(ctx)` therefore returns once the notification is queued, not once it is delivered. Call `.Immediate()` to bypass the queue and get the provider's error back from `.Do(ctx)`. `SendToProviders` also queues when a dispatcher is set. `SendBulk` and `SendBulkWithProvider` always send straight away so providers can use their native batch APIs.

## Types

| Type | Purpose |
|---|---|
| `Service` | Manages providers. |
| `ProviderPort` | Interface that a provider implements. |
| `DispatcherPort` | Interface for asynchronous dispatchers. |
| `SendParams` | Struct that holds every parameter of a send. |
| `NotificationContent` | The core content, which is the title, body and attachments. |
| `NotificationContext` | Metadata such as priority, source, environment, service, trace ID and timestamp, set as `SendParams.Context`. |
| `ProviderCapabilities` | Declares feature support per provider. |
| `DispatcherConfig` | Backoff, concurrency and dead-letter queue settings. |
| `DispatcherStats` | Live dispatcher counters. |
| `RetryConfig` | Backoff parameters. |
| `DeadLetterEntry` | A message the dispatcher failed to deliver. |

## Constants

| Group | Values |
|---|---|
| Priority | `PriorityLow`, `PriorityNormal`, `PriorityHigh`, `PriorityCritical` |
| Type | `TypePlain`, `TypeRich`, `TypeTemplated` |
| Provider name | `ProviderSlack`, `ProviderDiscord`, `ProviderPagerDuty`, `ProviderTeams`, `ProviderGoogleChat`, `ProviderNtfy`, `ProviderWebhook`, `ProviderStdout` |

## Providers

The `wdk/notification` package exposes the service facade, the dispatcher, the builder and the `ProviderPort` interface. Piko does not export its built-in provider implementations, apart from the default stdout provider, so sending to Slack, PagerDuty or another destination needs an application implementation of `ProviderPort` that is registered with `WithNotificationProvider`.

Piko registers a built-in **stdout** provider as the default when no custom provider is configured. The `Provider*` constants are names only. They suit registering your own implementation under a conventional name, for example `WithNotificationProvider(notification.ProviderSlack, mySlack)`, and selecting a registered provider through the builder's `.Provider(name)` method or `WithDefaultNotificationProvider`.

## Bootstrap options

| Option | Purpose |
|---|---|
| `piko.WithNotificationProvider(name, provider)` | Registers a provider. |
| `piko.WithDefaultNotificationProvider(name)` | Marks the default provider. |

## See also

- [How to send out-of-band notifications](../how-to/notifications.md) for task recipes.
