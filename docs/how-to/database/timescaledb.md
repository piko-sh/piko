---
title: How to use TimescaleDB with Piko
description: Hypertables, continuous aggregates, compression policies, and the TimescaleDB function library through Piko's postgres-derived engine.
nav:
  sidebar:
    section: "how-to"
    subsection: "database"
    order: 40
---

# How to use TimescaleDB with Piko

TimescaleDB is a PostgreSQL extension for time-series data. It adds hypertables, continuous aggregates, compression and retention policies, and functions such as `time_bucket`, `first`, `last`, `locf` and `interpolate`.

Piko's TimescaleDB engine reads PostgreSQL SQL plus TimescaleDB's statements and functions, so queries that use `time_bucket`, `first`, `last` and the toolkit aggregates get typed results. This guide shows how to register the engine and which TimescaleDB statements your migrations can use.

## Register a TimescaleDB database

Register the database as you would for PostgreSQL, with `piko.WithDatabase` and a `db.DatabaseRegistration`, but pass the TimescaleDB engine config:

```go
import (
    "database/sql"

    _ "github.com/jackc/pgx/v5/stdlib"

    "piko.sh/piko"
    "piko.sh/piko/wdk/db"
    "piko.sh/piko/wdk/db/db_engine_timescaledb"
)

database, err := sql.Open("pgx", "postgres://user:pass@localhost:5432/app")
if err != nil {
    return err
}

option := piko.WithDatabase("primary", &db.DatabaseRegistration{
    DB:           database,
    EngineConfig: db_engine_timescaledb.TimescaleDB(),
})
```

Pass `option` to `internal.NewServer` in `cmd/main/main.go`, as [How to write and run database migrations](migrations.md#run-migrations-at-startup) shows for SQLite. You open the connection yourself, here with the pgx driver. The engine config reuses PostgreSQL's migration dialect, `db.PostgresDialect()`, with its `piko_` tables and advisory lock.

Migrations follow TimescaleDB's rules, so a migration that creates a continuous aggregate with its data, meaning without `WITH NO DATA`, or calls `refresh_continuous_aggregate`, runs outside a transaction without a `no_transaction` directive. Because every statement in such a migration then runs without a transaction, put those statements in a migration of their own.

## Write TimescaleDB statements in migrations

Piko understands the TimescaleDB statements below in your migrations. Each one either creates a table or view, so your queries against it get typed fields, or annotates an existing one without changing its columns.

### CREATE HYPERTABLE (keyword form)

To create a hypertable directly, use the `CREATE HYPERTABLE` keyword form:

```sql
CREATE HYPERTABLE IF NOT EXISTS readings (
    ts          TIMESTAMPTZ NOT NULL,
    device_id   BIGINT,
    temperature DOUBLE PRECISION
) PARTITION BY RANGE (ts);
```

`CREATE HYPERTABLE` creates the table as `CREATE TABLE` does, including schema-qualified names such as `analytics.readings`, so queries against it get typed fields. Trailing `PARTITION BY` and `WITH` clauses are accepted.

### CREATE TABLE ... WITH (tsdb.hypertable)

Newer TimescaleDB releases also let you create a hypertable with an ordinary `CREATE TABLE` whose `WITH` list holds TimescaleDB's `tsdb.*` keys:

```sql
CREATE TABLE readings (ts TIMESTAMPTZ NOT NULL, device_id BIGINT)
WITH (tsdb.hypertable, tsdb.partition_column = 'ts', tsdb.chunk_interval = '1 day');
```

Piko creates the table as usual and accepts the `tsdb.*` and `timescaledb.*` keys in the `WITH` list.

### create_hypertable() function call

To turn a table that an earlier `CREATE TABLE` made into a hypertable, call `create_hypertable`:

```sql
SELECT create_hypertable('readings', 'ts', chunk_time_interval => INTERVAL '1 day');
```

The call marks the existing table as a hypertable and changes none of its columns. A dimension builder as the second argument, as in `create_hypertable('readings', by_range('ts'))`, and further named arguments are accepted.

### CREATE MATERIALIZED VIEW with timescaledb.continuous

To define a continuous aggregate, create a materialised view with the `timescaledb.continuous` option:

```sql
CREATE MATERIALIZED VIEW hourly_temps
WITH (timescaledb.continuous = true, timescaledb.materialized_only = true)
AS SELECT time_bucket('1 hour', ts) AS bucket, avg(temperature)
FROM readings
GROUP BY bucket
WITH NO DATA;
```

A continuous aggregate's columns are typed from its `SELECT`, as any view's are, so a query that reads `hourly_temps` gets typed fields. Here `bucket` is a `timestamptz`, and `avg` gives a nullable value. A `CREATE MATERIALIZED VIEW` without the `timescaledb.continuous` option is read as it is on PostgreSQL.

### ALTER TABLE / ALTER MATERIALIZED VIEW SET (timescaledb.*)

To turn on compression or change other TimescaleDB settings, use `ALTER TABLE ... SET` with `timescaledb.*` keys:

```sql
ALTER TABLE readings SET (
    timescaledb.compress = true,
    timescaledb.compress_segmentby = 'device_id',
    timescaledb.compress_orderby = 'ts DESC'
);
```

Piko accepts `ALTER TABLE ... SET (timescaledb.*)` and `ALTER MATERIALIZED VIEW ... SET (timescaledb.*)`, and neither changes any columns. `ALTER TABLE x SET SCHEMA y` is read as it is on PostgreSQL.

### Policy, job and dimension calls

TimescaleDB manages policies, jobs and dimensions through function calls, which you can make from a migration:

```sql
SELECT add_retention_policy('readings', INTERVAL '30 days');
SELECT add_dimension('readings', by_hash('device_id', 4));
```

Piko recognises the policy calls, such as `add_compression_policy`, `add_retention_policy`, `add_continuous_aggregate_policy` and their `remove_` forms, the job calls, such as `add_job` and `alter_job`, and calls such as `add_dimension` and `set_chunk_time_interval`. In a migration, the call must end the statement, so give each one a statement of its own. `CALL refresh_continuous_aggregate('hourly_temps', NULL, NULL)` is accepted too.

## Query with TimescaleDB functions

The function catalogue includes `time_bucket`, `first`, `last`, `locf`, `interpolate`, `histogram`, `stats_agg`, `counter_agg`, `candlestick_agg`, `hyperloglog`, `tdigest`, `approx_percentile`, the policy and job functions and the hypertable helpers such as `hypertable_size`, plus their close relatives. You can call them in queries without any set-up.

Aggregate-state types such as `statssummary1d`, `counter_summary`, `candlestick` and `tdigest` have no Go counterpart, so the generator emits them as `any`. To use your own Go type for such a column, name the output column in a `piko.column` directive in the query header:

```sql
-- piko.query(GetCounterState, one)
-- piko.column(state, go_type: "github.com/your/pkg.YourType")
SELECT counter_agg(ts, value) AS state FROM readings WHERE device_id = $1;
```

## Limitations

TimescaleDB shares PostgreSQL's analysis, so it has the same limits. Toolkit extensions also add functions and overloads that depend on the installed version, so a function signature Piko does not know about types as `any`, and you can give its column a type with `piko.column` as shown above. Seagull's own documentation lists the known limitations of each dialect in full.

## Use a custom TimescaleDB dialect

The TimescaleDB grammar, functions and statements live in [Seagull](https://github.com/piko-sh/seagull), the SQL analyser behind Piko's engines, as its `timescaledb` dialect. To use a TimescaleDB dialect with settings the built-in engine does not expose, such as a custom search path, build it with Seagull's `dialect_engine_timescaledb.New(dialect_engine_timescaledb.WithSearchPath(...))` and pass it to `db_provider_seagull.NewEngine`:

```go
config := db_provider_seagull.NewEngine(myDialect, "pgx", db.PostgresDialect())
```

`NewEngine` returns a `db.EngineConfig` like the built-in engines, and Piko keeps its `piko.` directives, `piko_` tables and generated-file header. A dialect passed this way runs its migrations on the plain PostgreSQL backend, so mark a migration that creates or refreshes a continuous aggregate with `-- piko.migration(no_transaction: true)`.

## See also

- [How to write and run database migrations](migrations.md) for running the migrations that hold these statements.
- [How to write type-safe database queries](queries.md) for the query annotations.
- [How to swap database engines](swapping-engines.md) for the other engines Piko supports.
