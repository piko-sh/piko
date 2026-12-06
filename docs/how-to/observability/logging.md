---
title: How to log from actions and pages
description: Get a named logger, log with the request context, attach attributes and log inside a tracing span.
nav:
  sidebar:
    section: "how-to"
    subsection: "observability"
    order: 5
---

# How to log from actions and pages

Include named fields in log entries so you can filter by values such as customer ID or order number.

## Get a logger for your package

Create one named logger per package at package level, because the name groups its entries and lets you filter them later:

```go
import "piko.sh/piko/wdk/logger"

var log = logger.GetLogger("myapp.actions.orders")
```

By convention the name is a dotted path that matches where the code lives.

## Log with the request context

Every logging method takes a `context.Context` as its first argument, so pass the context of the current request. When tracing is on, the logger reads the trace and span IDs from that context and adds them to the entry, which lets you jump from a log line to its trace. In an action, the context comes from `a.Ctx()`:

```go
type PlaceOrderAction struct {
    piko.ActionMetadata
}

func (a PlaceOrderAction) Call(input PlaceOrderInput) (PlaceOrderResponse, error) {
    ctx := a.Ctx()

    log.Info(ctx, "Placing order",
        logger.String("product_id", input.ProductID),
        logger.Int("quantity", input.Quantity),
    )

    orderID, err := saveOrder(ctx, input)
    if err != nil {
        log.Error(ctx, "Order failed", logger.Error(err))
        return PlaceOrderResponse{}, fmt.Errorf("placing order: %w", err)
    }

    return PlaceOrderResponse{OrderID: orderID}, nil
}
```

In a page's `Render` function, the same context comes from `r.Context()`:

```go
log.Info(r.Context(), "Rendering product page", logger.String("path", r.URL().Path))
```

## Attach attributes to every entry

Use `With` to attach shared fields to every entry written through the returned logger.

```go
orderLog := log.With(logger.String("customer_id", customerID))
orderLog.Info(ctx, "Basket loaded")
orderLog.Info(ctx, "Payment authorised")
```

Both entries carry `customer_id`. The attribute constructors cover the common types, such as `logger.String`, `logger.Int`, `logger.Bool`, `logger.Duration` and `logger.Error`, and the [attribute constructors](../../reference/logger-api.md#attribute-constructors) section of the reference lists the rest.

## Log inside a tracing span

A span is one timed step of a trace, and `RunInSpan` opens one, runs your function inside it and ends it when the function returns. The callback receives only the span's context, so retrieve a logger bound to that context with `logger.From`:

```go
err := log.RunInSpan(ctx, "SaveOrder", func(ctx context.Context) error {
    ctx, spanLog := logger.From(ctx, log)
    spanLog.Debug(ctx, "Writing order row")
    _, err := saveOrder(ctx, input)
    return err
}, logger.String("product_id", input.ProductID))
```

`RunInSpan` records any error the callback returns on the span, so you do not need to log it a second time inside the callback.

## Choose the output and level

During development, Piko prints entries in a readable console format. In production you usually want JSON instead, and [How to set up production logging, metrics and alerts](../deployment/monitoring.md#switch-logging-to-json-in-production) shows how to switch the output by run mode and how `PIKO_LOG_LEVEL` and `LOG_LEVEL` set the level without a rebuild.

## See also

- [Logger API reference](../../reference/logger-api.md) for every logger method, level and attribute constructor.
- [How to set up production logging, metrics and alerts](../deployment/monitoring.md) for JSON output, OpenTelemetry export and Sentry.
- [About monitoring](../../explanation/about-monitoring.md) for how logs, traces and metrics fit together.
