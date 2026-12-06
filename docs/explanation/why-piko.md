---
title: Why Piko
description: How Piko uses Go types across templates and actions, and which projects benefit from that design.
nav:
  sidebar:
    section: "explanation"
    subsection: "fundamentals"
    order: 5
---

# Why Piko

Piko lets a Go team use the same types in server code, templates and actions. It suits sites that render most content on the server and add interaction where the page needs it.

<p align="center">
  <img src="../diagrams/why-piko-the-glue.svg"
       alt="Two typed worlds on the outside. Go struct on the left, frontend interface on the right. A layer of auto-generated client code sits in the middle with dashed regenerate arrows pointing outward to both sides. The generated middle is much taller than either typed side."
       width="600"/>
</p>

## The frustration that started it

In late 2022, our team was running two projects in parallel, a video editor with a Vue.js frontend and a set of client websites built with Nuxt. Both had Go backends and JavaScript frontends, and both had the same problem.

The Go compiler finished in two seconds, while the TypeScript type-checker took forty. The Go binary was 18 MB, but the `node_modules` folder was 1.2 GB, so the folder that existed to help our frontend talk to our backend was sixty-six times larger than the backend itself.

Keeping the generated TypeScript client in step with the Go API cost more time than compiling either side.

The video editor had the same friction without the spec. Its Vue components called a Go API, so the team maintained two type systems, two build pipelines, two sets of linting rules and two package managers. We were spending more time on the glue between our frontend and backend than on either the frontend or the backend.

## The single decision that shaped everything

Piko compiles Vue-like single-file templates to typed Go code.

Compiling templates against the application’s Go module lets the compiler check field references. The generated code and assets ship with the server. See [PK files](about-pk-files.md) and [server-side rendering](about-ssr.md).

<p align="center">
  <img src="../diagrams/why-piko-the-decision.svg"
       alt="One teal Go-module container on the left, with a struct shape inside. Two dashed teal arrows fan out to the right, each terminating in a grey container. Top grey container is HTML rendered on the server from a pk file. Bottom grey container is a Web Component running in the browser from a pkc file. Types flow from the module to both."
       width="600"/>
</p>

One compilation unit produces two render targets, and the same Go types reach both.

## What flows from that decision

The consequences show up in the day-to-day loop.

**Single-binary deployment.** `piko build` produces one file, with no `npm build` step and no separate frontend bundle to copy alongside it. [Tutorial 04](../tutorials/04-shipping-a-real-site.md) follows the full path from the first edit to a running production server.

**No OpenAPI spec and no generated client to maintain.** An action is a Go function that the client calls by name, and the types are the contract. [About the action protocol](about-the-action-protocol.md) describes the wire format.

**No JavaScript build pipeline.** You do not need Vite, Webpack or `node_modules`, because Piko's generator compiles templates to Go source that the standard Go toolchain then builds. [About interpreted mode](about-interpreted-mode.md) explains how the development loop stays fast without bundlers.

**Template type checking.** Renaming or changing the type of a field exposes incompatible template references at build time.

**Development without a rebuild.** Interpreted mode reloads template edits while the Go server keeps running.

**Go tooling for Go problems.** `go test`, `go vet`, `pprof`, `delve` and every other tool a Go team already has keep working. The testing harness in the [testing API reference](../reference/testing-api.md) runs under `go test` rather than a separate runner.

**Editor support across the template boundary.** When you hover over `state.Customers` inside a template, the Piko language server (LSP) shows the `[]Customer` definition, and go-to-definition jumps into the Go struct. The [PK file format reference](../reference/pk-file-format.md) describes the section layout that the language server relies on.

## Why the scope grew

The services included with Piko grew out of projects that needed the same application to work with different backends.

- **Storage providers** exist because every client had a different cloud, whether S3, Google Cloud, Cloudflare R2 or local disk with a specific compliance requirement. The same application code runs on all of them because of [the hexagonal architecture](about-the-hexagonal-architecture.md).
- **The cache service** exists because the same workloads needed to run with different backends, in process for single-instance development, distributed for production with several instances, and tiered when an application needs both low latency and a shared view. See [about caching](about-caching.md).
- **Email templates** use PML to generate the table and VML markup that Outlook expects. See [email rendering](about-email-rendering.md).
- **PDF rendering** creates documents without running a browser. See [PDF rendering](about-pdf.md).
- **The image pipeline** exists because the video editor already had an image-transformation pipeline, and images on websites plugged into the same interfaces.
- **The template compiler** exists because Go's built-in `html/template` has no type checking, so a misspelt field only shows up in production.
- **The action system** exists because we refused to write another OpenAPI spec.
- **Database queries** use [Seagull](https://github.com/piko-sh/seagull) to generate typed Go methods from SQL. See the [data-backed pages tutorial](../tutorials/05-data-backed-pages.md).
- **The browser-testing harness** exists because PKC components need integration tests and we wanted one test binary rather than two. See [about browser testing](about-browser-testing.md).
- **The analytics layer** exists because every client asked for GA4, GTM or Plausible, and each one needed changes to the Content Security Policy (CSP). See [about analytics](about-analytics.md).
- **Collections** exist because some clients wanted Markdown pages, and we have our own headless CMS for our clients. See [about collections](about-collections.md).
- **The maths package** provides decimal arithmetic for money and rules for dividing amounts without losing the remainder. See [precision maths](about-maths.md).

<p align="center">
  <img src="../diagrams/why-piko-timeline.svg"
       alt="Horizontal timeline with five tick marks. Omega-centauri 2021 the abandoned cloud platform in grey. Alpha-centauri 2022 the video editor. Theta-centauri 2023 the origin of PKC components. Gossr April 2024 the origin of the PK file. Piko August 2025 the naming moment. Open source in 2026 the current position."
       width="600"/>
</p>

## The philosophy in one pass

Piko comes down to five core principles.

**One language.** Writing Go everywhere removes the context switch between Go and TypeScript, along with style guides that drift apart and confusion over import paths. Your backend developers write the frontend, and your frontend developers write the backend, if you have any, which in a Go team you usually do not.

**One type system.** Types flow from database row to rendered template without passing through YAML, JSON schema or a separate client generator. The compiler sees every layer, so renaming a field is a compile error wherever it breaks something.

**One compiler.** The Go toolchain checks the whole application, so errors appear at build time rather than at runtime.

**One binary.** Deployment is a file copy and a restart, and scaling means running more copies of that binary, so no process manager has to juggle a Node.js frontend and a Go backend.

**Go is the configuration language.** Bootstrap is Go code ([bootstrap options reference](../reference/bootstrap-options.md)) rather than YAML, so the compiler catches your misspellings and the editor completes the option names. Type-checked configuration is more verbose than YAML but much harder to get wrong.

Hexagonal architecture is where infrastructure plugs in. You swap S3 for Cloudflare R2 by changing a bootstrap option, and Redis for Valkey the same way, and application code does not change, because it talks to an interface rather than to an adapter.

## When Piko is the right choice

- **Go teams.** Your backend, your CLI tools and your infrastructure tooling are all Go, and Piko lets you write the frontend in the same language.
- **Projects where the backend is the interesting part.** These include admin panels, content-driven sites, catalogues, dashboards, internal tools and anything else where the server does the heavy lifting and the frontend covers forms, tables and well-styled content.
- **Deployment environments that reward a single binary.** These include serverless targets, small self-hosted servers, container images where every megabyte costs money, and offline environments where installing a runtime is a burden.
- **Teams that value single-language stacks.** Such a stack means fewer dependencies, fewer build pipelines, fewer roles to hire for and less to keep in your head.
## When Piko is not the right choice

- **Teams with a mature frontend stack.** Consider the cost of replacing your existing components, tests and editor tooling.
- **Frontend-heavy applications.** These include rich interactivity, drag-and-drop editors, live collaboration, canvas tools and design software. Piko's model of interactive islands works against you when the whole page is an island, so Next.js or Nuxt suits these projects better.
- **Projects that depend on a specific large npm component library.** Examples are Material UI, Ant Design or a specific charting package. Piko has no equivalent of `npm install`, so if the ecosystem you rely on lives in npm, stay in npm.
- **Teams without Go expertise.** Piko reduces tooling costs but increases the language knowledge the team needs, so a team that has never shipped Go before should not learn Go and Piko at the same time.
- **Applications built around another runtime.** Piko runs in a Go process. A Java application that depends on its container’s lifecycle and services would need a separate integration.

## What Piko is not trying to be

- **Not a static-site generator.** Piko is a server, and server-side rendering produces HTML at request time. See [about SSR](about-ssr.md).
- **Not a CMS.** Piko integrates with content management systems instead. See [about collections](about-collections.md).
- **Not a JavaScript replacement.** The problem Piko addresses is the two-language stack rather than JavaScript itself, so if your project already uses one language, Piko offers no improvement over your existing tooling.
## What Piko is trying to be

Piko targets teams building server-rendered sites in Go. A site can also include interactive components written in TypeScript or JavaScript.

[Core concepts](core-concepts.md) gives the mental model that the rest of the documentation builds on, [about swappable providers](about-the-hexagonal-architecture.md) explains the provider pattern, and [about project structure](about-project-structure.md) covers the folder layout the generator relies on.

## Your Go backend deserves a Go frontend

A production build includes the server and its frontend assets in one deployable binary.

If that sounds right, start with [Install and run](../get-started/install.md) for a running server in five minutes, or [Your first page](../tutorials/01-your-first-page.md) for a guided build. If you want to understand the design choices first, [about PK files](about-pk-files.md) and [about reactivity](about-reactivity.md) are the two pages that the rest build on.

Piko releases use alpha tags. Public APIs can change between releases.

## See also

- [Core concepts](core-concepts.md) for the mental model.
- [About PK files](about-pk-files.md) for why the single-file format is the right unit.
- [About SSR](about-ssr.md) for the rendering model.
- [About reactivity](about-reactivity.md) for the PK and PKC split.
- [About the action protocol](about-the-action-protocol.md) for typed RPC over HTTP.
- [About swappable providers](about-the-hexagonal-architecture.md) for the provider pattern.
- [About Piko, Vue, and Nuxt](about-piko-vs-vue.md) for specific positioning against the closest alternatives.
- [Install and run](../get-started/install.md) for getting a server going.
- [Your first page](../tutorials/01-your-first-page.md) for the guided build.
