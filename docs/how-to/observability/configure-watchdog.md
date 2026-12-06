---
title: How to configure the watchdog
description: Set heap, RSS, goroutine, FD, and scheduler-latency thresholds, choose a profile directory, enable delta profiling, and wire a notifier so the watchdog captures profiles and pages on-call when symptoms appear.
nav:
  sidebar:
    section: "how-to"
    subsection: "observability"
    order: 20
---

# How to configure the watchdog

The watchdog is a runtime supervisor that detects heap pressure, RSS pressure, goroutine leaks, file-descriptor (FD) pressure and scheduler latency, and captures diagnostic profiles the moment a threshold is breached. This guide covers the configuration choices that make it useful in a typical production deployment.

## Enable the watchdog with sensible defaults

The watchdog plugs into `WithMonitoring`, so wire the monitoring transport first, as [how to enable the monitoring endpoint](enable-monitoring.md) describes. Add `WithMonitoringProfiling()` alongside it, because the watchdog captures profiles through the profiling controller that option builds, and without it every capture does nothing. With those two in place, the defaults suit most services:

```go
piko.WithMonitoring(
    piko.WithMonitoringTransport(monitoring_grpc.Transport()),
    piko.WithMonitoringProfiling(),
    piko.WithMonitoringWatchdog(),
)
```

By default the watchdog fires at 85% of `GOMEMLIMIT` for heap, 85% of the cgroup limit for RSS, 10,000 goroutines and 80% of the file-descriptor limit, and at a scheduler-latency p99 of 10 ms. The loop checks every 500 ms, waits 2 minutes between captures of the same kind and keeps 5 profiles per type, in a directory under `os.TempDir()/piko-watchdog`.

If the profile directory only ever contains `startup_history.json` after threshold breaches, `WithMonitoringProfiling()` is missing, and Piko logs a warning at startup to say so.

## Pin the profile directory

The default temporary directory is fine for development, but in production its contents are lost when the container restarts. Pick a stable directory that you can mount:

```go
piko.WithMonitoringWatchdog(
    piko.WithWatchdogProfileDirectory("/var/lib/piko/profiles"),
)
```

If the application also calls `WithDiagnosticDirectory(root)`, the watchdog uses `<root>/profiles/` only when `WithWatchdogProfileDirectory` is not set. An explicit `WithWatchdogProfileDirectory` always wins, so use it when the profiles must live somewhere other than the shared diagnostic directory.

## Tune the thresholds for the workload

For a memory-bound service that keeps the heap close to the limit deliberately, the default heap fraction of 0.85 fires constantly, so loosen it:

```go
piko.WithMonitoringWatchdog(
    piko.WithWatchdogHeapThresholdPercent(0.92),
    piko.WithWatchdogRSSThresholdPercent(0.92),
)
```

For a service that spawns short-lived goroutines for each request, the default threshold of 10,000 goroutines is conservative, so raise it:

```go
piko.WithWatchdogGoroutineThreshold(50000),
```

For a network-heavy service that approaches its FD limit, tighten the threshold so that a leak fires earlier:

```go
piko.WithWatchdogFDPressureThresholdPercent(0.65),
```

Only `WithWatchdogFDPressureThresholdPercent` and `WithWatchdogSchedulerLatencyP99Threshold` treat `0` as "disable". `WithWatchdogHeapThresholdPercent` rejects `0`, and any other value outside the interval `(0.0, 1.0]`, at startup with `ErrInvalidWatchdogConfig`. `WithWatchdogRSSThresholdPercent` accepts `0` because the RSS rule is optional, but it rejects negative values and values above `1.0`. To loosen a heap threshold rather than disable it, set it close to the ceiling (`0.99`), or leave out the option to keep the default.

## Tighten or loosen the loop and budgets

Change how often the watchdog checks, how long it waits between captures and how many files it keeps:

```go
piko.WithMonitoringWatchdog(
    piko.WithWatchdogCheckInterval(250 * time.Millisecond),
    piko.WithWatchdogCooldown(5 * time.Minute),
    piko.WithWatchdogMaxProfilesPerType(10),
    piko.WithWatchdogMaxWarningsPerWindow(20),
)
```

Shorter check intervals catch briefer spikes at negligible CPU cost, while longer cooldowns suppress repeat captures from a threshold that keeps flapping. Larger profile budgets keep more history at the cost of disk space, and larger warning budgets let the FD-pressure and scheduler-latency rules log more before Piko throttles them.

## Enable delta profiling for easier diffs

Delta profiling saves the previous heap capture as a baseline when the watchdog takes a new one.

```go
piko.WithMonitoringWatchdog(
    piko.WithWatchdogDeltaProfiling(),
)
```

After a breach, download the heap capture and its baseline. Use the filenames printed by the downloads in the `pprof` command.

```bash
piko watchdog download --latest --type heap --dir ./pprof
piko watchdog download --latest --type heap-baseline --dir ./pprof
go tool pprof -diff_base=./pprof/heap-baseline-20260418T120000.pb.gz ./pprof/heap-20260418T120000.pb.gz
```

The diff shows the change from the previous heap capture to the current one. The first capture has no previous profile to save as a baseline.

## Wire a notifier for alerts

Without a notifier, watchdog events stay in memory and you can read them only with `piko watchdog events`. To push them to chat or paging, implement the one-method `piko.WatchdogNotifier` interface and forward each event to a `notification.ProviderPort` from `piko.sh/piko/wdk/notification`. Piko does not ship a ready-made bridge between the two, because the message shape varies from project to project:

```go
import (
    "context"

    "piko.sh/piko"
    monitoring_grpc "piko.sh/piko/wdk/monitoring/monitoring_transport_grpc"
    "piko.sh/piko/wdk/notification"
)

// slackWatchdogNotifier satisfies piko.WatchdogNotifier by turning each
// watchdog event into notification parameters and forwarding them to a
// notification.ProviderPort (a Slack provider here, but any provider fits).
type slackWatchdogNotifier struct {
    provider notification.ProviderPort
    service  string
}

func (n *slackWatchdogNotifier) Notify(ctx context.Context, event piko.WatchdogEvent) error {
    params := &notification.SendParams{
        Content: notification.NotificationContent{
            Title:   string(event.EventType),
            Message: event.Message,
            Fields:  event.Fields, // host, version, profile filename and so on
        },
    }
    params.Context.Priority = mapPriority(event.Priority)
    params.Context.Service = n.service
    return n.provider.Send(ctx, params)
}

func mapPriority(priority piko.WatchdogEventPriority) notification.NotificationPriority {
    switch priority {
    case piko.WatchdogPriorityCritical:
        return notification.PriorityCritical
    case piko.WatchdogPriorityHigh:
        return notification.PriorityHigh
    default:
        return notification.PriorityNormal
    }
}

notifier := &slackWatchdogNotifier{provider: slackProvider, service: "myapp"}

piko.WithMonitoring(
    piko.WithMonitoringTransport(monitoring_grpc.Transport()),
    piko.WithMonitoringWatchdog(
        piko.WithWatchdogProfileDirectory("/var/lib/piko/profiles"),
    ),
    piko.WithWatchdogNotifier(notifier),
)
```

Because `WatchdogNotifier` has a single method, your project owns the mapping. Copy `event.EventType`, `event.Message` and `event.Fields` (which carries the captured profile filename, host and version) into the notification content, and map `event.Priority` to a notification priority.

The notifier receives every watchdog event, including continuous-profiling events when the application turns on `WithWatchdogContinuousProfilingNotify`. For a busy workload, leave routine notifications off and alert only on threshold breaches.

## Upload profiles off-host

On containers and other short-lived hosts, store the profile files in object storage so that they survive a restart:

```go
piko.WithMonitoring(
    piko.WithMonitoringWatchdog(
        piko.WithWatchdogProfileDirectory("/var/lib/piko/profiles"),
    ),
    piko.WithWatchdogProfileUploader(NewS3WatchdogUploader(s3Client, "piko-profiles")),
)
```

The uploader runs after the local file write completes, and the local copy stays on disk for the configured retention. The notifier can include a remote URL by inspecting the upload result.

## Match the memory limit to the runtime

When the service runs in a container with a cgroup memory limit, also wire `WithAutoMemoryLimit`, so that the garbage collector observes the same ceiling the watchdog enforces:

```go
import "piko.sh/piko/wdk/system/system_memlimit_automemlimit"

piko.New(
    piko.WithAutoMemoryLimit(system_memlimit_automemlimit.Provider()),
    piko.WithMonitoring(
        // ...
        piko.WithMonitoringWatchdog(
            piko.WithWatchdogHeapThresholdPercent(0.85),
        ),
    ),
)
```

`system_memlimit_automemlimit.Provider()` reads the cgroup memory limit and sets `GOMEMLIMIT`. Without it, the watchdog falls back to the absolute heap threshold (512 MiB by default) instead of a percentage of the container's real ceiling. [How to set a memory limit automatically](automemorylimit.md) covers the details.

## Inspect what the watchdog is doing

Query the running watchdog from the CLI:

```bash
piko watchdog status                # current configuration and lifecycle
piko watchdog events --since 1h     # what fired in the last hour
piko watchdog list                  # stored profiles
piko watchdog history               # process start/stop ring (catches crash loops)
```

You can also run `piko tui` and open the watchdog panels.

## See also

- [Watchdog API reference](../../reference/watchdog-api.md) for every option, event type and CLI subcommand.
- [About the watchdog](../../explanation/about-the-watchdog.md) for the reasoning behind its design.
- [How to enable the monitoring endpoint for piko tui](enable-monitoring.md) for the underlying transport.
- [How to capture continuous profiles](continuous-profiling.md) for routine captures alongside threshold-fired ones.
- [How to capture a contention diagnostic](contention-diagnostic.md) for block and mutex profiling.
- [How to set a memory limit automatically](automemorylimit.md) for the cgroup-aware `GOMEMLIMIT`.
