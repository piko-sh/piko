---
title: How to wire backend analytics
description: Register a collector, emit custom events, attach revenue and properties to automatic events.
nav:
  sidebar:
    section: "how-to"
    subsection: "services"
    order: 120
---

# How to wire backend analytics

Piko emits backend analytics events automatically. Each page load produces one `EventPageView`, and each action invocation produces one `EventAction`. A project registers one or more collectors to forward those events to a destination. Piko ships collectors for Google Analytics 4, Plausible, stdout and a generic webhook, and you can write your own for any other service, such as Mixpanel.

## Register a collector at bootstrap

To start sending events, build each collector and pass it to [`WithBackendAnalytics`](../reference/bootstrap-options.md#analytics) when you create the server:

```go
import (
    "log"
    "os"

    "piko.sh/piko"
    "piko.sh/piko/wdk/analytics/analytics_collector_stdout"
    ga4 "piko.sh/piko/wdk/analytics/analytics_collector_ga4"
)

ga4Collector, err := ga4.NewCollector(
    os.Getenv("GA4_MEASUREMENT_ID"),
    os.Getenv("GA4_API_SECRET"),
)
if err != nil {
    log.Fatal(err)
}

ssr := piko.New(
    piko.WithBackendAnalytics(
        analytics_collector_stdout.NewCollector(),
        ga4Collector,
    ),
)
```

`ga4.NewCollector` returns an error if the measurement ID or API secret is empty. The GA4, Plausible and webhook collectors also require a positive batch size, flush interval and timeout, so when one of their constructors fails you can use `errors.Is` with `analytics.ErrNonPositiveBatchSize`, `analytics.ErrNonPositiveFlushInterval` or `analytics.ErrNonPositiveTimeout` to find the invalid option. The stdout constructor cannot fail, so it returns only the collector.

Every collector receives every event through its `Collect` method. Piko does not retry when a collector fails, so a collector that needs retries must implement them itself, as the GA4 collector does.

## Implement a collector

To send events somewhere Piko has no collector for, write a type that satisfies the `piko.AnalyticsCollector` interface by implementing all five of its methods. The simplest collector treats most of them as no-ops:

```go
package stdout

import (
    "context"
    "encoding/json"
    "fmt"
    "os"

    "piko.sh/piko"
)

type Collector struct{}

func NewCollector() *Collector { return &Collector{} }

func (c *Collector) Start(ctx context.Context) {}

func (c *Collector) Collect(ctx context.Context, event *piko.AnalyticsEvent) error {
    raw, err := json.Marshal(event)
    if err != nil {
        return err
    }
    fmt.Fprintln(os.Stdout, string(raw))
    return nil
}

func (c *Collector) Flush(ctx context.Context) error { return nil }

func (c *Collector) Close(ctx context.Context) error { return nil }

func (c *Collector) Name() string { return "stdout" }
```

Piko delivers events to each collector through its own buffered queue, so a slow collector never blocks the request. When that queue is full, Piko drops the event and increments a drop counter, which is why `Collect` should return quickly. A collector that batches should gather events in `Collect` and send them in `Flush`. Piko calls `Start` once at bootstrap, where you can launch your own periodic flush loop, then calls `Flush` once during graceful shutdown and `Close` once after that final flush.

## Emit a custom event

To record something that has no automatic event, call `piko.TrackAnalyticsEvent` from any action or render function:

```go
func (a CheckoutCompleteAction) Call(orderID int64) (Response, error) {
    order, err := orders.Get(a.Ctx(), orderID)
    if err != nil {
        return Response{}, err
    }

    piko.TrackAnalyticsEvent(a.Ctx(), &piko.AnalyticsEvent{
        Type:      piko.EventCustom,
        EventName: "checkout.completed",
        Properties: map[string]string{
            "order_id": fmt.Sprint(order.ID),
            "plan":     order.Plan,
        },
    })

    return Response{OK: true}, nil
}
```

Piko enriches the event from the request context, so it fills in `ClientIP`, `Locale`, `Hostname`, the matched route pattern and, when the user is authenticated, `UserID`.

## Promote the automatic event to a custom one

When a request already produces an automatic event, you can rename that event for the current request instead of emitting a second one:

```go
func (a SearchAction) Call(query string) (Response, error) {
    piko.SetAnalyticsEventName(a.Ctx(), "search.submitted")
    piko.AddAnalyticsProperty(a.Ctx(), "query_length", fmt.Sprint(len(query)))

    results, err := search.Query(a.Ctx(), query)
    if err != nil {
        return Response{}, err
    }

    return Response{Results: results}, nil
}
```

The analytics middleware promotes the automatic pageview event to a custom event with the given name once the handler returns.

## Attach revenue

To record the value of a purchase, call `piko.SetAnalyticsRevenue` from the action that completes it, passing a `maths.Money` value from `piko.sh/piko/wdk/maths`:

```go
piko.SetAnalyticsRevenue(a.Ctx(), maths.NewMoneyFromString("29.99", "GBP"))
```

Piko attaches the value to the automatic event for the current request.

## Keep event properties within the limit

`AddAnalyticsProperty` accepts up to 64 properties per event. It drops any property past that limit and logs a warning that names it, so keep property sets small, because every collector pays for each property on every event.

## Fill in context for background events

Piko enriches custom events emitted from actions with data from the current request. Events emitted from background goroutines have no request context, so they ship without enrichment, and you need to set `ClientIP`, `UserID` and any other fields yourself when the destination needs them.

## Batch events in a high-volume collector

A collector that posts every event synchronously becomes a bottleneck when traffic is high. A production collector therefore batches events and flushes them periodically. The GA4 collector in `wdk/analytics/analytics_collector_ga4` is the reference pattern, and the following sketch shows its main parts:

```go
package custom

import (
    "context"
    "sync"
    "time"

    "piko.sh/piko"
)

type Collector struct {
    endpoint string
    client   httpClient
    buf      []*piko.AnalyticsEvent
    mu       sync.Mutex
    flush    chan struct{}
    done     chan struct{}
}

func NewCollector(endpoint string) *Collector {
    c := &Collector{
        endpoint: endpoint,
        client:   defaultClient,
        buf:      make([]*piko.AnalyticsEvent, 0, 128),
        flush:    make(chan struct{}, 1),
        done:     make(chan struct{}),
    }
    return c
}

func (c *Collector) Start(ctx context.Context) {
    go c.loop()
}

func (c *Collector) Collect(ctx context.Context, event *piko.AnalyticsEvent) error {
    c.mu.Lock()
    c.buf = append(c.buf, event)
    full := len(c.buf) >= 128
    c.mu.Unlock()

    if full {
        select {
        case c.flush <- struct{}{}:
        default:
        }
    }
    return nil
}

func (c *Collector) Flush(ctx context.Context) error {
    c.flushNow()
    return nil
}

func (c *Collector) Close(ctx context.Context) error {
    close(c.done)
    return nil
}

func (c *Collector) Name() string { return "custom-batch" }

func (c *Collector) loop() {
    ticker := time.NewTicker(5 * time.Second)
    defer ticker.Stop()

    for {
        select {
        case <-c.done:
            c.flushNow()
            return
        case <-c.flush:
            c.flushNow()
        case <-ticker.C:
            c.flushNow()
        }
    }
}
```

`Start` launches the flush loop, so the loop runs once and begins when Piko starts the collector. `flushNow` takes the buffered events, posts them in one request, and handles retry or circuit-breaker logic. The details depend on the target, but a typical collector follows these rules:

- Retry 5xx responses with exponential backoff, and cap the number of attempts.
- Open a circuit breaker after N consecutive failures so the collector stops attempting for a cooldown window.
- Drop the oldest events when the buffer grows past a hard limit, because analytics data is not business-critical.
- Piko calls `Flush` during graceful shutdown, so any buffered events ship before `Close` releases resources.

See [`wdk/analytics/analytics_collector_ga4`](https://github.com/piko-sh/piko/tree/master/wdk/analytics/analytics_collector_ga4) for the full batching, retry, and circuit-breaker implementation.

## See also

The following pages cover analytics in more depth:

- [Analytics API reference](../reference/analytics-api.md) for the full surface.
- [About analytics](../explanation/about-analytics.md) for the collector-interface rationale, the frontend-vs-backend split, and privacy trade-offs.
- [Bootstrap options reference](../reference/bootstrap-options.md) for `WithBackendAnalytics`.
- [Scenario 028: analytics ecommerce](../../examples/scenarios/028_analytics_ecommerce/) for a full walkthrough.
