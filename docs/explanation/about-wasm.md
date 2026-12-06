---
title: About WebAssembly in Piko
description: What a WASM Piko build can and cannot do, and where the split belongs.
nav:
  sidebar:
    section: "explanation"
    subsection: "architecture"
    order: 90
---

# About WebAssembly in Piko

Piko’s WebAssembly build compiles and renders templates in the browser. It includes the [Pipit interpreter](https://github.com/piko-sh/pipit) for templates that run Go scripts.

<p align="center">
  <img src="../diagrams/wasm-scope.svg"
       alt="Two boxes. Inside WASM contains the template parser, Pipit interpreter, and PK-to-HTML renderer, and the use case is client-side template evaluation. Outside WASM contains the piko.sh/piko package, ActionMetadata, RequestData, storage, cache, email, LLM, PDF, notification, and database drivers, which all stay server-side."
       width="600"/>
</p>

## What sits inside a WASM build

A WASM build parses and compiles PK templates at runtime. It interprets the generated Go with Pipit, the same Go bytecode interpreter that Piko uses for server-side rendering in interpreted development mode (`dev-i`), and it produces HTML strings that the host page can insert into the DOM.

This suits live editors, interactive tutorials and dashboards that let users build their own layouts. Each can preview a template and its data without a server round trip.

## What sits outside

A WASM build leaves out the top-level `piko.sh/piko` package. The smaller helper packages, `wdk/binder`, `wdk/logger`, `wdk/maths`, `wdk/runtime` and the `piko.sh/safeconv` module, remain available. Leaving out the top-level package removes `ActionMetadata`, `RequestData` and the whole bootstrap API, and with them the storage, email, cache, LLM, PDF and database services that the bootstrap sets up, so none of the [hexagonal services](about-the-hexagonal-architecture.md) ship into the browser.

Server actions, health endpoints and the background task orchestrator require a server.

## Why the split is where it is

Server building blocks assume a server. `RequestData` reads from an `http.Request`, `ActionMetadata` connects to the CSRF and rate-limit layers, and storage providers open network sockets. Shipping any of them into the browser would need either a compatibility layer that imitates their behaviour or a second, browser-specific version of each interface. Either path would multiply the API that Piko has to maintain and blur what a "Piko app" means.

The narrow WASM scope keeps the template engine portable while the rest of Piko stays on the server, where it belongs. As a result, WASM Piko is useful specifically for template evaluation rather than for running a cut-down server in the browser.

## When to reach for WASM

Reach for a WASM build when the browser needs to render a template that the server did not already render. A live playground is the typical example, because the user types a template, the browser compiles and runs it, and the host page displays the output without contacting the server.

Do not reach for WASM when the goal is to run the whole application in the browser. A Piko application is a server plus PK templates plus PKC components, and the browser already runs the PKC components, because they compile to JavaScript, so the server part belongs on a server.

## See also

- [How to compile Piko to WebAssembly](../how-to/wasm.md) for the build and serving steps.
- [About reactivity](about-reactivity.md) for the wider PK/PKC split that motivates the WASM scope.
