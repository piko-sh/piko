---
title: How to filter, sort and paginate collection items
description: Filter, sort and paginate collection items, build navigation trees, and tune collection caching.
nav:
  sidebar:
    section: "how-to"
    subsection: "collections"
    order: 720
---

# How to filter, sort and paginate collection items

This guide covers what to do beyond `piko.GetData[T](r)`, such as filtering, sorting and paginating items, building navigation and tuning caching. For every type and constructor, see the [collections API reference](../../reference/collections-api.md).

## Know where the items come from

The filter, sort and pagination helpers in `piko.sh/piko/wdk/collection` work on `[]*collection.ContentItem`, the item type a collection provider builds. They are most useful inside a [custom provider](custom-providers.md), where your `Fetch` method receives the page's `FetchOptions` and can apply `options.FilterGroup`, `options.Sort` and `options.Pagination` to the items it loaded before it fills the page's slice. In a page's `Render` function, `piko.GetAllCollectionItems` returns plain metadata maps instead, which you filter and sort with ordinary Go code, as [How to build a Markdown-driven page](markdown.md#sort-and-filter) shows.

The snippets below use these imports:

```go
import (
    "piko.sh/piko"
    "piko.sh/piko/wdk/collection"
)
```

## Filter items by a metadata field

To filter by an exact field value, build a `Filter`, and then apply it by wrapping it in a `FilterGroup`, as the next section shows:

```go
filter := collection.Filter{
    Field:    "featured",
    Operator: collection.FilterOpEquals,
    Value:    true,
}
```

Other common operators are `FilterOpGreaterThan` for date ranges, `FilterOpIn` for matching any of several values, `FilterOpFuzzyMatch` for approximate text and `FilterOpExists` for checking that a field is present. The full list is in the [collections API reference](../../reference/collections-api.md#filter-api).

Field names match the keys in each item's `Metadata` map exactly. Items from the Markdown provider use PascalCase for standard fields, such as `PublishedAt`, `Title` and `Slug`, and keep custom frontmatter keys, such as `featured`, in their YAML spelling.

## Combine filters with `AND` or `OR`

To combine conditions, wrap two or more `Filter` values in a `FilterGroup` and set `Logic` to `"AND"` or `"OR"`:

```go
filterGroup := &collection.FilterGroup{
    Logic: "AND",
    Filters: []collection.Filter{
        {Field: "published", Operator: collection.FilterOpEquals, Value: true},
        {Field: "category", Operator: collection.FilterOpEquals, Value: "tutorial"},
    },
}

for _, item := range items {
    if collection.ApplyFilterGroup(item, filterGroup) {
        // item matches every filter in the group
    }
}
```

`ApplyFilterGroup(item *ContentItem, group *FilterGroup) bool` takes both arguments by pointer, so `items` here is a `[]*collection.ContentItem`. `Logic` is a plain string set to `"AND"` or `"OR"`.

## Sort items by one or more fields

To sort newest first, pass a `SortOption` slice to `SortItems`:

```go
sortOptions := []collection.SortOption{
    {Field: "PublishedAt", Order: collection.SortDesc},
}

collection.SortItems(items, sortOptions)
```

Several options apply in order, so the first is the primary sort and the next breaks ties. `SortRandom` shuffles the items instead. Sorting handles strings, numbers, booleans and dates in RFC 3339, `YYYY-MM-DD` or `YYYY-MM-DD HH:MM:SS` form without any type hints.

## Paginate a result set

To return one page of items, build `PaginationOptions` and call `PaginateItems`:

```go
pagination := &collection.PaginationOptions{
    Page:     2,
    PageSize: 10,
}

paginatedItems := collection.PaginateItems(items, pagination)
```

You can set `Offset` and `Limit` instead of `Page` and `PageSize`. To work out totals for page controls, call `CalculatePaginationMeta(totalItems, pagination)`.

## Build a sidebar navigation tree

Piko can build a navigation tree from your collection's frontmatter and return it as `piko.NavigationGroups`. To drive a sidebar, first declare a section in each item's frontmatter:

```yaml
---
title: Installation guide
nav:
  sidebar:
    section: "getting-started"
    subsection: "basics"
    order: 1
    label: "Install"
    icon: "download"
---
```

Then build the tree in `Render` from the collection's items:

```go
items, err := piko.GetAllCollectionItems(r.Context(), "docs")
if err != nil {
    return Response{}, piko.Metadata{}, err
}

navigation := piko.BuildNavigationFromMetadata(r.Context(), items, piko.DefaultNavigationConfig())
sidebar := navigation.Groups["sidebar"]
```

Each group is keyed by the name under `nav` in the frontmatter, and its `Sections` hold the top-level nodes. Walk them with `node.IsCategory()` for grouping nodes, `node.IsLeaf()` for items and `node.GetBreadcrumb()` for the path to a node. See the [collections API reference](../../reference/collections-api.md#navigation-types) for the full method set.

## Render a table of contents from headings

On a page rendered from a collection item, you can list the item's headings as a flat slice:

```go
sections := piko.GetSections(r)
```

To get a nested tree limited to `h2` and `h3` instead, use `GetSectionsTree`:

```go
tree := piko.GetSectionsTree(r,
    piko.WithMinLevel(2),
    piko.WithMaxLevel(3),
)
```

Return the tree in your response, here as `TableOfContents`, and render it with nested loops:

```piko
<nav class="toc">
  <ul>
    <li p-for="(_, section) in state.TableOfContents">
      <a :href="'#' + section.Slug">{{ section.Title }}</a>
      <ul p-if="len(section.Children) > 0">
        <li p-for="(_, child) in section.Children">
          <a :href="'#' + child.Slug">{{ child.Title }}</a>
        </li>
      </ul>
    </li>
  </ul>
</nav>
```

## Cache fetch results at request time

`FetchOptions.Cache` takes a `*CacheConfig` that applies at request time. It sets one of four strategies, `"cache-first"`, `"network-first"`, `"stale-while-revalidate"` or `"no-cache"`, and a TTL in seconds:

```go
options := collection.FetchOptions{
    Cache: &collection.CacheConfig{
        Strategy: "stale-while-revalidate",
        TTL:      300,
    },
}
```

Set `Key` on `CacheConfig` to replace the generated cache key, or `Tags` to attach tags you can later invalidate.

## Serve a cached snapshot and refresh it in the background

Hybrid mode, also called Incremental Static Regeneration, serves a snapshot taken at build time and refreshes it in the background. Hybrid settings belong to build-time providers, which are internal to Piko, and the runtime `Provider` interface you register with `pikoruntime.RegisterRuntimeProvider` has no hybrid settings, so a custom provider cannot use it today. To get a similar effect from a custom provider, set the `"stale-while-revalidate"` strategy on `FetchOptions.Cache`, as the previous section shows, which serves the cached result and refreshes it after the TTL.

## Fetch only the locales you need

Set one of `Locale`, `ExplicitLocales` or `AllLocales` on `FetchOptions`, because the three cannot be combined. Use `ExplicitLocales` to fetch a subset, for example for a language-switcher menu, and `AllLocales` only when one pass needs every locale.

To trim the payload, attach a `FieldProjection`:

```go
options := collection.FetchOptions{
    Projection: &collection.FieldProjection{
        IncludeFields: []string{"Title", "PublishedAt", "Slug"},
    },
}
```

Set `MaxArrayItems` to cap array fields, which helps when items carry long `tags` arrays that a list page does not show.

## Read standard frontmatter fields

Every `ContentItem` exposes `ID`, `Slug`, `URL`, `Locale`, `TranslationKey`, `CreatedAt`, `UpdatedAt`, `PublishedAt` and `ReadingTime`. For custom frontmatter, use the typed helpers:

```go
title := item.GetMetadataString("title", "Untitled")
viewCount := item.GetMetadataInt("views", 0)
isDraft := item.GetMetadataBool("draft", false)
tags := item.GetMetadataStringSlice("tags", nil)

if item.IsPublished() {
    // PublishedAt is set
}
```

## See also

- [Collections API reference](../../reference/collections-api.md) for every type, operator, constructor and helper.
- [About collections](../../explanation/about-collections.md) for the design rationale behind the query surface.
- [How to build a Markdown-driven page](markdown.md) for declarative collections and `piko:content`.
- [How to back a collection with a custom data source](custom-providers.md) for sources other than Markdown.
