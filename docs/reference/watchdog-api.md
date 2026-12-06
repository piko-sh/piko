---
title: Watchdog API
description: Every WithWatchdog* bootstrap option, watchdog event types and priorities, the WatchdogNotifier and WatchdogProfileUploader interfaces, and the piko watchdog CLI subcommands.
nav:
  sidebar:
    section: "reference"
    subsection: "operations"
    order: 210
---

# Watchdog API

The watchdog is a runtime supervisor that monitors heap, RSS, goroutines, file descriptors, and scheduler latency, and captures diagnostic profiles when thresholds breach. The application configures it under `WithMonitoring`, and it exposes its state to `piko tui` and the `piko watchdog` CLI through the gRPC monitoring transport. For the design rationale, see [about the watchdog](../explanation/about-the-watchdog.md), and for task recipes, see [how to configure the watchdog](../how-to/observability/configure-watchdog.md). The source lives in [`options.go`](https://github.com/piko-sh/piko/blob/master/options.go), [`cmd_watchdog.go`](https://github.com/piko-sh/piko/blob/master/cmd/piko/internal/cli/cmd_watchdog.go).

## Bootstrap entry point

One option turns the watchdog on, and it has the following signature:

```go
func WithMonitoringWatchdog(opts ...WatchdogOption) MonitoringOption
```

`WithMonitoringWatchdog` enables the watchdog inside the monitoring service. Without this option, the watchdog never starts and `piko watchdog` calls fail with a "service not registered" gRPC error.

> **Note:** This option must sit *inside* `WithMonitoring(...)`, not alongside it. The function returns a `MonitoringOption`, not an `Option`, so placing it at the top level fails to compile.

> **Prerequisite:** Pair this with `WithMonitoringProfiling()`. The watchdog's capture paths (continuous, threshold-triggered, pre-death and contention) all dispatch through the profiling controller that this option constructs. Without it, every capture does nothing, and the profile directory only ever contains `startup_history.json`. Piko logs a `WARN` at startup when this dependency is missing.

```go
piko.WithMonitoring(
    piko.WithMonitoringTransport(monitoring_grpc.Transport()),
    piko.WithMonitoringProfiling(),
    piko.WithMonitoringWatchdog(
        piko.WithWatchdogProfileDirectory("/var/lib/piko/profiles"),
        piko.WithWatchdogContinuousProfiling(),
    ),
)
```

## Threshold options

| Option | Default | Purpose |
|---|---|---|
| `WithWatchdogHeapThresholdPercent(p)` | `0.85` | Heap fraction of `GOMEMLIMIT` that triggers a heap profile. |
| `WithWatchdogHeapThresholdBytes(b)` | `512 MiB` | Absolute heap threshold when `GOMEMLIMIT` is unset. |
| `WithWatchdogRSSThresholdPercent(p)` | `0.85` | RSS fraction of the cgroup memory limit. |
| `WithWatchdogGoroutineThreshold(n)` | `10000` | Goroutine count that triggers a goroutine profile. |
| `WithWatchdogFDPressureThresholdPercent(p)` | `0.80` | File-descriptor fraction of soft `RLIMIT_NOFILE`. Pass `0` to disable. |
| `WithWatchdogSchedulerLatencyP99Threshold(d)` | `10ms` | p99 scheduler latency. Pass zero to disable. |

Floating-point thresholds use the `0.0-1.0` range, while counts and durations use their native types.

## Loop, capture, and budget options

| Option | Default | Purpose |
|---|---|---|
| `WithWatchdogCheckInterval(d)` | `500ms` | Tick frequency for threshold evaluation. |
| `WithWatchdogCooldown(d)` | `2m` | Minimum gap between captures for the same metric type. |
| `WithWatchdogMaxProfilesPerType(n)` | `5` | Files retained per profile type, with the oldest rotating out. |
| `WithWatchdogMaxWarningsPerWindow(n)` | `10` | Warning-only events permitted per capture window. |
| `WithWatchdogProfileDirectory(dir)` | `os.TempDir()/piko-watchdog` | Local directory for profile, sidecar, and history files. |
| `WithWatchdogDeltaProfiling()` | off | Stores a baseline heap snapshot beside each capture for `pprof -diff_base`. |
| `WithWatchdogIncludeGoroutineStacks(enabled)` | off | Writes a readable `.stacks.txt` sidecar with the full stack of every goroutine beside each goroutine profile. The sidecar can reach tens of megabytes for processes with many goroutines. |

When the application calls `WithDiagnosticDirectory` on the container, profile files land at `<dir>/profiles/`, but only when the application has not called `WithWatchdogProfileDirectory`, which takes precedence.

## Continuous profiling

A separate routine loop captures profiles at a fixed interval, independent of any threshold breach, and the following options configure it:

| Option | Default | Purpose |
|---|---|---|
| `WithWatchdogContinuousProfiling()` | off | Enables the routine loop. |
| `WithWatchdogContinuousProfilingInterval(d)` | `10m` | Period between routine captures. Minimum `1m`. |
| `WithWatchdogContinuousProfilingTypes(t...)` | `["heap"]` | Profile types per interval, from `heap`, `goroutine` and `allocs`. |
| `WithWatchdogContinuousProfilingRetention(n)` | `6` | Files retained per type. |
| `WithWatchdogContinuousProfilingNotify()` | off | Emits informational notifications for each routine capture. |
| `WithWatchdogContinuousProfilingUpload()` | off | Sends each routine capture through the profile uploader as well as storing it locally. |

## Contention diagnostic

The contention diagnostic is a short-window capture that turns block and mutex profiling on at configurable rates, captures the resulting profiles, and turns them off again. The following options configure it:

| Option | Default | Purpose |
|---|---|---|
| `WithWatchdogContentionDiagnosticWindow(d)` | `60s` | How long block and mutex profiling stay active, in the range `1s-5m`. |
| `WithWatchdogContentionDiagnosticAutoFire()` | off | Fires automatically on repeated scheduler-latency events. |
| `WithWatchdogContentionDiagnosticBlockProfileRate(rate)` | `1e6` | Runtime block profile rate (one sample per `rate` ns of blocking). |
| `WithWatchdogContentionDiagnosticMutexProfileFraction(frac)` | `100` | Runtime mutex profile fraction (1 in `frac` events sampled). |

A manual trigger runs the diagnostic once and blocks until the window ends:

```bash
piko watchdog contention-diagnostic
```

## Notifier and uploader

Two interfaces, `piko.WatchdogNotifier` and `piko.WatchdogProfileUploader`, plug into the monitoring level rather than into `WithMonitoringWatchdog`, so every watchdog notification flows through the same notifier. The following options register them:

| Option | Purpose |
|---|---|
| `WithWatchdogNotifier(notifier)` | Delivers `WatchdogEvent`s to an external system (Slack, PagerDuty, email). |
| `WithWatchdogProfileUploader(uploader)` | Uploads each captured profile to remote storage after the local write. |

The notifier receives every event that the watchdog emits, including the event types below.

## Event types

The notifier receives each event as a `piko.WatchdogEvent`, which carries a `piko.WatchdogEventType` and a `piko.WatchdogEventPriority`. The priority takes one of the following constants:

| Constant | Meaning |
|---|---|
| `WatchdogPriorityNormal` | Informational. Safe to ignore in alerting. |
| `WatchdogPriorityHigh` | Warrants prompt investigation. |
| `WatchdogPriorityCritical` | Imminent system instability. |

A `WatchdogEventType` is a string, and the CLI's `piko watchdog events --type <type>` flag filters by it. The watchdog emits the following values:

| Value | Emitted when |
|---|---|
| `heap_threshold_exceeded` | The heap passes its threshold and the watchdog captures a profile. |
| `rss_threshold_exceeded` | RSS approaches the cgroup memory limit. |
| `goroutine_threshold_exceeded` | The goroutine count passes its threshold and the watchdog captures a profile. |
| `goroutine_safety_ceiling` | The goroutine count passes the safety ceiling, so the watchdog suppresses the capture. |
| `gc_pressure_warning` | The garbage collector's CPU fraction passes its threshold. |
| `capture_error` | A profile capture or storage operation fails. |
| `gomemlimit_not_configured` | `GOMEMLIMIT` is unset at startup. |
| `memprofilerate_disabled` | `runtime.MemProfileRate` is zero at startup, which disarms heap and allocs captures. |
| `heap_trend_warning` | The heap growth rate projects a breach within the warning horizon. |
| `goroutine_leak_detected` | The goroutine leak profile finds unreachable blocked goroutines. |
| `pre_death_snapshot` | The watchdog captures a diagnostic snapshot before shutdown. |
| `loop_panicked` | The evaluation loop panics. The loop does not restart. |
| `fd_pressure_exceeded` | The open file-descriptor count approaches the soft `RLIMIT_NOFILE`. |
| `scheduler_latency_high` | The p99 scheduler latency passes its threshold. |
| `crash_loop_detected` | The startup history shows several unclean exits in a short window. |
| `previous_crash_classified` | The most recent startup-history entry has no clean stop marker. |
| `routine_profile_captured` | A continuous-profiling capture completes, when notification is on. |
| `contention_diagnostic` | A contention diagnostic starts or ends. |
| `watchdog_config` | The watchdog starts and reports its effective configuration. It never indicates a problem. |

## CLI: `piko watchdog`

The `piko watchdog` command connects to the monitoring transport (default `127.0.0.1:9091`) and operates on the running process's watchdog state through the following subcommands:

| Subcommand | Purpose |
|---|---|
| `piko watchdog status` | Prints lifecycle, thresholds, crash-loop, continuous-profiling and contention-diagnostic configuration. |
| `piko watchdog list [--type <type>]` | Lists stored profiles with their type, timestamp, size and filename. |
| `piko watchdog download [<filename> \| --latest --type <type>] [--dir <dir>] [--skip-sidecar]` | Downloads a profile file (and its JSON sidecar by default) to `--dir` (short form `-d`), which defaults to the current directory. `--output <dir>` also sets the directory when its value is not an output format. |
| `piko watchdog prune [--type <type>]` | Removes stored profiles, or every profile when `--type` is absent. |
| `piko watchdog history` | Prints the startup-history ring (process ID, started, stopped, reason, host, version). |
| `piko watchdog events [--since <duration>] [--type <type>] [--limit <n>] [--tail]` | Lists or streams events from the in-memory ring. `--tail` subscribes to new events as they fire. |
| `piko watchdog contention-diagnostic` | Runs a one-shot contention diagnostic and blocks for the configured window. |

The global flags from the [CLI reference](cli.md#global-flags-monitoring-commands), such as `-e/--endpoint`, `-o/--output` and `--no-colour`, also apply.

## Examples

```bash
# Status and recent activity
piko watchdog status
piko watchdog events --since 1h
piko watchdog events --type heap_threshold_exceeded
piko watchdog list

# Download the most recent heap profile and inspect it
piko watchdog download --latest --type heap --dir ./pprof
go tool pprof ./pprof/heap-<timestamp>.pprof

# Watch for new events live
piko watchdog events --tail

# Trigger a contention diagnostic on demand
piko watchdog contention-diagnostic

# Clean up stored heap profiles
piko watchdog prune --type heap

# Detect crash loops
piko watchdog history
```

## See also

- [About the watchdog](../explanation/about-the-watchdog.md) for the design rationale and budget design.
- [Monitoring API reference](monitoring-api.md) for the transport that exposes the watchdog.
- [How to configure the watchdog](../how-to/observability/configure-watchdog.md) for the wiring recipe.
- [How to capture continuous profiles](../how-to/observability/continuous-profiling.md) for the routine baseline.
- [How to capture a contention diagnostic](../how-to/observability/contention-diagnostic.md) for the on-demand block and mutex profile.
- [How to profile a Piko application](../how-to/profiling.md) for the manual `piko profile` flow.
- [CLI reference](cli.md) for the surrounding subcommands.
