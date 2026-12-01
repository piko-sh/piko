---
title: Data-backed pages with the querier
description: Build a task manager backed by SQLite, using the type-safe querier that the project's generator produces.
nav:
  sidebar:
    section: "tutorials"
    subsection: "side-quest"
    order: 50
---

# Data-backed pages with the querier

In this tutorial we build a task manager backed by SQLite, where users add, toggle and delete tasks that persist across restarts. The task list is a `public` partial that reloads after each change, so the list stays up to date without a full page navigation.

<p align="center">
  <img src="../diagrams/tutorial-05-preview.svg"
       alt="Preview of the finished task manager: a browser at /tasks with an add input, three tasks (one checked with its label struck through), and a delete button per row. A SQLite database cylinder sits behind the browser to show the querier persistence layer."
       width="500"/>
</p>

Start from a fresh project created with `piko new` (see [Install and run](../get-started/install.md)). You need the skills from [Shipping a real site](04-shipping-a-real-site.md), but not its code.

## Step 1: Add SQLite and the querier

The project needs a SQLite driver and Piko's database packages, so add them from the project root:

```bash
go get modernc.org/sqlite
go get piko.sh/piko/wdk/db
go get piko.sh/piko/wdk/db/db_engine_sqlite
```

`modernc.org/sqlite` is a pure-Go driver, so `CGO_ENABLED=0` builds keep working.

## Step 2: Write the schema migration

Create `db/migrations/001_tasks.up.sql` to define the tasks table. The startup code in step 5 applies pending migrations in order.

```sql
CREATE TABLE IF NOT EXISTS tasks (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  title TEXT NOT NULL,
  completed INTEGER NOT NULL DEFAULT 0,
  created_at INTEGER NOT NULL
);
```

The server reads the migrations from inside the binary, so embed the folder in `db/schema.go`:

```go
package db

import "embed"

//go:embed migrations/*.sql
var Migrations embed.FS
```

## Step 3: Write SQL queries with Piko annotations

Each query is plain SQL with a comment above it that tells the generator what to call the Go method and what it returns. Create `db/queries/tasks.sql`:

```sql
-- piko.query(ListTasks, many)
SELECT id, title, completed, created_at
FROM tasks
ORDER BY created_at DESC;

-- piko.query(CreateTask, one)
INSERT INTO tasks (title, completed, created_at)
VALUES (?, 0, ?)
RETURNING id, title, completed, created_at;

-- piko.query(ToggleComplete, exec)
UPDATE tasks SET completed = CASE WHEN completed = 0 THEN 1 ELSE 0 END
WHERE id = ?;

-- piko.query(DeleteTask, exec)
DELETE FROM tasks WHERE id = ?;
```

In `piko.query(Name, command)`, `many` returns a slice of rows, `one` returns one row and `exec` returns only an error. See the [querier reference](../reference/querier.md) for other commands and options.

## Step 4: Run the generator

The generator turns the annotated SQL into Go, but first it needs to know which database engine the queries are written for. Update `cmd/generator/main.go` so that it passes the SQLite database as an extra option to the scaffold's `internal.NewGenerator`:

```go
package main

import (
    "context"
    "os"

    "myapp/internal"
    "piko.sh/piko"
    "piko.sh/piko/wdk/db"
    "piko.sh/piko/wdk/db/db_engine_sqlite"
    "piko.sh/piko/wdk/logger"
)

func main() {
    logger.AddPrettyOutput()

    mode := internal.GenerateModeManifest
    if len(os.Args) > 1 {
        mode = os.Args[1]
    }

    ssr := internal.NewGenerator(
        piko.WithDatabase("tasks", &db.DatabaseRegistration{
            EngineConfig: db_engine_sqlite.SQLite(),
            QueryFS:      os.DirFS("db"),
        }),
    )
    if err := ssr.Generate(context.Background(), mode); err != nil {
        panic(err)
    }
}
```

Replace `myapp` with your module name from `go.mod`, then run the generator:

```bash
go run ./cmd/generator/main.go all
```

The `QueryFS` line tells the generator to read your SQL from the `db` folder. The generator writes typed Go to `db/generated/`. Each SQL file becomes a `<name>.sql.go` file with typed methods and result structs, so `ListTasks` returns `[]ListTasksRow`. Run the generator again after every SQL change.

## Step 5: Wire the database at bootstrap

Replace `cmd/main/main.go` with the following startup code. It opens SQLite, applies pending migrations and supplies the connection to `internal.NewServer`.

```go
package main

import (
    "context"
    "database/sql"
    "fmt"
    "os"

    _ "modernc.org/sqlite"

    taskdb "myapp/db"
    _ "myapp/dist"
    "myapp/internal"
    "piko.sh/piko"
    "piko.sh/piko/wdk/db"
    "piko.sh/piko/wdk/db/db_engine_sqlite"
    "piko.sh/piko/wdk/logger"
)

// Version is the release identity stamped into the binary at build time.
var Version string

func main() {
    logger.AddPrettyOutput()

    command := internal.RunModeDev
    if len(os.Args) > 1 {
        command = os.Args[1]
    }

    database, err := openDatabase()
    if err != nil {
        fmt.Fprintf(os.Stderr, "piko: %v\n", err)
        os.Exit(1)
    }

    extras := []internal.Option{
        piko.WithDatabase("tasks", &db.DatabaseRegistration{
            DB:           database,
            EngineConfig: db_engine_sqlite.SQLite(),
        }),
    }
    if Version != "" {
        extras = append(extras, piko.WithReleaseID(Version))
    }

    ssr := internal.NewServer(command, extras...)
    if err := ssr.Run(command); err != nil {
        fmt.Fprintf(os.Stderr, "piko: %v\n", err)
        os.Exit(1)
    }
}

// openDatabase opens ./data/tasks.db and applies the migrations.
func openDatabase() (*sql.DB, error) {
    if err := os.MkdirAll("./data", 0o755); err != nil {
        return nil, err
    }

    database, err := sql.Open("sqlite", "file:./data/tasks.db")
    if err != nil {
        return nil, err
    }
    database.SetMaxOpenConns(1)

    if _, err := database.Exec(
        "PRAGMA journal_mode=WAL; PRAGMA foreign_keys=ON; PRAGMA busy_timeout=5000",
    ); err != nil {
        return nil, err
    }

    migrator, err := db.NewMigrator(db_engine_sqlite.SQLite(), database, taskdb.Migrations, "migrations")
    if err != nil {
        return nil, err
    }
    if _, err := migrator.Up(context.Background()); err != nil {
        return nil, err
    }
    return database, nil
}
```

For every bootstrap option, including the `WithDatabase` registration model and `*sql.DB` retrieval, see the [bootstrap options reference](../reference/bootstrap-options.md#database).

## Step 6: Build the task list partial

The task list fetches its own rows from the database, and marking its template `public` lets the browser reload it on its own after each change. Create `partials/task-list.pk`:

```piko
<template public>
  <div class="task-list-container">
    <ul class="task-list" p-if="len(state.Tasks) > 0">
      <li p-for="task in state.Tasks" p-key="task.ID"
          p-class="'task-item' + (task.Completed ? ' completed' : '')">
        <button class="toggle-btn" p-on:click="handleToggle(task.ID)">
          <span p-if="task.Completed">&#10003;</span>
          <span p-if="!task.Completed">&#9675;</span>
        </button>
        <span class="task-title" p-text="task.Title"></span>
        <button class="delete-btn" p-on:click="handleDelete(task.ID)">
          &times;
        </button>
      </li>
    </ul>

    <p p-if="len(state.Tasks) == 0" class="empty-message">
      No tasks yet. Add one above.
    </p>
  </div>
</template>

<script type="application/x-go">
package main

import (
    "piko.sh/piko"
    pikoDb "piko.sh/piko/wdk/db"

    "myapp/db/generated"
)

type Task struct {
    ID        int64  `json:"id"`
    Title     string `json:"title"`
    Completed bool   `json:"completed"`
}

type Response struct {
    Tasks []Task `json:"tasks"`
}

func Render(r *piko.RequestData, props piko.NoProps) (Response, piko.Metadata, error) {
    conn, err := pikoDb.GetDatabaseConnection("tasks")
    if err != nil {
        return Response{}, piko.Metadata{}, err
    }

    queries := generated.New(conn)
    rows, err := queries.ListTasks(r.Context())
    if err != nil {
        return Response{}, piko.Metadata{}, err
    }

    taskList := make([]Task, len(rows))
    for i, row := range rows {
        taskList[i] = Task{
            ID:        row.ID,
            Title:     row.Title,
            Completed: row.Completed != 0,
        }
    }

    return Response{Tasks: taskList}, piko.Metadata{}, nil
}
</script>

<script lang="ts">
async function handleToggle(id: number): Promise<void> {
    await action.tasks.Toggle({ id }).call();
    piko.partials.reload("task-list");
}

async function handleDelete(id: number): Promise<void> {
    await action.tasks.Delete({ id }).call();
    piko.partials.reload("task-list");
}
</script>
```

For the `public` keyword and `piko.partials.reload`, see the [PK file format reference](../reference/pk-file-format.md).

## Step 7: Build the tasks page

The page holds the form for adding a task and pulls in the task list partial. Create `pages/tasks.pk`, which serves `/tasks` and leaves the scaffolded home page and its test untouched:

```piko
<template>
  <div id="app">
    <h1>Task Manager</h1>

    <form id="add-form" p-on:submit.prevent="handleAdd($event, $form)">
      <div class="add-row">
        <input type="text" name="title" placeholder="What needs doing?" required />
        <button type="submit">Add</button>
      </div>
    </form>

    <piko:partial is="task_list" />
  </div>
</template>

<script type="application/x-go">
package main

import (
    "piko.sh/piko"

    task_list "myapp/partials/task-list.pk"
)

type Response struct{}

func Render(r *piko.RequestData, props piko.NoProps) (Response, piko.Metadata, error) {
    return Response{}, piko.Metadata{Title: "Task Manager"}, nil
}
</script>

<script lang="ts">
async function handleAdd(event: SubmitEvent, form: FormDataHandle): Promise<void> {
    await action.tasks.Create(form).call();
    piko.partials.reload("task-list");

    const formElement = event.target as HTMLFormElement;
    const input = formElement.querySelector('input[name="title"]') as HTMLInputElement | null;
    if (input) {
        input.value = '';
        input.focus();
    }
}
</script>
```

The page itself has no database state, because the partial fetches its own data.

## Step 8: Write the Create action

The form on the page calls a `Create` action, which inserts a row through the generated querier. Create `actions/tasks/create.go`:

```go
package tasks

import (
    "time"

    "piko.sh/piko"
    "piko.sh/piko/wdk/db"

    "myapp/db/generated"
)

type CreateAction struct {
    piko.ActionMetadata
}

type CreateInput struct {
    Title string `json:"title" validate:"required,min=1,max=500"`
}

type CreateResponse struct {
    ID    int64  `json:"id"`
    Title string `json:"title"`
}

func (a *CreateAction) Call(input CreateInput) (CreateResponse, error) {
    conn, err := db.GetDatabaseConnection("tasks")
    if err != nil {
        return CreateResponse{}, err
    }

    queries := generated.New(conn)
    row, err := queries.CreateTask(a.Ctx(), generated.CreateTaskParams{
        Title:     input.Title,
        CreatedAt: int32(time.Now().Unix()),
    })
    if err != nil {
        return CreateResponse{}, err
    }

    return CreateResponse{ID: row.ID, Title: row.Title}, nil
}
```

`Title` and `CreatedAt` are the two `?` placeholders in the SQL. The generator names each parameter after the column it fills and takes its type from that column. `id` is SQLite's 64-bit row id, so the generated `ID` is an `int64`, and `created_at` is a plain `INTEGER`, so it becomes an `int32`. For the naming rules, named parameters and `piko.param` directives, see the [querier reference](../reference/querier.md).

## Step 9: Add toggle and delete

The partial's buttons call two more actions, which follow the same pattern as `Create`. Create `actions/tasks/toggle.go`:

```go
package tasks

import (
    "piko.sh/piko"
    "piko.sh/piko/wdk/db"

    "myapp/db/generated"
)

type ToggleAction struct {
    piko.ActionMetadata
}

type ToggleInput struct {
    ID int64 `json:"id" validate:"required"`
}

type ToggleResponse struct{}

func (a *ToggleAction) Call(input ToggleInput) (ToggleResponse, error) {
    conn, err := db.GetDatabaseConnection("tasks")
    if err != nil {
        return ToggleResponse{}, err
    }

    queries := generated.New(conn)
    if err := queries.ToggleComplete(a.Ctx(), input.ID); err != nil {
        return ToggleResponse{}, err
    }

    return ToggleResponse{}, nil
}
```

Then create `actions/tasks/delete.go`:

```go
package tasks

import (
    "piko.sh/piko"
    "piko.sh/piko/wdk/db"

    "myapp/db/generated"
)

type DeleteAction struct {
    piko.ActionMetadata
}

type DeleteInput struct {
    ID int64 `json:"id" validate:"required"`
}

type DeleteResponse struct{}

func (a *DeleteAction) Call(input DeleteInput) (DeleteResponse, error) {
    conn, err := db.GetDatabaseConnection("tasks")
    if err != nil {
        return DeleteResponse{}, err
    }

    queries := generated.New(conn)
    if err := queries.DeleteTask(a.Ctx(), input.ID); err != nil {
        return DeleteResponse{}, err
    }

    return DeleteResponse{}, nil
}
```

Run the generator again so it picks up the new actions, and then build the server:

```bash
go run ./cmd/generator/main.go all
go build ./cmd/main
```

## Step 10: Run the app

Start the binary you just built:

```bash
./main
```

Visit `/tasks` on the URL printed at startup, type "buy milk" and press Enter. The partial reloads and the task appears. When you click the toggle button the task gains a strikethrough, and when you click the delete button it disappears. The task list survives restarts, because SQLite stores the rows in `./data/tasks.db`.

## Where to next

When you are ready, continue with one of these:

- Next tutorial: [Testing what you built](06-testing-what-you-built.md) adds pikotest coverage to the task manager.
- Reference: [Querier reference](../reference/querier.md) for the annotation grammar and generator options, and the [bootstrap options reference](../reference/bootstrap-options.md#database) for `WithDatabase`.
- Explanation: [About collections](../explanation/about-collections.md) and [About project structure](../explanation/about-project-structure.md) cover where data layers fit.
- How-to: [Swapping database engines](../how-to/database/swapping-engines.md) for PostgreSQL, MySQL and DuckDB, plus [migrations](../how-to/database/migrations.md) and [queries](../how-to/database/queries.md).
- Runnable source: [`examples/scenarios/022_database_sqlite/`](../../examples/scenarios/022_database_sqlite/) and [`examples/scenarios/023_database_mysql/`](../../examples/scenarios/023_database_mysql/).
