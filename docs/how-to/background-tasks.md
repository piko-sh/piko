---
title: How to run background tasks
description: Patterns for one-shot startup work, periodic jobs, and post-request follow-ups using lifecycle components and the clock facade.
nav:
  sidebar:
    section: "how-to"
    subsection: "lifecycle"
    order: 20
---

# How to run background tasks

Piko has no built-in job queue, so this guide combines the lifecycle and clock facades with ordinary goroutines to run one-shot startup work, periodic jobs and follow-up work after a request.

## Run a one-shot task at startup

To run work once when the server starts, put it inside the `OnStart` method of a lifecycle component. Piko calls `OnStart` once during managed startup, before it serves traffic, and stops the boot if the method returns an error:

```go
package components

import "context"

type WarmCacheComponent struct{ store CacheStore }

func (c *WarmCacheComponent) Name() string { return "warm-cache" }

func (c *WarmCacheComponent) OnStart(ctx context.Context) error {
    return c.store.Prefetch(ctx, popularKeys())
}

func (c *WarmCacheComponent) OnStop(ctx context.Context) error { return nil }
```

Then register the component on the server at bootstrap:

```go
ssr := piko.New()
ssr.RegisterLifecycle(&components.WarmCacheComponent{store: store})
```

[How to register a lifecycle component](lifecycle.md) covers the full interface, the start timeout and health probes.

## Run a periodic task

To repeat a job on a schedule, start a goroutine in `OnStart` that waits on a `clock.Ticker`, and cancel it from `OnStop` so that shutdown is clean. Take the clock from the `clock` facade rather than calling `time.NewTicker` directly, because tests can then advance virtual time:

```go
package components

import (
    "context"
    "time"

    "piko.sh/piko/wdk/clock"
)

type NightlyReport struct {
    clock  clock.Clock
    cancel context.CancelFunc
    done   chan struct{}
}

func (c *NightlyReport) Name() string { return "nightly-report" }

func (c *NightlyReport) OnStart(ctx context.Context) error {
    runCtx, cancel := context.WithCancelCause(context.Background())
    c.cancel = func() { cancel(context.Canceled) }
    c.done = make(chan struct{})

    ticker := c.clock.NewTicker(1 * time.Hour)
    go func() {
        defer close(c.done)
        defer ticker.Stop()
        for {
            select {
            case <-runCtx.Done():
                return
            case <-ticker.C():
                c.runOnce(runCtx)
            }
        }
    }()
    return nil
}

func (c *NightlyReport) OnStop(ctx context.Context) error {
    c.cancel()
    select {
    case <-c.done:
        return nil
    case <-ctx.Done():
        return ctx.Err()
    }
}

func (c *NightlyReport) runOnce(ctx context.Context) { /* report */ }
```

For a schedule such as "every Tuesday at 03:00", check `c.clock.Now()` inside `runOnce` and skip the run when the wall clock does not match, because `wdk/` has no cron parser. If you would rather schedule the job outside the application, point a system cron job at an authenticated action endpoint.

## Defer work after a request returns

Some follow-up work is best-effort, such as analytics, audit logs or cache priming. When the action's response can ship straight away, start a goroutine with a fresh context that outlives the request. Do not pass the request context itself, because Piko cancels it as soon as it writes the response:

```go
package main

import (
    "context"
    "errors"
    "time"

    "piko.sh/piko"
    "piko.sh/piko/wdk/logger"
)

type RegisterInput struct {
    Email  string `json:"email"`
    UserID string `json:"userId"`
}

type RegisterResponse struct {
    OK bool `json:"ok"`
}

type RegisterAction struct {
    piko.ActionMetadata
    users     UserStore
    analytics AnalyticsRecorder
    log       *logger.Logger
}

func (a *RegisterAction) Call(input RegisterInput) (RegisterResponse, error) {
    ctx := a.Ctx()
    if err := a.users.Create(ctx, input); err != nil {
        return RegisterResponse{}, err
    }

    bgCtx, cancel := context.WithTimeoutCause(
        context.WithoutCancel(ctx),
        30*time.Second,
        errors.New("register: post-response work timed out"),
    )
    go func() {
        defer cancel()
        runCtx, log := logger.From(bgCtx, a.log)
        if err := a.analytics.Record(runCtx, "user_registered", input.UserID); err != nil {
            log.Warn(runCtx, "post-response analytics failed", logger.Error(err))
        }
    }()

    return RegisterResponse{OK: true}, nil
}
```

`context.WithoutCancel(ctx)` keeps request values such as the request ID and locale without inheriting the cancellation, so add a timeout with a cause to stop the goroutine from running forever. Then use the context that `logger.From(ctx, log)` returns, so that log lines carry the request values.

This pattern has no retry and stops when the process stops. For work that must survive a restart, such as email batches, uploads or calls to unreliable third-party APIs, run a lifecycle-managed worker that polls a table or queue you own.

## See also

The following pages cover the pieces this guide combines:

- [How to register a lifecycle component](lifecycle.md) for `OnStart` and `OnStop` mechanics.
- [Lifecycle API reference](../reference/lifecycle-api.md) for the interfaces.
- [How to embed a Piko server in-process](embed-in-process.md) for running workers inside another Go program.
- [SSR server API](../reference/ssr-server-api.md) for the order of `Start`, `Stop` and `Close`.
- [Clock API reference](../reference/clock-api.md) for `Clock`, `Ticker`, and the mock used in tests.
- [How to send notifications](notifications.md) for sending out-of-band messages from a background worker.
- [How to write email templates](email-templates.md) for rendering the messages those workers send.
