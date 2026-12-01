---
title: About collections
description: Why Piko generates routes and data from content sources at build time, and the provider model that makes it swappable.
nav:
  sidebar:
    section: "explanation"
    subsection: "architecture"
    order: 60
---

# About collections

A collection in Piko is a declarative mapping between a content source and a set of generated routes. The source can be a directory of Markdown files or any custom provider that wraps a JSON API, a database or another source that can list its entries. At build time Piko reads the source, creates one route per entry and passes the entry's structured data (front matter, columns or JSON keys) to the page that renders it. This page explains why collections are a built-in concept and how the provider model keeps the API the same across very different sources.

<p align="center">
  <img src="../diagrams/collections-pipeline.svg"
       alt="Build time reads source files, parses them through a collection provider, and emits one generated route per item. Runtime matches a request to a generated route and calls Render with the item data through the GetData helper."
       width="600"/>
</p>

## The problem

Most websites have two kinds of content. The first is code, meaning pages with unique layouts, and the second is data, meaning sets of pages with the same structure. A product catalogue, a blog, a documentation site and a team directory are each a template plus a dataset. Building one in a conventional toolkit involves three separate jobs, because the toolkit has to read the data, generate the routes and render each route's template.

A toolkit can join those jobs by convention, for example with file-based routing for Markdown or a plugin for SQL sources. It can also leave them to the application, which then loops over rows in `main.go` and registers a route for each. The convention approach breaks down as the number of data types grows, while the application approach repeats the same boilerplate for every data source.

Piko instead makes "a data source bound to a template" something a page declares. A PK template adds `p-collection="blog"` and `p-provider="markdown"` to its root element, and the build then asks the provider for every entry in the `blog` collection and generates one route per entry. The template reads each entry's front matter through `piko.GetData[T](r)`, with a Go type whose fields match the front matter.

## Why build time rather than runtime

Collections could have been a runtime concept, for example a query in the `Render` function that runs once per request. Piko chose build time because both the cost and the behaviour improve.

Consider the cost first. If a blog has two hundred posts that do not change between deploys, fetching the list on every request (or caching it in memory) is wasteful, whereas generating two hundred static HTML files at build time removes both the query and the rendering cost when serving. The hybrid provider model supports Incremental Static Regeneration for content that does change, so the build-time default still leaves room for dynamic content.

The behaviour improves too, because building the list at build time makes missing slugs and 404 responses predictable. A request to `/blog/foo` either matches a generated route or falls through to the error page. Because the list is fixed at build time, Piko never fetches it while a request is in flight, and every replica serves the same set of routes.

For data that truly changes per request, such as user dashboards or search results, collections are the wrong tool, and actions or regular dynamic routes handle those cases by running their own queries.

## The provider interface

A provider implements a small interface that returns the list of items for a collection name and, optionally, the full item for a given key, so details can load lazily. The Markdown provider, which reads a directory of `.md` files with YAML front matter, ships with Piko. A custom provider can wrap any data source that can list its entries, such as a JSON API, a database query or a content-management backend.

Storage, cache and email follow the same pattern, because each one defines an interface, ships one or more providers and lets you register your own at start-up. A runtime collection provider registers with `RegisterRuntimeProvider` from `piko.sh/piko/wdk/runtime`, usually from an `init()` function in the package that defines it. Examples import that package as `pikoruntime` so it does not clash with the standard library's `runtime`. Once you understand one of these services, the others work the same way.

## Filters, sort, and pagination

Collections grow, and pages that list them (a blog index or a product catalogue) need filtering, sorting and pagination, so Piko puts these on the collection service instead of making each page implement them.

Pages search, filter, sort and paginate through the collection service, which evaluates each request against the provider's data. The built-in Markdown provider loads entries and filters them in memory, while a provider that wraps a database can push the work into its backend. The [collections API reference](../reference/collections-api.md) lists the search, filter, sort and pagination functions.

The page template therefore does not depend on the data backend, so moving from Markdown to a custom provider means changing the provider rather than rewriting the template.

## Trade-offs

Build-time generation struggles at extreme scale. Ten thousand blog posts still build quickly, but ten million rows do not, and the output grows to ten million HTML files. Piko handles this with hybrid routes, a model sometimes called Incremental Static Regeneration, in which some routes render at build time while others render on demand and are then cached. Each collection makes this choice for itself.

Large front matter schemas can drift, so that the template expects fields the files do not contain. Typed access is an opt-in layer that guards against this, because a page calls `piko.GetData[Post](r)` to decode the front matter into `Post` and gains compile-time checks on the field set in exchange for flexibility. Code that needs untyped access can call `r.CollectionData()`, which returns the raw collection data.

## See also

- [Collections API reference](../reference/collections-api.md) for every function and directive.
- [How to use Markdown collections](../how-to/collections/markdown.md) for the default source.
- [How to query and filter collections](../how-to/collections/querying-and-filtering.md) for the `Filter`, `SortOption` and `PaginationOptions` APIs.
- [How to write custom providers](../how-to/collections/custom-providers.md) for backing a collection with a non-Markdown source.
