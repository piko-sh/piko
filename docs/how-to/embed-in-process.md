---
title: How to embed a Piko server in-process
description: Serve a Piko application from inside another Go program with SSRServer.Start, without a network listener.
nav:
  sidebar:
    section: "how-to"
    subsection: "operations"
    order: 120
---

# How to embed a Piko server in-process

`SSRServer.Run` opens a network listener, installs signal handlers and owns the process until shutdown. Some hosts need the application without any of that: a native shell that renders pages without a browser, a harness that drives requests through an `http.Handler`, or a tool that needs one page's HTML. `SSRServer.Start` builds the same server `Run` builds and returns an `http.Handler` instead of listening. This guide walks through the pattern. See the [SSR server API reference](../reference/ssr-server-api.md) for the full contract.

## Generate first, then start in production mode

In-process hosting targets production mode. Generate the project as usual:

```bash
go run ./cmd/generator/main.go all
```

The embedding binary must blank-import the generated `dist` package, as `cmd/main` does, so the compiled pages and actions register themselves.

## Start the server

```go
package main

import (
    "context"
    "net/http"

    "piko.sh/piko"
    _ "my-app/dist" // registers the compiled pages and actions
)

func startApp(ctx context.Context, appDir string) (piko.EmbeddedServer, http.Handler, error) {
    ssr := piko.New(
        piko.WithBaseDir(appDir), // absolute project root
    )
    handler, err := ssr.Start(ctx, piko.RunModeProd)
    if err != nil {
        ssr.Close()
        return nil, nil, err
    }
    return ssr, handler, nil
}
```

`Close` after any `Start` error is safe. When `Start` is refused because another server owns the process, the refused server has built nothing and touched no process-wide state, so `Close` on it does nothing and the server that is already running keeps running.

Program your host against the `piko.EmbeddedServer` interface rather than `*piko.SSRServer`. It holds the calls a host needs (`Start`, `Shutdown`, `ProfilingURL`, `DiagnosticSnapshot`, `BuildInfo`), and your tests can substitute their own server.

`Start` returns once the server is ready:

- the lifecycle components registered with `RegisterLifecycle` have started;
- the daemon is assembled;
- in `RunModeProd` and `RunModeDev`, the one-time initial tasks (theme and asset seeding) have finished, so `/theme.css` answers the very first request.

`Run` serves while those tasks run and only logs a failure. `Start` waits for them and returns their error, so startup takes longer as the asset count grows.

`Start` checks the `ctx` you pass before it begins and between its assembly steps. It also uses `ctx` to bound the lifecycle component starts and the wait for the initial tasks. If `ctx` ends, `Start` returns early with an error that wraps the cause. `Start` has then stopped any daemon it built, and you call `Close`.

The services `Start` builds are not tied to `ctx`. Ending `ctx` after `Start` has returned does not stop them.

A `ctx` that has already ended when the wait begins is reported even if the tasks have finished too. So a cancelled `Start` always fails.

You can also call `Shutdown` or `Close` from another goroutine while `Start` is running, for example on your own startup deadline. They end the `Start`, wait for it to return, and then tear down what it built.

`RunModeDevInterpreted` runs no initial tasks, so in that mode `Start` does not wait for theme seeding and `/theme.css` is not guaranteed on the first request.

`Start` opens no listener, installs no signal handlers and never calls `os.Exit`. Your program owns the process and its signals.

## Serve requests through the returned handler

Send every request to the handler `Start` returned. It is safe for concurrent use. It sets up the per-request carrier and extracts the trace context, exactly as the network server does.

Never use `GetHandler` in an embedder. It returns the raw router without that wrapping, so downstream code sees neither the trace context nor the development-mode flag. It remains only for Piko's own test harnesses.

## Shut down with a deadline

Call `Shutdown` with the time your host can spare:

```go
func stopApp(server piko.EmbeddedServer) error {
    ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
    defer cancel()
    return server.Shutdown(ctx)
}
```

`Shutdown` does the whole teardown, in order, within the context's deadline:

1. ends a `Start` that is still running and waits for it;
2. closes the request gate: from now on the handler answers every new request `503 Service Unavailable` with `Retry-After: 0` and the body `piko: server is shutting down`;
3. waits for the requests already admitted to return;
4. stops the daemon;
5. runs the process-wide cleanup (lifecycle components' `OnStop`, caches, the logger) with the time left;
6. frees the process, so another server may `Start`.

If the context ends first, `Shutdown` returns an error that wraps `piko.ErrShutdownIncomplete` and the context's cause, and the server keeps the process. Call `Shutdown` (or `Close`) again to finish: the steps already done are not repeated. A long-lived request, such as a server-sent event stream or a hijacked connection, keeps step 3 waiting until it returns, so close those streams first.

`Shutdown` is safe to call from several goroutines and more than once; once the teardown is complete it returns nil. After it, `Start` on the same server returns `piko.ErrServerClosed`.

`Close` does the same teardown with fixed ten-second limits for each step, and logs instead of returning an error. `Stop` only closes the request gate and stops the daemon; it remains for callers that drain requests themselves.

`Start` sets the shutdown drain delay to zero. The drain delay gives a load balancer time to deregister the instance, and `Run` defaults it to three seconds in production. In-process there is nothing to deregister, so the delay would only slow shutdown down. Pass `WithShutdownDrainDelay` if you want a delay anyway.

## Profiling, diagnostics and build identity

These calls are safe from any goroutine at any time, before `Start`, while it runs and after `Shutdown`:

- `ProfilingURL()` returns the pprof index URL (`http://<address>/_piko/debug/pprof/`) once the profiling server enabled with `WithProfiling` is listening, and an empty string otherwise. `ProfilingAddress()` returns the bare `host:port`, and `piko.ProfilingBasePath` is the path, so a host never builds it by hand.
- `DiagnosticSnapshot(ctx, request)` collects a snapshot from the monitoring collectors enabled with `WithMonitoring`. Before the container is built, or without monitoring, it returns an error wrapping `piko.ErrMonitoringUnavailable`. Because the server itself satisfies `debugging.MonitoringProvider`, you can hand it straight to `debugging.MonitoringHandler` before `Start`.
- `BuildInfo()` returns the release identifier (`WithReleaseID`, else the binary's VCS revision) and the piko version (`piko.Version`). `Release` is empty until the container is built.

## Set the base directory explicitly

Pass `WithBaseDir` with an absolute path. The embedding program's working directory is rarely the project root, and the base directory decides where Piko finds `.piko/`, the generated manifest and the source directories.

## One server per process

Piko keeps process-wide state: the shutdown manager, the frontend asset store and module HTML, the SRI flag, the logger, the OpenTelemetry propagator and the render caches. So:

- start one server at a time per process: a second server's `Start` is refused until the first has been shut down with `Shutdown` or `Close`, after which a new server may `Start`;
- call `Start` at most once per server, and not after `Run`, `Generate` or `Setup`;
- do not restart a server after `Shutdown` or `Close`: build a new one with `piko.New`.

A second `Start` on the same server returns an error wrapping `piko.ErrServerAlreadyStarted`, even when the first one failed. A second server's `Start` while another owns the process returns the same error; the process is claimed before anything is built, so that server builds nothing and is closed for good. A `Start` after `Run`, `Generate`, `Setup` or `RetireRelease` returns an error that wraps `piko.ErrServerAlreadyBuilt`, and those four calls are refused after `Start` in turn, with `piko.ErrServerAlreadyStarted`. A `Start` after `Shutdown` or `Close` returns `piko.ErrServerClosed`. Check for each with `errors.Is`.

A `Start` that fails before it has touched process-wide state (for example `RunModeDevInterpreted` without an interpreter provider) frees the process at once.

## Framework scripts revalidate

The framework scripts under `/_piko/dist/` keep the same URL across releases, and pages load them with an integrity hash. The server therefore sends them with `Cache-Control: public, no-cache`. A browser checks its copy with the ETag on each use, which costs a small `304 Not Modified` response when nothing has changed, and never runs an old copy that no longer matches the page.

## Development modes

`Start` also accepts `RunModeDev` and `RunModeDevInterpreted`. The daemon then subscribes to build notifications, and the teardown ends the subscription. For `RunModeDevInterpreted`, call `ssr.WithInterpreterProvider(...)` on the server before `Start`. That mode runs no initial tasks, so `Start` returns without waiting for theme seeding.

Hot reload in the browser streams server-sent events, which need a response writer that implements `http.Flusher` and a client that keeps the stream open. An embedder that wants development mode must provide such a streaming transport. Production mode needs none.

## See also

- [SSR server API](../reference/ssr-server-api.md) for every method and the states between them.
- [Lifecycle API](../reference/lifecycle-api.md) for components that start with the server.
- [How to register a lifecycle component](lifecycle.md) for the component pattern.
