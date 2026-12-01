---
title: How to swap database engines
description: Change between SQLite, PostgreSQL, MySQL, MariaDB, CockroachDB, TimescaleDB, DuckDB and ClickHouse without touching application code.
nav:
  sidebar:
    section: "how-to"
    subsection: "database"
    order: 30
---

# How to swap database engines

Piko supports SQLite, PostgreSQL, MySQL, MariaDB, CockroachDB, TimescaleDB, DuckDB and ClickHouse through swappable engine configs. A project picks its engine when it creates the server, and the generator, migrator and queries adapt to that engine's SQL dialect. This guide covers what changes between engines and how to move a project from one to another.

## What stays the same

Changing engine leaves these parts of a project untouched:

- The `piko.query(...)` headers in `db/queries/*.sql`, such as `-- piko.query(GetUser, one)`, although the SQL beneath them may need changes (see [Adjust the SQL](#adjust-the-sql)).
- The generated `Queries` struct and the names of its methods.
- Call sites in actions and partials, so `queries.ListTasks(ctx)` looks the same whatever the engine.
- The `MigrationService` API.

## What changes

These parts change when you switch engine:

| Area | Effect of changing engine |
|---|---|
| SQL dialect in queries and migrations | Small syntax differences in placeholders, data types, `RETURNING` support and upsert syntax. Column types can also change the Go types of generated fields. |
| Engine config import | Swap `db_engine_sqlite.SQLite()` for the target's config constructor, such as `db_engine_postgres.Postgres()`. |
| Engine passed to `db.NewMigrator` | Swap `db_engine_sqlite.SQLite()` for the target's constructor, which carries its migration dialect. |
| Driver import | Swap `modernc.org/sqlite` for the target's driver, such as `github.com/jackc/pgx/v5/stdlib` or `github.com/go-sql-driver/mysql`. |
| DSN format | Each driver has its own connection string format. |

## Engine catalogue

Each engine has its own import, constructor, migration dialect and usual driver:

| Engine | Import | Constructor | Dialect | Driver (typical) |
|---|---|---|---|---|
| SQLite | `piko.sh/piko/wdk/db/db_engine_sqlite` | `db_engine_sqlite.SQLite()` | `db.SQLiteDialect()` | `modernc.org/sqlite` (pure Go) or `github.com/mattn/go-sqlite3` (CGO) |
| PostgreSQL | `piko.sh/piko/wdk/db/db_engine_postgres` | `db_engine_postgres.Postgres()` | `db.PostgresDialect()` | `github.com/jackc/pgx/v5/stdlib` |
| PostgreSQL (PgBouncer) | `piko.sh/piko/wdk/db/db_engine_postgres` | `db_engine_postgres.PostgresPgBouncer()` | `db.PostgresPgBouncerDialect()` | `github.com/jackc/pgx/v5/stdlib` |
| MySQL | `piko.sh/piko/wdk/db/db_engine_mysql` | `db_engine_mysql.MySQL()` | `db.MySQLDialect()` or `db.MySQLDialectWithDSN(dsn)` | `github.com/go-sql-driver/mysql` |
| MariaDB | `piko.sh/piko/wdk/db/db_engine_mariadb` | `db_engine_mariadb.MariaDB()` | `db.MySQLDialect()` | `github.com/go-sql-driver/mysql` |
| CockroachDB | `piko.sh/piko/wdk/db/db_engine_cockroachdb` | `db_engine_cockroachdb.CockroachDB()` | `db.CockroachDBDialect()`, with a table lock, because CockroachDB has no advisory locks | `github.com/jackc/pgx/v5/stdlib` |
| TimescaleDB | `piko.sh/piko/wdk/db/db_engine_timescaledb` | `db_engine_timescaledb.TimescaleDB()` | `db.PostgresDialect()`, with PostgreSQL's transactions and advisory lock, except that a migration that creates or refreshes a continuous aggregate runs outside a transaction | `github.com/jackc/pgx/v5/stdlib` |
| DuckDB | `piko.sh/piko/wdk/db/db_engine_duckdb` | `db_engine_duckdb.DuckDB()` | None. Piko only generates code for DuckDB and has no migration support for it, so do not point a `MigrationService` at a DuckDB connection, and apply the schema yourself. | `github.com/duckdb/duckdb-go/v2` |
| ClickHouse | `piko.sh/piko/wdk/db/db_engine_clickhouse` | `db_engine_clickhouse.ClickHouse()` | `db.ClickHouseDialect()`, which takes no lock and runs without transactions, so coordinate concurrent migrators outside the database, for example through a CI lock or a deployment gate. | `github.com/ClickHouse/clickhouse-go/v2` |

Use `db_engine_postgres.PostgresPgBouncer()` when your application talks to PostgreSQL through PgBouncer in transaction-pooling mode. It avoids advisory locks, which do not survive across pooled queries, and uses a table-based migration lock instead. `db_engine_mariadb.MariaDB()` is a variant of the MySQL engine that also knows MariaDB's own functions and its `RETURNING` support.

## Example: swap SQLite to PostgreSQL

This example starts from a SQLite set-up:

```go
import (
    _ "modernc.org/sqlite"

    "piko.sh/piko"
    "piko.sh/piko/wdk/db"
    "piko.sh/piko/wdk/db/db_engine_sqlite"
)

database, _ := sql.Open("sqlite", "file:./data/app.db")

migrator, _ := db.NewMigrator(db_engine_sqlite.SQLite(), database, mydb.Migrations, "migrations")

ssr := piko.New(
    piko.WithDatabase("primary", &db.DatabaseRegistration{
        DB:           database,
        EngineConfig: db_engine_sqlite.SQLite(),
    }),
)
```

To switch to PostgreSQL, change the driver import, the engine import, the `sql.Open` call and the two engine constructors:

```go
import (
    _ "github.com/jackc/pgx/v5/stdlib"

    "piko.sh/piko"
    "piko.sh/piko/wdk/db"
    "piko.sh/piko/wdk/db/db_engine_postgres"
)

database, _ := sql.Open("pgx", os.Getenv("DATABASE_URL"))

migrator, _ := db.NewMigrator(db_engine_postgres.Postgres(), database, mydb.Migrations, "migrations")

ssr := piko.New(
    piko.WithDatabase("primary", &db.DatabaseRegistration{
        DB:           database,
        EngineConfig: db_engine_postgres.Postgres(),
    }),
)
```

Everything else in the codebase, including action handlers, partials and the code that calls the generated queries, stays as it is once you rerun the generator.

## Adjust the SQL

The generator reads your `db/migrations/*.sql` and `db/queries/*.sql` files as they are. These are the scaffold's directories, which you can change through `MigrationDirectory` and `QueryDirectory`. If you wrote the files for SQLite and now target PostgreSQL, the following syntax differences matter:

| Feature | SQLite | PostgreSQL | MySQL |
|---|---|---|---|
| Parameter placeholder | `?` | `$1`, `$2`, `$N` | `?` |
| Auto-increment primary key | `INTEGER PRIMARY KEY AUTOINCREMENT` | `SERIAL` or `GENERATED ALWAYS AS IDENTITY` | `INT AUTO_INCREMENT PRIMARY KEY` |
| Boolean | Stored as INTEGER | `BOOLEAN` | `TINYINT(1)` or `BOOLEAN` |
| Timestamp | Stored as INTEGER (epoch) or TEXT | `TIMESTAMPTZ` | `DATETIME` or `TIMESTAMP` |
| UPSERT | `ON CONFLICT ... DO UPDATE` | `ON CONFLICT ... DO UPDATE` | `ON DUPLICATE KEY UPDATE` |
| RETURNING | Supported (SQLite 3.35+) | Supported | Not supported, so use a separate `SELECT` (but see the MariaDB note below) |
| LIMIT with offset | `LIMIT n OFFSET m` | `LIMIT n OFFSET m` | `LIMIT n OFFSET m` (or `LIMIT m, n`) |

MariaDB, unlike MySQL, supports `RETURNING`, and the `db_engine_mariadb` engine knows this, so a MariaDB target can use `RETURNING` where the MySQL column above says it cannot.

Where you can, write SQL that both engines accept, such as `LIMIT n OFFSET m`, so the move needs fewer changes. Where the engines differ, rewrite the query for the target, because the generator reads every file in `queries/` and query names must be unique across the folder.

## Run migrations against the new engine fresh

Migrations applied to a SQLite database do not carry over to PostgreSQL by themselves, so choose one of two paths:

1. **Fresh database.** Apply every migration from the start on the new engine. This suits development, or projects that have no production data yet.
2. **Data migration.** Export the data from the source, recreate the schema on the target, then import the data. Mark the matching migrations as applied on the target without rerunning them, using a one-off script that writes the rows to the migration history table.

For production databases, the second path is usually the only practical one, so write it as a one-off tool outside the main binary and run it during a maintenance window.

## Test against the target engine

The generator catches many dialect differences when it runs, but some only appear when a query executes, so exercise the target engine in integration tests:

- Use testcontainers-go to start a real PostgreSQL, MySQL or MariaDB container for each test run. Scenarios [023 MySQL](../../../examples/scenarios/023_database_mysql/) and [024 PostgreSQL](../../../examples/scenarios/024_database_postgres/) demonstrate the pattern.
- For SQLite, point `sql.Open` at an in-memory database (`file::memory:?cache=shared`) for fast tests.

Never let a query reach production that has not run against the target engine at least once.

## Multiple databases in one project

To use more than one database, call `piko.WithDatabase(name, ...)` once for each, with a different name:

```go
piko.WithDatabase("primary", &db.DatabaseRegistration{
    DB:           primaryDB,
    EngineConfig: db_engine_postgres.Postgres(),
}),
piko.WithDatabase("analytics", &db.DatabaseRegistration{
    DB:           duckDB,
    EngineConfig: db_engine_duckdb.DuckDB(),
}),
```

By default, every database in a project shares the single `db/generated/` output directory. The generator produces one `Queries` struct per project, and each call site gets the right `*sql.DB` by name with `db.GetDatabaseConnection("analytics")` from `piko.sh/piko/wdk/db`. To generate a database's code into its own subdirectory instead, set `GeneratedOutputDirectory` on its `DatabaseRegistration`.

## Back Piko's internal services with SQL

Piko's registry and orchestrator keep their data in memory by default. To store it in SQL instead, register databases under the reserved names and pass each subsystem's bundled schema as `MigrationFS`, so Piko creates its tables on first use:

```go
import (
    "piko.sh/piko/wdk/db/db_schema_orchestrator_postgres"
    "piko.sh/piko/wdk/db/db_schema_registry_postgres"
)

piko.WithDatabase(db.DatabaseNameRegistry, &db.DatabaseRegistration{
    DB:           postgresDB,
    EngineConfig: db_engine_postgres.Postgres(),
    MigrationFS:  db_schema_registry_postgres.Migrations,
}),
piko.WithDatabase(db.DatabaseNameOrchestrator, &db.DatabaseRegistration{
    DB:           postgresDB,
    EngineConfig: db_engine_postgres.Postgres(),
    MigrationFS:  db_schema_orchestrator_postgres.Migrations,
}),
```

The bundled schemas keep their files under `migrations/`, which is the default `MigrationDirectory`. Both registrations can point at the same database as your application. Each of Piko's migration sets records its history in its own table (`piko_registry_migrations` and `piko_orchestrator_migrations`), so neither collides with the other or with your application's `piko_migrations` table. Without `MigrationFS`, Piko creates no tables and the orchestrator refuses to start until its schema exists.

Use this for production deployments where a process restart should not lose in-flight orchestrator tasks.

## See also

- [Querier reference](../../reference/querier.md) for the engine config API.
- [How to write and run database migrations](migrations.md) for migrating the new database.
- [How to write type-safe database queries](queries.md) for the query annotations.
- [How to use ClickHouse with Piko](clickhouse.md) and [How to use TimescaleDB with Piko](timescaledb.md) for what differs on those engines.
- Scenarios: [022 SQLite](../../../examples/scenarios/022_database_sqlite/), [023 MySQL](../../../examples/scenarios/023_database_mysql/), [024 PostgreSQL](../../../examples/scenarios/024_database_postgres/), [025 DuckDB](../../../examples/scenarios/025_database_duckdb/).
