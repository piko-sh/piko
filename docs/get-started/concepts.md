---
title: Concepts
description: The Piko vocabulary in one pass. PK files, PKC components, actions, partials, routing, collections, the querier, services, and i18n with deep-link anchors.
nav:
  sidebar:
    section: "get-started"
    subsection: "overview"
    order: 30
---

# Concepts

Use this glossary to look up Piko terms. [Core concepts](../explanation/core-concepts.md) explains how the parts work together.

<p align="center">
  <img src="../diagrams/concepts-graph.svg"
       alt="PK pages render on the server and can embed PKC components that run in the browser. Pages and actions can query collections, databases and runtime services."
       width="760"/>
</p>

## File formats

Piko has two file formats of its own, one for pages rendered on the server and one for components that run in the browser.

### PK files

A PK file (`.pk` extension) is the single-file component format for server-rendered pages. One file can hold up to six sections: an HTML `<template>`, a Go `<script type="application/x-go">`, an optional client-side `<script lang="ts">`, a `<style>` block, an `<i18n lang="json">` block and a `<piko:timeline>` block for dev-mode component previews. The Go script declares types and the template binds to those types. Piko then compiles the whole file to Go, and the server turns it into HTML on each request. See the [PK file format reference](../reference/pk-file-format.md) for the full grammar and [about PK files](../explanation/about-pk-files.md) for why Piko chose the single-file shape.

### PKC components

A PKC file (`.pkc` extension) is the client-side counterpart to a PK file. It compiles to a Web Component with reactive state, shadow DOM and lifecycle hooks. You mount one inside a PK template by writing a custom-element tag (`<pp-counter />`), and the browser upgrades it when the page loads. PKC handles the client-side interactivity that the server cannot keep between requests, such as local state, click handlers and two-way input binding, while heavy computation and authoritative data stay on the server. See the [client components reference](../reference/client-components.md) for the file format and [about reactivity](../explanation/about-reactivity.md) for the PK/PKC split.

## Templates

PK and PKC files share one template language, so the ideas in this section apply to both.

### Directives

Directives control template behaviour. For example, `p-if` renders an element conditionally, and `p-for` repeats an element for each item. PK and PKC templates share many directives, while `p-memo` and animation timelines apply only to PKC components. See the [directives reference](../reference/directives.md) and [template syntax reference](../reference/template-syntax.md).

### Partials and slots

A partial is a reusable PK fragment. You use `<piko:partial is="layout">` to pull one into a page, and `<piko:slot />` inside the partial to mark where the caller's content goes. Named slots (`<piko:slot name="footer" />`) let a single partial accept content in more than one region. Partials are how you build layouts, cards, navigation bars and any other repeated structure. See [how to use a layout partial](../how-to/partials/layout.md) for the steps.

### i18n

Translations (i18n, short for internationalisation) live as JSON files under `locales/`, which is the default folder and can be changed, and inside per-page `<i18n>` blocks. A template or `Render` function calls `r.T("key")` for a global lookup or `r.LT("key")` for a page-scoped one. Both return a `*Translation` builder, so you can chain typed setters (`StringVar`, `IntVar`, `MoneyVar`, `Count`, `TimeVar`) before the value renders to a string in the active locale. The locale can appear in the URL in one of four ways, set by the strategy `query-only` (the default), `prefix`, `prefix_except_default` or `disabled`. See the [i18n API reference](../reference/i18n-api.md), [about i18n](../explanation/about-i18n.md) and [tutorial 07: going multilingual](../tutorials/07-going-multilingual.md) for a guided build.

## Request handling

Every request passes through the router to a page or an action, and this section names the pieces involved.

### Server rendering

Piko renders HTML on the server. A request reaches the router, the matching page's `Render` function runs, and the server writes HTML to the response. JavaScript does not build the page, because only the PKC islands embedded in the HTML ship JavaScript, and each island runs on its own. See [about SSR](../explanation/about-ssr.md) for why Piko rejects hydration and what the trade-offs are.

### Routing

Routes come from the filesystem. A file at `pages/about.pk` serves `/about`. A file at `pages/blog/{slug}.pk` serves `/blog/{slug}`. A file at `pages/admin/!404.pk` serves the 404 page for the `/admin` subtree. Piko derives the whole URL map from the files under `pages/`, so there is no route-registration table to maintain. See the [routing rules reference](../reference/routing-rules.md) for the filename-to-URL grammar and [about routing](../explanation/about-routing.md) for the design trade-offs.

> **Note:** Three filename conventions drive routing. `{slug}.pk` captures one URL segment, the same file captures the whole trailing path when the page declares `p-collection` (see [how to add a catch-all route](../how-to/routing/catch-all-routes.md)), and a leading `!` marks an error page. Error pages accept a single status (`!404.pk`, `!500.pk`), a status range (`!400-499.pk`) or the `!error.pk` catch-all, and any other `!`-prefixed `.pk` file is a build error. See the [routing rules reference](../reference/routing-rules.md).

### Actions

An action is a typed RPC between a PKC component and the server. A Go struct under `actions/` embeds `piko.ActionMetadata` and implements a `Call` method. The generator emits a matching TypeScript function, so `action.contact.Submit(form).call()` on the client invokes the Go method on the server with CSRF protection, rate limiting and validation already handled. For long-running responses, an action implements `StreamProgress` to send Server-Sent Events. See the [server actions reference](../reference/server-actions.md) and [about the action protocol](../explanation/about-the-action-protocol.md).

## Data

Piko offers two ways to bring data into pages, depending on whether it lives in content files or in a database.

### Collections

A collection turns content files into routes. A page template that declares `p-collection="blog"` generates one route per item in the `blog` collection, and each item's front matter shows up as typed data in `Render`. Markdown is the default source (`driver_markdown`), and a mock CMS driver also ships. You can add other sources, such as SQL tables or JSON APIs, by writing a custom provider. See the [collections API reference](../reference/collections-api.md) and [about collections](../explanation/about-collections.md).

### The querier

When a project needs a real database (SQLite, PostgreSQL, MySQL or DuckDB), the project's scaffolded generator reads annotated `.sql` files and emits type-safe Go functions. You run the generator with `piko generate`, or directly with `go run ./cmd/generator/main.go all`. A query annotated `-- piko.query(name: ListRows, command: many)` becomes a `ListRows` method that returns `[]ListRowsRow`, so actions and render functions call the generated querier instead of writing raw SQL strings. See [tutorial 05: data-backed pages](../tutorials/05-data-backed-pages.md) for a guided build and [querier reference](../reference/querier.md) for the annotation grammar.

## Runtime services

The last group covers the services a running application calls on, such as storage and email.

### Services and bootstrap

Services (storage, cache, email, LLM, notifications, crypto, analytics and more) plug into Piko through interfaces. The application wires in concrete implementations with `With*` options, such as `WithDatabase`, `WithCacheProvider`, `WithBackendAnalytics` and `WithEmailProvider`, and the scaffold collects these options in `internal/piko.go`. Because each service sits behind an interface, a test can pass a fake while a production deployment passes S3, Redis, SES or whatever else fits. See the [bootstrap options reference](../reference/bootstrap-options.md) for every `With*` and [about swappable providers](../explanation/about-the-hexagonal-architecture.md) for the pattern.

## Ready to build something

Start with [Your first page](../tutorials/01-your-first-page.md), which walks through creating a page, binding data, adding styles and rendering content conditionally. After that, the tutorial sequence continues through interactivity, server actions, composition, data-backed pages, testing and i18n.

The rest of the documentation is organised by what you need at the time. The [how-to guides](../how-to/index.md) answer task questions, the [reference](../reference/index.md) describes every API, and the [explanation](../explanation/index.md) pages discuss why Piko is designed the way it is. Follow the inline links from the tutorials whenever you want to go deeper.
