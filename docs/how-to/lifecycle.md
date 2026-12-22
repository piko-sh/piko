---
title: How to register a lifecycle component
description: Run code during Piko startup and shutdown by implementing LifecycleComponent.
nav:
  sidebar:
    section: "how-to"
    subsection: "lifecycle"
    order: 10
---

# How to register a lifecycle component

A lifecycle component runs code during Piko's managed start-up and graceful shutdown. Use one for resources that need to open and close cleanly, such as database connections, message-queue workers and background goroutines. This guide walks through the pattern, and the [lifecycle API reference](../reference/lifecycle-api.md) describes each interface in full.

The following diagram shows the states a single component moves through:

<p align="center">
  <img src="../diagrams/lifecycle-states.svg"
       alt="State machine for a single lifecycle component. From registered, the Run call transitions to starting where OnStart executes. A nil return moves the component to running. SIGTERM transitions to stopping where OnStop executes, then to stopped. An error return from OnStart unwinds via an error path that triggers rollback and exit."
       width="760"/>
</p>

## Implement the interface

A lifecycle component is any type that implements `LifecycleComponent`, which needs a `Name`, an `OnStart` and an `OnStop` method. This example opens a PostgreSQL connection pool:

```go
package components

import (
    "context"
    "database/sql"
    "fmt"

    _ "github.com/jackc/pgx/v5/stdlib"
)

type PostgresComponent struct {
    db      *sql.DB
    connStr string
}

func NewPostgresComponent(connStr string) *PostgresComponent {
    return &PostgresComponent{connStr: connStr}
}

func (c *PostgresComponent) Name() string {
    return "postgres"
}

func (c *PostgresComponent) OnStart(ctx context.Context) error {
    db, err := sql.Open("pgx", c.connStr)
    if err != nil {
        return fmt.Errorf("connecting to postgres: %w", err)
    }

    if err := db.PingContext(ctx); err != nil {
        return fmt.Errorf("pinging postgres: %w", err)
    }

    c.db = db
    return nil
}

func (c *PostgresComponent) OnStop(ctx context.Context) error {
    if c.db == nil {
        return nil
    }
    return c.db.Close()
}

func (c *PostgresComponent) DB() *sql.DB {
    return c.db
}
```

The `OnStart` context carries a 30-second timeout by default. Return a non-nil error to stop the server from starting. Piko then runs `OnStop` on every registered component, including any that had not started yet, so make `OnStop` safe to call when `OnStart` never ran, as the `c.db == nil` check above does.

## Register with the server

After you create the server, register the component with `RegisterLifecycle`:

```go
postgres := components.NewPostgresComponent(os.Getenv("POSTGRES_URL"))

ssr := piko.New()
ssr.RegisterLifecycle(postgres)
```

Components start in the order you register them and stop in the reverse order.

## Extend the startup timeout

A component that needs longer than 30 seconds to start, such as one that ingests documents or runs large migrations, can implement `LifecycleStartTimeout` to set its own limit:

```go
func (c *DocumentIngestComponent) StartTimeout() time.Duration {
    return 5 * time.Minute
}
```

## Expose a custom health probe

A component that also implements `LifecycleHealthProbe` adds its state to the `/live` and `/ready` endpoints. Add a `Check` method, importing `time` and `piko.sh/piko`:

```go
func (c *PostgresComponent) Check(ctx context.Context, checkType piko.HealthCheckType) piko.HealthStatus {
    start := time.Now()
    err := c.db.PingContext(ctx)

    state := piko.HealthStateHealthy
    message := "postgres connection OK"
    if err != nil {
        state = piko.HealthStateUnhealthy
        message = fmt.Sprintf("postgres connection failed: %v", err)
    }

    return piko.HealthStatus{
        Name:      c.Name(),
        State:     state,
        Message:   message,
        Timestamp: time.Now(),
        Duration:  time.Since(start).String(),
    }
}
```

When you register a component that implements both `LifecycleComponent` and `LifecycleHealthProbe`, Piko registers it as a health probe as well, so you do not need to call `WithCustomHealthProbe` for it.

## Avoid goroutine leaks

If `OnStart` starts background goroutines, give them their own context and cancel it from `OnStop`, because the `OnStart` context ends as soon as start-up finishes:

```go
type WorkerComponent struct {
    cancel context.CancelFunc
    done   chan struct{}
}

func (c *WorkerComponent) OnStart(ctx context.Context) error {
    runCtx, cancel := context.WithCancel(context.Background())
    c.cancel = cancel
    c.done = make(chan struct{})

    go func() {
        defer close(c.done)
        c.run(runCtx)
    }()

    return nil
}

func (c *WorkerComponent) OnStop(ctx context.Context) error {
    c.cancel()
    select {
    case <-c.done:
        return nil
    case <-ctx.Done():
        return ctx.Err()
    }
}
```

The `OnStop` context carries the shutdown timeout, so return its error if the worker does not stop in time, and Piko logs the error and carries on shutting down.

## See also

- [Lifecycle API reference](../reference/lifecycle-api.md).
- [How to add a custom health probe](health-checks.md) for contributing custom probes.
- [Bootstrap options reference](../reference/bootstrap-options.md) for `WithShutdownDrainDelay` and other shutdown knobs.
- [How to embed a Piko server in-process](embed-in-process.md) for starting components with `Start` instead of `Run`.
- [SSR server API](../reference/ssr-server-api.md) for the order of `Start`, `Stop` and `Close`.
