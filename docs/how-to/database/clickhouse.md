---
title: How to use ClickHouse with Piko
description: Codegen and migrations for ClickHouse via the piko querier, covering type wrappers, named parameters, MergeTree engine clauses, ARRAY JOIN, and FINAL.
nav:
  sidebar:
    section: "how-to"
    subsection: "database"
    order: 35
---

# How to use ClickHouse with Piko

The Piko querier supports ClickHouse as a full engine. Piko parses
ClickHouse SQL, builds a model of your schema from your migrations
and generates type-safe Go code from your queries. The workflow
matches the PostgreSQL, SQLite and MySQL engines, and Piko handles
ClickHouse-specific syntax and types automatically.

This guide covers the areas where ClickHouse differs from engines that
follow standard SQL more closely. Those areas are `{name:Type}` named
parameters, type wrappers, MergeTree table-engine clauses, `ARRAY JOIN`,
`FINAL`, asynchronous mutations and migration behaviour.

## Register a ClickHouse database

Open a connection with the ClickHouse driver and register it with the
ClickHouse engine:

```go
import (
    "database/sql"
    "os"

    _ "github.com/ClickHouse/clickhouse-go/v2"

    "piko.sh/piko"
    "piko.sh/piko/wdk/db"
    "piko.sh/piko/wdk/db/db_engine_clickhouse"
)

conn, err := sql.Open("clickhouse", os.Getenv("CLICKHOUSE_DSN"))
if err != nil {
    return err
}

option := piko.WithDatabase("analytics", &db.DatabaseRegistration{
    DB:           conn,
    EngineConfig: db_engine_clickhouse.ClickHouse(),
})
```

Pass `option` to `internal.NewServer` in `cmd/main/main.go`, as
[How to write and run database migrations](migrations.md#run-migrations-at-startup)
shows for SQLite. `ClickHouse()` returns a complete `db.EngineConfig`
with these parts:

- The driver name `clickhouse`, which the
  `github.com/ClickHouse/clickhouse-go/v2` package registers.
- The ClickHouse engine, which knows ClickHouse's syntax, types and
  functions.
- `db.ClickHouseDialect()` for running migrations, which runs each
  statement separately, because ClickHouse has no DDL transactions,
  and takes no lock, because ClickHouse has no advisory locks.

## Write named parameters as `{name:Type}`

ClickHouse's native protocol uses parameters in braces with the type
written inside them. Piko keeps this `{name:Type}` form rather than
rewriting it to positional placeholders, but it does give each
parameter a `p_` prefix on the wire, so reserved words such as `limit`
and `offset` never reach the server as parameter names. For example,
this query takes one `UInt64` parameter:

```sql
-- piko.query(GetUser, one)
SELECT id, email FROM users WHERE id = {user_id:UInt64};
```

Piko sends `{user_id:UInt64}` to the server as `{p_user_id:UInt64}`,
and the generated method binds the value with
`clickhouse.Named("p_user_id", ...)`, so you call it with a plain
argument:

```go
user, err := queries.GetUser(ctx, 42)
```

The same `{name:Type}` token can appear several times in one query,
and every occurrence binds to the single Go parameter:

```sql
-- piko.query(FindLinked, many)
SELECT id FROM nodes WHERE id = {nid:UInt64} OR parent_id = {nid:UInt64};
```

## Know the Go type of each column

ClickHouse writes wrappers such as `Nullable` and `Array` inside the
type name. Piko unwraps them, and the table shows the Go type each
declaration produces:

| Type declaration | Generated Go field |
|---|---|
| `UInt64` | `uint64` |
| `Int32` | `int32` |
| `Nullable(String)` | `Null[string]` |
| `Array(String)` | `[]string` |
| `Array(Nullable(UInt32))` | `[]*uint32` |
| `LowCardinality(String)` | `string` (storage hint only) |
| `Bool` | `bool` |
| `UInt8` used as a flag | `uint8` |
| `Tuple(String, UInt64)` | `[]any`, with the fields in order |
| `Tuple(name String, age UInt64)` | `map[string]any` keyed by field name through `database/sql`, or a struct with the declared field names on the native driver |
| `Map(String, UInt32)` | `map[string]uint32` |
| `Nested(name String, age UInt64)` | one field per stored column, such as `[]string` and `[]uint64` |
| `DateTime64(6, 'UTC')` | `time.Time` |
| `Decimal(18, 4)` | high-precision decimal type |
| `Enum8('a' = 1, 'b' = 2)` | `string` |
| `UUID` | `github.com/google/uuid.UUID` |

`Nullable(T)` becomes `Null[T]` in a row struct, while a nullable array
element stays a `*T` and a custom `go_type:` mapping stays a pointer.
Piko drops `LowCardinality(T)` because it is a storage-side compression
hint that makes no difference to the client. A `Bool` column becomes a
Go `bool`, and older schemas that store flags as `UInt8` keep a `uint8`
field.

## Declare MergeTree tables

ClickHouse's `CREATE TABLE` carries query-planning settings after the
column list, and Piko reads the whole declaration:

```sql
CREATE TABLE events (
    id UInt64,
    ts DateTime,
    payload String
)
ENGINE = MergeTree()
PARTITION BY toYYYYMM(ts)
ORDER BY (ts, id)
SETTINGS index_granularity = 8192
TTL ts + INTERVAL 90 DAY;
```

Piko reads the `ENGINE`, `PARTITION BY`, `ORDER BY`, `PRIMARY KEY`,
`SAMPLE BY`, `SETTINGS`, `TTL` and `COMMENT` clauses. When the table
has no explicit `PRIMARY KEY`, Piko takes it from `ORDER BY`, as
ClickHouse does. Piko accepts any engine declaration, and the engine
you choose does not change how queries are typed.

## Use ClickHouse's SELECT extensions

ClickHouse-specific clauses such as `FINAL`, `ARRAY JOIN`, `SAMPLE`,
`PREWHERE` and `LIMIT ... BY` parse cleanly, and the generated code
keeps them in the SQL it sends to the driver:

```sql
-- piko.query(LatestVersion, one)
SELECT id, val FROM versioned FINAL WHERE id = {id:UInt64};

-- piko.query(EventsByTag, many)
SELECT id, tag FROM events ARRAY JOIN tags AS tag WHERE tag = {filter_tag:String};

-- piko.query(SampledStats, many)
SELECT category, count(*) AS c FROM events SAMPLE 0.1 GROUP BY category;

-- piko.query(RegionalFiltered, many)
SELECT id FROM events PREWHERE region = {region:String} WHERE ts > {start:DateTime};

-- piko.query(LatestPerCategory, many)
SELECT id, cat, ts FROM events ORDER BY cat, ts DESC LIMIT 3 BY cat;
```

The supported joins are `INNER`, `LEFT`, `RIGHT`, `FULL` and `CROSS`,
plus ClickHouse's `ASOF`, `SEMI` and `ANTI` variants. `ARRAY JOIN` and
`LEFT ARRAY JOIN` both parse, and Piko types each array-joined name as
the server does.

`GROUP BY` accepts the `WITH ROLLUP`, `WITH CUBE` and `WITH TOTALS`
extensions.

## Handle outer joins and `join_use_nulls`

ClickHouse fills the unmatched side of a `LEFT`, `RIGHT` or `FULL`
join according to the server's `join_use_nulls` setting. By default
the setting is off, and an unmatched row carries each column type's
default value, such as `0` or `''`, rather than NULL. Piko therefore
generates a joined column as a `Null[T]` only when its type is
`Nullable(T)`:

```sql
-- piko.query(ListAuthorsWithBooks, many)
SELECT authors.name, books.title
FROM authors LEFT JOIN books ON books.author_id = authors.id;
```

With the default, `Title` is a `string`, and an author without books
reads as an empty title. If your servers or settings profile turn
`join_use_nulls` on, tell the engine, so that the outer side's columns
become `Null[T]` fields that can hold the NULLs the server then
returns:

```go
config := db_engine_clickhouse.ClickHouse()
config.Engine = db_engine_clickhouse.NewClickHouseEngine(
    db_engine_clickhouse.WithJoinUseNulls(true),
)
```

## Run migrations on ClickHouse

ClickHouse has no DDL transactions and no advisory locks, so the
ClickHouse migration dialect (`db.ClickHouseDialect()`) works around
both:

- **One statement at a time.** Piko splits each migration on top-level
  semicolons and runs one statement at a time.
- **Resumable progress.** Each migration records one completed history
  row once every statement has run. Piko keeps its progress statement
  by statement in a separate table, so a migration that fails part-way
  stays pending and the next `Up` resumes after the last completed
  statement.
- **No lock.** Piko takes no lock on ClickHouse, so nothing in the
  database stops two migrators running at once. For production set-ups
  with several replicas, coordinate migrators outside the database,
  for example with a CI lock or a deployment gate.
- **History table engine.** The `piko_migrations` and `piko_seeds`
  tables use `ENGINE = ReplacingMergeTree(applied_at) ORDER BY
  version`, which merges duplicate version rows, and Piko reads the
  history with `FINAL` to see the current set of applied migrations.

## Run asynchronous mutations

`ALTER TABLE ... UPDATE` and `ALTER TABLE ... DELETE` run in the
background on the ClickHouse server. The server accepts the statement,
queues a mutation in `system.mutations` and sends the client no count
of affected rows. Use the `asyncexec` command so that the generated
method makes this clear:

```sql
-- piko.query(PurgeOld, asyncexec)
ALTER TABLE events DELETE WHERE ts < {cutoff:DateTime};
```

The generated method has the signature `PurgeOld(ctx, cutoff) error`,
and its doc comment says that a nil return means the server accepted
the queued mutation, not that the mutation has finished. Check
`system.mutations` to see whether it has completed.

Using `exec` on the same statement also works, because the driver
call is identical. The analyser then reports a hint diagnostic, `Q040`,
that recommends `asyncexec`, so the synchronous-looking signature does
not hide that the mutation runs in the background.

## Call user-defined functions

`CREATE FUNCTION name AS (params) -> expr` in a migration defines a
lambda function. Piko types each call as ClickHouse does, from the
lambda's body, with each parameter taking the type of its argument.
For example, a migration can create two functions:

```sql
CREATE FUNCTION times_two AS x -> x * 2;
CREATE FUNCTION add_xy AS (x, y) -> x + y;
```

A query can then call both:

```sql
-- piko.query(Compute, one)
SELECT times_two({n:UInt32}) AS doubled, add_xy({a:Int32}, {b:Int32}) AS total;
```

`doubled` is a `uint64` and `total` an `int64`. Where a function's body
calls something Piko cannot type, the column becomes `any`, and you can
give it a type with a `piko.column` directive:

```sql
-- piko.query(ComputeTyped, one)
-- piko.column(result, go_type: int64)
SELECT my_function({a:Int32}) AS result;
```

Piko also accepts the older form `CREATE FUNCTION name` without
`AS lambda`, but it then has no body to read, so a call of that
function is typed `any`.

## Read variant, dynamic and aggregate-state columns

Some ClickHouse types have no direct Go counterpart, so Piko maps or
refuses them as follows:

| ClickHouse type | Generated Go type |
|---|---|
| `SimpleAggregateFunction(f, T)` | the Go type of `T`, such as `uint64` for `SimpleAggregateFunction(sum, UInt64)` |
| `Dynamic` | `any`, holding the value the row stores, or `nil` |
| `AggregateFunction(f, T)` | refused with `Q059`, because neither driver can decode the state |
| `Variant(A, B, ...)` | refused with `Q059`, because both drivers read a `Variant` only into their own type |

To read an `AggregateFunction` column, select `finalizeAggregation(x)`
or the aggregate's `-Merge` combinator, such as `uniqMerge(x)`. To read
a `Variant` column, select `toString(x)` for its value as text or
`variantElement(x, 'T')` for one member.

To use your own Go type for a column the driver can scan, override the
default at one call site with `piko.column(go_type: ...)`:

```sql
-- piko.query(LoadEvent, one)
-- piko.column(payload, go_type: "myapp.EventPayload")
SELECT id, payload FROM events WHERE id = {id:UInt64};
```

## Features Piko does not support yet

The ClickHouse provider has the following limitations.

- Cluster-wide DDL (`ON CLUSTER cluster_name`) is accepted, but code
  generation is not cluster-aware.
- The `COLUMNS(...)` matcher fails with a syntax error, so name the
  columns instead.
- A query that starts with `FROM`, as in `FROM t SELECT ...`, or with a
  parenthesis, as in `(SELECT ...) UNION ...`, fails with a syntax
  error, so put `SELECT` first and leave out the outer parentheses.

## See also

- [Querier reference](../../reference/querier.md) for every directive
  and command kind.
- [How to swap database engines](swapping-engines.md) for moving
  between engines.
- ClickHouse documentation: https://clickhouse.com/docs
- `clickhouse-go/v2` driver: https://github.com/ClickHouse/clickhouse-go
