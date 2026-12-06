---
title: How to profile a Piko application
description: Capture CPU, heap, goroutine, and trace profiles from a running Piko server or a generator build.
nav:
  sidebar:
    section: "how-to"
    subsection: "observability"
    order: 70
---

# How to profile a Piko application

This guide shows how to capture CPU, allocation and trace profiles from a running Piko server or from a generator build, and then analyse them with `go tool pprof`.

## Enable profiling

Piko can profile either a long-running server or a short generator build, and each has its own option.

### Profile a running server

Add `WithProfiling()` to your server options, which in a project created with the Piko wizard live in `baseOptions` in `internal/piko.go`. Piko then starts a separate pprof HTTP server on `localhost:6060` at start-up and stops it during graceful shutdown:

```go
server := piko.New(
    piko.WithProfiling(),
)
```

The profiling server listens on **localhost only** by default. Piko groups all its endpoints under the `/_piko/` prefix, so a single reverse-proxy rule can block them in production.

To change the port, bind address or sampling rates, pass sub-options to `WithProfiling`. The comments in the following example show each default, and the [bootstrap options reference](../reference/bootstrap-options.md#profiling-options) lists every sub-option:

```go
server := piko.New(
    piko.WithProfiling(
        piko.WithProfilingPort(7070),                // default: 6060
        piko.WithProfilingBindAddress("0.0.0.0"),     // default: "localhost"
        piko.WithProfilingBlockRate(500),              // default: 1000 (nanoseconds)
        piko.WithProfilingMutexFraction(5),            // default: 10 (1/n events)
        piko.WithProfilingMemProfileRate(4096),        // default: 0 (runtime default, 512KB)
        piko.WithProfilingRollingTrace(),              // default: disabled
        piko.WithProfilingRollingTraceMinAge(30*time.Second),  // default: 15s
        piko.WithProfilingRollingTraceMaxBytes(32*1024*1024),  // default: 16 MiB
    ),
)
```

`WithProfilingRollingTrace()` keeps a bounded execution trace in memory, and the two rolling-trace options set how much of it to keep.

Once you enable profiling, Piko serves the standard pprof endpoints at the following addresses:

```text
http://localhost:6060/_piko/debug/pprof/          # index
http://localhost:6060/_piko/debug/pprof/profile   # CPU profile
http://localhost:6060/_piko/debug/pprof/heap      # heap profile
http://localhost:6060/_piko/debug/pprof/allocs    # allocation profile
http://localhost:6060/_piko/debug/pprof/block     # blocking profile
http://localhost:6060/_piko/debug/pprof/mutex     # mutex contention profile
http://localhost:6060/_piko/debug/pprof/goroutine # goroutine dump
http://localhost:6060/_piko/debug/pprof/trace     # execution trace
```

When you enable rolling trace capture, Piko also serves two further endpoints:

```text
http://localhost:6060/_piko/profiler/status        # profiler capabilities / metadata
http://localhost:6060/_piko/profiler/trace/recent  # rolling trace snapshot download
```

The rolling trace endpoint complements `/debug/pprof/trace`, because it lets you download the most recent trace window on demand instead of starting a new trace after you notice a problem.

### Profile a generator build

To profile the generator, which is a short-lived build process, use `WithGeneratorProfiling()`. It writes CPU, trace, heap, block, mutex, goroutine and allocation profiles to disk instead of starting an HTTP server:

```go
server := piko.New(
    piko.WithGeneratorProfiling(),
)
```

Piko writes the profiles to `./profiles/` by default, with a separate `.pprof` file for each profile type that you can analyse with `go tool pprof`.

To change the output directory or sampling rates, pass sub-options to `WithGeneratorProfiling`:

```go
server := piko.New(
    piko.WithGeneratorProfiling(
        piko.WithGeneratorProfilingOutputDir("/tmp/profiles"),
        piko.WithGeneratorProfilingBlockRate(1),
        piko.WithGeneratorProfilingMutexFraction(1),
        piko.WithGeneratorProfilingMemProfileRate(4096),
    ),
)
```

## Profile under load with `piko profile`

The `piko profile` command automates the whole profiling workflow. It sends sustained HTTP load to your running application while it captures pprof profiles from the profiling server. When the server enables rolling trace capture, `piko profile` also saves the profiler status and the most recent trace alongside the profiles.

### Before you start

The command needs two things to be true:

1. Your application has `WithProfiling()` enabled.
2. Your application is running.

### Run a profile

Pass the address of the page to load:

```bash
piko profile http://localhost:8080/
```

The command runs a baseline phase followed by CPU, allocation, heap, mutex and block profiling phases, each lasting 30 seconds by default. It then writes a text report and the raw `.pprof` files to `./pprof/`.

### Adjust the run

The [CLI reference](../reference/cli.md) lists every `piko profile` flag with its default, and the following examples show the common adjustments.

To watch the run on a live terminal dashboard, add `--tui`:

```bash
piko profile http://localhost:8080/ --tui
```

To apply more load for longer, raise the concurrency and duration:

```bash
piko profile http://localhost:8080/ --concurrency 200 --duration 60
```

To profile a page that needs authentication, send a header with each request:

```bash
piko profile http://localhost:8080/dashboard \
    --header "Authorization: Bearer token123" \
    --duration 30
```

To focus the report on rendering functions, pass a regular expression:

```bash
piko profile http://localhost:8080/ --focus "render"
```

To authenticate with a session cookie instead, use `--cookie`:

```bash
piko profile http://localhost:8080/ --cookie "session_id=abc123"
```

### Choose a duration

Durations below 30 seconds produce unreliable CPU statistics, so the CLI warns when you pass a shorter `--duration`. Use shorter runs only for quick checks.

### Read the dashboard

The `--tui` dashboard shows the following panels while the run is in progress:

| Panel | Content |
|---|---|
| Phase progress | Which profiling phase is active |
| Requests per second | Sparkline of throughput over time |
| Latency | Sparkline of mean response time with percentile breakdown (p50, p80, p99, p100) |
| Goroutine count | Sparkline of active goroutines, useful for spotting leaks |
| Totals | Cumulative requests, failures, and bytes received |

### Analyse the results

After profiling completes, the output directory contains the following files:

```text
./pprof/
  cpu.pprof
  heap.pprof
  allocs.pprof
  block.pprof
  mutex.pprof
  baseline.goroutines.txt
  cpu.goroutines.txt
  allocs.goroutines.txt
  heap.goroutines.txt
  mutex.goroutines.txt
  block.goroutines.txt
  baseline.stats
  cpu.pprof.stats
  allocs.pprof.stats
  heap.pprof.stats
  mutex.pprof.stats
  block.pprof.stats
  profiler_status.json      # when the status endpoint is available
  rolling_trace.out         # when rolling trace capture is enabled
  live_performance_report.txt
```

`profiler_status.json` records which profiler features were available during the run, and `rolling_trace.out` is a raw Go execution trace that you can inspect with `go tool trace`.

The text report lists the functions that cost the most. For interactive analysis, use Go's built-in tools:

```bash
# Interactive web UI for CPU profile
go tool pprof -http=:8081 ./pprof/cpu.pprof

# Interactive web UI for allocation profile
go tool pprof -http=:8081 ./pprof/allocs.pprof

# Compare two profiles (before/after optimisation)
go tool pprof -diff_base=./before/cpu.pprof ./after/cpu.pprof

# Inspect the rolling trace snapshot
go tool trace ./pprof/rolling_trace.out
```

## Keep profiling secure

Profiling endpoints reveal a lot about your application, so follow these rules:

- The profiling server defaults to **localhost only**. It stays off the network unless you explicitly set `WithProfilingBindAddress("0.0.0.0")`.
- Piko groups the profiling endpoints under `/_piko/`, so a single reverse-proxy rule such as `deny /_piko/` blocks them all.
- Profiling endpoints expose internal application state. **Never expose them to untrusted networks in production.**
- For production diagnostics, enable profiling temporarily with localhost binding and use SSH tunnelling or `kubectl port-forward` to reach it.

## Build with optimisations on

When you enable profiling, Piko checks whether the build turned off compiler optimisations with `-l` or `-N` in `-gcflags`. If it finds them, Piko logs a warning, because an unoptimised binary produces misleading profiles. Functions that would normally be inlined appear as separate call sites, which skews the CPU and allocation figures.

For accurate profiles, build with the default optimisations:

```bash
go build ./cmd/main
```

Do not profile a binary built with the debug flags that a debugger set-up uses:

```bash
go build -gcflags="all=-N -l" ./cmd/main
```

## See also

- [CLI reference](../reference/cli.md) for the `piko profile` command and its flags.
- [How to set up production logging, metrics and alerts](deployment/monitoring.md) for always-on observability.
- [Bootstrap options reference](../reference/bootstrap-options.md) for `WithProfiling` and `WithGeneratorProfiling`.
