---
title: How to write a client component in GoScript
description: Write a component's client script in Go with <script lang="gs">, built to JavaScript or WebAssembly.
nav:
  sidebar:
    section: "how-to"
    subsection: "client-components"
    order: 15
---

# How to write a client component in GoScript

A `.pkc` component or a `.pk` page can write its client script in GoScript, the Go subset the goscript compiler lowers to JavaScript or WebAssembly. The template keeps Piko's syntax.

## Turn GoScript on

The compiler is opt-in, so a server that does not use GoScript never links it. Pass `gs.Option()` to `piko.New` in the program that generates and develops the site:

```go
import "piko.sh/piko/gs"

server := piko.New(gs.Option())
```

A generator program that cannot pass an option calls `gs.Install(".")` instead. A production server needs neither: it serves the products the build published under `.piko/gs`.

## Write the component

```html
<template name="pp-counter">
  <p p-text="state.count"></p>
  <button p-on:click="increment">+</button>
</template>

<script lang="gs">
package counter

import "piko.sh/pkc"

type State struct {
	Count int32 `json:"count"`
}

type Counter struct {
	ctx   pkc.Context
	state State
}

func Create(ctx pkc.Context, initial State) *Counter {
	return &Counter{ctx: ctx, state: initial}
}

func (c *Counter) State() State { return c.state }

func (c *Counter) Increment() {
	c.state.Count++
	c.ctx.emit("changed", "")
}
</script>
```

- `State` is the template's state and the component's props. A field's name in the template is its `json` tag, or its name in lower camel case.
- `Create` makes one instance per element when it connects. It takes the context and, optionally, the initial `State` with the attributes applied.
- `State()` returns what the template reads. Piko copies it into the template after every call into the instance.
- Every other exported method with no parameters, or one `pkc.Event`, is a handler that `p-on` names in lower camel case.
- `Connected`, `Disconnected` and `Updated` are lifecycle hooks. `SetProps(State)` receives attribute changes.

`pkc.Context` is Piko's component API: `invalidate()` re-renders after a change made outside a handler, `emit(name, detail)` dispatches a bubbling, composed event, `ref(name)` returns the element marked `p-ref`, `attr(name)` reads an attribute and `log(message)` writes to the console. Its members keep their JavaScript names.

## Choose the target

Development always builds JavaScript, for a fast rebuild. A production build honours `target="wasm"`:

```html
<script lang="gs" target="wasm">
```

The component then loads WebAssembly, and the Content Security Policy gains `'wasm-unsafe-eval'`. A native AOT build (`piko build --native-aot`) also builds each component to `wasm-native` and lists it in `dist/aot/manifest.json` with its C ABI header, imports list and symbol table.

## Write a page script

A `.pk` page's GoScript exports package functions. Each is a handler with no parameters or one `pkc.Event`:

```html
<button p-on:click="save()">Save</button>

<script lang="gs">
package main

func Save() {}
</script>
```

## Inspect a component

- Diagnostics appear at their lines in the `.pk` or `.pkc` file: in the build, the dev overlay and the editor (`pikopls` answers hover, definition and completion in GoScript blocks).
- The dev widget's GoScript tab lists each script's target, generation and diagnostics. `piko inspect .piko/gs/catalogue.json` prints the same.
- `element[Symbol.for("piko.debug.gs")]()` returns a bounded, read-only copy of a component's GoScript state with its generation and target.
- `piko.trace` records `gs.create`, `gs.connected`, one `gs.<handler>` span per handler call and a `gs.emit` marker per event.
