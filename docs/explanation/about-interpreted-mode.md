---
title: About interpreted mode
description: Why Piko can run generated code through the Pipit interpreter during development and how it differs from compiled dev mode.
nav:
  sidebar:
    section: "explanation"
    subsection: "architecture"
    order: 55
---

# About interpreted mode

Piko has three run modes, `dev`, `dev-i` and `prod`. The two development modes reload templates after an edit, while production runs compiled Go without any development machinery. Interpreted mode (`dev-i`) removes the server rebuild from the loop of editing a template and seeing the result, and this page explains how it does that and what it costs.

<p align="center">
  <img src="../diagrams/interpreted-modes.svg"
       alt="Dev regenerates Go, rebuilds the binary, and reloads. Dev-i regenerates Go and compiles it to bytecode in memory with Pipit, without restarting the server. Prod runs a binary built ahead of time, without a watcher."
       width="600"/>
</p>

## The three modes

| Mode | Flag | Template engine | Hot reload | Who uses it |
|---|---|---|---|---|
| Dev | `piko dev` or `RunModeDev` | Compiled Go (regenerated on file change) | Yes | Default development |
| Dev interpreted | `piko dev-i` or `RunModeDevInterpreted` | Generated Go, interpreted by Pipit | Yes | Faster iteration for PK template changes |
| Production | `piko build` then `./bin/app prod`, or `RunModeProd` | Compiled Go, optimised | No | Shipping |

## What dev-i changes

In dev mode, a `.pk` edit triggers regeneration and a rebuild of the Go binary, so the loop detects the change, regenerates Go, rebuilds the binary and reloads the server. How long that takes depends on the project and the build environment.

In dev-i mode, template edits do not rebuild the server binary, because Piko runs the generated code through [Pipit](https://github.com/piko-sh/pipit), a Go bytecode interpreter. On each edit the generator produces Go source, Pipit compiles it to bytecode in memory, and the server loads the updated templates without restarting.

Both modes use the same generated Go source and differ only in how they execute it, so interpreter support and the available native symbols also affect what can run in `dev-i`.

## How an edit reaches the browser

Dev-i keeps the server running and recompiles only what an edit touches. It watches pages, partials, components, emails, PDFs, assets and locales (and end-to-end templates when they are enabled), so a template or style change rebuilds the affected component and the components that depend on it, including those that import an edited stylesheet. A change to project Go code, or a targeted rebuild that fails, falls back to a full rebuild. When overlapping builds finish out of order, Piko drops the stale result and requests a full rebuild if the newer one may have missed changes.

Rebuilds stay quick because Piko caches the Go type information that the generated code needs. Template, style and translation edits reuse that cache, and so does an edit that changes only a function body in a `.pk` script, in which case Piko reports any errors in the new body in the terminal when it compiles the generated code. Changes to a script declaration, signature or import, to project Go code or to `go.mod` rebuild the type information and take longer. Files under `content/` are not watched, so changes there take effect on the next build.

Browsers receive a reload notification once an update succeeds. If building the routes fails, Piko keeps the previous routes installed and reports the build or reload error in the terminal, so the site stays usable while you fix the problem.

## What you trade for the faster loop

Interpreted execution adds runtime overhead compared with compiled Go, so although the shorter rebuild cycle helps with template editing, rendering performance in `dev-i` does not represent production performance.

The interpreter can only call compiled code through native symbol tables, which map package names to the compiled functions and types in the server binary. Pipit supplies tables for the standard library and Piko adds its runtime packages. Piko can compile local project packages from source or use registered native symbols, but third-party Go packages need native symbol tables, and the [runtime symbols reference](../reference/runtime-symbols.md) describes the available packages.

Native symbols belong to the server binary, so changes to those packages require a rebuild and restart even in interpreted mode. Projects that often edit native packages therefore gain less from dev-i.

## Package state in dev-i

Dev-i compiles your project's own packages from source and runs that copy in Pipit, but the server binary still contains its compiled copy of every project package that `cmd/main` imports, directly or through other packages. The two copies do not share package variables. A value that `main` sets before `ssr.Run`, such as a flag that shows draft posts, therefore changes only the compiled copy, while pages run the interpreted copy and see the variable's initial value. Compiled `dev` and `prod` have only one copy, so the same code behaves differently there.

Piko logs a warning at start-up for each package that it compiles from source, that the binary also links and that declares exported package variables. Two changes avoid the split. The first passes the value through the request, for example by deciding with `piko.IsDevelopmentMode(r)` in the page instead of reading a variable set by `main`. The second registers the package as native symbols with `piko extract --include-project`, so pages call the binary's copy, at the cost of a restart after each edit to that package.

## When to use each mode

Each mode suits a different stage of work, so the choice depends on what you are measuring or changing.

**Use `dev` when**:

- Measuring rendering performance locally.
- Debugging an issue that only appears in compiled code (rare, but it happens).

**Use `dev-i` when**:

- Iterating on templates and UI without restarting the server.
- Working on a large project where the compiled rebuild is noticeable.
- Demonstrating template changes where rebuild time interrupts the flow.

**Use `prod` when**:

- Benchmarking production performance.
- Running integration tests that approximate production behaviour.
- Shipping.

## How the interpreter integrates with the generator

The generator emits Go source for each template in every run mode. In `dev` and `prod` the Go toolchain compiles that source into the binary, whereas in `dev-i` Pipit compiles it to bytecode at runtime and runs the package initialisation functions that register template builders.

Each project has a generator entry point at `cmd/generator/main.go`, and the output tree stays the same across run modes, so the only differences are when compilation happens and which runtime executes the generated code.

## See also

- [How to run interpreted mode](../how-to/interpreted-mode.md) for setup, native symbols and bytecode inspection.
- [Interpreter API reference](../reference/interpreter-api.md) for `(*SSRServer).WithInterpreterProvider`, resource limits and diagnostic output.
- [CLI reference](../reference/cli.md) for `piko dev`, `piko dev-i`, `piko extract` and the per-project generator scaffolded into your own tree (typically run as `go run ./cmd/generator/main.go all`).
- [Runtime symbols reference](../reference/runtime-symbols.md) for what the interpreter can see.
- Integration tests: [`tests/integration/interpreted_runner`](https://github.com/piko-sh/piko/tree/master/tests/integration/interpreted_runner) and [`interpreted_cache_invalidation`](https://github.com/piko-sh/piko/tree/master/tests/integration/interpreted_cache_invalidation).
