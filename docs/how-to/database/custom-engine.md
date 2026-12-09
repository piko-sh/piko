---
title: How to plug in a custom database engine
description: Generate Go for a custom database client and run migrations and seeds through its executors.
nav:
  sidebar:
    section: "how-to"
    subsection: "database"
    order: 50
---

# How to plug in a custom database engine

Use a custom engine when you need to generate Go for a database or client outside Piko's
built-in engines. This guide connects a Seagull dialect and emitter to Piko and shows
how to run migrations and seeds through an application-owned client. If the engine you
need is built in, follow [How to swap database engines](swapping-engines.md).

## Configure the engine

Bring a `dialect.Dialect` for your SQL and an emitter that generates code for your
client. The [Seagull external engine guide][seagull-engine] explains how to build both.
The [Seagull example][example] uses `minibq`, a small dialect inspired by GoogleSQL,
and an emitter that generates methods against a client interface.

Pass the dialect and emitter to `NewEngine` from `piko.sh/piko/wdk/db/db_provider_seagull`.
For a client you manage yourself, leave the `database/sql` driver name empty. Use a
zero `db.DialectConfig` unless you need to pass settings such as `HistoryTable` to a
migration executor. The factories in this example are needed only if you plan to run
migrations or seeds through the client.

```go
engine := db_provider_seagull.NewEngine(customDialect, "", db.DialectConfig{},
    db_provider_seagull.WithEmitter(customEmitter),
    db_provider_seagull.WithMigrationExecutor(buildMigrationExecutor),
    db_provider_seagull.WithSeedExecutor(buildSeedExecutor),
)
```

## Register the query files and generate Go

Place annotated queries under `db/analytics/queries/` and the migrations that describe
their schema under `db/analytics/migrations/`. Use Piko's `piko.query` annotations, as
shown in [How to write type-safe database queries](queries.md).

Register the files and engine in your generator's `piko.New` call.

```go
server := piko.New(
    piko.WithDatabase("analytics", &db.DatabaseRegistration{
        QueryFS:                  os.DirFS("db/analytics"),
        GeneratedOutputDirectory: "db/analytics/generated",
        GeneratedPackageName:     "analytics",
        EngineConfig:             engine,
    }),
)
```

In a scaffolded project, run `go run ./cmd/generator/main.go sql`. You can also call
`server.Generate(ctx, piko.GenerateModeSQL)` directly. The emitter writes the package
under `db/analytics/generated/`. Pass your client or its adapter to the generated code
using the API your emitter provides.

Leave connection settings, replicas, `MigrationFS` and `SeedFS` unset for a registration
that only generates code. The generator reads schema migrations from `QueryFS`.
Piko skips opening a connection for this registration. Connection and service lookups
report that the registration only generates code.

## Run migrations and seeds through your client

`buildMigrationExecutor` returns a Seagull `migrate.ExecutorPort`, and
`buildSeedExecutor` returns a `migrate.SeedExecutorPort`. Piko calls each factory with
the engine's `db.DialectConfig` when building its service. The application owns the
client and closes it when all executor calls have finished.

With the corresponding factories installed, pass nil for the connection pool when
creating each service. Use the directory paths relative to the supplied filesystem.

```go
files := os.DirFS("db/analytics")
migrator, err := db.NewMigrator(engine, nil, files, "migrations")
if err != nil {
    return err
}
if _, err := migrator.Up(ctx); err != nil {
    return err
}

seeder, err := db.NewSeeder(engine, nil, files, "seeds")
if err != nil {
    return err
}
_, err = seeder.Apply(ctx)
return err
```

Run this from your application or a migration command that owns the client. Piko's
connection registry, health probes and automatic migrations for its internal services
use `database/sql`.

[seagull-engine]: https://github.com/piko-sh/seagull/blob/master/docs/how-to/external-engine.md
[example]: https://github.com/piko-sh/seagull/tree/master/tests/externalengine
