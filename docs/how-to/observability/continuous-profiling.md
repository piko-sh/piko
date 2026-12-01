---
title: How to capture continuous profiles
description: Enable the watchdog's routine-profiling loop, choose interval, profile types, retention, and decide whether routine captures should notify.
nav:
  sidebar:
    section: "how-to"
    subsection: "observability"
    order: 30
---

# How to capture continuous profiles

The watchdog's continuous-profiling loop captures profiles on a fixed schedule, whether or not a threshold is breached. The captures stay on disk so that the on-call engineer can compare a breach profile with a healthy baseline, or pick up a recent profile after a brief symptom that did not trip a threshold.

## Turn the loop on

Continuous profiling is off until you turn it on. It also depends on `WithMonitoringProfiling()`, because the loop captures through the profiling controller that option builds, and without it every capture is dropped:

```go
piko.WithMonitoring(
    piko.WithMonitoringTransport(monitoring_grpc.Transport()),
    piko.WithMonitoringProfiling(),
    piko.WithMonitoringWatchdog(
        piko.WithWatchdogContinuousProfiling(),
    ),
)
```

With nothing else set, the loop captures a heap profile every 10 minutes and keeps the 6 most recent files. If the profile directory still contains only `startup_history.json` after the loop has had time to produce files, `WithMonitoringProfiling()` is missing, and Piko logs a warning at startup to say so.

## Pick the interval and profile types

Most projects benefit from a heap baseline and an occasional goroutine snapshot, so set the interval and the profile types together:

```go
piko.WithMonitoringWatchdog(
    piko.WithWatchdogContinuousProfiling(),
    piko.WithWatchdogContinuousProfilingInterval(60 * time.Second),
    piko.WithWatchdogContinuousProfilingTypes("heap", "goroutine", "allocs"),
)
```

The interval must be at least one minute, and the allowed types are `heap`, `goroutine` and `allocs`. A short interval gives finer-grained baselines at the cost of disk space, while a long interval costs less but widens the gap between an incident and the nearest baseline.

## Tune retention to your incident-investigation window

Set how many captures of each type to keep:

```go
piko.WithWatchdogContinuousProfilingRetention(24),
```

Retention applies to each profile type separately. With an interval of 60 seconds and a retention of 24, the loop keeps the most recent 24 minutes of heap profiles. Pick a retention long enough to cover the time between an incident and the on-call engineer logging in.

## Decide whether routine captures should notify

By default routine captures send no notifications, because a Slack message every 10 minutes is noise. Turn them on only when a downstream system wants the stream of captures, such as an audit pipeline or a profile archive:

```go
piko.WithMonitoringWatchdog(
    piko.WithWatchdogContinuousProfiling(),
    piko.WithWatchdogContinuousProfilingNotify(),
)
```

When notifications are on, every routine capture fires a `WatchdogPriorityNormal` event through the configured notifier.

## List and download the routine captures

Routine captures share the profile store with threshold-fired captures, so the same CLI commands list and download them:

```bash
piko watchdog list
piko watchdog list --type heap
piko watchdog download --latest --type heap --dir ./pprof
```

The JSON sidecar stored beside each profile records whether the capture was routine or threshold-fired, which threshold tripped and the runtime metrics at capture time.

## Diff a breach profile against a routine baseline

List the heap profiles and choose the breach capture and the last routine capture before it. Substitute those filenames for the two example names below.

```bash
piko watchdog list --type heap
breach=heap-20260418T121000.pb.gz
baseline=heap-20260418T120000.pb.gz
piko watchdog download "$breach" --dir ./pprof
piko watchdog download "$baseline" --dir ./pprof
go tool pprof -diff_base="./pprof/$baseline" "./pprof/$breach"
```

[Delta profiling](configure-watchdog.md) saves the previous heap capture alongside a new one. Routine captures also let you compare earlier points in time while the profiles are still available.

## See also

- [Watchdog API reference](../../reference/watchdog-api.md) for every option.
- [How to configure the watchdog](configure-watchdog.md) for thresholds and notifier wiring.
- [How to capture a contention diagnostic](contention-diagnostic.md) for the block and mutex profile counterpart.
- [How to profile a Piko application](../profiling.md) for the manual `piko profile` flow.
- [About the watchdog](../../explanation/about-the-watchdog.md) for why routine profiling matters.
