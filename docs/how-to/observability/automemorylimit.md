---
title: How to set a memory limit automatically
description: Use WithAutoMemoryLimit and the automemlimit provider so the Go GC respects the container's cgroup memory limit and the watchdog's percentage thresholds align with the actual ceiling.
nav:
  sidebar:
    section: "how-to"
    subsection: "observability"
    order: 60
---

# How to set a memory limit automatically

In a containerised deployment, the cgroup imposes a memory limit that the Go runtime does not see by default. The garbage collector (GC) sizes itself against the host's memory, so the heap can grow until the kernel sends `SIGKILL`. `WithAutoMemoryLimit` reads the cgroup limit and sets `GOMEMLIMIT`, so the GC runs more aggressively as the heap approaches the ceiling. The watchdog's percentage thresholds then resolve to the real limit instead of the absolute fallback.

## Wire the provider

Pass the automemlimit provider to `piko.WithAutoMemoryLimit` in `func main`:

```go
package main

import (
    "log"

    "piko.sh/piko"
    "piko.sh/piko/wdk/system/system_memlimit_automemlimit"
)

func main() {
    server := piko.New(
        piko.WithAutoMemoryLimit(system_memlimit_automemlimit.Provider()),
        // ... other options, including WithMonitoring(...) and the watchdog.
    )
    if err := server.Run(piko.RunModeProd); err != nil {
        log.Fatal(err)
    }
}
```

`system_memlimit_automemlimit.Provider()` returns a function that detects the cgroup limit and returns a byte count, which Piko calls at startup before setting `GOMEMLIMIT` and logging the value. The provider applies a default ratio of `0.9` to the detected limit, so `GOMEMLIMIT` lands at 90% of the container ceiling. That leaves headroom for memory outside the heap (stacks, runtime metadata, cgo arenas) before the kernel's out-of-memory kill. If the workload tolerates a tighter margin, raise the ratio with `system_memlimit_automemlimit.Provider(system_memlimit_automemlimit.WithRatio(0.95))`. On a host without a cgroup limit the provider falls back to the host's memory.

With the limit in place, the GC paces itself towards it, running more often as the heap approaches the ceiling. Expect slightly lower throughput when the heap is close to `GOMEMLIMIT`, and far fewer out-of-memory kills, because the GC reclaims memory before the kernel limit is reached. The GC does not enforce the limit absolutely, though, so a workload that allocates faster than the GC can reclaim still hits the out-of-memory kill. The watchdog's heap threshold catches that case earlier, so you get a profile first.

## Work out the effective watchdog threshold

Set the memory limit before you tune the watchdog's percentages, because `WithWatchdogHeapThresholdPercent(0.85)` interprets `0.85` against `GOMEMLIMIT`. Without `WithAutoMemoryLimit`, the threshold falls back to `WithWatchdogHeapThresholdBytes`, which defaults to 512 MiB. On a 4 GiB container, the provider applies its default `0.9` ratio first, so `GOMEMLIMIT` lands at 3.6 GiB, and the heap threshold then resolves to 0.85 of that:

| Configuration | `GOMEMLIMIT` | Effective heap threshold |
|---|---|---|
| `WithAutoMemoryLimit` set | 0.9 \* 4 GiB = 3.6 GiB | 0.85 \* 3.6 GiB ~= 3.06 GiB |
| Not set, default fallback | runtime default (no limit) | 512 MiB (unrelated to container size) |

On a 4 GiB workload the 512 MiB fallback fires constantly and floods the alert channel. With `WithAutoMemoryLimit` the threshold tracks the actual ceiling, so the watchdog captures only when the process is close to the out-of-memory kill.

`WithWatchdogRSSThresholdPercent` always evaluates against the cgroup memory limit, whatever `GOMEMLIMIT` says, so together the heap and RSS thresholds cover both views of memory pressure.

## Verify the limit

After startup, check the log. Piko writes an `Auto memory limit applied` entry at info level, with a `GOMEMLIMIT` field that carries the value in MiB. Through a typical text encoder it looks like this:

```text
Auto memory limit applied GOMEMLIMIT="3686 MiB"
```

The exact prefix and field separator depend on the configured log encoder (text, JSON, console or OpenTelemetry export), but this line always prints the value in MiB. On a 4 GiB cgroup with the default 0.9 ratio, expect `3686 MiB` (3.6 GiB). You can also query the running process from the TUI's system-info panel, or from the CLI:

```bash
piko info memory
```

`piko info memory` opens a gRPC connection to the monitoring server, so the application must be running with `WithMonitoring`, as [how to enable the monitoring endpoint](enable-monitoring.md) describes. Without it the command exits with a connection error before it can read the memory state.

When the provider applies nothing, Piko logs `Auto memory limit skipped` instead, with a `reason` field. That happens when `GOMEMLIMIT` is already set in the environment, when `AUTOMEMLIMIT=off` or when no memory limit is detected. An explicit `GOMEMLIMIT` always wins over the detected value.

If the cgroup is unreadable or the kernel disables memory accounting, the provider falls back to the total host RAM rather than leaving the runtime with no limit. To detect that case, compare the logged `GOMEMLIMIT` with the container's known cgroup limit.

## Combine with explicit heap thresholds

When the workload normally runs close to the auto-detected limit, as a memory-bound service that fills the heap deliberately does, keep `WithAutoMemoryLimit` and loosen the watchdog's heap percentage:

```go
piko.WithMonitoringWatchdog(
    piko.WithWatchdogHeapThresholdPercent(0.95),
)
```

The GC still paces against `GOMEMLIMIT`, but the watchdog now captures only when the heap passes 95% of it.

## See also

- [Monitoring API reference](../../reference/monitoring-api.md) for the related bootstrap options.
- [Watchdog API reference](../../reference/watchdog-api.md) for the heap and RSS threshold options.
- [How to configure the watchdog](configure-watchdog.md) for thresholds and notifier wiring.
- [About the watchdog](../../explanation/about-the-watchdog.md) for the reasoning behind percentage thresholds.
