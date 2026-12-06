---
title: How to inspect a running app with piko tui
description: Connect piko tui to the monitoring endpoint, navigate the watchdog, metrics, traces, and inspector panels, and triage an incident from the terminal.
nav:
  sidebar:
    section: "how-to"
    subsection: "observability"
    order: 50
---

# How to inspect a running app with piko tui

`piko tui` is an interactive terminal UI that talks to the monitoring transport on a running Piko process. It is the fastest way to see health, metrics, traces, watchdog events, stored profiles, and the orchestrator and registry inspector views in one place. This guide covers connecting, the panels and a typical incident triage flow, and the [monitoring API reference](../../reference/monitoring-api.md) describes the underlying transport.

## Connect

Make sure the application is running with `WithMonitoring`, as [how to enable the monitoring endpoint](enable-monitoring.md) describes, and then start the TUI:

```bash
piko tui
```

The TUI connects to `127.0.0.1:9091` by default. To connect to a different address, pass `--endpoint`:

```bash
piko tui --endpoint 192.0.2.10:9091
```

The `--endpoint` flag takes a `host:port` address for the gRPC monitoring server, because the gRPC transport does not support Unix-domain sockets.

When a remote process listens only on its loopback address, open an SSH tunnel or run `kubectl port-forward` first:

```bash
ssh -L 9091:127.0.0.1:9091 prod-host
piko tui   # then point at localhost
```

## Panels available

The panels you see depend on which monitoring services the application registered:

| Panel | Available when |
|---|---|
| Health | Always, through the default `HealthService`. |
| Metrics | OTel factories registered (`WithMonitoringOtelFactories`). |
| Traces | OTel factories registered. |
| Watchdog: events, profiles, diagnostic, configuration, overview | `WithMonitoringWatchdog` enabled. |
| Watchdog: history | `WithMonitoringWatchdog` enabled. The startup-history ring lives in its own panel and shows recent crash, restart and shutdown markers. |
| Profiling control | `WithMonitoringProfiling` enabled. |
| Orchestrator inspector | Orchestrator service enabled in the application. |
| Registry inspector | Registry service enabled in the application. |
| System info | Always. |

The TUI has more panels than this table lists, covering process, memory, providers, rate limiter, resources, routes, runtime overview, state store, storage, symbols, telemetry overview, content overview, dead-letter queue, build, lifecycle and others. Each appears when the bootstrap registers the matching service.

An empty panel usually means the matching service is not enabled, so add the corresponding `With*` option to the application's bootstrap.

## Triage an incident from the TUI

A typical contention incident runs through the panels in this order:

1. Open the **watchdog events** panel and filter by recent activity and event type.
2. If a `heap_threshold_exceeded` or `scheduler_latency` event fired, switch to **watchdog profiles**, find the matching capture, and either inspect it inline or copy the filename to download with `piko watchdog download`.
3. Cross-check the **metrics** panel for the corresponding window to confirm the trend (heap rising, p99 climbing, FD count growing).
4. If the symptom is contention and no profile is yet captured, switch to the **profiling** panel and use the single-key shortcuts (`e` to enable profiling, `c` to capture a 10 s CPU profile, `h` to capture a heap profile). Capture block and mutex profiles from the CLI with `piko profiling capture block` and `piko profiling capture mutex`. Both subcommands take a snapshot of the active profile, and the runtime's block and mutex rates are off by default, so run `piko profiling enable <duration>` first.
5. Open **system info** for the runtime context, which shows the Go version, `GOMAXPROCS`, `GOMEMLIMIT` and the current process ID. Then open **watchdog: history**, a separate panel from the watchdog configuration, for the startup-history ring, which records recent process starts, exits and crash markers across restarts.

The TUI is read-only except for the profiling control panel and the contention diagnostic trigger, so it cannot change the application's configuration. To change configuration, restart the process with new options.

## Compose with the CLI

Use the TUI for live state and navigation, and the CLI when the output needs to live in a shell session, a script or an alert payload:

```bash
piko watchdog events --tail               # stream events live
piko watchdog events -o json | jq ...     # script around the event ring
piko get metrics                          # snapshot for a CI check
piko watch health --interval 2s           # poll a health probe
```

## See also

- [Monitoring API reference](../../reference/monitoring-api.md) for the surface the TUI consumes.
- [Watchdog API reference](../../reference/watchdog-api.md) for the watchdog panels' source data.
- [CLI reference](../../reference/cli.md) for the commands that complement the TUI.
- [How to enable the monitoring endpoint for piko tui](enable-monitoring.md) for the wiring that makes the TUI work.
- [How to configure the watchdog](configure-watchdog.md) for the supervisor whose state populates the watchdog panels.
