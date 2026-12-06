---
title: Core concepts
description: The mental model a Piko developer carries. Pages, components, actions, and collections explained together.
nav:
  sidebar:
    section: "explanation"
    subsection: "fundamentals"
    order: 20
---

# Core concepts

A Piko developer carries a short mental model. Pages render on the server and components render in the browser, with actions as the typed remote procedure calls (RPC) between them. Collections turn content files into routes, and services plug in through interfaces. Everything compiles, and everything the compiler sees is a Go type. This page explains how those pieces fit together, and [Concepts](../get-started/concepts.md) gives a short definition of each term if you want the vocabulary first.

<p align="center">
  <img src="../diagrams/core-concepts-map.svg"
       alt="Three lanes with wide gutters between them. Build time on the left chains content into the project's cmd/generator, expands collections, emits the dist/ and .piko/ artefacts, and runs go build. Server runtime in the centre holds pages, actions, and services behind ports, and the binary at the bottom is the one go build produced. Browser runtime on the right hosts served HTML, PKC components, and the typed action call. A horizontal HTML arrow runs from server pages to browser served HTML in the upper gutter, and a horizontal action RPC arrow runs from browser call back to server actions in the middle gutter."
       width="760"/>
</p>

## One language, one compiler, one binary

Piko is a website development kit for Go. The server is Go, the template logic is Go and the build is `go build`. A Piko project ships as a single binary that contains the HTTP server, the compiled templates, the actions and the assets. Nothing runs beside it, so there is no Node runtime and no serialised API between the renderer and the backend.

Every other design decision builds on this one. Types flow from end to end because they are Go types, and renaming a field is a compiler error because the template compiler has seen the struct. The cost is that everyone who touches the project writes Go, including the parts that feel like frontend work. The benefit is that those frontend parts stay connected to the domain types they display. [About single-binary deployment](about-single-binary-deployment.md) explains how the shipped binary carries its assets and what that means in production.

[About PK files](about-pk-files.md) gives the reasons for the single-file format, and [about swappable providers](about-the-hexagonal-architecture.md) explains how the binary stays testable.

## Two template formats, not one

Piko ships two template formats, because PK files render on the server and PKC files render in the browser. Choosing a format means choosing which side of the network owns the component.

A PK file compiles to Go. It runs inside the HTTP handler, reads request data, returns typed response data and produces HTML. The browser receives the HTML and nothing else from that template.

A PKC file compiles to JavaScript wrapped in a Web Component, which ships to the browser alongside the HTML. It owns its state, re-renders when that state changes and responds to events locally. The server sends the initial HTML once, and after that the PKC component runs on its own.

Both formats share one expression language, the Go-like domain-specific language (DSL) used in `{{ ... }}` and directive attributes. The DSL compiles to Go in PK files and to JavaScript in PKC files, so the syntax stays the same and only the target differs.

This split is deliberate. [About reactivity](about-reactivity.md) explains why, and [about PK files](about-pk-files.md) covers the single-file format that both use.

## Actions are the RPC between them

When a PKC component needs to talk to the server, it calls a server action. An action is a Go struct that embeds `piko.ActionMetadata` and implements a `Call` method, and the generator emits a TypeScript function for it, so the client calls the action as if it were local.

Actions are narrower than `http.Handler`. They mount at POST (a streaming action can opt in to an extra GET route), they accept typed parameters or a typed input struct, and they return a typed response. Piko handles CSRF, rate limiting and validation before `Call` runs. When the call needs to stream a long-running response, the action implements `StreamProgress` to emit server-sent events instead of a single JSON body.

The action boundary is the standard path from client code to server code in a Piko application, and custom handlers on `AppRouter` cover the rare exceptions. [About the action protocol](about-the-action-protocol.md) gives the reasoning.

## Routes come from files

Piko derives routes from the filesystem. A file at `pages/about.pk` serves `/about`, a file at `pages/blog/{slug}.pk` serves `/blog/{slug}`, and a file at `pages/admin/!404.pk` serves the 404 page for everything under `/admin`. The [routing rules reference](../reference/routing-rules.md) gives the full rules for turning file names into URLs.

The filesystem carries both the URL and the hierarchy, so `ls pages/blog/` lists the blog routes, and a request that fails points to exactly one file. There is no registration table to maintain and no middleware chain to trace.

Two costs follow. Routes added at runtime and alternative URLs for the same page are awkward, and middleware is attached to each page through an optional `Middlewares()` function rather than in one central place. [About routing](about-routing.md) discusses the trade-off.

## Collections promote data to routes

A page template that declares `p-collection="blog"` generates one route per item in the `blog` collection. The generator reads the collection at build time, creates the routes and makes each item's front matter available inside the page's `Render` function through `piko.GetData[T](r)`.

Collections give a project a place to keep many pages that share one layout, such as a blog, a docs site, a product catalogue or a team directory. Without collections, these would live in code that registers routes from a data source at request time. With collections, they live in content directories that the generator reads at build time, and the output is one static route per item.

The provider model lets a project swap the source of a collection. Markdown is the default driver, and a mock CMS driver ships for testing, while any other source (a database, a JSON API, a headless CMS) plugs in through a custom provider that fits the same interface. See the [collections API reference](../reference/collections-api.md) for the provider contract and [how to collections/markdown](../how-to/collections/markdown.md) or [how to collections/custom providers](../how-to/collections/custom-providers.md) for worked setups. [About collections](about-collections.md) covers the trade-off between building at build time and at runtime.

## Services hide behind interfaces

Piko applications use services (storage, cache, email, LLM, notification, crypto, analytics and more) through Go interfaces, and the application registers concrete implementations at bootstrap with `With*` options. A test can swap in a mock, while a production deployment swaps in S3, Redis, SES or any other backend.

This hexagonal design runs throughout Piko. Every service Piko ships follows it, custom services follow it too, and application code refers to the port (the interface) rather than the adapter. [About swappable providers](about-the-hexagonal-architecture.md) explains why designing the interfaces up front is worth the freedom to swap implementations later.

## Typed props travel between components

Pages and partials pass data through typed props. A partial's script block defines a `Props` struct, and a parent page uses the partial with `<piko:partial is="layout" :page_title="state.Title">`, so the compiler can check that the parent sent the fields the partial declares.

PKC components receive input from their parent through their reactive `state` rather than a separate `props` declaration. A parent page writes `<pp-counter start="10">`, and the PKC component's script block declares `const state = { start: 0 as number }`. The runtime binds the `start` HTML attribute on the host element to `state.start` in both directions. The `as number` annotation tells it how to convert the attribute string back to a typed value, and a write to `state.start` appears as the attribute. The attributes a parent supplies are the component's input, and the same attributes are what a sibling component or page script can drive with `setAttribute`.

In both formats, the boundary between components is therefore typed input, which lands on the `Props` struct in partials and on annotated `state` fields in PKC components. Inside a component, the owner changes its own state, and the rest of the page treats that state as read-only apart from attribute writes.

## The mental model, in one pass

Files under `pages/` become routes, and each page file has a `Render` function that returns typed data, which the template turns into HTML. If the page needs interactivity, a PKC component (a tag like `<pp-counter>`) sits inside the template, ships its own JavaScript and runs in the browser. If the PKC component needs to reach the server, it calls an action, which is a Go struct in a package under `actions/`. If the list of routes comes from content rather than code, the page declares `p-collection="x"`, and the generator produces one route per item in `content/x/`. Wherever Piko connects to external systems, it does so through an interface registered at bootstrap.

Every other concept in the docs is either a tooling detail (the CLI, the generator, the `With*` options you pass to `piko.New`) or a special case of one of the ideas above. Scoped CSS, partial refresh, internationalisation (i18n), error pages, email templates and PDF rendering all build on the same foundations.

## See also

Each idea on this page has its own explanation page, and the how-to guides and reference cover the details:

- [About PK files](about-pk-files.md) for the single-file format rationale.
- [About reactivity](about-reactivity.md) for the PK/PKC split.
- [About the action protocol](about-the-action-protocol.md) for how client calls cross the wire.
- [About routing](about-routing.md) for the file-based rules.
- [About collections](about-collections.md) for the build-time generation model.
- [About swappable providers](about-the-hexagonal-architecture.md) for the service boundary.
- [How-to guides](../how-to/index.md) for task recipes.
- [Reference](../reference/index.md) for the API surface.
