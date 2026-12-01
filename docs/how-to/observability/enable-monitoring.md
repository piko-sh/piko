---
title: How to enable the monitoring endpoint for piko tui
description: Wire WithMonitoring with a gRPC transport, OTel SDK factories, optional TLS, and the profiling control service so piko tui and the watchdog can connect.
nav:
  sidebar:
    section: "how-to"
    subsection: "observability"
    order: 10
---

# How to enable the monitoring endpoint for piko tui

The monitoring endpoint is a gRPC server that the running Piko process exposes for `piko tui`, the watchdog, and the `piko get`, `piko watch`, `piko describe`, `piko profiling` and `piko watchdog` commands. This guide wires it up from a clean bootstrap.

## Wire the minimum monitoring transport

Pass a gRPC transport and the OpenTelemetry factories to `piko.WithMonitoring`:

```go
package main

import (
    "log"

    "piko.sh/piko"
    "piko.sh/piko/wdk/logger/logger_otel_sdk"
    monitoring_grpc "piko.sh/piko/wdk/monitoring/monitoring_transport_grpc"
)

func main() {
    server := piko.New(
        piko.WithMonitoring(
            piko.WithMonitoringTransport(monitoring_grpc.Transport()),
            piko.WithMonitoringOtelFactories(logger_otel_sdk.OtelServiceFactories()),
        ),
    )
    if err := server.Run(piko.RunModeProd); err != nil {
        log.Fatal(err)
    }
}
```

Without `WithMonitoringTransport` the service starts no listener, and without `WithMonitoringOtelFactories` the transport runs but the metrics, traces and span backlog views stay empty. The endpoint binds to `127.0.0.1:9091` by default.

## Verify with the CLI

With the server running, check the connection from another shell:

```bash
piko diagnostics
```

The command resolves the endpoint, opens a connection and reports health. If it succeeds, `piko tui`, `piko watch` and the watchdog commands can reach the same endpoint. A failure usually means that the application did not call `WithMonitoring`, that the transport factory was not passed, or that another process holds the port.

## Pick a non-default port

Set the listen address with `WithMonitoringAddress`:

```go
piko.WithMonitoring(
    piko.WithMonitoringTransport(monitoring_grpc.Transport()),
    piko.WithMonitoringAddress(":9192"),
)
```

Then point the CLI at the new endpoint with `--endpoint`:

```bash
piko diagnostics --endpoint 127.0.0.1:9192
piko tui --endpoint 127.0.0.1:9192
```

## Run multiple Piko processes on the same host

When a developer runs several Piko processes on one machine, they collide on the default port. Turn on auto-next-port so that each process moves on to the next free port and logs its choice:

```go
piko.WithMonitoring(
    piko.WithMonitoringTransport(monitoring_grpc.Transport()),
    piko.WithMonitoringAutoNextPort(true),
)
```

When the default port is taken, Piko logs `gRPC monitoring server using alternative port` with `port` and `address` fields. Copy that address into the CLI's `--endpoint` flag.

In production, leave auto-next-port off, because a port that moves without warning is usually a worse problem than a port that fails to bind.

## Expose the endpoint over the network with TLS

The endpoint binds to localhost by default. To reach it from a remote shell or another node, bind it to the network interface and turn on TLS:

```go
piko.WithMonitoring(
    piko.WithMonitoringTransport(monitoring_grpc.Transport()),
    piko.WithMonitoringBindAddress("0.0.0.0"),
    piko.WithMonitoringTLS(
        piko.WithMonitoringTLSCertFile("/etc/piko/tls/monitoring.pem"),
        piko.WithMonitoringTLSKeyFile("/etc/piko/tls/monitoring.key"),
        piko.WithMonitoringTLSMinVersion("1.3"),
        piko.WithMonitoringTLSHotReload(true),
    ),
)
```

Hot reload picks up a rotated certificate without a restart. For mutual TLS, add a client CA and a verification mode:

```go
piko.WithMonitoringTLS(
    piko.WithMonitoringTLSCertFile("/etc/piko/tls/monitoring.pem"),
    piko.WithMonitoringTLSKeyFile("/etc/piko/tls/monitoring.key"),
    piko.WithMonitoringTLSClientCA("/etc/piko/tls/ops-ca.pem"),
    piko.WithMonitoringTLSClientAuth("require_and_verify"),
    piko.WithMonitoringTLSMinVersion("1.3"),
)
```

When the endpoint stays on `127.0.0.1`, you do not need TLS. To reach the loopback address remotely, use an SSH tunnel or `kubectl port-forward`.

## Add the profiling control service

`WithMonitoringProfiling` builds the profiling controller behind every pprof capture, which covers the remote CLI commands *and* the watchdog's continuous, threshold-triggered, pre-death and contention captures. Without it the watchdog has no way to take a profile and drops every capture attempt, so add it alongside the transport:

```go
piko.WithMonitoring(
    piko.WithMonitoringTransport(monitoring_grpc.Transport()),
    piko.WithMonitoringProfiling(),
)
```

If you forget it, `piko profiling enable` returns an unimplemented error, and the watchdog's profile directory never holds more than `startup_history.json`, however many thresholds are breached. Piko also logs a warning at startup (`Watchdog has no profiling controller; ...`) when you enable the watchdog without it. The profiling service costs nothing while no profile is active.

## Compose with the watchdog

The watchdog plugs into the monitoring service through `WithMonitoringWatchdog`, and [how to configure the watchdog](configure-watchdog.md) covers its thresholds and notifier:

```go
piko.WithMonitoring(
    piko.WithMonitoringTransport(monitoring_grpc.Transport()),
    piko.WithMonitoringOtelFactories(logger_otel_sdk.OtelServiceFactories()),
    piko.WithMonitoringWatchdog(
        // thresholds, profile directory, continuous profiling, etc.
    ),
)
```

## See also

- [Monitoring API reference](../../reference/monitoring-api.md) for every option.
- [About monitoring](../../explanation/about-monitoring.md) for the reasoning behind the design.
- [How to configure the watchdog](configure-watchdog.md) for the supervisor that plugs into this transport.
- [How to inspect a running app with piko tui](inspect-with-tui.md) for the consumer side.
- [CLI reference](../../reference/cli.md) for `piko diagnostics`, `piko tui`, `piko get`, `piko watch` and the profiling subcommands.
