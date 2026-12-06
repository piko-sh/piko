---
title: How to set up production logging, metrics and alerts
description: Configure structured logging, OpenTelemetry export, health probes, Sentry, and notification alerts.
nav:
  sidebar:
    section: "how-to"
    subsection: "deployment"
    order: 40
---

# How to set up production logging, metrics and alerts

Piko ships structured logging, OpenTelemetry hooks, health probes, Prometheus metrics, Sentry integration and a notification service out of the box. This guide wires them into a typical production setup, and the [logger reference](../../reference/logger-api.md), [health API reference](../../reference/health-api.md) and [notification reference](../../reference/notification-api.md) describe each API in full.

## Switch logging to JSON in production

The development default is a human-readable console logger. In production you want structured JSON instead, so that log aggregators such as Datadog, Splunk or Grafana Loki can index the fields. Choose the output from the run mode in `func main`:

```go
package main

import (
    "context"
    "os"

    "piko.sh/piko"
    "piko.sh/piko/wdk/logger"
)

func main() {
    mode := piko.RunModeDev
    if len(os.Args) > 1 {
        mode = os.Args[1]
    }

    if mode == piko.RunModeProd {
        logger.AddJSONOutput()
    } else {
        logger.AddPrettyOutput()
    }

    log := logger.GetLogger("myapp")
    log.Info(context.Background(), "Server started", logger.String("mode", mode))
    // ...
}
```

Set the level explicitly with `piko.WithLogLevel("info")`, passing any level name (`trace`, `internal`, `debug`, `info`, `notice`, `warn`, `error`) or its numeric value. The [logger reference](../../reference/logger-api.md#log-levels) describes what each level is for. You can also change the level at startup without rebuilding, because two environment variables control it:

- `PIKO_LOG_LEVEL` sets the framework's level. Piko reads it once before any options apply, so an explicit `WithLogLevel` always wins.
- `LOG_LEVEL` sets the level of the outputs that `logger.AddPrettyOutput()` and `logger.AddJSONOutput()` add, which is the logger you call in your own code.

```bash
PIKO_LOG_LEVEL=debug LOG_LEVEL=debug ./my-app prod
```

## Add contextual attributes

Attach attributes that belong to the whole request with `With(...)`, so you do not repeat them on every call:

```go
ctx := r.Context()
log := logger.GetLogger("myapp/handlers").With(
    logger.String("request_id", getRequestID(r)),
    logger.String("method", r.Method),
    logger.String("path", r.URL.Path),
)

log.Info(ctx, "Request received")
// ... process ...
log.Info(ctx, "Request completed",
    logger.Int("status_code", 200),
    logger.Duration("duration", time.Since(start)),
)
```

Each log entry from this logger carries `request_id`, `method` and `path`. Pass
the request or span context as well, so that each entry also includes its trace and span IDs.

## Export traces and metrics with OpenTelemetry

Configure OTLP with the per-field options such as `piko.WithOTLPEnabled` and `piko.WithOTLPEndpoint`, which save you from building the `OtlpConfig` struct and its pointer fields yourself:

```go
piko.New(
    piko.WithOTLPEnabled(true),
    piko.WithOTLPEndpoint("otel-collector:4317"),
    piko.WithOTLPProtocol("grpc"),
    piko.WithOTLPHeaders(map[string]string{
        "Authorization": "Bearer " + os.Getenv("OTLP_TOKEN"),
    }),
    piko.WithOTLPInsecureTLS(false),
)
```

The endpoint scheme decides transport security. An `http://` endpoint sends plaintext (suitable for a collector on the same host or pod), and an `https://` endpoint uses TLS with certificate verification. A bare `host:port` uses TLS with the `grpc` and `https` protocols and plaintext with the `http` protocol. `piko.WithOTLPInsecureTLS(true)` keeps TLS but skips certificate verification, for collectors with self-signed certificates in test environments. It defaults to `false`.

If you prefer to build the struct yourself, pass `piko.WithOTLP(piko.OtlpConfig{...})` instead. Every settable field on `OtlpConfig` is a pointer (`*bool`, `*string`, `*float64`), so set each one with `new(true)` or `new("...")`, and note that the insecure-TLS flag lives under `OtlpConfig.TLS.Insecure` rather than on the top-level struct.

Wrap units of work in spans so traces correlate with log lines:

```go
func (s *OrderService) ProcessOrder(ctx context.Context, orderID string) error {
    log := logger.GetLogger("myapp/orders")

    return log.RunInSpan(ctx, "ProcessOrder", func(spanCtx context.Context) error {
        spanCtx, spanLog := logger.From(spanCtx, log)
        spanLog.Info(spanCtx, "Processing order")

        if err := s.validateOrder(spanCtx, orderID); err != nil {
            return fmt.Errorf("validation failed: %w", err)
        }
        if err := s.chargePayment(spanCtx, orderID); err != nil {
            return fmt.Errorf("payment failed: %w", err)
        }
        spanLog.Info(spanCtx, "Order completed")
        return nil
    }, logger.String("order_id", orderID))
}
```

`RunInSpan` passes the span context to the callback, records any error the callback returns and ends the span when the callback returns. The callback receives no logger, so use `logger.From` to retrieve one bound to the span.

## Wire health probes to Kubernetes

Enable the health probe server and bind it to all interfaces so that the kubelet can reach it:

```go
ssr := piko.New(
    piko.WithHealthEnabled(true),
    piko.WithHealthProbePort(9090),
    piko.WithHealthBindAddress("0.0.0.0"),
    piko.WithHealthLivePath("/live"),
    piko.WithHealthReadyPath("/ready"),
    piko.WithHealthMetricsPath("/metrics"),
    piko.WithHealthMetricsEnabled(true),
    piko.WithHealthCheckTimeout(5*time.Second),
)
```

The probe server runs on its own port, so problems in the application server do not stop it from answering. Point the Deployment's liveness and readiness probes at that port:

```yaml
apiVersion: apps/v1
kind: Deployment
spec:
  template:
    spec:
      containers:
        - name: myapp
          ports:
            - containerPort: 8080
              name: http
            - containerPort: 9090
              name: health
          livenessProbe:
            httpGet:
              path: /live
              port: health
            initialDelaySeconds: 5
            periodSeconds: 10
          readinessProbe:
            httpGet:
              path: /ready
              port: health
            initialDelaySeconds: 5
            periodSeconds: 5
```

Both endpoints return a JSON body that lists the state of the application and each of its dependencies:

```json
{
  "name": "application",
  "state": "HEALTHY",
  "timestamp": "2026-04-21T10:00:00Z",
  "duration": "1.234ms",
  "dependencies": [
    {"name": "database", "state": "HEALTHY", "duration": "0.5ms"}
  ]
}
```

Each probe reports one of three states, `HEALTHY`, `DEGRADED` or `UNHEALTHY`. Liveness returns 200 when healthy and 503 when unhealthy, while readiness returns 200 for healthy or degraded and 503 for unhealthy.

## Register a custom health probe

Each external dependency, such as a database or a cache, needs its own probe so that the readiness endpoint reflects its state. [How to add a custom health probe](../health-checks.md) shows how to write one and register it with `piko.WithCustomHealthProbe`.

## Scrape Prometheus metrics

`piko.WithHealthMetricsEnabled(true)` serves OpenTelemetry metrics at `http://<host>:9090/metrics` in Prometheus exposition format. Point your scraper at that endpoint:

```yaml
scrape_configs:
  - job_name: myapp
    static_configs:
      - targets: ["myapp.default.svc.cluster.local:9090"]
```

Piko emits HTTP request counters, latencies, process statistics and any custom metrics registered through the metrics exporter.

## Enable Sentry error reporting

Import the Sentry integration and enable it at startup, before you add the log outputs:

```go
import (
    "piko.sh/piko/wdk/logger"
    sentry "piko.sh/piko/wdk/logger/logger_integration_sentry"
)

func main() {
    sentry.Enable(sentry.Config{
        DSN:              os.Getenv("SENTRY_DSN"),
        Environment:      os.Getenv("APP_ENV"),
        Release:          buildVersion,
        TracesSampleRate: 0.1,
        SampleRate:       1.0,
    })
    logger.AddJSONOutput()
    // ...
}
```

`log.Error(...)` calls automatically become Sentry events once `sentry.Enable(...)` has run. Call `sentry.Enable` before `piko.New` so that Piko's OpenTelemetry setup also installs the Sentry span processor and propagator, which send traces to Sentry.

To configure Sentry declaratively instead (for example to set event and breadcrumb levels), list it in the logger config:

```go
import (
    "piko.sh/piko"
    _ "piko.sh/piko/wdk/logger/logger_integration_sentry"
)

ssr := piko.New(
    piko.WithLogger(piko.LoggerConfig{
        Integrations: []piko.LoggerIntegrationConfig{{
            Type:    "sentry",
            Enabled: true,
            Sentry: &piko.LoggerSentryConfig{
                DSN:              os.Getenv("SENTRY_DSN"),
                Environment:      os.Getenv("APP_ENV"),
                EventLevel:       "error",
                BreadcrumbLevel:  "info",
                TracesSampleRate: 0.1,
                SampleRate:       1.0,
                EnableTracing:    true,
            },
        }},
    }),
)
```

## Send alerts to a chat channel

Use the notification service for high-priority incidents. Piko's `wdk/notification` package gives you the notification service, a fluent builder and the provider-name constants (Slack, Discord, PagerDuty, Teams, Google Chat, ntfy.sh, Webhook, Stdout), but you supply the provider itself. Implement `notification.ProviderPort` (a webhook sender is the smallest useful one) and register it at bootstrap:

```go
piko.New(
    piko.WithNotificationProvider("ops-webhook", myWebhookProvider),
    piko.WithDefaultNotificationProvider("ops-webhook"),
)
```

The [notification API reference](../../reference/notification-api.md) describes the full `ProviderPort` contract. Once the provider is registered, send notifications from your code with the builder:

```go
builder, err := notification.NewNotificationBuilderFromDefault()
if err != nil {
    return err
}
return builder.
    Title("Payment provider down").
    Message("Stripe returned 503 for the last 10 minutes.").
    Priority(notification.PriorityHigh).
    Do(ctx)
```

To alert on log errors, call the notification builder from your own error-handling path. The [notification reference](../../reference/notification-api.md) lists every builder method.

## Uptime monitoring

An external uptime service catches failures that the process cannot report itself, so point one at either or both of these URLs:

- `https://<public-domain>/`, which follows the full path through the application.
- `http://<host>:9090/ready`, the readiness probe, which is cheaper because it does not render a page.

Typical alert conditions are a response time above 5 seconds, a status other than 200, or downtime longer than one minute.

## See also

- [How to add a custom health probe](../health-checks.md) for writing and registering probes.
- [How to log from actions and pages](../observability/logging.md) for logging from your own code.
- [Logger API reference](../../reference/logger-api.md).
- [Health API reference](../../reference/health-api.md).
- [Notification API reference](../../reference/notification-api.md).
- [How to profile a Piko application](../profiling.md) for CPU and allocation analysis.
- [How to troubleshoot a deployment](troubleshooting.md).
