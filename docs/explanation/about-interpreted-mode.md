---
title: About interpreted mode (dev-i)
description: Why Piko can run generated code through the Pipit interpreter during development and how it differs from compiled dev mode.
nav:
  sidebar:
    section: "explanation"
    subsection: "architecture"
    order: 50
---

# About interpreted mode (dev-i)

Piko has three run modes, `dev`, `dev-i`, and `prod`. The two development modes reload templates after an edit. Production runs compiled Go without development machinery. Interpreted mode (`dev-i`) removes the server rebuild from the template editing loop.

<p align="center">
  <img src="../diagrams/interpreted-modes.svg"
       alt="Dev regenerates Go, rebuilds the binary, and reloads. Dev-i regenerates Go and compiles it to bytecode in memory with Pipit, without restarting the server. Prod runs a binary built ahead of time, without a watcher."
       width="600"/>
</p>

## The three modes in one line

| Mode | Flag | Template engine | Hot reload | Who uses it |
|---|---|---|---|---|
| Dev | `piko dev` or `RunModeDev` | Compiled Go (regenerated on file change) | Yes | Default development |
| Dev interpreted | `piko dev-i` or `RunModeDevInterpreted` | Generated Go, interpreted by Pipit | Yes | Faster iteration for PK template changes |
| Production | `piko build` then `./bin/app prod`, or `RunModeProd` | Compiled Go, optimised | No | Shipping |

## What dev-i changes

In dev mode, a `.pk` edit triggers regeneration and a rebuild of the Go binary. The feedback loop detects the change, regenerates Go, rebuilds the binary, and reloads the server. Its duration depends on the project and build environment.

In dev-i mode, template edits do not rebuild the server binary. Piko runs the generated code through [Pipit](https://github.com/piko-sh/pipit), a Go bytecode interpreter. On each edit, the generator produces Go source and Pipit compiles it to bytecode in memory. The server then loads the updated templates without restarting.

Both modes use the same generated Go source. They differ in how they execute it, so interpreter support and available native symbols also affect what can run in `dev-i`.

## How an edit reaches the browser

Dev-i watches pages, partials, components, emails, PDFs, assets and locales. It also
watches end-to-end templates when enabled. Editing an imported stylesheet rebuilds the
components that import it.

A template edit can rebuild just the changed component and its dependants. Changes to
project Go code trigger a full rebuild. A failed targeted rebuild can also trigger a
full rebuild. If overlapping builds finish out of order, Piko drops a stale result
and requests a full rebuild when the newer result may have missed changes.

Browsers receive a reload notification after the update succeeds. A route-build error
keeps the previous routes installed. Check the terminal for build or reload errors.

## What you trade for the faster loop

Interpreted execution adds runtime overhead compared with compiled Go. The shorter rebuild cycle can help with template editing, but rendering performance in `dev-i` does not represent production performance.

Pipit supplies native symbol tables for the standard library, and Piko adds its runtime packages. Piko can compile local project packages from source or use registered native symbols. Third-party Go packages need native symbol tables. The [runtime symbols reference](../reference/runtime-symbols.md) describes the available packages.

Native symbols belong to the server binary. Changes to those packages require a rebuild and restart, even in interpreted mode. This makes the distinction between template edits and native package edits relevant when choosing a development workflow.

## Package state in dev-i

Dev-i compiles your project's own packages from source and runs that copy in Pipit. The server binary still contains its compiled copy of every project package that `cmd/main` imports, directly or through other packages. The two copies do not share package variables. A value that `main` sets before `ssr.Run`, such as a flag that shows draft posts, changes only the compiled copy. Pages run the interpreted copy and see the variable's initial value. Compiled `dev` and `prod` have one copy, so the same code behaves differently there.

Piko logs a warning at start-up for each package it compiles from source that the binary also links and that declares exported package variables. Two changes avoid the split. Pass the value through the request, for example by deciding with `piko.IsDevelopmentMode(r)` in the page instead of reading a variable set by `main`. Alternatively, register the package as native symbols with `piko extract --include-project`, so pages call the binary's copy. A native package needs a restart after each edit.

## When to use each mode

**Use `dev` when**:

- Measuring rendering performance locally.
- Debugging an issue that only surfaces under compiled-code conditions (rare but happens).
- Working on Piko itself, where you want to test generator changes.

**Use `dev-i` when**:

- Iterating on templates and UI without restarting the server.
- Working on a large project where the compiled rebuild is noticeable.
- Demonstrating template changes where rebuild time interrupts the flow.

**Use `prod` when**:

- Benchmarking production performance.
- Running integration tests that approximate production behaviour.
- Shipping.

## How the interpreter integrates with the generator

The generator emits Go source for each template in every run mode. In `dev` and `prod`, the Go toolchain compiles that source into the binary. In `dev-i`, Pipit compiles it to bytecode at runtime and runs the package initialisation functions that register template builders.

Each project has a generator entry point at `cmd/generator/main.go`. The output tree stays the same across run modes. The difference lies in when compilation happens and which runtime executes the generated code.

## See also

- [How to run interpreted mode](../how-to/interpreted-mode.md) for setup, native symbols, and bytecode inspection.
- [Interpreter API reference](../reference/interpreter-api.md) for resource limits and diagnostic output.
- [CLI reference](../reference/cli.md) for `piko dev`, `piko dev-i`, `piko extract`, and the per-project generator scaffolded into your own tree (typically run as `go run ./cmd/generator/main.go all`).
- [Runtime symbols reference](../reference/runtime-symbols.md) for what the interpreter can see.
- [Bootstrap options reference](../reference/bootstrap-options.md) for `WithInterpreterProvider`.
- Integration tests: [`tests/integration/interpreted_runner`](https://github.com/piko-sh/piko/tree/master/tests/integration/interpreted_runner) and [`interpreted_cache_invalidation`](https://github.com/piko-sh/piko/tree/master/tests/integration/interpreted_cache_invalidation).
