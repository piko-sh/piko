---
title: Analytics API
description: Collector interface, event types, and helper functions for backend analytics.
nav:
  sidebar:
    section: "reference"
    subsection: "runtime"
    order: 60
---

# Analytics API

Register collectors with [`WithBackendAnalytics`](bootstrap-options.md#analytics) to receive page views, action calls and custom events. Piko sends each event to every registered collector.

## Interface

Every backend analytics collector implements one interface, which Piko calls at each stage of the collector's life.

### `AnalyticsCollector`

The interface that every backend analytics collector implements. A collector receives every analytics event and forwards it to its destination, such as Google Analytics, Plausible, Mixpanel, stdout or a webhook.

Implementers must satisfy five methods:

| Method | Purpose |
|---|---|
| `Start(ctx)` | Launch any background goroutines (flush loops, batch workers). Called once at bootstrap. |
| `Collect(ctx, *AnalyticsEvent) error` | Receive a single event. Implementations may buffer for batching. |
| `Flush(ctx) error` | Send any buffered events to the destination. Called during graceful shutdown and optionally on a timer. |
| `Close(ctx) error` | Release resources. Called once after `Flush` during shutdown. |
| `Name() string` | Human-readable identifier for logging and metrics. |

Application code does not call these methods. It calls `piko.TrackAnalyticsEvent(ctx, event)` and the helpers below, and Piko passes each event to every registered collector through `Collect`.

## Types

Two types describe an event and its kind.

### `AnalyticsEvent`

The data for a single event, held in these fields:

- `Type` (`AnalyticsEventType`): the kind of event.
- `EventName` (`string`): the explicit name of a custom event, which is separate from `ActionName`, the field that identifies a server action.
- `ActionName` (`string`): the server action name, which Piko fills in automatically for `EventAction` events.
- `Timestamp` (`time.Time`): when the event occurred.
- `ClientIP`, `Locale`, `Hostname`, `UserID`, `MatchedPattern`, `URL`, `Path`, `Method`, `UserAgent`, `Referrer` (`string`): filled in automatically from the request context when one is available.
- `Duration` (`time.Duration`): the time spent handling the request.
- `StatusCode` (`int`): the HTTP response status code.
- `Properties` (`map[string]string`): custom key-value pairs, up to 64 of them.
- `Revenue` (`*maths.Money`): an optional monetary value.

### `AnalyticsEventType`

The kind of event, which takes one of these values:

| Constant | When fired |
|---|---|
| `EventPageView` | Automatic, once per page request. |
| `EventAction` | Automatic, once per action invocation. |
| `EventCustom` | Fired manually with `TrackAnalyticsEvent`, or by promoting the current page view with `SetAnalyticsEventName`. |

## Functions

These functions send custom events or add data to the automatic event for the current request.

### `TrackAnalyticsEvent(ctx, event)`

Sends a custom event to every registered collector. When a request context is available, Piko fills in the event's empty fields from it, such as the client IP, locale, matched route pattern and authenticated user ID. When the project registers no collectors, the call does nothing. Outside a request, Piko still sends the event, but it cannot fill in the request fields.

```go
event := &piko.AnalyticsEvent{
    Type:       piko.EventCustom,
    EventName:  "checkout.completed",
    Properties: map[string]string{"plan": "annual"},
}
piko.TrackAnalyticsEvent(ctx, event)
```

### `SetAnalyticsRevenue(ctx, revenue)`

Attaches revenue data to the current request's automatic event. Outside a request context, the call does nothing.

```go
piko.SetAnalyticsRevenue(ctx, maths.NewMoneyFromMinorInt(2999, "GBP"))
```

### `AddAnalyticsProperty(ctx, key, value)`

Attaches a custom property to the current request's automatic event. An event accepts up to 64 distinct keys. At the limit, Piko still updates existing keys but drops new keys and logs a warning. Outside a request context, the call does nothing.

### `SetAnalyticsEventName(ctx, name)`

Promotes the automatic page-view event to a named custom event. Outside a request context, the call does nothing.

```go
piko.SetAnalyticsEventName(ctx, "search.submitted")
```

### `SetAnalyticsActionName(ctx, name)`

Attributes the request's automatic event to a named action, which promotes it from a page view to an action event. Outside a request context, the call does nothing.

Both setters truncate names longer than 256 bytes at a UTF-8 boundary and log a warning.

## Enrichment

Every event sent through `TrackAnalyticsEvent` has its empty fields filled in from the request context:

| Field | Source |
|---|---|
| `ClientIP` | Resolved from the trusted-proxy chain. |
| `Locale` | Current request locale. |
| `Hostname` | Request host. |
| `MatchedPattern` | The matched route pattern (for example `/blog/{slug}`). |
| `UserID` | The authenticated user ID, if an auth guard has set one. |
| `ActionName` | The action name set for the current request. |

Piko preserves any field that the caller sets explicitly.

## Registration

Collectors register at bootstrap, as in this example:

```go
import (
    "log"

    "piko.sh/piko"
    "piko.sh/piko/wdk/analytics/analytics_collector_stdout"
    ga4 "piko.sh/piko/wdk/analytics/analytics_collector_ga4"
)

ga4Collector, err := ga4.NewCollector("G-MEASUREMENT", "api-secret", ga4.WithDebug(true))
if err != nil {
    log.Fatalf("ga4 collector: %v", err)
}

ssr := piko.New(
    piko.WithBackendAnalytics(
        analytics_collector_stdout.NewCollector(),
        ga4Collector,
    ),
)
```

Piko ships these collector packages:

| Package | Constructor | Use |
|---|---|---|
| `analytics_collector_stdout` | `NewCollector()` | Logs events to stdout, which is useful during development. |
| `analytics_collector_ga4` | `NewCollector(measurementID, apiSecret, opts...)` | Google Analytics 4. |
| `analytics_collector_plausible` | `NewCollector(domain, opts...)` | Plausible. |
| `analytics_collector_webhook` | `NewCollector(url, opts...)` | Sends batches of events to a webhook as a JSON `POST`. |
| `analytics_collector_grpcpwk` | `New(client, opts...)` | Streams events to a telemetry gRPC endpoint through a shared `telemetry_grpcpwk` client, hashing the client IP and user agent by default. |

The `telemetry_grpcpwk` client sends Periwinkle frames to `piko.telemetry.v2.Telemetry` with the gRPC subtype `x-piko-telemetry-pwk`, so the sink must serve that API. A sink that does not rejects the stream with `Unimplemented`, and the client counts the undelivered events as dropped.

## See also

- [How to wire backend analytics](../how-to/analytics.md) for collector implementation and custom-event patterns.
- [About analytics](../explanation/about-analytics.md) for why collectors use an interface and how the frontend and backend split the work.
- [Bootstrap options reference](bootstrap-options.md) for `WithBackendAnalytics`.
- Source: [`analytics.go`](https://github.com/piko-sh/piko/blob/master/analytics.go).
