---
title: Tutorials
description: A guided journey from "hello, page" to a multilingual, tested, data-backed Piko site.
nav:
  sidebar:
    section: "tutorials"
    subsection: "learning-path"
    order: 0
---

# Tutorials

Build a blog with server-rendered pages and interactive components, or build and test a SQLite-backed task manager.

Start with [Install and run](../get-started/install.md) to set up the CLI and development server.

## The journey

The tutorials split into two arcs that share scaffolding and conventions:

- **Blog.** Follow tutorials 01 through 04, then tutorial 07 to add French content and locale routing.
- **Task manager.** Start a fresh `piko new` project in tutorial 05. Use the same project for the tests in tutorial 06.

## Index

Work through the tutorials in this order:

- [01: Your first page](01-your-first-page.md): build an "About" page with dynamic data, scoped CSS, conditionals, lists and a layout partial.
- [02: Adding interactivity](02-adding-interactivity.md): drop a reactive counter and a todo list onto pages using PKC components.
- [03: Server actions and forms](03-server-actions-and-forms.md): write a validated contact form and a streaming progress action.
- [04: Shipping a real site](04-shipping-a-real-site.md): assemble layouts, Markdown collections, slots, metadata and a sitemap into a deployable blog.
- [05: Data-backed pages with the querier](05-data-backed-pages.md): build a SQLite-backed task manager with the type-safe querier (side-quest).
- [06: Testing what you built](06-testing-what-you-built.md): add component tests, action tests and a markup test to the task manager (side-quest).
- [07: Going multilingual](07-going-multilingual.md): translate the blog into French with locale files, prefix routing and per-locale content.

## Where to next

- [How-to guides](../how-to/index.md) for goal-oriented recipes once a tutorial wraps up.
- [Reference](../reference/index.md) for the exact API of every helper, directive and component.
- [Explanation](../explanation/index.md) for the reasoning behind PK files, the action protocol and the hexagonal architecture.
- [Runnable scenarios](../../examples/scenarios/) for end-to-end source you can clone and modify.
