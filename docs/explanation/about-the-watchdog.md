---
title: About the watchdog
description: Why a runtime watchdog ships with Piko, the tick-threshold-capture-notify model, the budget design, and why the right time to capture is the moment the symptom appears.
nav:
  sidebar:
    section: "explanation"
    subsection: "operations"
    order: 75
---

# About the watchdog

External alerting tools tell an operator that *something is wrong*, but on their own they cannot say *what was happening at the time things went wrong*. By the time the alert fires, the on-call engineer has at best a Grafana panel showing the last fifteen minutes of a metric, and the state that would actually explain the failure has gone. The heap snapshot, the goroutine stacks and the block profile have all moved on with the next request, the next garbage collection (GC) cycle and the next minute of normal operation.

Piko's watchdog exists to close this gap. It runs inside the process the operator wants to debug and checks a small set of runtime thresholds on a tight loop, so the moment a threshold trips it captures the diagnostic profiles and sends a notification. The captured file and the alert therefore come from the same moment in time. This page explains why Piko chose that design, what the watchdog watches and how its budget rules stop it from becoming part of the problem.

<p align="center">
  <img src="../diagrams/watchdog-loop.svg"
       alt="The watchdog tick loop. Every check interval the watchdog reads runtime metrics, compares them to the configured thresholds, and on a breach branches into capture and notify. Capture writes profile and sidecar files to the profile directory and feeds them into the in-memory event ring. Notify pushes a typed event to the optional notifier."
       width="640"/>
</p>

## The right time to capture is the moment the symptom appears

A simple observability strategy waits for an external system to detect a problem and then asks an operator to capture a profile by hand. By that point the heap has changed and goroutines have come and gone, so the captured profile reflects the state the process is in *now* rather than the state that triggered the alert, and it has little diagnostic value left.

Continuous profiling with `pprof` goes the other way. It captures profiles on a fixed schedule and stores them all, in the hope that one happens to fall close enough to the incident. Storage costs grow without limit, most captures are useless, and the relevant capture, if it exists, sits among thousands of others that the operator has to search through afterwards.

The watchdog captures *because* the symptom appeared. Its check loop runs every 500 ms by default, and when a threshold trips, the watchdog captures the relevant profile types within that same tick. The profile goes to disk, a typed event goes into an in-memory ring buffer of recent events, and the notifier (Slack, PagerDuty or email) receives the event with the profile's file name. The first link in the on-call engineer's alert is therefore a profile taken at the moment of the breach.

## What the thresholds watch

The watchdog tracks five main families of signal, plus GC pressure and trend checks:

- **Heap pressure.** A fraction of `GOMEMLIMIT` (default 0.85) or an absolute byte threshold when `GOMEMLIMIT` is not set. A breach means the garbage collector is about to start working harder, or the process is approaching an out-of-memory kill in a containerised deployment.
- **RSS pressure.** A fraction of the cgroup memory limit (default 0.85). The resident set size (RSS), which is the memory the operating system has given the process, can drift away from the heap size when allocations outside the heap dominate (cgo, mmap, large stacks), so watching both catches more failure modes.
- **Goroutine count.** A flat threshold (default 10,000). Sustained growth almost always means a leak, such as a worker that never returns, a channel that never closes or a context that is never cancelled.
- **File-descriptor pressure.** A fraction of `RLIMIT_NOFILE` (default 0.80). File-descriptor (FD) leaks show no symptoms until the limit is reached, and then every new connection or file open fails at once.
- **Scheduler latency.** A p99 threshold on the runtime scheduler (default 10 ms). Sustained high values signal contention, a runaway goroutine or a shortage of CPU across the whole system.
- **GC pressure.** A fraction of CPU time spent in garbage collection (default 0.50). A breach means the collector is struggling to keep up with allocation.

The watchdog also emits warnings when heap growth is on course to breach the threshold soon, when it detects leaked goroutines and when the process is restarting in a crash loop. Each rule fires its own typed event, so an alert routing rule further down the line can treat heap pressure differently from FD pressure. The defaults are deliberately conservative, and the threshold options, such as `WithWatchdogHeapThresholdPercent` and `WithWatchdogGoroutineThreshold`, let operators tighten or relax each one independently.

## Budgets keep the watchdog from drowning the alert channel

A watchdog that fired on every tick would bury real alerts, so three budgets keep firing in check:

- **Cooldown.** After a capture, the same metric type cannot capture again until a configurable cooldown has passed (default two minutes), which stops a threshold that keeps crossing back and forth from flooding the profile directory and the notifier.
- **Profile rotation.** Each profile type holds at most a configurable number of files (default five). When the budget is full, the oldest file is removed as the new one arrives, so the profile directory never grows beyond a fixed size.
- **Warning budget.** Warning-only events (FD pressure, scheduler latency and GC pressure) get their own budget per capture window (default ten warnings), so they cannot crowd out actual profile captures.

The aim is to make the watchdog cheap *and* uneventful, so that operators learn to trust that each alert and its profile are both rare and meaningful.

## Continuous profiling fills in the routine background

Most of the time nothing is wrong and the threshold captures stay silent, but the on-call engineer who answers a heap alert at 3 a.m. often also wants a baseline from *yesterday*, when the process was healthy, to compare the breach against.

`WithWatchdogContinuousProfiling` enables a separate routine loop. It captures a configurable set of profile types (default `heap`) on a fixed interval (default ten minutes) and keeps them within their own retention budget (default six). These captures do not send notifications by default, because nobody wants a Slack message every ten minutes, so they wait on disk for `piko watchdog list` and `piko watchdog download`. The threshold captures and the continuous captures share the same store and the same naming, which makes a `pprof` comparison between them straightforward:

```bash
go tool pprof -diff_base=./baseline-heap.pprof ./incident-heap.pprof
```

When `WithWatchdogDeltaProfiling` is on, the watchdog stores a baseline alongside each threshold capture, so the comparison is available without relying on a continuous capture that happened to land near the incident.

## Contention diagnostics are a separate, deliberate tool

Block and mutex profiling are expensive enough that the Go runtime keeps them off by default, and turning them on permanently slows every running goroutine. Turning them on for a short window during a contention event gives the data without that ongoing cost.

The contention diagnostic turns both on at configurable rates, runs for a configurable window (default 60 s), captures the resulting profiles and turns them off again. An operator triggers it by hand with `piko watchdog contention-diagnostic`, which runs once and waits until it finishes, or sets it to fire automatically on repeated scheduler-latency events with `WithWatchdogContentionDiagnosticAutoFire`. The diagnostic deliberately stays out of the regular tick loop, because running block and mutex profiling all the time would itself cause contention.

## The startup-history ring catches the symptoms that crash the process

The watchdog records each process start on disk and closes the entry on a clean stop. An entry without a stop time can identify a running process or one that exited unexpectedly. Use `piko watchdog history` to compare process IDs, timestamps, hosts and versions across restarts.

## Why this lives in Piko, not in the application

Enable the same watchdog in each deployment with `WithMonitoringWatchdog`. Operators can then collect profiles and inspect startup history with the same commands across services.

## See also

- [Watchdog API reference](../reference/watchdog-api.md) for every option, event type, and the `piko watchdog` CLI.
- [About monitoring](about-monitoring.md) for the gRPC transport that exposes the watchdog to `piko tui`.
- [How to configure the watchdog](../how-to/observability/configure-watchdog.md) for the wiring recipe.
- [How to capture continuous profiles](../how-to/observability/continuous-profiling.md) for the routine baseline.
- [How to capture a contention diagnostic](../how-to/observability/contention-diagnostic.md) for the on-demand block and mutex profile.
- [How to profile a Piko application](../how-to/profiling.md) for the manual `piko profile` flow that complements the watchdog's automatic capture.
