---
title: How to add a custom health probe
description: Implement HealthProbe for an application-specific check and register it with Piko.
nav:
  sidebar:
    section: "how-to"
    subsection: "lifecycle"
    order: 30
---

# How to add a custom health probe

A custom health probe monitors a dependency that belongs to your application, such as a Redis cache, an external API or a feature flag service, and adds its state to Piko's `/live` and `/ready` endpoints. This guide shows how to write and register one, and the [health API reference](../reference/health-api.md) lists every type it uses.

## Implement the interface

A probe is any type that implements `piko.HealthProbe`, which needs a `Name` method and a `Check` method. This example pings a Redis client:

```go
package probes

import (
    "context"
    "fmt"
    "time"

    "github.com/redis/go-redis/v9"
    "piko.sh/piko"
)

type RedisProbe struct {
    client *redis.Client
}

func NewRedisProbe(client *redis.Client) *RedisProbe {
    return &RedisProbe{client: client}
}

func (p *RedisProbe) Name() string {
    return "ApplicationRedis"
}

func (p *RedisProbe) Check(ctx context.Context, checkType piko.HealthCheckType) piko.HealthStatus {
    start := time.Now()

    err := p.client.Ping(ctx).Err()
    state := piko.HealthStateHealthy
    message := "redis reachable"
    if err != nil {
        state = piko.HealthStateUnhealthy
        message = fmt.Sprintf("redis ping failed: %v", err)
    }

    return piko.HealthStatus{
        Name:      p.Name(),
        State:     state,
        Message:   message,
        Timestamp: time.Now(),
        Duration:  time.Since(start).String(),
    }
}
```

## Distinguish liveness from readiness

The `checkType` argument tells you whether Piko is asking for a liveness or a readiness check. A liveness check asks whether the process is alive, while a readiness check asks whether the component can serve traffic right now. Keep the liveness check fast, such as a ping, and use a fuller operation for readiness, such as a write followed by a read:

```go
func (p *RedisProbe) Check(ctx context.Context, checkType piko.HealthCheckType) piko.HealthStatus {
    if checkType == piko.HealthCheckLiveness {
        return liveness(ctx, p)
    }
    return readiness(ctx, p)
}
```

Liveness should never fail because of a short-lived problem, because an `Unhealthy` liveness result makes the orchestrator restart the process. Readiness can fail more readily, because an `Unhealthy` result makes the endpoint return 503, which tells the orchestrator to stop routing traffic until the probe recovers. A `Degraded` result still returns 200, so use it for problems that should not take the instance out of rotation.

## Register the probe

Pass the probe to `piko.WithCustomHealthProbe` when you create the server:

```go
redisClient := redis.NewClient(&redis.Options{Addr: os.Getenv("REDIS_ADDR")})

ssr := piko.New(
    piko.WithCustomHealthProbe(probes.NewRedisProbe(redisClient)),
)
```

Piko then includes the probe in both `/live` and `/ready` without any further set-up.

## Combine a probe with a lifecycle component

A component that needs managed start-up and shutdown as well as health probing can implement both interfaces, and the [lifecycle how-to](lifecycle.md) shows the combined pattern.

## Choose a state value

The state you return decides the HTTP status code of the endpoint, as the following table shows:

| State | Meaning | Behaviour |
|---|---|---|
| `HealthStateHealthy` | Component is working normally. | Endpoint returns 200. |
| `HealthStateDegraded` | Component is working with reduced performance or limited features. | Endpoint returns 200 but surfaces the state in the response body. |
| `HealthStateUnhealthy` | Component is not working. | Endpoint returns 503. |

A single `Unhealthy` probe makes the whole endpoint unhealthy, but `Degraded` probes do not, so the endpoint still returns 200.

## Respect the check deadline

The `ctx` argument carries a deadline, which defaults to 5 seconds and which you can change with `piko.WithHealthCheckTimeout(...)`. Pass `ctx` on to every call your probe makes so that it honours the deadline, because Piko cancels any probe that runs past it and reports that probe as unhealthy with a timeout message.

## Expose the endpoint

The health server listens on `127.0.0.1:9090` by default, so only the same machine can reach it. To expose it to an orchestrator, set the bind address where you create the server:

```go
ssr := piko.New(
    piko.WithHealthEnabled(true),
    piko.WithHealthBindAddress("0.0.0.0"),
)
```

The endpoint reveals internal service state, so do not expose it on a public network without the reverse-proxy controls your environment needs.

## See also

- [Health API reference](../reference/health-api.md).
- [How to register a lifecycle component](lifecycle.md) for `LifecycleHealthProbe`.
- [Bootstrap options reference](../reference/bootstrap-options.md) for `WithHealthTLS`.
