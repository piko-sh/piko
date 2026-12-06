---
title: Querier and migrations API
description: Generator annotations, generated types, migration service, dialects, and engine configs.
nav:
  sidebar:
    section: "reference"
    subsection: "runtime"
    order: 80
---

# Querier and migrations API

Piko's querier system generates type-safe Go code from plain `.sql` files. A project writes SQL, annotates each query with a small comment header and runs the generator, and Piko then emits a `Queries` struct whose methods match the annotated queries exactly. The migration service runs schema changes with locking, checksum verification and dialect-specific SQL.

The analyser, code generator and migration runner behind this API are [Seagull](https://github.com/piko-sh/seagull), a standalone SQL-to-Go generator that began as Piko's querier. Piko reaches it only through its database engines (`wdk/db/db_engine_*`), so projects keep using Piko's `piko.` directives, `piko_` tables and `wdk/db` types, and never import Seagull themselves.

For examples, see [Writing queries](../how-to/database/queries.md), [Migrations](../how-to/database/migrations.md) and [Swapping database engines](../how-to/database/swapping-engines.md).

## Project layout

Every database in a project lives in its own directory under `db/`, laid out as follows:

```
db/
  schema.go              Go package that embeds the migration FS.
  migrations/
    001_initial.up.sql   First forward migration.
    001_initial.down.sql Optional rollback.
    002_add_index.up.sql
  queries/
    *.sql                Annotated query files.
  generated/             Generator output, not edited by hand.
    querier.go
    models.go
    prepared.go
    otel.go
    piko_null.go         Only when a query uses a nullable value.
    <name>.sql.go
```

The project's scaffolded generator (`cmd/generator/main.go`) reads every `.sql` file under `migrations/` and `queries/` and writes type-safe Go under `generated/`. The output is stale until the generator runs again, and the command that runs it is in the how-to guides on [writing queries](../how-to/database/queries.md) and [migrations](../how-to/database/migrations.md).

## Query annotations

Every query in `queries/*.sql` starts with a single `piko.query(...)` header that carries the query name and the command kind:

```sql
-- piko.query(ListTasks, many)
SELECT id, title, completed, created_at
FROM tasks
ORDER BY created_at DESC;
```

### Grammar

The header follows a function-call grammar with keyword arguments. Each directive accepts zero or more positional arguments followed by zero or more `key: value` keyword arguments:

```
-- piko.query(<positionals>, <key>: <value>, ...)
-- $N as piko.<role>(<positionals>, <key>: <value>, ...)
-- piko.<role>(<positionals>, <key>: <value>, ...)
```

Required arguments are positional and optional arguments are keyword arguments. Every positional argument can also be passed by name, so the following three headers are equivalent:

```sql
-- piko.query(GetUser, one)                     -- positional
-- piko.query(name: GetUser, command: one)      -- keyword-as-positional
-- piko.query(GetUser, command: one)            -- mixed
```

The generator accepts either a positional argument or its named equivalent for any required argument.

### Top-level header: `piko.query(...)`

A long call can span several lines, because the parser continues across comment-prefixed lines while a parenthesis stays open:

```sql
-- piko.query(
--   SearchOrders,
--   many,
--   dynamic: runtime,
--   group_by: orders.id,
-- )
```

The header takes the following **positional arguments**, in order:

| Position | Name | Type | Purpose |
|---|---|---|---|
| 1 | `name` | identifier (required) | Go method name on `Queries`. PascalCase. |
| 2 | `command` | enum (required) | Execution pattern. See command kinds below. |

It also accepts the following **keyword arguments**:

| Key | Type | Purpose |
|---|---|---|
| `dynamic` | `runtime` | Emits a fluent runtime builder instead of a static method. |
| `readonly` | `true`/`false` | Overrides the automatic read/write detection. |
| `nullable` | `true`/`false` | Overrides the automatic nullability of the output columns. |
| `optional` | `true`/`false` | Returns `(row, false, nil)` for a zero-row result instead of the driver's no-rows sentinel. Valid only on a static `command: one`. |
| `group_by` | qualified column (for example `orders.id`) | Declares the grouping column that collapses repeated parent rows in an embed join. |

### Command kinds

The `command` argument selects one of the following kinds, each of which generates a different method signature.

| Kind | Generated signature | Return shape |
|---|---|---|
| `one` | `(Queries).<Name>(ctx, params) (<Name>Row, error)` | Single row, or `sql.ErrNoRows` when no row matches. With `optional: true` the signature becomes `(<Name>Row, bool, error)` and a miss returns `(zero, false, nil)` rather than the sentinel. |
| `many` | `(Queries).<Name>(ctx, params) ([]<Name>Row, error)` | Slice of rows. |
| `exec` | `(Queries).<Name>(ctx, params) error` | Returns no rows, and suits INSERT, UPDATE and DELETE without `RETURNING`. |
| `asyncexec` | `(Queries).<Name>(ctx, params) error` | Same signature as `exec`, but the generated doc comment states that the call returns when the server accepts the queued mutation, not when the mutation finishes. It suits engines that apply mutations asynchronously on the server, such as ClickHouse `ALTER UPDATE` and `ALTER DELETE`. |
| `execrows` | `(Queries).<Name>(ctx, params) (int64, error)` | Returns the number of rows affected by the statement. |
| `execresult` | `(Queries).<Name>(ctx, params) (sql.Result, error)` | Returns the raw `sql.Result` so callers can read both `LastInsertId` and `RowsAffected`. |
| `stream` | `(Queries).<Name>(ctx, params, fn func(<Name>Row) error) error` | Streams rows to the callback without buffering the full result set. |
| `batch` | `(Queries).<Name>(ctx, items []<Name>Params) (*<Name>BatchResults, error)` | Pipelines one statement per item through the driver's batch API (Postgres only), and the result type carries `Close()` and `Exec(fn)`. |
| `copyfrom` | `(Queries).<Name>(ctx, items []<Name>Params) (int64, error)` | Streams rows through the Postgres `COPY FROM STDIN` protocol and returns the row count. |

### Dynamic runtime builder

`dynamic: runtime` emits a fluent builder instead of a fixed method, so callers compose the filter, ordering and pagination at runtime:

```go
rows, err := queries.SearchPosts(ctx).
    Where("category", "=", "tech").
    Where("views", ">=", 100).
    OrderBy("published", "DESC").
    Limit(20).
    Offset(40).
    All(ctx) // also .One(ctx) and .Count(ctx)
```

When the terminal runs, Piko validates every dynamic input against a closed allow-list.
The builder rejects column names, operators and ORDER BY directions outside their
allow-list with a sentinel error. The sentinel is `piko: unknown column in runtime query
filter` plus its operator and direction equivalents. The builder never interpolates them
into SQL, and an invalid input makes the terminal return that error instead of panicking.
Piko always sends bound values as driver parameters, so a value can never alter the
statement's structure.

**Dynamic queries can only filter and order over the data they select.** The column allow-list
is the query's SELECT projection. A column becomes filterable and orderable only when it
appears in the SELECT list, whether directly, through `*` or through a CTE that projects it. A
column that exists on a FROM or JOIN table but stays absent from the projection falls outside
the allow-list. The builder rejects `.Where("password_hash", "LIKE", "a%")` or
`.OrderBy("password_hash", "ASC")` on a query that does not select `password_hash`, so a column
must be selected before it can be filtered or ordered. Computed expressions and aggregates, which have no underlying
source column, are likewise not filterable or orderable as bare identifiers.

### Parameter directives

Parameter placeholders in the SQL (`$1` and `$2` for Postgres, `?` for SQLite and MySQL, `:name` and `@name` for named-parameter engines) become typed Go parameters through a directive line for each placeholder:

```sql
-- piko.query(SearchOrders, many)
-- $1 as piko.param(status, optional: true)
-- $2 as piko.param(ids, type: int, kind: slice)
-- piko.sortable(order_by, [name, total, placed_at])
-- $3 as piko.param(page_size, default: 10, max: 100)
-- $4 as piko.param(skip)
SELECT id, status, total FROM orders
WHERE ($1::text IS NULL OR status = $1) AND id = ANY($2)
LIMIT $3 OFFSET $4;
```

#### `piko.param(name, type:, nullable:, default:)`

`piko.param` is the default binding. It gives the placeholder a Go-friendly name and can override its inferred SQL type or nullability:

```sql
-- $1 as piko.param(user_id, type: int8, nullable: false)
```

#### `piko.param` qualities: `optional:` and `kind: slice`

`piko.param` carries keyword qualities that shape the input instead of acting as separate directives.

`optional: true` makes the parameter nullable. When the caller passes nil, the generated code drops the matching WHERE predicate, which is what the `$1 IS NULL OR column = $1` idiom expresses. It cannot be combined with `default:`:

```sql
-- $1 as piko.param(status, optional: true)
SELECT id, status FROM orders WHERE status = $1;
```

`kind: slice` expands a Go slice into IN-list placeholders at call time, and `type:` overrides the element type when inference is too loose:

```sql
-- $1 as piko.param(ids, type: int, kind: slice)
SELECT * FROM users WHERE id IN ($1);
```

#### `piko.sortable(name, [columns])`

`piko.sortable` declares a validated dynamic ORDER BY. The second positional argument is a bracketed list of allowed column names, and any value outside the list fails at call time. `piko.sortable` is a standalone header that binds no placeholder, so it carries no `$N as` prefix. The SELECT carries no `ORDER BY` clause either, because the generator appends one from the validated column enum:

```sql
-- piko.sortable(order_by, [name, price, created_at])
SELECT id, name, price FROM products;
```

The `columns` list can also be given as a keyword argument (`columns: [name, price, created_at]`), which reads better for long lists that break across lines.

#### LIMIT / OFFSET parameters

The generator types a `piko.param` in a `LIMIT` or `OFFSET` clause as a non-negative integer from its position, with no special directive. The `default:` and `max:` qualities clamp the value at call time, where the default fills a zero value and the maximum caps it:

```sql
-- $1 as piko.param(page_size, default: 10, max: 100)
-- $2 as piko.param(page_offset)
SELECT id, name FROM products LIMIT $1 OFFSET $2;
```

### Header directive: `piko.embed`

`piko.embed` groups projection columns into a nested Go struct. The required positional argument is the source table or view, and the `from:` keyword names the FROM-clause alias whose columns belong to the group:

```sql
-- piko.query(GetBookWithAuthor, one)
-- piko.embed(authors, from: a)
SELECT b.id, b.title, a.id, a.name
FROM books b
INNER JOIN authors a ON a.id = b.author_id
WHERE b.id = $1;
```

The generated row type carries an `Authors AuthorsRow` field, or a field with the name given by `as:`. The directive takes the following arguments.

| Position / Key | Type | Purpose |
|---|---|---|
| 1 (positional) | `table` | Source table or view whose columns the embed group holds. |
| `from:` | identifier | FROM-clause alias whose columns belong to this embed group. |
| `as:` | identifier | Overrides the Go field name, which defaults to the table name in Go casing. |

### Type override: `piko.column`

`piko.column` overrides the inferred SQL type, the Go destination type or the nullability of one output column. It is valid both in query headers, where it overrides one query, and in migration files, where the override applies to the whole catalogue and passes through every passthrough query.

A **per-query override** pins a derived column's type when the analyser cannot infer it precisely:

```sql
-- piko.query(GetUserEmailLower, one)
-- piko.column(email_lower, type: text)
SELECT id, LOWER(email) AS email_lower FROM users WHERE id = $1;
```

A **custom Go destination type** maps a column to a user-defined Go type, and the generated file imports the package automatically:

```sql
-- piko.query(GetUserUUID, one)
-- piko.column(id, go_type: "github.com/google/uuid.UUID")
SELECT id, email FROM users WHERE id = $1;
```

The generated row struct uses `uuid.UUID` instead of the default type, and the file gains `import "github.com/google/uuid"`. A nullable column with a `go_type:` override becomes a pointer, `*uuid.UUID`, rather than a `Null[T]`.

A **migration-level (schema-wide) override** is declared once above the `CREATE TABLE`, and every passthrough query that selects the column inherits it:

```sql
-- piko.column(users.id, go_type: "github.com/google/uuid.UUID")
CREATE TABLE users (
    id UUID PRIMARY KEY,
    email TEXT NOT NULL
);
```

```sql
-- piko.query(GetUser, one)
SELECT id, email FROM users WHERE id = $1;   -- ID field is uuid.UUID

-- piko.query(GetUserAsString, one)
SELECT id::text AS id_str FROM users;        -- ID_str field is string
```

The override passes only through *direct passthrough projections*. Any cast (`::type`, `CAST(...)`), function call or arithmetic operation drops the override and falls back to the analyser's inferred type, so a derived column needs its own `piko.column` line in the query.

The overrides follow these **precedence** rules:

1. Query-level `piko.column` directive wins over migration-level.
2. Migration-level `piko.column` wins over inferred type.
3. `type:` and `go_type:` are mutually exclusive on one directive, and the generator raises a Q038 diagnostic when a directive declares both.
4. `nullable:` works alongside either `type:` or `go_type:`.

The directive takes the following arguments.

| Position / Key | Type | Purpose |
|---|---|---|
| 1 (positional) | `name` | Output column name (query header) or qualified `table.column` (migration). |
| `type:` | SQL type | Overrides the analyser's inferred SQL type, which the engine's type registry then maps to Go. Mutually exclusive with `go_type:`. |
| `go_type:` | quoted string | Explicit Go destination type with its import path, for example `"github.com/google/uuid.UUID"`. The generator imports the package automatically. Mutually exclusive with `type:`. |
| `nullable:` | `true`/`false` | Overrides the inferred nullability. A nullable column with a custom `go_type:` becomes a pointer, `*Type`. |

### Migration directive: `piko.migration`

In a migration file (`*.up.sql`), `piko.migration(readonly: ...)` overrides the read-only detection on the `CREATE FUNCTION` that immediately follows it. This matters for a function that is logically read-only when the engine cannot tell, such as Postgres `STABLE` or `IMMUTABLE` against `VOLATILE`, or MySQL `MODIFIES SQL DATA`:

```sql
-- piko.migration(readonly: true)
CREATE FUNCTION calculate_score(item_id INT) RETURNS INT ...

-- piko.migration(readonly: false)
CREATE FUNCTION reset_counter() RETURNS VOID ...
```

`piko.migration` also accepts `no_transaction: true` above a statement that cannot run inside a
transaction. The generator ignores `piko.migration` in a query file and ignores `piko.query`
in a migration file, and each raises a Q044 warning.

A query's read-only flag is set with the keyword on the query header instead:

```sql
-- piko.query(BareReadOnly, many, readonly: true)
SELECT id, name FROM items;
```

## Parameter types

Positional parameters in SQL (`?` for SQLite and MySQL, `$1` and `$2` for Postgres) map to Go in one of two shapes. A parameter compared with a column or assigned to one is named after that column and takes its type. A parameter bound to no column is named after its position (`p1`, or `P1` in a params struct), and a `piko.param` directive names any parameter. The examples below use the `tasks` table of [Scenario 022](../../examples/scenarios/022_database_sqlite/), whose `id` is an `INTEGER PRIMARY KEY`, SQLite's 64-bit row id, and whose `created_at` is a plain `INTEGER`.

A **single parameter** (one `?` or `$1`) becomes a plain argument:

```sql
-- piko.query(DeleteTask, exec)
DELETE FROM tasks WHERE id = ?;
```

The generator emits:

```go
func (queries *Queries) DeleteTask(ctx context.Context, id int64) error
```

**Multiple parameters** (two or more) become a params struct:

```sql
-- piko.query(CreateTask, one)
INSERT INTO tasks (title, created_at) VALUES (?, ?) RETURNING id, title, created_at;
```

The generator emits:

```go
type CreateTaskParams struct {
    Title     string
    CreatedAt int32
}

func (queries *Queries) CreateTask(ctx context.Context, params CreateTaskParams) (CreateTaskRow, error)
```

The SQL the generated code sends numbers SQLite's placeholders, so this `INSERT` is sent as `VALUES (?1, ?2)`. The types on the params struct come from the engine's type inference over the SQL expression, and type hints override them when the inference is too loose, as the [writing queries how-to](../how-to/database/queries.md) shows.

## Generated types

The generator emits the following files under `generated/`.

### `querier.go`

`querier.go` defines the `DBTX` interface, which `*sql.DB`, `*sql.Tx` and `*sql.Conn` satisfy, and the `Queries` struct:

```go
type Queries struct { ... }

func New(db DBTX) *Queries
func NewWithReplica(writer DBTX, reader DBTX) *Queries
func (queries *Queries) WithTx(transaction *sql.Tx) *Queries
func (queries *Queries) RunInTx(ctx context.Context, db *sql.DB, fn func(*Queries) error) error
```

`NewWithReplica` routes read-only queries to the reader and writing queries to the writer, based on the analysed query's read/write nature. A query that only reads goes to the reader. Any statement that modifies data, including a writing CTE or a call to a data-modifying function, goes to the writer. The `readonly:` keyword on the query header overrides the automatic detection.

### `models.go`

`models.go` holds a Go struct for every table that the migrations define, with field names taken from the column names in Go casing.

### `prepared.go`

`prepared.go` holds the prepared-statement cache, which the generated methods use automatically.

### `<name>.sql.go`

Each `queries/<name>.sql` file produces one `<name>.sql.go` file, which contains the typed methods for that file's queries.

### `otel.go`

`otel.go` declares the query-name resolver, which Piko's database instrumentation calls to name each query.

### Nullable values

A nullable scalar column or parameter uses the generic `Null[T]` type, which the generator declares in `piko_null.go` when a query needs it:

```go
type Null[T any] struct {
    V     T
    Valid bool
}
```

`Valid` is false for SQL `NULL`, and `V` then holds the zero value of `T`, so the fields match the standard library's `sql.Null[T]`. Some nullable values use a pointer instead, where `nil` means `NULL`. These are slices, maps, network types, nullable struct types, nullable array elements, outer-joined embeds, values whose type a `go_type:` override chose, enums, which Piko keeps as plain strings, and Piko's precise numeric types, so a nullable `numeric` column becomes a `*maths.Decimal`.

## Diagnostics

The generator emits diagnostics with stable `Q`-prefixed codes, so that LSP plugins, IDE integrations and CI scripts can match against them. The generator never re-uses a number, so the codes have gaps at `Q019`, `Q021` and `Q025`. The following table lists every current code.

| Code | Severity | Meaning |
|---|---|---|
| `Q001` | warning | Unknown column. The column reference does not match any table, view, alias or CTE in scope, so its type cannot be inferred. |
| `Q002` | warning | Ambiguous column. An unqualified column name matches columns in more than one table in scope. |
| `Q003` | warning | Unknown table. The referenced table, view, CTE or table-valued function is not in the schema catalogue. |
| `Q004` | warning | Expression type cannot be inferred, usually because an operator or function has operands of incompatible or unknown types. |
| `Q005` | warning | Unknown function. The dialect does not know the function and no migration creates it, or no overload accepts the given arguments. |
| `Q006` | error | Duplicate query name. Two queries declare the same `name`, compared regardless of letter case and underscores. |
| `Q007` | error | Malformed directive. An argument is out of place, a separator is missing, or the call is otherwise not a valid directive call. |
| `Q008` | error | A `piko.query` header is missing its name or its command. |
| `Q009` | warning | Command and output mismatch. The declared `command` does not fit what the statement returns, for example `exec` on a `SELECT`. |
| `Q010` | error | SQL cannot be parsed or analysed, or a query block holds no statement. In a migration it stops generation, because the schema is unknown. |
| `Q011` | warning | `piko.sortable` lists a column that is not in the query output. |
| `Q012` | error | A query block holds more than one SQL statement. Only the last one would be analysed, so the generated method would describe a different statement from the one that runs. |
| `Q013` | warning | A parameter writes to a generated (computed) column. |
| `Q014` | warning | `group_by` names a column that is not in the query output. |
| `Q015` | warning | `group_by` is present but no `piko.embed` directive groups the columns of the other tables in the join. |
| `Q016` | warning | The query pairs `group_by` with a command other than `many`. |
| `Q017` | error | A `kind: slice` parameter appears in a `batch` or `copyfrom` query. |
| `Q018` | error | A `kind: slice` parameter appears in a `dynamic: runtime` query. |
| `Q020` | error | The branches of a compound query (`UNION`, `INTERSECT` or `EXCEPT`) select different numbers of columns. |
| `Q022` | hint | A `dynamic: runtime` query already has a `WHERE` clause, so the builder joins its predicates to it with `AND`. |
| `Q023` | hint | The generated count query wraps the original `SELECT`, because its result rows differ from the rows it reads, for example through `GROUP BY`, `DISTINCT` or a window function. |
| `Q024` | warning | A `dynamic: runtime` query cannot be rewritten into a count query, so the generated builder has no `.Count(ctx)`. |
| `Q026` | error | Unknown directive. Carries a `Suggestion` with the closest known directive. |
| `Q027` | error | Unknown keyword argument for the directive. Carries a `Suggestion`. |
| `Q028` | error | Invalid keyword-argument value. A value outside a closed set carries a `Suggestion`, but a value of the wrong shape, such as a non-integer or a non-list, does not. |
| `Q029` | error | The same keyword argument appears twice in one directive call, which includes a positional and a keyword filling the same slot. |
| `Q030` | warning | Internal analysis guard. The analyser met an internal inconsistency and skipped part of the query. It should not normally appear. |
| `Q031` | error | A directive call lacks a required positional or keyword argument. |
| `Q032` | error | Unclosed directive call. A parenthesis or bracket opened in a multi-line call never closes. |
| `Q033` | error | Malformed parameter binding. The line is not of the form `$N as piko.<role>(...)`. Carries a `Suggestion` for near-miss spellings. |
| `Q034` | error | Unclosed list literal. A bracketed list ends with something other than `]`, commonly a stray `)`, and the value is discarded. |
| `Q035` | error | Unterminated string literal in a directive, such as a `go_type:` value without its closing quote. |
| `Q036` | error | A `piko.column` directive in a query header names a column that is not in the SELECT projection. Carries a `Suggestion` with the closest output column. |
| `Q037` | error | A `piko.column` directive in a migration names a `table.column` that does not exist in the schema built so far. Carries a `Suggestion`. |
| `Q038` | error | One directive call sets two mutually exclusive keyword arguments, such as `type:` and `go_type:` on `piko.column`. |
| `Q039` | error | A directive header is longer than the parser reads, so the rest was ignored. The limit is far above any realistic header. |
| `Q040` | hint | An `exec` query runs a mutation that the engine applies asynchronously, such as ClickHouse `ALTER UPDATE` or `ALTER DELETE`. The `asyncexec` command states that the call returns when the server accepts the mutation. |
| `Q041` | error | A query uses `asyncexec` on an engine whose mutations are synchronous, such as PostgreSQL, SQLite or MySQL. |
| `Q042` | error | A parameter directive names a parameter whose placeholder never appears in the statement. |
| `Q043` | warning | A migration mixes a non-transactional statement, marked with `piko.migration(no_transaction: true)` or detected automatically, with other statements, so the whole migration runs without a transaction and is not atomic. |
| `Q044` | warning | A directive sits in the wrong kind of file, such as `piko.migration` in a query file or `piko.query` in a migration file. The directive is ignored. |
| `Q045` | warning | The engine resolved a function without declaring whether it reads or modifies data, so the generator treats it as read-only. |
| `Q046` | warning | A `command: one` query combines a conflict clause that skips the row, such as `ON CONFLICT DO NOTHING`, with `RETURNING`. On a conflict no row comes back, so the generated scan returns the driver's no-rows error. |
| `Q047` | error | `optional: true` sits on a query where it has no meaning. It applies only to a static `command: one` query. |
| `Q048` | warning | The migration loader ignores a `.sql` file because its name ends in neither `.up.sql` nor `.down.sql`. |
| `Q049` | error | A `go_type` override names a Go type that the generator cannot write, so nothing is generated until it is fixed. |
| `Q050` | hint | A directive uses an alias of the canonical directive prefix. It is parsed as usual. |
| `Q051` | warning | A comment looks like a directive but uses another tool's prefix, so it is not parsed. |
| `Q052` | error | An `INSERT`, `UPDATE` or `DELETE` has a `RETURNING` clause on an engine that does not support one, such as MySQL or ClickHouse. |
| `Q053` | error | Two migration files share a version and direction. |
| `Q054` | warning | Part of a query, view or function body is nested more deeply than the analyser follows. |
| `Q055` | error | A `kind: slice` parameter is not the only element of an `IN` list, so the generated code has no list to fill. |
| `Q056` | error | An `optional: true` parameter has a placeholder type that cannot hold NULL. |
| `Q057` | error | A sortable query has a parameter in the `ORDER BY` that the generated ordering replaces, so its value would never reach the database. |
| `Q058` | error | A statement before the query's own statement holds a placeholder, which would reach the database unbound. |
| `Q059` | error | The engine's code emitter cannot generate the query, or one of its options, as written. |
| `Q060` | error | A `batch` or `copyfrom` query cannot be repeated once per row, because it is not an `INSERT` with exactly one `VALUES` row. |
| `Q061` | warning | A type override names a SQL type that the engine does not know and no column uses, so the override changes nothing. |
| `Q062` | error | A query that calls an aggregate without `GROUP BY` also reads a column outside every aggregate, so that column has no single value. |
| `Q063` | warning | The engine reads part of the SQL differently from how it appears, for example `\|\|` as a logical OR in the default MySQL and MariaDB mode. |
| `Q064` | error | An `INSERT` gives the target columns a different number of values than the engine accepts. |
| `Q065` | error | The rows do not fit the struct that the query header's `model:` or `row:` keyword names. |
| `Q066` | warning | The generator stopped listing diagnostics at its limit, and this entry counts the ones it left out. |
| `Q067` | error | A migration creates an object, column, constraint or index whose name is already taken. |
| `Q068` | error | A migration alters, drops, renames or comments on an object that no earlier migration creates, or one of a different kind. |
| `Q069` | warning | Part of a statement, such as the body of a view, could not be analysed. The rest of the statement still applies. |
| `Q070` | error | A panic was recovered while handling a statement or query, and this error takes the place of the result. |
| `Q071` | warning | On SQLite or DuckDB, the columns of a view did not settle after a schema change. |
| `Q072` | error | A `dynamic: runtime` builder sits over a statement that changes data, which would run again on every terminal call. |
| `Q073` | error | A migration contains its own transaction statements, such as `BEGIN`, `COMMIT` or `SAVEPOINT`, and the runner refuses it. |
| `Q074` | warning | A MySQL or MariaDB `MATCH ... AGAINST` search has no `FULLTEXT` index covering exactly those columns. |
| `Q075` | error | A `dynamic: runtime` query with its own `LIMIT`, `OFFSET`, `DISTINCT ON` or similar clause selects columns without distinct names. |
| `Q076` | warning | An index hint, such as MySQL `USE INDEX` or SQLite `INDEXED BY`, names an index the table does not have. |
| `Q077` | warning | A subdirectory of the query directory holds `.sql` files, which the generator ignores. |

LSP plugins can use the `Suggestion` field on diagnostics that carry one to offer one-click fixes. [Seagull's diagnostics reference](https://github.com/piko-sh/seagull/blob/master/docs/reference/diagnostics.md) explains each code in more depth, although it writes directives with Seagull's own `sgl.` prefix where Piko uses `piko.`.

## Migration service

The migration service applies `.up.sql` files in order, records a checksum for each applied file and refuses to run when a file on disk has changed since the migrator applied it. If the history table lacks a column the service expects, `Up` stops, and the migrations how-to describes [how to add the column](../how-to/database/migrations.md#fix-a-history-table-with-missing-columns).

### `db.NewMigrator(engine, database, files, directory, opts...) (MigrationService, error)`

`NewMigrator` creates a migration service from an engine configuration, which supplies the toolchain and its migration dialect. A typical set-up looks like this:

```go
import (
    "piko.sh/piko/wdk/db"
    "piko.sh/piko/wdk/db/db_engine_sqlite"
)

migrator, err := db.NewMigrator(db_engine_sqlite.SQLite(), database, embeddedFS, "migrations")
if err != nil {
    panic(err)
}

if _, err := migrator.Up(ctx); err != nil {
    panic(err)
}
```

`files` is any `io/fs.FS`, typically a `go:embed` filesystem so that migrations ship inside the binary, although `os.DirFS` also works.

### `MigrationService` methods

The migration service has the following methods.

| Method | Purpose |
|---|---|
| `Up(ctx) (int, error)` | Applies every unapplied up migration. Returns the count applied. |
| `UpTo(ctx, targetVersion int64) (int, error)` | Applies pending up migrations up to and including `targetVersion`. Returns the count applied. |
| `Down(ctx, steps int) (int, error)` | Rolls back the last `steps` applied migrations in reverse order. Returns the count rolled back. |
| `DownTo(ctx, targetVersion int64) (int, error)` | Rolls back applied migrations down to (but not including) `targetVersion`. Returns the count rolled back. |
| `Status(ctx) ([]MigrationStatus, error)` | Lists every migration and whether the migrator has applied it. |
| `Validate(ctx) error` | Checks that every recorded migration's checksum still matches its on-disk file without executing anything. Returns an error on the first mismatch or missing file. |

### Migration service options

`NewMigrator` accepts the following options in its variadic `opts...`:

| Option | Purpose |
|---|---|
| `WithNonBlockingLock() MigrationServiceOption` | Makes a single non-blocking lock attempt that returns `ErrLockNotAcquired` instead of waiting. |
| `WithBeforeMigration(hook BeforeMigrationHook) MigrationServiceOption` | Registers a hook that runs before each individual migration. |
| `WithAfterMigration(hook AfterMigrationHook) MigrationServiceOption` | Registers a hook that runs after each individual migration completes. |
| `WithBeforeRun(hook BeforeRunHook) MigrationServiceOption` | Registers a hook that runs before the migration run begins. |
| `WithAfterRun(hook AfterRunHook) MigrationServiceOption` | Registers a hook that runs after the migration run completes. |

The package exports the hook function types as `BeforeMigrationHook`, `AfterMigrationHook`, `BeforeRunHook` and `AfterRunHook`.

### `DialectConfig`

`DialectConfig` is a descriptor that selects the migration backend for a database, and each engine configuration carries one in `EngineConfig.MigrationDialect`. Its `HistoryTable` field renames the history table. The migration lock is keyed on that name, and on MySQL and MariaDB it is also scoped to the current database, as in `<database>.piko_migrations`, so migrators of different databases on one server do not wait for each other. The following functions return a `DialectConfig`.

| Function | Dialect |
|---|---|
| `db.SQLiteDialect()` | SQLite. |
| `db.PostgresDialect()` | PostgreSQL with advisory locks. |
| `db.PostgresPgBouncerDialect()` | PostgreSQL behind PgBouncer, with table-based locking. |
| `db.CockroachDBDialect()` | CockroachDB, with table-based locking because CockroachDB has no advisory locks. |
| `db.MySQLDialect()` | MySQL and MariaDB. |
| `db.MySQLDialectWithDSN(dsn)` | MySQL and MariaDB, with detection of `multiStatements=true`. |
| `db.ClickHouseDialect()` | ClickHouse, with no lock and no transactions. |

### Migration errors

The migration service returns the following error types and sentinels.

| Error | Meaning |
|---|---|
| `db.ChecksumMismatchError` | Someone edited an applied migration's file after the migrator applied it. |
| `db.DownChecksumMismatchError` | A down file's checksum does not match the value the migrator recorded when the up ran. |
| `db.MigrationExecutionError` | The SQL itself failed. |
| `db.LockAcquisitionError` | The migration lock could not be obtained. |
| `db.MissingMigrationFileError` | The database records a version that has no file on disk. |
| `db.NoDownMigrationError` | A rollback was requested for a version with no `.down.sql`. |
| `db.DuplicateMigrationVersionError` | Two migration files share a version and direction. |
| `db.DirtyMigrationError` | A migration stopped part-way through and does not line up with the next pending file. |
| `db.ErrLockNotAcquired` | Sentinel returned when a non-blocking lock attempt fails. |
| `db.ErrNoDownMigration` | Sentinel matched by `NoDownMigrationError`. |

## Seed service

The seed service applies SQL seed files in order and records a checksum for each applied file. It is constructed in the same way as the migration service.

### `db.NewSeeder(engine, database, files, directory) (SeedService, error)`

`NewSeeder` creates a seed service that reads seed files from `directory` in `files` and applies them through the engine's migration backend. `SeedService` exposes `Apply`, `Status` and
`Reseed`. Seed failures surface as `db.SeedExecutionError` and duplicate versions as
`db.DuplicateSeedVersionError`.

## Database and service helpers

These accessors look up registered databases and services by the name passed to `piko.WithDatabase`.

| Function | Purpose |
|---|---|
| `GetDatabaseConnection(name string) (*sql.DB, error)` | Returns the underlying `*sql.DB` for a registered database. |
| `GetDatabaseReader(name string) (DBTX, error)` | Returns the read-side `DBTX`, honouring replica routing if configured. |
| `GetDatabaseWriter(name string) (DBTX, error)` | Returns the write-side `DBTX`, honouring replica routing if configured. |
| `GetMigrationService(name string) (MigrationService, error)` | Returns the migration service registered for the named database. |
| `GetSeedService(name string) (SeedService, error)` | Returns the seed service registered for the named database. |

## Engine configs

`piko.WithDatabase(name, registration)` accepts a `*db.DatabaseRegistration`, as in the following example:

```go
piko.WithDatabase("primary", &db.DatabaseRegistration{
    DB:           sqlDB,
    EngineConfig: db_engine_postgres.Postgres(),
})
```

| Import | Helper | Dialect |
|---|---|---|
| `wdk/db/db_engine_sqlite` | `SQLite()` | SQLite. |
| `wdk/db/db_engine_postgres` | `Postgres()`, `PostgresPgBouncer()` | PostgreSQL. |
| `wdk/db/db_engine_mysql` | `MySQL()` | MySQL. |
| `wdk/db/db_engine_mariadb` | `MariaDB()` | MariaDB. |
| `wdk/db/db_engine_cockroachdb` | `CockroachDB()` | CockroachDB. |
| `wdk/db/db_engine_timescaledb` | `TimescaleDB()` | TimescaleDB, a PostgreSQL child engine that recognises `CREATE HYPERTABLE`, continuous aggregates, compression DDL and about 70 time-series functions. |
| `wdk/db/db_engine_duckdb` | `DuckDB()` | DuckDB. |
| `wdk/db/db_engine_clickhouse` | `ClickHouse()` | ClickHouse, with no migration lock and no transactions. |

Each engine config gives the generator its type inference and the migrator the correct dialect, so changing the engine means changing the import and no other application code.

### Parser limits

Engine parsers limit recursion and token processing for each statement, and exceeding a limit returns a parse error. The engine constructor accepts limit options, and `EngineConfig.Engine` selects the configured instance, as in the following example:

```go
config := db_engine_postgres.Postgres()
config.Engine = db_engine_postgres.NewPostgresEngine(
    db_engine_postgres.WithMaxTokensPerStatement(250_000),
)

piko.WithDatabase("primary", &db.DatabaseRegistration{
    DB:           sqlDB,
    EngineConfig: config,
})
```

The engines accept the following limit options.

| Option | Engines | Default | Bounds |
|---|---|---|---|
| `WithMaxParseDepth(depth int)` | postgres, mysql, sqlite, duckdb, clickhouse | 256 | Parser recursion depth across nested expressions and subqueries. |
| `WithMaxTokensPerStatement(limit int)` | postgres, mysql, sqlite, duckdb, clickhouse | 100,000 | Tokens the parser walks for one statement. |
| `WithMaxTypeParseDepth(depth int)` | clickhouse | 64 | Nesting of type names such as `Array(Array(Tuple(...)))`. |

Values below one keep the default. Two further options change how an engine behaves:

| Option | Engines | Effect |
|---|---|---|
| `WithDialectName(name string)` | postgres, mysql, duckdb, clickhouse | Reports a different dialect name in logs and diagnostics, for a compatible database. |
| `WithReturningSupport(supported bool)` | mysql | Overrides whether `RETURNING` is accepted on `INSERT`, `UPDATE` and `DELETE`. |

Derived engines accept their base engine's options, as the following table shows.

| Constructor | Option type |
|---|---|
| `db_engine_mariadb.NewMariaDBEngine` | `db_engine_mysql.Option` |
| `db_engine_cockroachdb.NewCockroachDBEngine` | `db_engine_postgres.Option` |
| `db_engine_timescaledb.NewTimescaleDBEngine` | `db_engine_postgres.Option` |

### Reserved database names

Two database names are reserved for Piko's own subsystems.

| Constant | Role |
|---|---|
| `db.DatabaseNameRegistry` | Backs Piko's internal registry instead of the default in-memory store. |
| `db.DatabaseNameOrchestrator` | Backs the orchestrator queue. |

A SQL database registered under either name keeps that subsystem's state across restarts. Set `MigrationFS` to the matching `wdk/db/db_schema_*` package's `Migrations` so Piko creates the schema on first use. These migration sets record their history in `piko_registry_migrations` and `piko_orchestrator_migrations`, apart from the application's `piko_migrations`, so both subsystems and the application can share one database. A `HistoryTable` set on the engine's `MigrationDialect` overrides that name.

### Migration and query directories

`MigrationDirectory` and `QueryDirectory` on a `DatabaseRegistration` default to `migrations` and `queries`. At runtime `MigrationDirectory` is read from `MigrationFS`, and during code generation both are read from `QueryFS`. When `MigrationDirectory` is empty and `MigrationFS` has no `migrations` directory, the runtime reads migration files from the root of `MigrationFS`. A resolved migration directory with no `.sql` files logs a warning at startup.

## Code-generation config

Piko runs generation during `go run ./cmd/generator/ sql` (or `all`) for every registered database that sets `QueryFS`, and tools can run it directly with `db.Generate`:

```go
result, err := db.Generate(ctx, db_engine_postgres.Postgres(), db.GenerateRequest{
    Files:              os.DirFS("db"),
    PackageName:        "store",
    MigrationDirectory: "migrations",
    QueryDirectory:     "queries",
    TypeOverrides:      []db.TypeOverride{{SQLTypeName: "public.mood", GoPackage: "example.com/app/domain", GoName: "Mood"}},
    CustomFunctions:    nil,
    Driver:             db.DriverDatabaseSQL,
})
```

`result.Files` holds the generated Go, `result.Diagnostics` every error, warning and hint, and `result.QueryCount` the number of query methods. `TypeOverride` entries force a SQL type to a specific Go type, and `CustomFunction` entries register stored functions that the engine would not otherwise know about.

## See also

- [How to write and run database migrations](../how-to/database/migrations.md).
- [How to write type-safe database queries](../how-to/database/queries.md).
- [How to swap database engines](../how-to/database/swapping-engines.md).
- Scenarios: [022 SQLite](../../examples/scenarios/022_database_sqlite/), [023 MySQL](../../examples/scenarios/023_database_mysql/), [024 PostgreSQL](../../examples/scenarios/024_database_postgres/), [025 DuckDB](../../examples/scenarios/025_database_duckdb/).

Seagull's repository holds the integration tests for each dialect, and Piko's own end-to-end suite is [`tests/integration/db_seagull_sqlite`](https://github.com/piko-sh/piko/tree/master/tests/integration/db_seagull_sqlite).
