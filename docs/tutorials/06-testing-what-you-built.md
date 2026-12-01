---
title: Testing what you built
description: Add pikotest coverage over the task manager. Component tests, action tests, and one snapshot.
nav:
  sidebar:
    section: "tutorials"
    subsection: "side-quest"
    order: 60
---

# Testing what you built

In this tutorial we add a test suite to the task manager from [Data-backed pages with the querier](05-data-backed-pages.md). The suite covers component tests for the task list, action tests for the Create action, and a markup test for the empty state.

<p align="center">
  <img src="../diagrams/tutorial-06-preview.svg"
       alt="Preview of the finished test suite: a terminal window showing go test output. Three green passing lines cover a component test, an action test and a markup test, with a final badge confirming three of three tests succeeded in under a second."
       width="500"/>
</p>

Before starting, complete [Data-backed pages with the querier](05-data-backed-pages.md), because every test here runs against that project.

## Step 1: Add a database test helper

Each test needs its own empty database, so we start with a helper that opens one in memory and creates the `tasks` table. Create `testhelpers/db.go`:

```go
package testhelpers

import (
    "context"
    "database/sql"
    "testing"

    _ "modernc.org/sqlite"

    "myapp/db/generated"
)

// OpenMemoryDB returns a fresh in-memory SQLite connection seeded with the
// task schema. Each call gives a clean database.
func OpenMemoryDB(t *testing.T) *sql.DB {
    t.Helper()

    db, err := sql.Open("sqlite", ":memory:")
    if err != nil {
        t.Fatalf("open: %v", err)
    }
    t.Cleanup(func() { db.Close() })

    _, err = db.Exec(`
        CREATE TABLE tasks (
          id INTEGER PRIMARY KEY AUTOINCREMENT,
          title TEXT NOT NULL,
          completed INTEGER NOT NULL DEFAULT 0,
          created_at INTEGER NOT NULL
        );
    `)
    if err != nil {
        t.Fatalf("schema: %v", err)
    }

    return db
}

// SeedTasks inserts a small fixture for tests that need existing data.
func SeedTasks(t *testing.T, db *sql.DB, titles ...string) {
    t.Helper()
    q := generated.New(db)
    for i, title := range titles {
        if _, err := q.CreateTask(context.Background(), generated.CreateTaskParams{
            Title:     title,
            CreatedAt: int32(1_700_000_000 + i),
        }); err != nil {
            t.Fatalf("seed: %v", err)
        }
    }
}
```

## Step 2: Make the app read the database from context

At the moment the partial and the actions look up the registered database themselves, so a test has no way to hand them an in-memory one. A small package that checks the request context first solves this. Create `dbconn/conn.go`:

```go
package dbconn

import (
    "context"
    "database/sql"

    "piko.sh/piko/wdk/db"
)

type ctxKey struct{}

func WithConn(ctx context.Context, c *sql.DB) context.Context {
    return context.WithValue(ctx, ctxKey{}, c)
}

func Conn(ctx context.Context) (*sql.DB, error) {
    if c, ok := ctx.Value(ctxKey{}).(*sql.DB); ok {
        return c, nil
    }
    return db.GetDatabaseConnection("tasks")
}
```

Update the task list partial to use the new helper. In `partials/task-list.pk`, replace the connection lookup with:

```go
conn, err := dbconn.Conn(r.Context())
```

Apply the same change to `actions/tasks/create.go`, `toggle.go` and `delete.go`, replacing `db.GetDatabaseConnection("tasks")` with `dbconn.Conn(a.Ctx())`. In each of these files, and in the partial, add `"myapp/dbconn"` to the imports and remove the `piko.sh/piko/wdk/db` import (named `pikoDb` in the partial), which is no longer used.

Production behaviour does not change, because `Conn` falls back to the registered database when no test connection is present.

## Step 3: Write the first component test

A component test renders the partial and checks the result. Create `partials/task_list_pikotest_test.go` next to the partial. The test imports the Go package that the generator writes for the partial under `dist/partials/`, so list that folder to find the exact import path:

```bash
ls dist/partials | grep task_list
# partials_task_list_a1b2c3d4
```

Use the printed directory name (here `partials_task_list_a1b2c3d4`) as the last segment of the import:

```go
package partials_test

import (
    "context"
    "testing"

    "piko.sh/piko"

    taskList "myapp/dist/partials/partials_task_list_a1b2c3d4"
    "myapp/dbconn"
    "myapp/testhelpers"
)

func TestTaskListPartial_EmptyState(t *testing.T) {
    db := testhelpers.OpenMemoryDB(t)
    ctx := dbconn.WithConn(context.Background(), db)

    req := piko.NewTestRequest("GET", "/").Build(ctx)

    tester := piko.NewComponentTester(t, taskList.BuildAST)
    view := tester.Render(req, piko.NoProps{})

    view.QueryAST("ul.task-list").NotExists()
    view.QueryAST("p.empty-message").Exists()
    view.QueryAST("p.empty-message").ContainsText("No tasks yet")
}
```

Run the test:

```bash
go test ./partials/...
```

The test passes.

## Step 4: Cover the populated state

An empty list is only half the story, so add a second test to the same file that seeds three tasks first:

```go
func TestTaskListPartial_PopulatedState(t *testing.T) {
    db := testhelpers.OpenMemoryDB(t)
    testhelpers.SeedTasks(t, db, "buy milk", "walk the dog", "write tests")

    ctx := dbconn.WithConn(context.Background(), db)
    req := piko.NewTestRequest("GET", "/").Build(ctx)

    tester := piko.NewComponentTester(t, taskList.BuildAST)
    view := tester.Render(req, piko.NoProps{})

    view.QueryAST("li.task-item").Count(3)
    view.QueryAST("li.task-item").FirstResult().ContainsText("write tests")
    view.QueryAST("p.empty-message").NotExists()
}
```

Run `go test ./partials/...` again, and both tests pass. `SeedTasks` uses increasing timestamps, so the partial's `ORDER BY created_at DESC` puts "write tests" first.

## Step 5: Tighten the Create action

The `validate:"..."` tags do not run under `pikotest`, so we add an explicit title check at the top of `Call` that the action test can exercise. See [about the action protocol](../explanation/about-the-action-protocol.md) for the reason.

Update `actions/tasks/create.go`:

```go
func (a *CreateAction) Call(input CreateInput) (CreateResponse, error) {
    if strings.TrimSpace(input.Title) == "" {
        return CreateResponse{}, piko.ValidationField("title", "Title is required.")
    }

    conn, err := dbconn.Conn(a.Ctx())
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

Add `"strings"` to the import block. The action tester reports the resulting error through `result.AssertError()` and `result.AssertErrorContains(...)`. See the [errors reference](../reference/errors.md) for `ValidationField` and the 422 mapping.

## Step 6: Write an action test

An action test needs the generated entry for the action it calls, so add a helper that looks it up by name in `testhelpers/actions.go`:

```go
package testhelpers

import (
    "piko.sh/piko"

    actions "myapp/dist/actions"
)

func ActionEntry(name string) piko.ActionHandlerEntry {
    handler, ok := actions.Registry()[name]
    if !ok {
        panic("unknown action: " + name)
    }
    return piko.ActionHandlerEntry{
        Name:   handler.Name,
        Method: handler.Method,
        Create: handler.Create,
        Invoke: handler.Invoke,
        HasSSE: handler.HasSSE,
    }
}
```

Then create `actions/tasks/create_test.go`:

```go
package tasks_test

import (
    "context"
    "testing"

    "piko.sh/piko"

    "myapp/actions/tasks"
    "myapp/dbconn"
    "myapp/testhelpers"
)

func TestCreateAction_Success(t *testing.T) {
    db := testhelpers.OpenMemoryDB(t)
    ctx := dbconn.WithConn(context.Background(), db)

    tester := piko.NewActionTester(t, testhelpers.ActionEntry("tasks.Create"))
    result := tester.Invoke(ctx, map[string]any{
        "title": "buy milk",
    })

    result.AssertSuccess()
    data, ok := result.Data().(tasks.CreateResponse)
    if !ok {
        t.Fatalf("expected tasks.CreateResponse, got %T", result.Data())
    }
    if data.Title != "buy milk" {
        t.Fatalf("got title %q, want buy milk", data.Title)
    }
    if data.ID == 0 {
        t.Fatal("expected a non-zero ID")
    }
}

func TestCreateAction_ValidationError(t *testing.T) {
    db := testhelpers.OpenMemoryDB(t)
    ctx := dbconn.WithConn(context.Background(), db)

    tester := piko.NewActionTester(t, testhelpers.ActionEntry("tasks.Create"))
    result := tester.Invoke(ctx, map[string]any{
        "title": "",
    })

    result.AssertError()
    result.AssertErrorContains("title")
}
```

Run `go test ./actions/tasks/...`, and both tests pass. The empty title trips the check you added in step 5, so the action returns a validation error before it touches the database.

For every `*ActionResultView` assertion, see the [testing API reference](../reference/testing-api.md#action-tester).

## Step 7: Pin the empty-state markup

The last test pins the empty-state markup with AST queries, which check the structure without a golden file to maintain. Add it to the partial test file:

```go
func TestTaskListPartial_EmptyStateMarkup(t *testing.T) {
    db := testhelpers.OpenMemoryDB(t)
    ctx := dbconn.WithConn(context.Background(), db)

    req := piko.NewTestRequest("GET", "/").Build(ctx)
    tester := piko.NewComponentTester(t, taskList.BuildAST)
    view := tester.Render(req, piko.NoProps{})

    view.QueryAST("ul.task-list").NotExists()
    view.QueryAST("p.empty-message").Exists()
    view.QueryAST("p.empty-message").HasText("No tasks yet. Add one above.")
    view.QueryAST("div.task-list-container").Exists()
}
```

Each assertion checks one part of the structure. If a future change drops the empty-message paragraph, renames the wrapper class or shows the list too early, the matching line fails with a clear message, and the change to the test shows up plainly in a pull request.

## Step 8: Run everything

Finally, run every test in the project, including the home page test that the wizard scaffolded:

```bash
go test ./...
```

The full suite passes in well under a second.

## Where to next

When you are ready, continue with one of these:

- Next tutorial: [Going multilingual](07-going-multilingual.md) adds i18n to the blog from tutorial 04.
- Reference: [Testing API reference](../reference/testing-api.md) for the full builder, tester and assertion API, and [browser testing reference](../reference/browser-testing.md).
- Explanation: [About browser testing](../explanation/about-browser-testing.md) covers the runtime model used by the headless harness.
- How-to: [Testing](../how-to/testing.md) for mocking, benchmarking and table-driven patterns, and [browser testing](../how-to/browser-testing.md) for client-side and middleware coverage.
- Runnable source: [`examples/scenarios/022_database_sqlite/`](../../examples/scenarios/022_database_sqlite/) is the canonical task-manager scenario this tutorial extends.
