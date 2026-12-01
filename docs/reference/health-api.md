---
title: Health API
description: Interfaces, types, and endpoints for liveness and readiness probes.
nav:
  sidebar:
    section: "reference"
    subsection: "bootstrap"
    order: 50
---

# Health API

Piko exposes `/live` and `/ready` endpoints on a separate port, which defaults to 9090 on localhost. Each endpoint combines the results of every registered health probe into an overall state.

## Endpoints

The health server answers on two paths:

| Endpoint | Purpose | Failure consequence |
|---|---|---|
| `/live` | Is the application running, and not deadlocked? | The orchestrator typically restarts the container. |
| `/ready` | Is the application ready to serve traffic? | The orchestrator typically holds back traffic until the application is ready. |

Both run on a separate health HTTP server, which binds to `127.0.0.1:9090` by default. Binding it to `0.0.0.0` for a container orchestrator is worth doing only when necessary, because the health endpoint reveals internal service state.

## Interface

Every health probe implements one interface.

### `HealthProbe`

The interface has two methods:

```go
type HealthProbe interface {
    Name() string
    Check(ctx context.Context, checkType HealthCheckType) HealthStatus
}
```

- `Name()` returns the probe's display name, which appears in the combined output.
- `Check(ctx, checkType)` runs the probe. A liveness check should return quickly, but a readiness check may test connections thoroughly.

## Types

### `HealthCheckType`

The check type takes one of these values:

| Constant | Meaning |
|---|---|
| `HealthCheckLiveness` | Is the service alive? |
| `HealthCheckReadiness` | Is the service ready to accept traffic? |

### `HealthState`

The state takes one of these values:

| Constant | Meaning |
|---|---|
| `HealthStateHealthy` | Component is working normally. |
| `HealthStateDegraded` | Component is working but with reduced performance or limited features. |
| `HealthStateUnhealthy` | Component is not working. |

### `HealthStatus`

A probe returns its result in this struct:

```go
type HealthStatus struct {
    Name         string
    State        HealthState
    Message      string
    Timestamp    time.Time
    Duration     string
    Dependencies []*HealthStatus
}
```

`Dependencies` lets a probe report the health of nested sub-components, for example a database probe that wraps separate replica probes.

## Registration

`WithCustomHealthProbe` registers a probe when the server starts:

```go
ssr := piko.New(
    piko.WithCustomHealthProbe(&RedisProbe{client: redisClient}),
)
```

See the [bootstrap options reference](bootstrap-options.md#health) for TLS options on the health endpoint, set with `WithHealthTLS`.

## Built-in probes

Piko registers probes for its own services automatically:

- `RegistryService`, for artefact storage and metadata
- `OrchestratorService`, for the task queue and workers
- `CollectionService`, for content providers
- `RenderService`, for the template rendering pipeline
- `StorageService`, for file and blob storage
- `EmailService`, for email delivery
- `CryptoService`, for encryption operations
- `CacheService`, for cache backends

Piko also registers any component that implements [`LifecycleComponent`](lifecycle-api.md) as a health probe. Its default probe reports the component as healthy for liveness and degraded for readiness, because it did not supply a readiness check. A component that implements [`LifecycleHealthProbe`](lifecycle-api.md) reports its own readiness instead.

## Response format

Each endpoint returns the combined result as a `HealthStatus` in JSON, with one entry in `dependencies` for each probe, sorted by name. A healthy readiness response looks like this:

```json
{
  "name": "my-app",
  "state": "healthy",
  "message": "Readiness check completed",
  "timestamp": "2026-01-01T00:00:00Z",
  "duration": "3ms",
  "dependencies": [
    { "name": "ApplicationRedisCache", "state": "healthy", "timestamp": "2026-01-01T00:00:00Z", "duration": "1ms" },
    { "name": "RegistryService", "state": "healthy", "timestamp": "2026-01-01T00:00:00Z", "duration": "2ms" }
  ]
}
```

Any probe in the `unhealthy` state makes the overall state `unhealthy`, and the endpoint returns HTTP 503. A `degraded` or `healthy` result returns HTTP 200. While the server drains connections during shutdown, `/ready` returns `unhealthy` straight away without running the probes.

## Configuration

The health server is configured with `With*` options, as in this example:

```go
ssr := piko.New(
    piko.WithHealthEnabled(true),
    piko.WithHealthProbePort(9090),
    piko.WithHealthBindAddress("127.0.0.1"),
    piko.WithHealthLivePath("/live"),
    piko.WithHealthReadyPath("/ready"),
    piko.WithHealthCheckTimeout(5*time.Second),
)
```

An external binding, which is worth using only when the orchestrator needs it, looks like this:

```go
piko.WithHealthBindAddress("0.0.0.0")
```

See [bootstrap options](bootstrap-options.md#health) for every health option.

## See also

- [How to add a custom health probe](../how-to/health-checks.md) for implementing probes.
- [Lifecycle API reference](lifecycle-api.md) for `LifecycleWithHealth`.
- [Bootstrap options reference](bootstrap-options.md) for `WithCustomHealthProbe` and `WithHealthTLS`.
- The source is [`health.go`](https://github.com/piko-sh/piko/blob/master/health.go).
