---
title: SSR server API
description: The SSRServer methods that build, run, embed and tear down a Piko server, and the states between them.
nav:
  sidebar:
    section: "reference"
    subsection: "bootstrap"
    order: 60
---

# SSR server API

`piko.New` returns an `*SSRServer`. Its methods build the project, run it behind a network listener or serve it in-process, and tear it down. This page documents those methods and the order they may be called in. For a task recipe see [How to embed a Piko server in-process](../how-to/embed-in-process.md). Source file: [`piko.go`](https://github.com/piko-sh/piko/blob/master/piko.go).

## Methods

| Method | Behaviour |
|---|---|
| `Generate(ctx context.Context, runMode string) error` | Builds the project for a generate mode (`all`, `manifest`, `assets`, `sql`). In `dev-i` mode it instead builds the daemon, without starting it, so `GetHandler` can serve. |
| `Run(runMode string) error` | Builds the server for a run mode and serves it behind a network listener, with signal handling, until shutdown. |
| `Start(ctx context.Context, runMode string) (http.Handler, error)` | Builds and starts the server for a run mode and returns a handler that serves it in-process. It opens no listener, installs no signal handlers and never calls `os.Exit`. |
| `Setup() error` | Bootstraps the configuration and the container without building a daemon, for access to services in tests. A server that has been set up can no longer `Start`. |
| `Shutdown(ctx context.Context) error` | Tears down a server brought up with `Start` within `ctx`'s deadline: ends a running `Start`, closes the request gate (new requests get `503`), waits for in-flight requests, stops the daemon, runs the shutdown hooks with the time left and frees the process for another server. If `ctx` ends first it returns an error wrapping `piko.ErrShutdownIncomplete` and the cause, keeps the process, and a later call finishes the remaining steps. Safe to call concurrently and more than once; nil once the teardown is complete. On a server that never touched process-wide state it only marks the server closed. |
| `Stop() error` | Closes the request gate `Start` set up, without waiting for in-flight requests, and gracefully shuts down the daemon built by `Run`, `Start` or `Generate`, within 10 seconds. Each daemon is stopped once: concurrent and later calls wait for that stop and return its result. Returns nil when no daemon was built. If `Start` is still running, `Stop` ends it and waits for it to return first. |
| `Close()` | `Shutdown` with fixed limits, logging instead of returning: ends a `Start` that is still running and waits for it, closes the request gate and waits up to 10 seconds for in-flight requests, stops the daemon `Start` built if `Stop` has not (10 seconds), runs every registered shutdown hook once (lifecycle components, caches, the logger, the application context) with its own 10 second limit, resets the shutdown manager and frees the process. On a server that never touched process-wide state, such as one whose `Start` was refused, it touches none. Safe to call more than once. |
| `ProfilingURL() string` | The pprof index URL, `"http://" + ProfilingAddress() + piko.ProfilingBasePath`, or empty while no profiling server is listening. |
| `ProfilingAddress() string` | The `host:port` the profiling server enabled with `WithProfiling` bound to, or empty. It starts while `Start` or `Run` builds the daemon. |
| `DiagnosticSnapshot(ctx, DiagnosticRequest) (DiagnosticSnapshot, error)` | A snapshot of the monitoring collectors. Returns an error wrapping `piko.ErrMonitoringUnavailable` without `WithMonitoring` or before the container is built. |
| `BuildInfo() BuildInfo` | `Release` (the `WithReleaseID` value, else the VCS revision, else `unversioned`; empty until the container is built) and `PikoVersion` (`piko.Version`). After setup it also reports the selected `CoreVariant` and `FrameworkAssets`. Each bundle includes its embedded path, stable and immutable URLs, variant, SHA-256 and browser integrity value. |
| `GetHandler() http.Handler` | Returns the raw router, or nil before a daemon is built. For Piko's own test harnesses only. |

`ProfilingURL`, `ProfilingAddress`, `DiagnosticSnapshot` and `BuildInfo` are safe to call from any goroutine at any time, including while `Start` runs.

## `EmbeddedServer`

```go
type EmbeddedServer interface {
    Start(ctx context.Context, runMode string) (http.Handler, error)
    Shutdown(ctx context.Context) error
    ProfilingURL() string
    ProfilingAddress() string
    DiagnosticSnapshot(ctx context.Context, request DiagnosticRequest) (DiagnosticSnapshot, error)
    BuildInfo() BuildInfo
}
```

`*SSRServer` implements it. A host that embeds Piko programs against this interface, so it depends on the lifecycle and not on the server's internals, and its tests can supply their own implementation.

| Name | Value |
|---|---|
| `piko.ProfilingBasePath` | `"/_piko/debug/pprof/"` |
| `piko.ErrServerClosed` | `Start` after `Shutdown` or `Close`, or after a `Start` refused because another server owned the process |
| `piko.ErrShutdownIncomplete` | `Shutdown`'s context ended before the teardown finished |

The run modes are `piko.RunModeProd` (`"prod"`), `piko.RunModeDev` (`"dev"`) and `piko.RunModeDevInterpreted` (`"dev-i"`). For `dev-i`, call `ssr.WithInterpreterProvider(...)` on the server before `Start`, `Run` or `Generate`. It is a method on the server, not an option for `piko.New`.

## `Run` and `Start` compared

| Step | `Run` | `Start` |
|---|---|---|
| Configuration bootstrap, crash output, development frontend modules, global setup | yes | yes |
| Lifecycle health probes and shutdown hooks registered | yes | yes |
| SIGINT and SIGTERM listener, and `os.Exit` | yes | no |
| Lifecycle components started | yes | yes |
| Startup banner and bound-address callbacks | yes | no |
| Daemon assembled | yes | yes |
| Main, health and TLS-redirect servers | yes | no |
| Watch mode turned off in production | yes | yes |
| Build-notification subscription in development | yes | yes, until `Shutdown`, `Stop` or `Close` |
| Request gate (503 once teardown begins) | no; `http.Server.Shutdown` drains | yes |
| Initial tasks (theme and asset seeding) | served while they run; a failure is logged | awaited in `prod` and `dev`, and a failure is returned; `dev-i` runs none, so nothing is awaited |
| A panic during startup | shutdown hooks run, then `os.Exit(1)` | shutdown hooks run, then it is returned as an error |
| Shutdown drain delay | three seconds in production | zero, unless `WithShutdownDrainDelay` sets it |

## The handler `Start` returns

The handler wraps the final router with the per-request carrier and the trace-context extraction the network server applies. Downstream code sees `OtelExtracted` set, and `DevelopmentMode` following the run mode. It is safe for concurrent use.

`GetHandler` returns the router without that wrapping; `RealIPMiddleware` backfills a bare carrier with neither flag set. Embedders must use the handler `Start` returns.

## Errors from `Start`

`Start` returns an error when:

- `runMode` is not a run mode;
- `ctx` has already ended when `Start` is called;
- `Start` already ran on this server, whether it succeeded or failed;
- another server in the same process has been started and not closed;
- `Run`, `Generate`, `Setup` or `RetireRelease` was already called on the server;
- configuration bootstrap or daemon assembly fails;
- `Shutdown` or `Close` was already called on the server, or an earlier `Start` was refused for another server (`piko.ErrServerClosed`);
- `ctx` ends, or `Shutdown`, `Close` or `Stop` is called, between the assembly steps;
- a lifecycle component fails to start, after the shutdown hooks have run, as in `Run`;
- a panic occurs during startup, after the shutdown hooks have run;
- an initial task fails, or `ctx` ends before the initial tasks finish. `Start` has then already stopped the daemon it built.

When `ctx` ends, the error wraps its cause, so `errors.Is` finds the cause you passed to `context.WithCancelCause`. A `ctx` that has already ended when the wait for the initial tasks begins is reported even if the tasks have finished too. This holds in every run mode.

`ctx` is checked before each step, and it bounds the lifecycle component starts and the wait for the initial tasks. Building the container and the daemon cannot be interrupted. `Start` notices an ended `ctx` once that step is done.

Refusals wrap `piko.ErrServerAlreadyStarted` (a server that `Start` has already been called on, or another started server in the process), `piko.ErrServerAlreadyBuilt` (a server that `Run`, `Generate`, `Setup` or `RetireRelease` has built) or `piko.ErrServerClosed`. The process is claimed before anything is built, so a `Start` refused for another server builds nothing, touches no process-wide state and leaves its server closed. `Close` or `Shutdown` after any `Start` error is safe: on a server that never touched process-wide state they do nothing to it, so the server that owns the process keeps serving. A `Start` that fails before touching that state frees the process at once; after a later failure, call `Close` or `Shutdown` to free it. The shutdown hooks run only once, even when `Start` already ran them.

In `dev-i` mode the daemon runs no initial tasks, so `Start` returns without waiting for theme seeding and `/theme.css` is not guaranteed on the first request.

## States

| State | Reached by | Allowed next |
|---|---|---|
| new | `piko.New` | `Generate`, `Run`, `Start`, `Setup`, `RetireRelease` |
| generated | `Generate` in a generate mode | `Generate`, `Setup`, `Run`, `RetireRelease`, `Close` |
| set up | `Setup` | `Generate`, `Setup`, `Run`, `RetireRelease`, `Close` |
| daemon built | `Generate` in `dev-i` mode | `GetHandler`, `Generate` again to rebuild, `Stop`, `Close` |
| serving on the network | `Run` | a shutdown signal, which runs the hooks and exits the process |
| starting | `Start`, until it returns | `Shutdown`, `Stop` or `Close`, which end the start and wait for it |
| serving in-process | `Start` | requests through the returned handler, then `Shutdown` |
| start failed | `Start` returning an error that is not a refusal | `Shutdown` or `Close` |
| stopped | `Stop` | `Shutdown` or `Close` |
| shutting down | `Shutdown` whose context ended (`ErrShutdownIncomplete`) | `Shutdown` or `Close` again, which finish the remaining steps |
| closed | `Shutdown` or `Close`, or a `Start` refused for another server | nothing: `Start` returns `piko.ErrServerClosed` |

`Start` is refused after any earlier `Start`, successful or not, and once `Run`, `Generate`, `Setup` or `RetireRelease` has been called. Those four are refused after `Start` in turn, with `piko.ErrServerAlreadyStarted`. A `Start` after one of them is refused with `piko.ErrServerAlreadyBuilt`. Piko keeps process-wide state (the shutdown manager, the frontend asset store and module HTML, the SRI flag, the logger, the OpenTelemetry propagator and the render caches), so only one server may be started per process. A second server's `Start` is refused with `piko.ErrServerAlreadyStarted` until the first is torn down with `Shutdown` or `Close`; a new server may then `Start`.

## Teardown after `Start`

Call `Shutdown` with a deadline. In order it:

1. ends a `Start` that is still running and waits for it to return;
2. closes the request gate. Every new request through the handler is answered `503 Service Unavailable` with `Retry-After: 0` and the body `piko: server is shutting down`, so no request reaches a daemon that is being stopped;
3. waits for the requests already admitted to return. A long-lived request (an event stream, a hijacked connection) keeps this step waiting, so end those first;
4. stops the daemon, bounded by the deadline. This ends the development build-notification subscription;
5. runs the shutdown hooks (lifecycle components, caches, the logger) with the time left, and resets the shutdown manager;
6. frees the process for another server.

When the deadline passes first, `Shutdown` returns `errors.Join(piko.ErrShutdownIncomplete, cause)` and keeps the process. A later `Shutdown` or `Close` resumes at the first step not done; shutdown hooks the deadline skipped are not run again. A daemon that fails to stop for another reason is reported, and the teardown still completes.

`Close` performs the same steps with a 10 second limit for each of the drain, the daemon stop and the hooks. `Stop` performs only steps 2 (without waiting) and 4, within 10 seconds.

`Start` sets the shutdown drain delay to zero. The delay, three seconds by default under `Run` in production, exists for load balancers; in-process it would only delay the stop. Pass `piko.WithShutdownDrainDelay` to set another value. The option is applied in whole seconds.

## Caching of framework scripts

Full pages use content-addressed framework scripts by default. The core script, module preloads and import map resolve to the same URL. The 16 hexadecimal characters in the filename identify the uncompressed bundle's SHA-256 digest. The integrity attribute carries the SHA-384 hash of the same bytes. Immutable URLs receive `Cache-Control: public, max-age=31536000, immutable`. Both embedded variants remain accessible by hash after the server changes its selected variant.

Compiled components import stable specifiers under `/_piko/dist/`. The import map resolves those specifiers to the selected bundles, including when `WithDistServePath` sets a different distribution mount. Piko’s default CSP authorises the exact import-map bytes with a SHA-256 hash. A custom policy can authorise the map by using the CSP builder’s request-token source. Strict CSP adds the request nonce to the map and the framework's loading tags. Partial responses inherit the containing document's map.

Hosts with their own module loader can select `piko.WithFrameworkURLs(piko.Stable)`. Pages then load stable specifiers directly. Those URLs receive `Cache-Control: public, no-cache` and an ETag for revalidation.
