---
title: Testing API
description: The pikotest surface, covering the request builder, component and action testers, view assertions, and AST query results.
nav:
  sidebar:
    section: "reference"
    subsection: "testing"
    order: 230
---

# Testing API

The `piko.sh/piko` package exposes a unit-test harness for pages, PKC components, and server actions. This page lists every public symbol. For recipes, see [how to test pages, components, and actions](../how-to/testing.md), and for browser-driven end-to-end tests, see the [browser testing harness reference](browser-testing.md).

## Request builder

The test harness builds request data through the following constructor:

```go
func NewTestRequest(method, path string) *RequestBuilder
```

`NewTestRequest` returns a fluent `*RequestBuilder`. A chain of `With*` calls ends with `Build(ctx)`, which returns a `*RequestData`, or `BuildHTTPRequest(ctx)`, which returns both an `*http.Request` and a `*RequestData`. `Build` and `BuildHTTPRequest` take the context, so the builder has no `WithContext` method. The builder has the following methods:

| Method | Purpose |
|---|---|
| `WithQueryParam(key, value)` | Add a single URL query parameter. |
| `WithQueryParams(map[string][]string)` | Add multiple query parameters. |
| `WithPathParam(key, value)` | Add a single route path parameter. |
| `WithPathParams(map[string]string)` | Add multiple path parameters. |
| `WithFormData(key, value)` | Add a single form field. |
| `WithFormDataMap(map[string][]string)` | Add multiple form fields. |
| `WithLocale(locale)` | Set the request locale. |
| `WithDefaultLocale(locale)` | Set the fallback locale. |
| `WithHost(host)` | Set the Host header. |
| `WithHeader(key, value)` | Add an HTTP header. |
| `WithGlobalTranslations(map)` | Seed global translations. |
| `WithLocalTranslations(map)` | Seed component-scoped translations. |
| `WithCollectionData(any)` | Seed collection data for `p-collection` pages. |
| `Build(ctx)` | Return `*RequestData`. |
| `BuildHTTPRequest(ctx)` | Return `(*http.Request, *RequestData)`. |

## Component tester

A component tester renders one compiled page or component, and the following function creates it:

```go
func NewComponentTester(tb testing.TB, buildAST BuildASTFunc, opts ...ComponentOption) *ComponentTester
```

`buildAST` is the generated `BuildAST` function from the compiled component package at `dist/pages/.../`. The tester has the following methods:

| Method | Purpose |
|---|---|
| `Render(req, props)` | Return a `*TestView` bound to the rendered output. |
| `Benchmark(req, props)` | Run the render in a benchmark loop (the method calls `b.ResetTimer()` internally). |

| Option | Purpose |
|---|---|
| `piko.WithPageID(id)` | Set the page identifier used in renders and error messages. Defaults to `test-component`. |
| `piko.WithRenderer(renderer)` | Replace the renderer behind `HTML()`, `HTMLString()` and `MatchSnapshot()`. The value must implement the render service interface. A nil value keeps the default. |

## Test view

A `*TestView` exposes the rendered AST, the metadata and helper assertions, which the following sections group by purpose.

### State and metadata

| Method | Purpose |
|---|---|
| `State() any` | Return the rendered component state. |
| `AssertState(func(state any))` | Run a callback against the typed state for fine-grained assertions. |
| `Metadata()` | Return the internal metadata struct. |
| `AssertTitle(s)` | Assert `Metadata.Title`. |
| `AssertDescription(s)` | Assert `Description`. |
| `AssertLanguage(s)` | Assert `Language`. |
| `AssertCanonicalURL(s)` | Assert `CanonicalURL`. |
| `AssertStatusCode(n)` | Assert `Metadata.Status`, treating `0` as `200`. Production responses ignore this field, so a real status comes from a typed error. |
| `AssertDefaultStatusCode()` | Assert that the render left `Metadata.Status` unset. |
| `AssertClientRedirect(url)` | Assert that `Metadata.ClientRedirect` equals `url`. |
| `AssertServerRedirect(url)` | Assert that `Metadata.ServerRedirect` equals `url`. |
| `AssertHasMetaTag(name, content)` | Assert a `<meta>` entry. |
| `AssertHasOGTag(property, content)` | Assert an Open Graph tag. |
| `AssertHasJSScript()` / `AssertNoJSScript()` | Assert client-script presence. |
| `AssertJSScriptURLs(expected []string)` | Assert the exact set of script URLs. |
| `AssertJSScriptURLContains(substr)` | Assert that some script URL contains the substring. |

### AST queries

```go
func (v *TestView) AST() *TemplateAST
func (v *TestView) QueryAST(selector string) *ASTQueryResult
```

`QueryAST` accepts any standard CSS selector, including tag, class, ID and attribute selectors, combinators, and pseudo-classes such as `:first-child`, `:nth-child(2n+1)` and `:not(...)`. It returns an `*ASTQueryResult` with the following methods:

| Method on `*ASTQueryResult` | Purpose |
|---|---|
| `Exists()` | Assert at least one match. |
| `NotExists()` | Assert zero matches. |
| `Count(n)` | Assert exact match count. |
| `MinCount(n)` / `MaxCount(n)` | Bound the match count. |
| `HasText(text)` | Assert that the first match's text content equals `text`. |
| `ContainsText(text)` | Assert substring match in any of the matched nodes. |
| `HasAttribute(key, value)` | Exact attribute match. |
| `HasAttributeContaining(key, substr)` | Attribute substring match. |
| `HasAttributePresent(key)` | Attribute exists (any value). |
| `HasClass(name)` | Assert CSS class. |
| `HasTag(name)` | Assert tag name. |
| `First()` / `Last()` / `At(i)` | Return a `*TemplateNode`. |
| `FirstResult()` / `Index(i)` | Return a chainable `*ASTQueryResult` (for further assertions). |
| `Len()` | Return the match count. |
| `Nodes()` | Return `[]*TemplateNode`. |
| `Each(func(int, *TemplateNode))` | Call the function for each match. |
| `Filter(func(*TemplateNode) bool)` | Return a filtered `*ASTQueryResult`. |
| `Map(func(*TemplateNode) any) []any` | Project each match to a derived value. |
| `Dump()` | Log matched nodes to test output (debugging aid). |

> **Note:** `First()` returns a raw `*TemplateNode`, which has no assertion methods, whereas `FirstResult()` returns an `*ASTQueryResult` that accepts `.ContainsText(...)` and the other assertions.

### HTML rendering and snapshots

```go
func (v *TestView) HTML() []byte
func (v *TestView) HTMLString() string
func (v *TestView) WriteTo(w io.Writer) (int64, error)
func (v *TestView) MatchSnapshot(name string)
```

HTML rendering works without any setup, because the tester uses a built-in renderer. That renderer does not resolve asset URLs or add CSRF tokens, so the rendered HTML and snapshots leave both out. Use `piko.WithRenderer` to supply a different renderer. AST queries run faster than HTML rendering because they skip it.

`MatchSnapshot` writes to `__snapshots__/<test-directory>/<name>.golden.html` on the first run, and later runs compare against that file and fail on a difference. Setting `PIKO_UPDATE_SNAPSHOTS=1` (or `UPDATE_SNAPSHOTS=1`) regenerates the files.

## Action tester

An action tester runs one server action without an HTTP server, and the following function creates it:

```go
func NewActionTester(tb testing.TB, entry ActionHandlerEntry) *ActionTester
```

`entry` is a generated `piko.ActionHandlerEntry` that describes the action. It carries its `Name`, a `Create` factory that returns a fresh action instance, and an `Invoke` function that calls the action's `Call` method against a parsed argument map. Generated code emits one `ActionHandlerEntry` per action, and the tester takes that value (for example `actions.CustomerCreate`) rather than a pointer to a struct literal, as in the following test.

```go
func TestCustomerCreate(t *testing.T) {
    tester := piko.NewActionTester(t, actions.CustomerCreate)
    result := tester.Invoke(context.Background(), map[string]any{"name": "Acme Corp"})
    result.AssertSuccess()
}
```

The tester has one method:

| Method | Purpose |
|---|---|
| `Invoke(ctx, args map[string]any)` | Run the action through `entry.Invoke`. Returns `*ActionResultView`. The map is the form-style argument set that the action would receive in production, and `nil` suits actions with no parameters. |

## Action result view

An `*ActionResultView` exposes the action's response and the following helper assertions:

| Method | Purpose |
|---|---|
| `AssertSuccess()` | Assert that the action returned no error. |
| `AssertError()` | Assert that the action returned an error. |
| `AssertErrorContains(substr)` | Assert that the error's user-safe message contains `substr`. This also covers field-level validation messages. |
| `AssertHelper(name)` | Assert that the action queued a response helper, such as `redirect` or `showToast`. |
| `AssertNoHelpers()` | Assert that the action queued no helpers. |
| `Data() any` | Return the typed response, which a type assertion converts to the action's response type. |
| `Err() error` | Return the raw error from `Call`, for checks on its type. |
| `Result() *ActionResult` | Return the full `ActionResult` (status, helpers, body). |

## Environment variables

The test harness reads the following environment variables:

| Variable | Effect |
|---|---|
| `PIKO_UPDATE_SNAPSHOTS=1` | Rewrite golden files in `__snapshots__/`. |
| `UPDATE_SNAPSHOTS=1` | Alias for `PIKO_UPDATE_SNAPSHOTS`. |

## See also

- [How to test pages, components, and actions](../how-to/testing.md) for scaffolding, mocking, and action-test recipes.
- [Browser testing harness reference](browser-testing.md) for end-to-end tests.
- [Errors reference](errors.md) for the error types that action assertions inspect.
- Tutorial: [Testing what you built](../tutorials/06-testing-what-you-built.md).
