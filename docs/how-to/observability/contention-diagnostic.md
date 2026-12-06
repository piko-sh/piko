---
title: How to capture a contention diagnostic
description: Run a one-shot block and mutex profile capture, configure the diagnostic window and rates, and choose between manual and auto-fire triggering.
nav:
  sidebar:
    section: "how-to"
    subsection: "observability"
    order: 40
---

# How to capture a contention diagnostic

A contention diagnostic turns on the Go runtime's block and mutex profiling at configurable rates, captures the resulting profiles after a short window and turns them off again. Block and mutex profiling cost too much to run all the time, so the diagnostic runs them only for a short window while the contention symptom is present.

## Trigger a one-shot diagnostic from the CLI

With the watchdog enabled, start a diagnostic from the CLI:

```bash
piko watchdog contention-diagnostic
```

The command waits for the configured window (60 seconds by default) and the capture, then prints `Contention diagnostic completed.` List and download the profiles, then open either one with `pprof` using the filename printed by its download.

```bash
piko watchdog list --type block
piko watchdog list --type mutex
piko watchdog download --latest --type block --dir ./pprof
piko watchdog download --latest --type mutex --dir ./pprof
go tool pprof -http=:8081 ./pprof/block-20260418T120000.pb.gz
go tool pprof -http=:8081 ./pprof/mutex-20260418T120000.pb.gz
```

Run a diagnostic when you notice contention symptoms, such as rising scheduler latency, slow long-tail requests or threads piling up, and want to find the source.

## Configure the diagnostic window

A shorter window costs less, while a longer window gathers more samples. Set any value from 1 second to 5 minutes:

```go
piko.WithMonitoringWatchdog(
    piko.WithWatchdogContentionDiagnosticWindow(30 * time.Second),
)
```

For most workloads, 30 to 60 seconds is enough to capture a representative contention pattern.

## Tune the block and mutex rates

The runtime's profile rates are global, so the diagnostic sets them only for the length of the window and then restores them. The defaults sample often enough to catch contention without overwhelming the runtime:

```go
piko.WithMonitoringWatchdog(
    piko.WithWatchdogContentionDiagnosticBlockProfileRate(1_000_000),    // 1 sample per 1 ms blocking
    piko.WithWatchdogContentionDiagnosticMutexProfileFraction(100),      // 1 in 100 mutex events
)
```

Lower the block-profile rate to sample more often, for example `100_000` for 1 sample per 100 µs of blocking, and lower the mutex fraction to sample more events, for example `10`. On a contended workload the captured profiles are then larger, but the signal is clearer.

## Auto-fire on repeated scheduler-latency events

The diagnostic can fire automatically when scheduler-latency events repeat within a short window. Turn this on in production, where nobody is watching the latency dashboard:

```go
piko.WithMonitoringWatchdog(
    piko.WithWatchdogSchedulerLatencyP99Threshold(5 * time.Millisecond),
    piko.WithWatchdogContentionDiagnosticAutoFire(),
)
```

When the scheduler-latency threshold trips repeatedly, the watchdog runs a contention diagnostic as well as raising the threshold's normal warning event. The captured block and mutex profiles then point at the source of the contention without anyone having to step in.

Two configuration fields decide when it fires. `ContentionDiagnosticConsecutiveTrigger` (default 3) is the number of scheduler-latency events that must build up before a diagnostic fires, and `ContentionDiagnosticTriggerWindow` (default 15 minutes) is the rolling window in which the runner counts them. Raising the count or shortening the window makes automatic firing less sensitive, while lowering the count or lengthening the window makes it more sensitive. The defaults fire on a sustained pattern rather than a single brief spike.

Without `WithWatchdogContentionDiagnosticAutoFire`, the diagnostic runs only when you start it from the CLI.

## See also

- [Watchdog API reference](../../reference/watchdog-api.md) for every contention-diagnostic option.
- [About the watchdog](../../explanation/about-the-watchdog.md) for why continuous block and mutex profiling is a bad default.
- [How to configure the watchdog](configure-watchdog.md) for the surrounding watchdog wiring.
- [How to capture continuous profiles](continuous-profiling.md) for the heap, goroutine and allocation counterpart.
- [How to profile a Piko application](../profiling.md) for the manual `piko profile` flow that also captures block and mutex profiles.
