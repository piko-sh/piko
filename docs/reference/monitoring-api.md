---
title: Monitoring API
description: WithMonitoring and the monitoring transport options, including TLS, OTel factories, profiling, and the diagnostic-directory and crash-output options that compose with monitoring.
nav:
  sidebar:
    section: "reference"
    subsection: "operations"
    order: 200
---

# Monitoring API

The monitoring API enables a gRPC transport on the running Piko process. The transport exposes telemetry, watchdog state, profiling control and inspector services to local consumers, mainly `piko tui` and the `piko get`, `piko watch`, `piko describe` and `piko watchdog` command families. For the design rationale, see [about monitoring](../explanation/about-monitoring.md), and for task recipes, see [how to enable the monitoring endpoint](../how-to/observability/enable-monitoring.md). The watchdog that plugs into this transport has its own [watchdog API reference](watchdog-api.md). The options on this page are defined in [`options.go`](https://github.com/piko-sh/piko/blob/master/options.go).

## Bootstrap entry point

One option turns monitoring on, and every other monitoring option is passed to it:

```go
func WithMonitoring(opts ...MonitoringOption) Option
```

`WithMonitoring` registers the monitoring service on the container. Without it, no gRPC transport runs, no inspector services are reachable and `piko tui` cannot connect.

> **Note:** `piko tui`, `piko get`, `piko watch` and `piko watchdog` all need this option. Without `WithMonitoring(...)` in the bootstrap, those commands report a service-not-registered error and the gRPC port stays silent.

| Function | Purpose |
|---|---|
| `WithMonitoring(opts...)` | Enables the monitoring service. |
| `WithMonitoringAddress(addr)` | Sets the listen port (default `":9091"`). |
| `WithMonitoringBindAddress(addr)` | Sets the bind interface (default `"127.0.0.1"`). |
| `WithMonitoringAutoNextPort(enabled)` | When the configured port is busy, tries up to 100 consecutive ports. |
| `WithMonitoringTransport(factory)` | Picks the transport implementation. Required. |
| `WithMonitoringOtelFactories(factories)` | Replaces the default no-op OTel factories with real SDK implementations. |
| `WithMonitoringProfiling()` | Registers the remote pprof control service. |
| `WithMonitoringWatchdog(opts...)` | Enables the runtime watchdog. See [watchdog API reference](watchdog-api.md). |
| `WithWatchdogNotifier(notifier)` | Injects a `WatchdogNotifier`. Returns a `MonitoringOption`. See [watchdog API reference](watchdog-api.md). |
| `WithWatchdogProfileUploader(uploader)` | Injects a `WatchdogProfileUploader`. Returns a `MonitoringOption`. See [watchdog API reference](watchdog-api.md). |

## Transport

The transport option decides how the monitoring service listens:

```go
func WithMonitoringTransport(factory monitoring_domain.TransportFactory) MonitoringOption
```

`WithMonitoringTransport` connects a transport implementation to the monitoring service, and the shipped factory is `monitoring_grpc.Transport()`. Without a transport, the service starts no listener and exposes no RPCs, so a typical bootstrap passes the gRPC transport as follows:

```go
import (
    "piko.sh/piko"
    monitoring_grpc "piko.sh/piko/wdk/monitoring/monitoring_transport_grpc"
)

piko.WithMonitoring(
    piko.WithMonitoringTransport(monitoring_grpc.Transport()),
)
```

## OpenTelemetry factories

The OpenTelemetry factories supply the data that the monitoring views show:

```go
func WithMonitoringOtelFactories(factories monitoring_domain.ServiceFactories) MonitoringOption
```

`WithMonitoringOtelFactories` replaces the default factories, which do nothing. Without real factories the gRPC transport starts, but the metrics, traces and span backlog views stay empty. The OpenTelemetry SDK module provides real factories:

```go
import (
    "piko.sh/piko"
    "piko.sh/piko/wdk/logger/logger_otel_sdk"
)

piko.WithMonitoring(
    piko.WithMonitoringOtelFactories(logger_otel_sdk.OtelServiceFactories()),
)
```

The same factories drive both the OTLP push pipeline and the gRPC transport's read views, so one configuration covers both.

## Address and port

| Function | Default | Purpose |
|---|---|---|
| `WithMonitoringAddress(addr)` | `":9091"` | The listen port, in a port-only form such as `":9092"` or a host and port form. |
| `WithMonitoringBindAddress(addr)` | `"127.0.0.1"` | The interface to bind, which is localhost by default. Setting `"0.0.0.0"` exposes the port on all interfaces. |
| `WithMonitoringAutoNextPort(enabled)` | `false` | When `true`, tries up to 100 further ports if the configured one is in use. The startup log records the port that was used. |

## TLS

`WithMonitoringTLS(opts...)` enables TLS, and the options in the following table configure it. Without TLS the transport runs in cleartext, so it should bind only to `127.0.0.1`.

| Function | Purpose |
|---|---|
| `WithMonitoringTLS(opts...)` | Toggles TLS on. |
| `WithMonitoringTLSCertFile(path)` | Sets the certificate file. |
| `WithMonitoringTLSKeyFile(path)` | Sets the private key file. |
| `WithMonitoringTLSClientCA(path)` | Sets the client CA file, which enables mutual TLS (mTLS). |
| `WithMonitoringTLSClientAuth(authType)` | Sets the client certificate verification mode, such as `"require_and_verify"` or `"request"`. |
| `WithMonitoringTLSMinVersion(version)` | Sets the minimum TLS version (`"1.2"` or `"1.3"`). |
| `WithMonitoringTLSHotReload(enabled)` | When `true`, the server re-reads cert and key files on change without a restart. |

## Profiling control

Remote profiling is a separate monitoring option:

```go
func WithMonitoringProfiling() MonitoringOption
```

`WithMonitoringProfiling` registers the gRPC profiling control service, which the following CLI commands use:

```bash
piko profiling enable 30m       # start pprof and block/mutex profiling for 30 minutes
piko profiling capture heap     # save a heap profile in the current directory (or --dir <dir>)
piko profiling capture cpu 30s  # CPU profile for a fixed duration
piko profiling status           # report whether profiling is active
piko profiling disable          # turn profiling off early
```

`piko profiling enable` also starts the pprof HTTP server on localhost, on port 6060 unless `--port` says otherwise, and stops it when the window ends. `piko profiling capture` streams the profile to the CLI and saves it locally, in the directory given by `--dir` (`-d`), which defaults to the current directory. Only watchdog captures appear in `piko watchdog list`.

## Diagnostic directory and crash capture

The following options are passed alongside `WithMonitoring` rather than inside it. They configure the files and directories that the monitoring tools, the watchdog and the Go runtime write to.

| Function | Purpose |
|---|---|
| `WithDiagnosticDirectory(directory)` | One root directory for all runtime diagnostic artefacts. The crash mirror writes to `<dir>/crash.log`, the watchdog writes profiles to `<dir>/profiles/`, and startup history lives under the same root. |
| `WithCrashOutput(path)` | Copies fatal-error output, such as panics, stack overflows, concurrent map writes and out-of-memory aborts, to the given file. The runtime appends to the file and keeps it open for the lifetime of the process. An empty path leaves the feature off. |
| `WithCrashTraceback(level)` | Sets `GOTRACEBACK` to one of `"none"`, `"single"` (the Go default), `"all"`, `"system"`, `"crash"` or `"wer"`. `"crash"` raises SIGABRT after the traceback, so the kernel or systemd-coredump can capture a core dump, and `"wer"` uses Windows Error Reporting. |
| `WithAutoMemoryLimit(provider)` | Sets `GOMEMLIMIT` from a cgroup-aware provider, such as `system_memlimit_automemlimit.Provider()` from `wdk/system/system_memlimit_automemlimit`, so the garbage collector works within the container's memory limit. |

## gRPC services exposed

When monitoring is on, the transport registers the following services on the listen port:

| Service | Used by |
|---|---|
| `HealthService` | `piko get health`, `piko diagnostics`. |
| `MetricsService` | `piko get metrics`, `piko get traces`, `piko info`. Driven by the OTel factories. |
| `WatchdogInspectorService` | `piko watchdog *`. Driven by the watchdog. |
| `ProfilingService` | `piko profiling *`. Registers only when the application calls `WithMonitoringProfiling()`. |
| `OrchestratorInspectorService` | `piko get tasks`, `piko get workflows`. Registers only when the application enables the orchestrator. |
| `RegistryInspectorService` | `piko get artefacts`, `piko get variants`. Registers only when the application enables the registry. |
| `DispatcherInspectorService` | Inspects the background dispatchers for email, notifications and analytics, when they are enabled. |
| `RateLimiterInspectorService` | Inspects rate-limiter state, when the application configures the rate limiter. |
| `ProviderInfoService` | Reports the configured provider implementations, such as email, captcha, storage and notification providers. |

Inspector services that depend on optional subsystems register only when the application configures those subsystems. Tool authors can read the service definitions in [`monitoring.proto`](https://github.com/piko-sh/piko/blob/master/internal/monitoring/monitoring_api/monitoring.proto).

## Default endpoint summary

| Aspect | Default |
|---|---|
| Listen port | `:9091` |
| Bind address | `127.0.0.1` |
| TLS | off |
| Auto-next-port | off |
| Watchdog profile directory, when the watchdog is on and `WithDiagnosticDirectory` is not set | `os.TempDir()/piko-watchdog` |

## See also

- [About monitoring](../explanation/about-monitoring.md) for the design rationale.
- [About the watchdog](../explanation/about-the-watchdog.md) for the supervisor that plugs into this transport.
- [Watchdog API reference](watchdog-api.md) for thresholds, capture types and the `piko watchdog` CLI.
- [How to enable the monitoring endpoint for piko tui](../how-to/observability/enable-monitoring.md) for the wiring recipe.
- [How to inspect a running app with piko tui](../how-to/observability/inspect-with-tui.md) for the consumer side.
- [Bootstrap options reference](bootstrap-options.md) for the broader option surface.
- [CLI reference](cli.md) for `piko get`, `piko watch`, `piko describe`, `piko tui` and the profiling subcommands.
