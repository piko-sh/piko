---
title: Collections API
description: Functions, types, and template attributes for content collections.
nav:
  sidebar:
    section: "reference"
    subsection: "runtime"
    order: 40
---

# Collections API

Collections hold structured content, usually Markdown files with YAML front matter, under a shared schema. Piko reads them at build time and exposes them through the package-level functions and template attributes documented below. For task recipes, see the [Markdown collections how-to](../how-to/collections/markdown.md) and the [querying and filtering how-to](../how-to/collections/querying-and-filtering.md).

## Directory layout

A collection named `blog` lives at `content/blog/`. Piko reads every file that matches the provider's pattern, typically `*.md`, at build time, as in this layout:

```
content/
  blog/
    hello-world.md
    second-post.md
  docs/
    getting-started.md
    routing.md
```

## Template attributes

When a PK page sets `p-collection`, Piko generates one route for each item in that collection and binds the item's front matter to the page's render context. The page accepts these attributes:

| Attribute | Default | Purpose |
|---|---|---|
| `p-collection` | required | Collection name, which is the directory under `content/` |
| `p-provider` | `"markdown"` | Provider backing the collection |
| `p-param` | `"slug"` | Route parameter used to look up the current item |
| `p-collection-source` | none | Import alias for a collection defined in an external module |

Inside the template, `<piko:content />` renders the parsed Markdown body as HTML.

> **Note:** `<piko:content />` is a meta element. Tags in the `piko:` namespace render as the name after the colon, with Piko behaviour added. This one disappears from the output, and Piko puts the rendered Markdown body in its place. See [About PK files](../explanation/about-pk-files.md) for the other meta elements.

## Data access

### `piko.GetData[T](r) T`

Returns the front matter for the current item, decoded into `T`. Its signature is:

```go
func GetData[T any](r *piko.RequestData) T
```

If `GetData` cannot decode the front matter into `T`, it returns the zero value.

### `piko.GetAllCollectionItems(ctx context.Context, name string) ([]map[string]any, error)`

Returns the front matter of every item in the named collection, without body content, which suits listing pages and dynamic navigation. It returns an error if the collection does not exist or its provider cannot list the items.

### Metadata value types

Piko stores each item's metadata in a binary file at build time. When you read it back, through `GetAllCollectionItems`, `r.CollectionData()` or a `ContentItem`'s `Metadata` map, the values have these Go types:

| Stored value | Go type when read |
|---|---|
| Text | `string` |
| Whole number | `int64`, or `uint64` above the `int64` range |
| Decimal number | `float64` |
| True or false | `bool` |
| Date or time, such as YAML `date: 2026-01-15` | `time.Time`, in the zone offset it was written in |
| List | `[]any` |
| Map | `map[string]any` |
| Bytes | `[]byte` |
| Null | `nil` |

Check numbers with `value.(int64)`, not `value.(float64)` or `value.(int)`. `GetMetadataInt` and the other `ContentItem` helpers handle this for you. `GetData[T]` converts the values into the fields of `T`.

A custom provider may return these Go types in its metadata:

- `nil`, `bool`, `string` and `[]byte`.
- Every signed and unsigned integer type, `float32` and `float64`. A `time.Duration` is stored as an `int64` count of nanoseconds.
- `time.Time` between the years 1678 and 2262.
- A value that implements `encoding.TextMarshaler`, which is stored as its text.
- Slices and arrays, and maps with string keys, of any of these types.
- Structs, which are stored as maps of their exported fields. A `json` tag sets the key, and `omitempty` and `-` work as they do for JSON.
- Pointers and interfaces holding any of these types.

Values may nest up to 128 levels. Any other value, such as a map with integer keys, a channel or a function, stops the build with an error that names the item and the metadata key.

`SearchCollection[T]`, `QuickSearch[T]` and the hybrid collection getters fill `T` straight from the stored metadata. A key matches a field by its `json` tag name or field name, exactly first and then ignoring case. A whole number fills any integer or float field it fits, an RFC 3339 or `YYYY-MM-DD` string fills a `time.Time`, and a string fills any field whose type implements `encoding.TextUnmarshaler`. An item whose metadata does not fit `T`, or nests deeper than 128 levels, is skipped.

### `piko.GetSections(r *piko.RequestData) []piko.Section`

Returns a flat list of the headings in the current item's Markdown body, which suits a table of contents.

### `piko.GetSectionsTree(r *piko.RequestData, opts ...piko.SectionTreeOption) []piko.SectionNode`

Returns the same headings as a nested tree, and takes these options:

| Option | Default | Effect |
|---|---|---|
| `piko.WithMinLevel(n)` | 2 | Minimum heading level to include, where 2 means `h2`. |
| `piko.WithMaxLevel(n)` | 4 | Maximum heading level to include. |

Each node is a `SectionNode`:

```go
type SectionNode struct {
    Title    string
    Slug     string
    Children []SectionNode
    Level    int
}
```

`Slug` is the URL-safe anchor ID (for example `"getting-started"`). `Level` is the heading level from 2 to 6, where 2 means `h2`.

## Search and filtering

Collections support fuzzy search and structured filtering, as the diagram shows.

<p align="center">
  <img src="../diagrams/collections-enumeration.svg"
       alt="A provider enumerates items from its source. The result passes through a filter pipeline of filter predicate, sort option, and pagination. SQL providers push the filter into a WHERE clause, while other providers filter in memory. Call sites either retrieve one item via GetData or a result set via SearchCollection, with typed outputs."
       width="600"/>
</p>

### `piko.SearchCollection[T any](r *RequestData, collectionName, query string, opts ...SearchOption) ([]SearchResult[T], error)`

Runs a fuzzy full-text search against the items of a named collection, with field weighting, fuzziness tuning and relevance scoring. `T` is the struct type that each item is decoded into.

### `piko.QuickSearch[T any](r *RequestData, collectionName, query string) ([]T, error)`

Calls `SearchCollection` with the default search options and a limit of 10 results, and returns the decoded items without the `SearchResult` wrapper.

### Search options

These options are passed as variadic `SearchOption` values to `SearchCollection`:

| Option | Effect |
|---|---|
| `WithSearchFields(fields...)` | Searches only the named fields and weights each one, for example `piko.SearchField{Name: "Title", Weight: 2}`. |
| `WithFuzzyThreshold(threshold)` | Minimum fuzzy-match score, from 0.0 to 1.0. The default is 0.3. |
| `WithSearchLimit(limit)` | Maximum number of results. |
| `WithSearchOffset(offset)` | Pagination offset. |
| `WithMinScore(score)` | Minimum relevance score to include. |
| `WithCaseSensitive(sensitive)` | Turns case-sensitive matching on or off. |
| `WithSearchMode(mode)` | Selects the search mode, either `"fast"` (the default) or `"smart"`, which adds stemming and phonetic matching. |

### Advanced search

`runtime.AdvancedSearch[T](ctx, collectionName, query, opts...)` from `piko.sh/piko/wdk/runtime` searches the inverted index and ranks results with BM25. Each `AdvancedSearchResult[T]` holds the item, its score and the score of each field. It takes these `AdvancedSearchOption` values:

| Option | Effect |
|---|---|
| `WithMode(mode)` | `runtime.SearchModeFast` (basic matching) or `runtime.SearchModeSmart` (stemming and phonetic matching). |
| `WithAdvancedSearchFields(fields...)` | Searches only the named fields, each with a weight. |
| `WithAdvancedSearchLimit(limit)` | Maximum number of results. |
| `WithAdvancedSearchOffset(offset)` | Number of results to skip. |
| `WithAdvancedMinScore(score)` | Drops results below this BM25 score. |
| `WithAdvancedFuzzyFallback(enabled)` | Uses fuzzy matching for a query term that matches no indexed term exactly, by prefix or by sound, so a misspelt term still finds close matches. On by default. Pass `false` to return only exact, prefix and phonetic matches. |

The server limits query size and index size. See the `WithSearch*` options in [bootstrap options](bootstrap-options.md#performance-and-caching).

## Filter API

| Function or type | Purpose |
|---|---|
| `piko.NewFilter(field, operator, value)` | Builds a single filter condition. |
| `piko.And(filters...)` | Combines filters with AND. |
| `piko.Or(filters...)` | Combines filters with OR. |
| `piko.NewSortOption(field, order)` | Builds a sort option. |
| `piko.NewPaginationOptions(limit, offset)` | Builds pagination options. |

Filter operator constants use the `FilterOp` prefix, and they are `piko.FilterOpEquals`, `piko.FilterOpNotEquals`, `piko.FilterOpGreaterThan`, `piko.FilterOpGreaterEqual`, `piko.FilterOpLessThan`, `piko.FilterOpLessEqual`, `piko.FilterOpContains`, `piko.FilterOpStartsWith`, `piko.FilterOpEndsWith`, `piko.FilterOpIn`, `piko.FilterOpNotIn`, `piko.FilterOpExists` and `piko.FilterOpFuzzyMatch`. Sort orders are `piko.SortAsc` and `piko.SortDesc`.

See the [querying and filtering how-to](../how-to/collections/querying-and-filtering.md) for usage.

## Navigation types

| Type | Purpose |
|---|---|
| `NavigationGroups` | Top-level grouping for sidebar and footer structures. |
| `NavigationTree` | Hierarchical view of groups and their children. |
| `NavigationNode` | Single node in a navigation tree. |
| `NavigationConfig` | Options that control how Piko builds trees. |

## Providers

The default provider is `markdown`. Other providers, such as SQL, JSON or custom ones, register through a provider registry instead of a bootstrap option. The [custom providers how-to](../how-to/collections/custom-providers.md) explains how registration works.

## See also

- [How to build a Markdown-driven page](../how-to/collections/markdown.md) for an end-to-end Markdown walkthrough.
- [How to filter, sort and paginate collection items](../how-to/collections/querying-and-filtering.md) for the filter, sort and pagination APIs.
- [How to back a collection with a custom data source](../how-to/collections/custom-providers.md) for writing a provider for data sources other than Markdown.
- [Scenario 015: Markdown blog](../../examples/scenarios/015_markdown_blog/) for a runnable Markdown-driven site.

The integration tests are [`tests/integration/markdown_collection/`](https://github.com/piko-sh/piko/tree/master/tests/integration/markdown_collection) and [`tests/integration/registry/search_integration_test.go`](https://github.com/piko-sh/piko/blob/master/tests/integration/registry/search_integration_test.go).
