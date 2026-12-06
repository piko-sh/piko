---
title: How to test pages, components, and actions
description: Write unit tests and benchmarks for .pk pages, PKC components, and server actions with the pikotest harness.
nav:
  sidebar:
    section: "how-to"
    subsection: "testing"
    order: 140
---

# How to test pages, components, and actions

This guide shows how to write unit tests for compiled `.pk` pages and for server actions with the `pikotest` harness.

## See a complete test

The following test renders the customers page with a mock repository and checks its rows, heading and title. The sections after it explain each part:

```go
package pages_test

import (
    "context"
    "testing"

    "piko.sh/piko"
    customers "myapp/dist/pages/pages_customers_abc123"
    "myapp/internal/deps"
)

func TestCustomersPage(t *testing.T) {
    mockRepo := &MockCustomerRepo{Customers: []Customer{{Name: "Acme"}}}
    ctx := context.WithValue(context.Background(), deps.RepoKey{}, mockRepo)

    request := piko.NewTestRequest("GET", "/customers").Build(ctx)

    tester := piko.NewComponentTester(t, customers.BuildAST)
    view := tester.Render(request, piko.NoProps{})

    view.QueryAST(".customer-row").Count(1)
    view.QueryAST("h1").HasText("Customers")
    view.AssertTitle("Customers - MyApp")
}
```

## Lay out test files

Place test files next to the compiled component package in the `dist/` output directory:

```
dist/
  pages/
    pages_customers_abc123/
      component.go       // generated component
      component_test.go  // your test
```

You can also put tests wherever suits the project, as long as each test imports the generated component package.

## Build a test request

`piko.NewTestRequest(method, path)` returns a fluent builder. The final `Build` call takes the context, which carries cancellation, deadlines and any dependencies you inject:

```go
request := piko.NewTestRequest("GET", "/customers").
    WithQueryParam("sort", "desc").
    WithPathParam("id", "123").
    WithLocale("fr").
    Build(ctx)
```

The [testing API reference](../reference/testing-api.md#request-builder) lists every `With*` method.

## Inject dependencies through context

To replace a repository, clock or service with a mock, put the mock in the context that you pass to `Build`. Use a dedicated struct type as the context key, declared in a package that both the page and the test import, because a plain string key can collide with keys from other packages:

```go
// In myapp/internal/deps.
type RepoKey struct{}
```

The test then stores the mock under that key:

```go
mockRepo := &MockCustomerRepo{Customers: []Customer{{Name: "Acme"}}}
ctx := context.WithValue(context.Background(), deps.RepoKey{}, mockRepo)

request := piko.NewTestRequest("GET", "/").Build(ctx)
```

`Render` reads the mock back from the request context:

```go
func Render(r *piko.RequestData, props piko.NoProps) (Response, piko.Metadata, error) {
    repo := r.Context().Value(deps.RepoKey{}).(CustomerRepository)
    customers := repo.GetAll()
    // ...
}
```

A minimal mock records which methods ran, so that the test can check the code path:

```go
type MockCustomerRepo struct {
    Customers    []Customer
    GetAllCalled bool
    ShouldError  bool
}

func (m *MockCustomerRepo) GetAll() []Customer {
    m.GetAllCalled = true
    return m.Customers
}
```

## Assert against the template AST

`view.QueryAST(selector)` runs a CSS selector against the rendered template's abstract syntax tree (AST). AST queries are faster than rendering HTML and skip the renderer entirely. You can chain assertion methods such as `Count`, `HasText`, `HasAttribute` and `HasClass` on the result, and the [testing API reference](../reference/testing-api.md#ast-queries) lists them all:

```go
view.QueryAST("h1").HasText("Customers")
view.QueryAST(".customer-row").Count(10)
view.QueryAST("input[name='email']").HasAttribute("type", "email")
view.QueryAST(":not(.hidden)").MinCount(1)
```

The selectors support combinators, attribute selectors and pseudo-classes such as `:nth-child`, `:not` and `:first-of-type`.

To work on a subset of the matches, narrow them with `First()`, `At(i)` or `Filter`. The `Filter` callback receives a `*runtime.TemplateNode`, so import `piko.sh/piko/wdk/runtime` for the type:

```go
active := view.QueryAST(".customer-row").Filter(func(n *runtime.TemplateNode) bool {
    status, _ := n.GetAttribute("data-status")
    return status == "active"
})
active.Count(5)
```

## Assert metadata

The values a page sets in `piko.Metadata`, such as its title, description, status code, redirects and Open Graph tags, each have a dedicated `Assert*` method on the view:

```go
view.AssertTitle("Customers - MyApp")
view.AssertStatusCode(200)
view.AssertCanonicalURL("https://example.com/customers")
view.AssertHasOGTag("og:title", "Customers")
```

The [testing API reference](../reference/testing-api.md#state-and-metadata) lists every assertion, and the [metadata fields reference](../reference/metadata-fields.md) defines the underlying fields.

## Render HTML when you need it

AST queries cover most cases. When a test needs the full rendered HTML, for example for snapshot tests or checks on rendered attributes, call `HTMLString()`:

```go
html := view.HTMLString()
assert.Contains(t, html, "<h1>Customers</h1>")
```

The tester renders HTML with a built-in renderer, so no setup is needed. That renderer does not resolve asset URLs or add CSRF tokens, so your snapshots leave both out. To render with a different service, pass `piko.WithRenderer(renderer)` to `NewComponentTester`, as the [testing API reference](../reference/testing-api.md#html-rendering-and-snapshots) explains.

## Test server actions

`piko.NewActionTester(t, entry)` runs an action through an `ActionHandlerEntry`, which pairs a function that creates the action with a function that invokes it. Build the entry in the test from your own action struct, then call `Invoke(ctx, arguments)` with the parameter map and check the returned `*ActionResultView`. In this example the mock reaches the action through a `Repo` field that `Create` sets:

```go
package actions_test

import (
    "context"
    "testing"

    "github.com/stretchr/testify/assert"
    "piko.sh/piko"
    "myapp/actions/customer"
)

func TestCustomerCreateAction_Success(t *testing.T) {
    mockRepo := &MockCustomerRepo{}

    entry := piko.ActionHandlerEntry{
        Name:   "customer.Create",
        Method: "POST",
        Create: func() any { return &customer.CreateAction{Repo: mockRepo} },
        Invoke: func(ctx context.Context, action any, arguments map[string]any) (any, error) {
            name, _ := arguments["name"].(string)
            email, _ := arguments["email"].(string)
            return action.(*customer.CreateAction).Call(customer.CreateInput{
                Name:  name,
                Email: email,
            })
        },
    }

    tester := piko.NewActionTester(t, entry)
    result := tester.Invoke(context.Background(), map[string]any{
        "name":  "Acme Corp",
        "email": "contact@acme.com",
    })

    result.AssertSuccess()
    result.AssertHelper("redirect")
    assert.True(t, mockRepo.CreateCalled)
}
```

The `Invoke` function converts the harness's `map[string]any` into the action's typed input, which the generated registry does for you in production.

Pass `nil` to `tester.Invoke` for an action with no parameters. To check that an action fails, assert on the error:

```go
result := tester.Invoke(context.Background(), map[string]any{"email": "bad"})

result.AssertError()
result.AssertErrorContains("invalid email")
```

To check that the action added no helpers, use `result.AssertNoHelpers()`. For direct access to the response data, call `result.Data()` or `result.Err()`. The [testing API reference](../reference/testing-api.md#action-result-view) lists every action assertion and accessor.

## Snapshot unexpected regressions

`MatchSnapshot(name)` writes a golden file on the first run and compares the output with it on later runs:

```go
view := tester.Render(request, piko.NoProps{})
view.MatchSnapshot("customers-page")
```

Snapshots live in `__snapshots__/<test-directory>/<name>.golden.html`. After an intentional change, regenerate them:

```bash
PIKO_UPDATE_SNAPSHOTS=1 go test ./...
```

## Benchmark a page

`tester.Benchmark(req, props)` runs the render in a benchmark loop, so pass it a `*testing.B` when you create the tester:

```go
func BenchmarkCustomersPage(b *testing.B) {
    mockRepo := &MockCustomerRepo{Customers: generateMockCustomers(100)}
    ctx := context.WithValue(context.Background(), deps.RepoKey{}, mockRepo)

    request := piko.NewTestRequest("GET", "/customers").Build(ctx)
    tester := piko.NewComponentTester(b, customers.BuildAST)

    tester.Benchmark(request, piko.NoProps{})
}
```

Run the benchmark with the following command:

```bash
go test -bench=. -benchmem ./pages/...
```

## Write table-driven tests

The component and action testers work well with `t.Run` sub-tests, so you can check several inputs in one test:

```go
tests := []struct {
    name     string
    mockData []Customer
    want     int
}{
    {"empty", []Customer{}, 0},
    {"two customers", []Customer{{Name: "Acme"}, {Name: "Beta"}}, 2},
}

for _, tt := range tests {
    t.Run(tt.name, func(t *testing.T) {
        ctx := context.WithValue(context.Background(), deps.RepoKey{},
            &MockCustomerRepo{Customers: tt.mockData})
        request := piko.NewTestRequest("GET", "/").Build(ctx)

        view := piko.NewComponentTester(t, customers.BuildAST).Render(request, piko.NoProps{})
        view.QueryAST(".customer-row").Count(tt.want)
    })
}
```

## Run the tests

The usual `go test` commands apply, and the following list covers the common cases:

```bash
go test ./...                              # everything
go test -v ./pages/...                     # one package, verbose
go test -run TestCustomersPage ./pages/... # one test
go test -cover ./...                       # coverage
go test -bench=. -benchmem ./...           # benchmarks
go test -race ./...                        # race detection
PIKO_UPDATE_SNAPSHOTS=1 go test ./...      # refresh snapshots
```

## See also

- [Testing API reference](../reference/testing-api.md) for every builder method, assertion and option.
- [Browser testing harness reference](../reference/browser-testing.md) for end-to-end browser tests.
- [Server actions reference](../reference/server-actions.md) for the action API under test.
- [Metadata fields reference](../reference/metadata-fields.md) for the fields that metadata assertions inspect.
