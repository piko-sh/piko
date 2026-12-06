---
title: How to write type-safe database queries
description: Author SQL query files, annotate them for the generator, and call the generated Go methods from actions.
nav:
  sidebar:
    section: "how-to"
    subsection: "database"
    order: 20
---

# How to write type-safe database queries

Piko generates type-safe Go methods from annotated SQL, so you write the SQL and the generator produces the Go. This guide covers the annotation syntax and the generation workflow.

## Place queries under `db/queries/`

Group related queries into one file per topic:

```
db/
  queries/
    tasks.sql
    users.sql
    comments.sql
```

Each file produces one `<name>.sql.go` under `db/generated/`. The file name only affects where the code lands, because the method name comes from the query's annotation.

## Annotate every query

Each query needs a single `piko.query(...)` header. The first two
arguments are positional, the PascalCase Go method `name` and the
`command`, which sets how the query runs. Further flags, such as
`dynamic`, `readonly`, `nullable` and `group_by`, are optional keyword
arguments.

```sql
-- piko.query(ListTasks, many)
SELECT id, title, completed, created_at
FROM tasks
ORDER BY created_at DESC;

-- piko.query(GetTask, one)
SELECT id, title, completed, created_at
FROM tasks
WHERE id = ?;

-- piko.query(CreateTask, one)
INSERT INTO tasks (title, created_at) VALUES (?, ?)
RETURNING id, title, completed, created_at;

-- piko.query(ToggleComplete, exec)
UPDATE tasks
SET completed = CASE WHEN completed = 0 THEN 1 ELSE 0 END
WHERE id = ?;

-- piko.query(DeleteTask, exec)
DELETE FROM tasks WHERE id = ?;
```

You can also name the positional arguments, so these two forms are
equivalent:

```sql
-- piko.query(GetUser, one)                      -- positional
-- piko.query(name: GetUser, command: one)       -- keyword-as-positional
```

Use whichever form reads more clearly. The positional form is shorter
for one-line queries, and names help the reader through a long header
with many keywords. The two positional arguments are:

| Position / Key | Purpose |
|---|---|
| 1 (positional) `name` | Method name on the `Queries` struct. PascalCase. Must be unique within the whole `queries/` folder. |
| 2 (positional) `command` | Execution pattern. One of nine kinds. |

The commands you reach for most are `one`, `many`, `exec`, `execrows`, and `execresult`:

| Kind | Returns | Use |
|---|---|---|
| `one` | A single row struct, or `sql.ErrNoRows`. | `SELECT ... LIMIT 1`, `INSERT ... RETURNING`, or any single-row read. |
| `many` | `[]Row`. | `SELECT` returning zero or more rows. |
| `exec` | `error` only. | `INSERT`, `UPDATE`, `DELETE` where you do not need to inspect the result. |
| `execrows` | `(int64, error)`, the number of rows affected. | Mutations where the caller needs the affected-row count. |
| `execresult` | `(sql.Result, error)`. | Mutations where the caller needs `LastInsertId()` or the full `sql.Result`. |

The remaining four, `batch`, `stream`, `copyfrom` and `asyncexec`, cover batched execution, streamed iteration, bulk `COPY` inserts and fire-and-forget mutations that the server completes in the background, such as ClickHouse `ALTER UPDATE` and `DELETE`. See the [querier reference](../../reference/querier.md) for all nine kinds and their exact return types.

## Run the generator

Inside your scaffolded project, run the generator that the scaffold created at `cmd/generator/main.go`:

```bash
go run ./cmd/generator/main.go all
```

This command lives in your project rather than in the Piko repository. The generator reads `db/queries/*.sql`, takes column types from the schema your migrations build, and writes Go under `db/generated/`, so rerun it after every SQL change. The scaffold's Air configuration (`.air.toml`) runs the generator on each rebuild, but it only watches `.go`, `.pk` and `.json` files, so after you change a `.sql` file, run the generator yourself or add `sql` to `include_ext`.

Do not edit files under `generated/` by hand, because the next run overwrites them.

## Call the generated methods

Build the `Queries` struct from the registered database and call its methods directly:

```go
package tasks

import (
    "piko.sh/piko"
    "piko.sh/piko/wdk/db"

    generated "myapp/db/generated"
)

type ListAction struct {
    piko.ActionMetadata
}

type ListResponse struct {
    Tasks []generated.ListTasksRow `json:"tasks"`
}

func (a *ListAction) Call() (ListResponse, error) {
    database, err := db.GetDatabaseConnection("primary")
    if err != nil {
        return ListResponse{}, piko.Errorf("could not open database", "get database: %w", err)
    }
    queries := generated.New(database)

    tasks, err := queries.ListTasks(a.Ctx())
    if err != nil {
        return ListResponse{}, piko.Errorf("could not load tasks", "list tasks: %w", err)
    }

    return ListResponse{Tasks: tasks}, nil
}
```

`db.GetDatabaseConnection(name)` returns the `*sql.DB` registered under that name with `piko.WithDatabase`. When you split reads and writes, use `db.GetDatabaseReader(name)` and `db.GetDatabaseWriter(name)` instead.

## Parameters

Positional placeholders, `?` on SQLite, MySQL and MariaDB and `$1`, `$2` and so on for PostgreSQL, become Go parameters:

- **One placeholder** becomes a single typed argument named after the column it binds to, as in `DeleteTask(ctx, id int64) error`. Without a `piko.param` directive, Piko takes the name from the bound column, and a placeholder bound to no column is named after its position, such as `p1`.
- **Several placeholders** become a typed params struct whose fields are named in the same way, as in `CreateTask(ctx, params CreateTaskParams) (CreateTaskRow, error)` with `CreateTaskParams{Title: ..., CreatedAt: ...}`.

Go types come from the schema. On SQLite, `TEXT NOT NULL` becomes `string`, `INTEGER NOT NULL` becomes `int32`, and an `INTEGER PRIMARY KEY`, which is SQLite's 64-bit row id, becomes `int64`. Other engines use their own sizes.

### Naming parameters with directives

To give a positional placeholder a Go field name, add a `piko.param`
line above the query that names it:

```sql
-- piko.query(FindUser, one)
-- $1 as piko.param(user_id)
-- $2 as piko.param(email, optional: true)
SELECT id, name FROM users
WHERE id = $1 AND ($2::text IS NULL OR email = $2);
```

`piko.param(<name>)` produces a required field, and the generator
builds `FindUserParams{UserID: ..., Email: ...}` from the directives.
Adding `optional: true` makes the field a pointer that callers may
leave as nil. The SQL does not change, so the query has to switch the
predicate off itself when the value is NULL, which is what the
`($2::text IS NULL OR email = $2)` idiom does. On PostgreSQL, cast an
optional parameter where it first appears, as in `$2::text IS NULL`,
so the server knows its type.

On SQLite, you can write the numbered form `?1`, `?2` in the same way.
MySQL and MariaDB use plain `?` placeholders, numbered by position.
Named placeholders such as `:email` also work on every engine except
ClickHouse, and they keep their own name, so a `piko.param` line for
one only needs to add qualities, as in `:email as piko.param(optional: true)`.

`piko.param` is the only parameter directive, and its keyword arguments cover the common cases:

- `optional: true` makes the field a pointer that the caller can pass as nil, which binds NULL.
- `kind: slice` expands a Go slice into IN-list placeholders.
- `default:` and `max:` set a default and an inclusive cap for a numeric parameter, such as one in a `LIMIT` or `OFFSET` clause.
- `type:` and `nullable:` override the inferred SQL type and nullability.

See the [querier reference](../../reference/querier.md) for every keyword. To check a dynamic `ORDER BY` against a fixed list of allowed columns, use `piko.sortable` instead, as this example shows alongside `piko.param`:

```sql
-- piko.query(BrowseProducts, many)
-- $1 as piko.param(category, optional: true)
-- piko.sortable(order_by, columns: [name, price, created_at])
SELECT id, name, price, category FROM products
WHERE ($1::text IS NULL OR category = $1)
```

`piko.sortable` is a standalone header. It binds no placeholder, so it
takes no `$N as` prefix, and you do not write an `ORDER BY` clause in
the SQL body. Instead, the generated code appends an `ORDER BY` after
checking it against the allowed columns, and the caller picks the sort
column and direction at runtime through a generated input field. Leave
off any trailing semicolon on a sortable query, because the generator
adds the `ORDER BY` to the end of the SQL.

See the [querier reference](../../reference/querier.md) for every
directive, including `piko.embed` for nested struct
projections and `piko.migration(readonly:)` for migration-side function overrides.

### Nullable columns

A column that can hold NULL becomes a `Null[T]` field, which the
generator declares in `piko_null.go` beside your queries. `Valid`
reports whether the field holds a value, and `V` holds it. `Get()`
returns both, `Ptr()` converts the value to a `*T`, and `NullOf(value)`
and `NullFrom(pointer)` build one. A parameter that accepts NULL and
is not `optional` uses the same type.

After fetching an author, check whether a nullable field has a value:

```go
if bornYear, ok := author.BornYear.Get(); ok {
    fmt.Println("born", bornYear)
}
```

Pass `generated.NullOf(int32(5))` for a nullable argument that holds a value.

Some nullable values stay pointers instead of `Null[T]`:

- an `optional: true` parameter, so that passing nil binds NULL
- a column with a `go_type` override
- nullable array elements and map values, as in `[]*int32`
- nullable structs, composites, maps, arrays and network addresses
- an outer-joined embed
- a type that is already a pointer

See the [querier reference](../../reference/querier.md) for the full rules.

### Custom Go types per column

Sometimes the generator cannot work out a column's Go type precisely,
or you want to map a column to a Go type from another package, such as
`uuid.UUID` or your own domain type. In both cases, use `piko.column`:

```sql
-- piko.query(GetUserUUID, one)
-- piko.column(id, go_type: "github.com/google/uuid.UUID")
SELECT id, email FROM users WHERE id = $1;
```

The generated row struct field uses `uuid.UUID`, and the file imports
`github.com/google/uuid`. A nullable column becomes `*uuid.UUID`. Your
custom type must implement `sql.Scanner` for `database/sql` engines,
or the equivalent interface for `pgx`.

To override a column everywhere, declare `piko.column` in the
migration file above the `CREATE TABLE`. Every query that selects the
column unchanged inherits the override, but a cast or function call on
the column drops it.

```sql
-- piko.column(users.id, go_type: "github.com/google/uuid.UUID")
CREATE TABLE users (id UUID PRIMARY KEY, ...);
```

## Write queries

The commands map onto the usual statements. An `INSERT` that returns the row uses `one`:

```sql
-- piko.query(CreateAuthor, one)
INSERT INTO authors (name, email) VALUES (?, ?)
RETURNING id, name, email, created_at;
```

Use `one` when the `INSERT` has a `RETURNING` clause, and `exec` when it does not. An `UPDATE` that returns nothing uses `exec`:

```sql
-- piko.query(SetAuthorEmail, exec)
UPDATE authors SET email = ? WHERE id = ?;
```

A `DELETE` uses `exec` as well:

```sql
-- piko.query(DeleteAuthor, exec)
DELETE FROM authors WHERE id = ?;
```

## Complex read queries

The generator handles joins, common table expressions, window functions, subqueries and analytics-style queries. The `many` command in the `piko.query(...)` header tells it to return a slice, and the selected columns become the fields of the generated row type:

```sql
-- piko.query(GetTopProductsByRevenue, many)
WITH ranked AS (
    SELECT
        p.id,
        p.name,
        p.category,
        SUM(o.total) AS revenue,
        ROW_NUMBER() OVER (PARTITION BY p.category ORDER BY SUM(o.total) DESC) AS category_rank
    FROM products p
    JOIN orders o ON o.product_id = p.id
    GROUP BY p.id, p.name, p.category
)
SELECT id, name, category, revenue, category_rank
FROM ranked
WHERE category_rank <= $1
ORDER BY revenue DESC;
```

The generator works out every column type from the schema your migrations build.

## Transactions

Wrap a set of queries in a transaction with `RunInTx`:

```go
queries := generated.New(database)

err := queries.RunInTx(ctx, database, func(q *generated.Queries) error {
    if err := q.DebitAccount(ctx, params1); err != nil {
        return err
    }
    if err := q.CreditAccount(ctx, params2); err != nil {
        return err
    }
    return nil
})
```

`RunInTx` opens a transaction and runs the closure, then commits when the closure returns nil or rolls back when it returns an error.

To control the transaction yourself, begin it on the connection and bind the queries to it with `WithTx`:

```go
tx, err := database.BeginTx(ctx, nil)
if err != nil {
    return err
}
defer tx.Rollback()

txQueries := queries.WithTx(tx)
if err := txQueries.Something(ctx, ...); err != nil {
    return err
}

return tx.Commit()
```

## Read replicas

To send reads to a replica and writes to the primary, build the queries with both connections:

```go
queries := generated.NewWithReplica(writerDB, readerDB)
```

Each generated method routes by whether the generator found the query read-only, so read-only queries go to the reader and mutating queries go to the writer. You can override this with the `readonly:` keyword on `piko.query`. A `SELECT` that calls a data-modifying function goes to the writer, even with `one` or `many` as its command.

## Keep queries out of template expressions

Call the generated methods from Go code, meaning an action's `Call`, a page or partial `Render` function, or a package they import, and pass the results to the template. Do not call them from template expressions, because templates expect data already shaped for display rather than database calls.

## See also

- [Querier reference](../../reference/querier.md) for every directive and generated method.
- [How to write and run database migrations](migrations.md) for the schema the generator reads.
- [How to swap database engines](swapping-engines.md) for moving queries to another engine.
- [Server actions reference](../../reference/server-actions.md) for calling queries from actions.
- Scenarios: [022 SQLite](../../../examples/scenarios/022_database_sqlite/), [024 PostgreSQL](../../../examples/scenarios/024_database_postgres/) for analytics-style queries.
