---
title: How to write and run database migrations
description: Lay out migration files, run them on startup, write rollbacks, and handle checksum mismatches.
nav:
  sidebar:
    section: "how-to"
    subsection: "database"
    order: 10
---

# How to write and run database migrations

Piko's migration service applies SQL files in version order, records a checksum per applied file, and refuses to run if a previously applied file has changed on disk. This guide covers writing migrations, running them at startup and recovering when a checksum goes wrong.

## Lay out migration files

Migrations live under `db/migrations/` as paired `.up.sql` and `.down.sql` files, numbered for ordering:

```
db/
  schema.go
  migrations/
    001_initial.up.sql
    001_initial.down.sql
    002_add_comments.up.sql
    002_add_comments.down.sql
```

Every file name has a numeric version, an underscore, a non-empty descriptive name and then `.up.sql` or `.down.sql`, as in `{version}_{name}.up.sql`. The runner reads the leading digits as an `int64` version and orders files by it, so the descriptive name plays no part in the order. Use zero-padded integers (`001_initial`) or timestamps (`20260115_initial`), and keep to one scheme.

The runner skips files that do not match without reporting them. A name with no `_name` part, such as `20260115143000.up.sql`, and a name with a `T` before the underscore, such as `20260115T143000_init.up.sql`, both fail to match.

A minimal pair looks like this:

**`001_initial.up.sql`**:

```sql
CREATE TABLE tasks (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    title      TEXT NOT NULL,
    completed  INTEGER NOT NULL DEFAULT 0,
    created_at INTEGER NOT NULL
);

CREATE INDEX tasks_created_at_idx ON tasks (created_at DESC);
```

**`001_initial.down.sql`**:

```sql
DROP INDEX tasks_created_at_idx;
DROP TABLE tasks;
```

The down file is optional but recommended, because without one, rolling that version back returns a `db.NoDownMigrationError`.

## Embed migrations in the binary

Expose the migration folder from a package in `db/`, so the binary ships with its own schema. Embed the seed folder too if you use [seed data](#apply-seed-data):

**`db/schema.go`**:

```go
// Package db provides embedded database migrations.
package db

import "embed"

//go:embed migrations/*.sql
var Migrations embed.FS

//go:embed seeds/*.sql
var Seeds embed.FS
```

`go build` fails if an embed pattern matches no files, so leave out the `Seeds` lines until you have a seed file. The generator reports malformed SQL when it reads the migrations.

## Run migrations at startup

Apply `Up` before the server starts accepting traffic. The scaffolded `cmd/main/main.go` builds the server with `internal.NewServer`, so run the migrations above that call and pass the database registration in as an extra option:

```go
package main

import (
    "context"
    "database/sql"
    "fmt"
    "os"

    _ "modernc.org/sqlite"

    "piko.sh/piko"
    "piko.sh/piko/wdk/db"
    "piko.sh/piko/wdk/db/db_engine_sqlite"

    mydb "myapp/db"
    "myapp/internal"
)

func main() {
    database, err := sql.Open("sqlite", "file:./data/app.db")
    if err != nil {
        fmt.Fprintf(os.Stderr, "opening database: %v\n", err)
        os.Exit(1)
    }

    migrator, err := db.NewMigrator(db_engine_sqlite.SQLite(), database, mydb.Migrations, "migrations")
    if err != nil {
        fmt.Fprintf(os.Stderr, "creating migrator: %v\n", err)
        os.Exit(1)
    }

    applied, err := migrator.Up(context.Background())
    if err != nil {
        fmt.Fprintf(os.Stderr, "running migrations: %v\n", err)
        os.Exit(1)
    }
    fmt.Printf("applied %d migrations\n", applied)

    command := internal.RunModeDev
    if len(os.Args) > 1 {
        command = os.Args[1]
    }

    ssr := internal.NewServer(command,
        piko.WithDatabase("primary", &db.DatabaseRegistration{
            DB:           database,
            EngineConfig: db_engine_sqlite.SQLite(),
        }),
    )
    if err := ssr.Run(command); err != nil {
        fmt.Fprintf(os.Stderr, "piko: %v\n", err)
        os.Exit(1)
    }
}
```

`migrator.Up` returns the number of migrations it applied during the call. Log the number, or call `migrator.Status` afterwards for a record of each file.

### Let the registration build the migrator

Instead of calling `db.NewMigrator`, set `MigrationFS` on the registration and fetch the service with `db.GetMigrationService(name)` once the app has started. `MigrationDirectory` defaults to `migrations`, which matches the `//go:embed migrations/*.sql` layout above. When the filesystem has no `migrations` directory, Piko reads the migration files from its root instead, so `os.DirFS("db/migrations")` works without setting the field. Code generation reads the same `MigrationDirectory` from the registration's `QueryFS`, with the same `migrations` default. When the resolved directory holds no `.sql` files, Piko logs a warning at startup, because the service would otherwise apply nothing.

Piko runs migrations itself only for its own reserved databases (`db.DatabaseNameRegistry` and `db.DatabaseNameOrchestrator`). Your application's migrations run when you call `Up`.

## Choose the right dialect

Each engine config carries its migration dialect, so you choose the dialect by choosing the engine, for example `db_engine_postgres.Postgres()` or `db_engine_postgres.PostgresPgBouncer()`. To use a different dialect, set the `MigrationDialect` field on the engine config. The table shows each dialect and how it locks:

| Dialect | Lock style | Notes |
|---|---|---|
| `db.SQLiteDialect()` | None | SQLite has no advisory locks, so the dialect relies on SQLite allowing only one writer at a time. |
| `db.PostgresDialect()` | Advisory lock | Standard PostgreSQL deployments. Used by `Postgres()` and `TimescaleDB()`. |
| `db.PostgresPgBouncerDialect()` | Table-based lock | PostgreSQL behind PgBouncer in transaction mode, where advisory locks do not persist across queries. Used by `PostgresPgBouncer()`. |
| `db.MySQLDialect()` | `GET_LOCK()` | Used by `MySQL()` and `MariaDB()`. The lock key is scoped to the current database (`<database>.piko_migrations`), so migrations of different databases on one server do not wait for each other. |
| `db.MySQLDialectWithDSN(dsn)` | `GET_LOCK()` | Same as `MySQLDialect`, but it also reads `multiStatements=true` from the DSN, so seed files run whole in one call instead of statement by statement. Migrations are always split, so their progress can be recorded. Piko reads only that flag and does not link the MySQL driver. |
| `db.CockroachDBDialect()` | Table-based lock | CockroachDB has no advisory locks. Used by `CockroachDB()`. |
| `db.ClickHouseDialect()` | None | ClickHouse has no locks, so coordinate concurrent migrators outside the database. Used by `ClickHouse()`. |

The TimescaleDB engine (`db_engine_timescaledb.TimescaleDB()`) uses `db.PostgresDialect()`, and its migrations also recognise the TimescaleDB statements that cannot run in a transaction. A migration that creates a continuous aggregate with its data, meaning without `WITH NO DATA`, or calls `refresh_continuous_aggregate`, runs outside one automatically, with the same `piko_` tables and advisory lock. The same holds behind PgBouncer with `db.PostgresPgBouncerDialect()`.

## Roll forward and back

The migration service has four methods that move the schema forwards or backwards:

| Method | Signature | Use |
|---|---|---|
| `Up` | `Up(ctx) (int, error)` | Apply every pending migration. |
| `UpTo` | `UpTo(ctx, targetVersion int64) (int, error)` | Apply pending migrations up to and including the target version. |
| `Down` | `Down(ctx, steps int) (int, error)` | Roll back the last `steps` applied migrations. |
| `DownTo` | `DownTo(ctx, targetVersion int64) (int, error)` | Roll back applied migrations down to the target version, which stays applied. |

```go
migrator.Down(ctx, 1)         // Undo the most recent migration.
migrator.DownTo(ctx, int64(1)) // Roll back everything applied after version 1.
migrator.UpTo(ctx, int64(2))   // Apply pending migrations up to version 2.
```

The integer argument to `DownTo` and `UpTo` is the numeric prefix of the migration file name, so `001_initial.up.sql` is version `1`. Both rollback methods need a `.down.sql` for every version they touch.

## Inspect status

To see which migrations have run, call `Status`:

```go
status, err := migrator.Status(ctx)
for _, m := range status {
    fmt.Printf("%d %s applied=%v\n", m.Version, m.Filename, m.Applied)
}
```

`MigrationStatus` has `Name`, `Filename`, `Version` (`int64`), `Applied`, `AppliedAt`, `ChecksumMatch`, `HasDownMigration`, `Dirty` and `LastStatement`. `LastStatement` is a `*int` that is `nil` when no statement progress is recorded, and otherwise points at the index of the statement that was running when an earlier attempt failed. Use `Status` in a health probe or a command-line helper to report migration drift without querying the database yourself.

To check checksums without applying anything, call `migrator.Validate(ctx)`. It reads the applied rows, recomputes each file's checksum and returns an error if any file has changed, which makes it a useful check in CI.

## Skip the transaction wrapper

By default, Piko wraps each migration in `BEGIN` and `COMMIT`. Some statements, such as `CREATE INDEX CONCURRENTLY` on PostgreSQL and `VACUUM` on SQLite, refuse to run inside a transaction. Piko detects those two by itself, and for any other statement you can add `-- piko.migration(no_transaction: true)` above it to run the whole migration without a transaction:

```sql
-- piko.migration(no_transaction: true)
CREATE INDEX CONCURRENTLY tasks_completed_idx ON tasks (completed);
```

The directive applies to the whole file, and other migrations still run in transactions.

Some engines never wrap a migration in a transaction, because their DDL commits implicitly. MySQL and MariaDB commit around every DDL statement, CockroachDB does not make schema changes atomic with the rest of a transaction, and ClickHouse has no transactions. On MySQL, MariaDB and CockroachDB, each statement runs on its own and the history row records how far the migration got, so a migration that fails part-way stays dirty and resumes after its last completed statement (see below). Seeds still run in a transaction with their history row wherever the engine supports it.

## Lock acquisition mode

By default, the service that `db.NewMigrator` returns waits for the dialect lock. To fail straight away when another process is already migrating, pass `db.WithNonBlockingLock()`:

```go
migrator, err := db.NewMigrator(db_engine_sqlite.SQLite(), database, mydb.Migrations, "migrations",
    db.WithNonBlockingLock(),
)
if err != nil {
    return err
}

if _, err := migrator.Up(ctx); errors.Is(err, db.ErrLockNotAcquired) {
    // Another process holds the lock, so retry, exit or report it.
}
```

Use the non-blocking mode for short-lived command-line runs or sidecar containers, where retrying later is better than waiting.

## Recover from interrupted runs (dirty migrations)

If a process dies during a migration, its row in `piko_migrations` keeps `dirty` set, and `last_statement` points at the index of the statement that was running when the run died. On the next call to `Up`, the service finds the dirty row, matches it with the pending file and resumes from the next statement, so work that was already committed is not redone. When you retry the same migration after a temporary failure, you do not need to clean anything up.

If the dirty row does not match the next pending file, the run stops straight away with a dirty-migration error. This happens when the file is missing, when someone renumbered it, or when other pending versions come before it. The run then refuses to apply anything else until you resolve the mismatch.

Resuming is safe only when the statements the interrupted run completed are still the first statements of the file as the running version of Piko splits it. The history row therefore records the version of the statement splitter and a digest of the completed statements, in the `splitter_version` and `statements_hash` columns. When either no longer matches, for example because the file was edited or Piko splits it differently, the run stops instead of guessing. The error matches `db.DirtyMigrationError` with `errors.As` and carries the version and the last completed statement, so check which of the migration's statements ran and then correct the history row by hand.

## Fix a history table with missing columns

The `piko_migrations` table has nullable `splitter_version`, `statements_hash` and `rolling_back` columns, and `Up` expects all three. If one is missing, `Up` stops with an error that names the column and links to this section, and it leaves the database unchanged. Finish or roll back any dirty migration before you change the table.

On PostgreSQL and MariaDB, `ADD COLUMN IF NOT EXISTS` skips the columns that are already there, so one statement adds whichever ones are missing:

```sql
ALTER TABLE piko_migrations
    ADD COLUMN IF NOT EXISTS splitter_version INTEGER,
    ADD COLUMN IF NOT EXISTS statements_hash VARCHAR(64),
    ADD COLUMN IF NOT EXISTS rolling_back BOOLEAN;
```

SQLite and MySQL have no `IF NOT EXISTS` for columns, and adding a column that already exists fails. On these engines, list the existing columns first, with `PRAGMA table_info(piko_migrations);` on SQLite or `SHOW COLUMNS FROM piko_migrations;` on MySQL. Then add each missing column with its own statement. For example, this statement adds the `rolling_back` column:

```sql
ALTER TABLE piko_migrations ADD COLUMN rolling_back BOOLEAN;
```

The other two columns are added in the same way, as `splitter_version INTEGER` and `statements_hash VARCHAR(64)`. Adding a column changes neither the table name nor the recorded checksums, so no migration runs again.

## Keep the registry and orchestrator history apart

Piko's registry and orchestrator record their migrations in their own tables, `piko_registry_migrations` and `piko_orchestrator_migrations`, apart from your application's `piko_migrations`. When one of these tables has no applied migrations and `piko_migrations` records that subsystem's migrations as applied with matching checksums, Piko copies those records into the subsystem's table at start-up and runs none of the migrations again. If the subsystem shares a database with your application, delete its rows from `piko_migrations` after that start-up, because an application migration with the same version number otherwise fails its checksum check.

## Recover from a checksum mismatch

If you edit a migration file after it ran, `Up` returns `db.ChecksumMismatchError`, so that the recorded history cannot drift away from the files unnoticed. You can recover in one of three ways:

1. **Revert the edit.** This is the preferred option, because it keeps the history accurate, and you then add a new migration for the change.
2. **Add a new migration that describes the edit.** This keeps a record of every change.
3. **Update the recorded checksum by hand.** Do this only when the edit changes nothing the database runs, such as whitespace or comments, and you have checked the effects.

Never edit a migration file that has run in production without a conscious decision about which of the three paths applies.

Use `errors.As` to read the fields of typed migration errors, and `errors.Is(err, db.ErrLockNotAcquired)` for the lock error. See [Migration errors](../../reference/querier.md#migration-errors) for the full catalogue.

## Lifecycle hooks

To log, emit metrics or check the environment around a run, pass hook options to `db.NewMigrator`:

- `db.WithBeforeRun(hook)` runs before any migration.
- `db.WithBeforeMigration(hook)` runs before each migration.
- `db.WithAfterMigration(hook)` runs after each migration.
- `db.WithAfterRun(hook)` runs after the whole run.

A hook that returns an error stops the run:

```go
migrator, err := db.NewMigrator(db_engine_sqlite.SQLite(), database, mydb.Migrations, "migrations",
    db.WithBeforeMigration(func(ctx context.Context, hook db.MigrationHookContext) error {
        fmt.Printf("migrating %d %s\n", hook.Version, hook.Name)
        return nil
    }),
)
```

## Apply seed data

For reference data and fixtures, such as country lists, default roles and demo content, use the seed service rather than mixing `INSERT` statements into schema migrations. Seed files live in their own directory, usually `db/seeds/`, and use the same versioned names as migrations, such as `001_countries.sql` and `002_default_roles.sql`. The runner records applied versions in a `piko_seeds` table, so it runs each file at most once:

```go
seeds, err := db.NewSeeder(db_engine_sqlite.SQLite(), database, mydb.Seeds, "seeds")
if err != nil {
    panic(err)
}

if _, err := seeds.Apply(ctx); err != nil {
    panic(err)
}
```

`SeedService` has `Apply` and `Status`, and its status records follow the same shape as `MigrationStatus`. When you register seeds through `WithDatabase` by setting `SeedFS` on the registration, Piko creates the service for you, and you can get it with `db.GetSeedService(name)`.

Write seeds so that running them twice does no harm, using `INSERT ... ON CONFLICT DO NOTHING` or your engine's equivalent, so that rerunning a seed file during recovery stays safe even if the history table has lost its rows.

## Combine with a Lifecycle component

To run migrations when the server starts and close the database when it stops, wrap them in a [lifecycle component](../lifecycle.md) that implements `OnStart`, `OnStop` and `Name`:

```go
type DatabaseComponent struct {
    db       *sql.DB
    migrator db.MigrationService
}

func (c *DatabaseComponent) OnStart(ctx context.Context) error {
    _, err := c.migrator.Up(ctx)
    return err
}

func (c *DatabaseComponent) OnStop(ctx context.Context) error {
    return c.db.Close()
}

func (c *DatabaseComponent) Name() string {
    return "database"
}
```

Register it with `ssr.RegisterLifecycle(&DatabaseComponent{...})` before `ssr.Run`. This keeps database start-up and shutdown in one place, next to its health probe (see [how to add a custom health probe](../health-checks.md)).

## See also

- [Querier reference](../../reference/querier.md) for the migration service API and errors.
- [How to write type-safe database queries](queries.md) for the queries that run against this schema.
- [How to swap database engines](swapping-engines.md) for changing the engine and dialect.
- [How to register a lifecycle component](../lifecycle.md) for running migrations as a managed lifecycle component.
- Scenarios: [022 SQLite](../../../examples/scenarios/022_database_sqlite/), [023 MySQL](../../../examples/scenarios/023_database_mysql/), [024 PostgreSQL](../../../examples/scenarios/024_database_postgres/).
