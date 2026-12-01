---
title: About project structure
description: Why a Piko project's tree looks the way it does, what that layout commits to, and where new code naturally lands as a project grows.
nav:
  sidebar:
    section: "explanation"
    subsection: "architecture"
    order: 80
---

# About project structure

Every Piko project has the same tree because Piko treats the filesystem as part of its public interface. Folder names are not a matter of preference, because the generator reads them as a contract. This page steps back from that contract to consider why Piko picked this layout, what it gives up by doing so, and what it implies for how a project grows.

For the literal layout, links to each folder and a table of what each directory contains, see [project structure in get-started](../get-started/project-structure.md). This page discusses the reasons behind that layout rather than listing it.

## Why the tree looks like this

The layout comes from one decision. Piko separates *what the developer writes* from *what Piko derives*, and then lets the filesystem express that separation directly.

Source folders hold the project's intent. These are `pages/`, `partials/`, `components/` and `actions/`, plus `pkg/` for shared Go packages, `lib/icons/` for SVG icons, `e2e/` for browser-test specs, and the optional `assets/`, `styles/`, `emails/`, `pdfs/`, `content/`, `locales/` and `db/`. Generator folders (`.piko/` and `dist/`) hold what the toolchain builds out of that intent. The split is strict, so a developer never edits a generator folder by hand, and a production server never reads a source folder directly. Instead, each request resolves only against the artefacts that the generator produced before the binary started.

The reason for that strictness is determinism, which means the same source always produces the same running site. If page parsing, action discovery and template compilation all happened on the request path, a typo in `pages/about.pk` would surface as a 500 error in production. Because every parse goes through the generator, Piko turns that kind of mistake into a build-time failure. The cost is a build step, and the benefit is that the runtime has nothing left to fail at beyond the application logic the developer wrote on purpose. The same contract is what lets a production build embed the generator folders in the binary itself, as [about single-binary deployment](about-single-binary-deployment.md) explains.

A second decision follows from the first. The project has two `cmd/` entry points because the generator must run before the server, and the two are different programs. `cmd/generator/main.go` produces the manifests, and `cmd/main/main.go` consumes them. Splitting the entry points lets continuous integration (CI) build the manifests in one stage and then ship a runtime image that contains only the server binary and its compiled output. A single binary that did both would either bloat the production image or mix build-time concerns into request handling.

## What a flat tree commits to

Other web frameworks put everything under an `app/` or `src/` parent folder, but Piko deliberately does not. The reasoning is the same as for [file-based routing](about-routing.md), which is that being able to see the project's structure matters more than nesting it. `ls pages/` lists every route, and `ls actions/` lists every action namespace, so there is no top-level container to descend into and no hunting for where a file went. The cost is that the project root is busier than a more nested layout. The benefit is that no folder name hides structure that a newcomer has to learn.

A flat tree also sets a limit on what a project is. A Piko project is one website and its server, rather than a monorepo, a workspace of subpackages or a mesh of microservices. Code that does not fit one of the conventional folders goes in `internal/` or `pkg/`, and from there the project follows standard Go layout, because Piko intentionally stops having opinions at that boundary. Piko rejected an alternative layout that provided a `domain/` or `services/` directory and fixed its own application architecture. Piko's [hexagonal core](about-the-hexagonal-architecture.md) already supplies the boundary between Piko and the application, so a second boundary at the directory level would repeat the same abstraction without adding anything.

## Flat-package and deeply namespaced layouts compared

Piko's tree is easiest to understand next to two extremes that the wider ecosystem favours.

A flat-package framework, in the Express or Flask tradition, asks the developer to own the layout. It has no opinion about where routes, templates or business logic live, so every project ends up with a slightly different convention, and a developer joining a new project spends the first week learning how that project is organised. The strength of that approach is that it suits any kind of application. The weakness is that two teams looking at two flat-package projects gain nothing from each other's experience. Nothing transfers, because every codebase is its own dialect.

A deeply namespaced framework, in the Spring or .NET tradition, goes the other way. It dictates `controllers/`, `services/`, `repositories/`, `viewmodels/`, `dtos/` and a dozen other folders, each with its own naming convention and registration mechanism. The intent is that two teams looking at two such projects find them familiar at first sight. The cost is that the framework has committed to a particular application architecture, and projects pay that cost whether they need it or not, so a simple landing page carries the same folder layout as a monolith shared by many teams.

Piko takes a middle position. It dictates the folders that correspond to Piko concepts, which are the ones it has to read at build time, and says nothing about everything else. `pages/`, `actions/` and `components/` are fixed because they are Piko's interface, while `internal/`, `pkg/` and any application-specific subdivision are entirely up to the project. Two Piko projects therefore share the folders Piko reads and differ only where application code begins, which is where each project should differ.

## Build-time and runtime, kept apart

Every web toolkit has to decide where to draw the line between what the developer configured and what the toolkit computed from it. A toolkit that puts both on the request path is quick to iterate on, because every change takes effect at once, but slow at runtime, because every request works the same things out again. A toolkit that computes everything in advance is fast at runtime but slower to iterate on, because every change needs a rebuild. Piko leans towards the second, with hot reloading available during development, as [about interpreted mode](about-interpreted-mode.md) describes.

The directory structure reflects that choice. The project commits `dist/` to source control instead of ignoring it, and `cmd/main/main.go` blank-imports it, so the actions' `init()` registration runs when the process starts, before the first request. That import matters. Without it the project would still compile, but every action call would return a 404, because no package would have registered with the action registry. Committing the generator output makes the build repeatable for anyone who checks out the project. Because the scaffold commits `dist/`, a fresh checkout compiles with `go build` before the generator has run. A binary that serves the current site still needs the generator to run first, which is why `piko build` always runs it.

That choice has a price, because `dist/` adds noise to pull requests. Reviewers learn to skip it in the same way they skip `package-lock.json`.

## Where new code goes, and why

A Piko project rarely faces unclear decisions about where a file belongs, because each folder corresponds to a concept Piko already understands. A new server endpoint is an action rather than a controller, so it goes in `actions/<package>/`. A new piece of interactive UI is a client component, so it goes in `components/`. A new shared template fragment is a partial.

As a result, a project grows within its folders rather than by adding new top-level concepts. A two-page demo and a hundred-page commercial site have the same tree, and only the number of files inside each folder differs.

## See also

- [Project structure in get-started](../get-started/project-structure.md) for the literal layout and what each folder holds.
- [PK file format reference](../reference/pk-file-format.md) for the syntax of the source files the generator walks.
- [CLI reference](../reference/cli.md) for the generator commands that turn source folders into `dist/`.
- [About PK files](about-pk-files.md), [About the action protocol](about-the-action-protocol.md), and [About swappable providers](about-the-hexagonal-architecture.md) for the architectural choices the tree encodes.
