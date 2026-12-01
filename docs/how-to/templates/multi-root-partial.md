---
title: How to build a multi-root partial
description: Write a partial whose template has more than one root element, and see how Piko inserts every root at the call site.
nav:
  sidebar:
    section: "how-to"
    subsection: "templates"
    order: 760
---

# How to build a multi-root partial

Piko partials do not need a single root element, because a `<template>` with several top-level nodes inserts each node at the invocation point. A partial can therefore hold content before the slot, the slotted body and content after it in one file, without an extra wrapper `<div>`.

## Write the multi-root template

Write the partial with several top-level elements and no wrapper:

```piko
<!-- partials/layout.pk -->
<template>
    <div>{{ state.Hello }} {{ state.Place }}</div>
    <main><piko:slot></piko:slot></main>
    <div>{{ state.Goodbye }} {{ state.Place }}</div>
</template>

<script type="application/x-go">
package main

import "piko.sh/piko"

type Props struct {
    Place string `prop:"place"`
}

type Response struct {
    Hello   string
    Goodbye string
    Place   string
}

func Render(r *piko.RequestData, props Props) (Response, piko.Metadata, error) {
    return Response{
        Hello:   "Hello",
        Goodbye: "Goodbye",
        Place:   props.Place,
    }, piko.Metadata{}, nil
}
</script>
```

The template has three top-level nodes, and Piko keeps them as siblings. The partial's own `Render` function supplies `Hello`, `Goodbye` and `Place`, and callers pass values in through declared props (here, `place`) instead of writing to `state.*` directly.

## Invoke and inspect the output

Invoke the partial as usual:

```html
<piko:partial is="layout" place="world">
    <p>Body content</p>
</piko:partial>
```

Renders as:

```html
<div>Hello world</div>
<main><p>Body content</p></main>
<div>Goodbye world</div>
```

All three roots land at the call site as siblings, and the surrounding markup in the parent template is not affected. To pass a value from the parent's `Response`, bind the prop with a leading colon, for example `<piko:partial is="layout" :place="state.City">`. The `:server.place` form does the same thing.

## Trade-offs

A multi-root partial behaves differently from a single-root one in a few ways, so check these before you choose it.

> **Note:** Attributes on the invocation are copied to **every** root, not just the first, so `<piko:partial is="layout" class="x">` adds `x` to all three siblings. This suits shared classes and `data-*` attributes. Put an `id` only on a single-root partial, because a duplicated `id` is invalid HTML.

Piko also stamps each root with `p-fragment` and `p-fragment-id` attributes, so that it can match the inlined siblings back to the partial they came from. These markers appear in the rendered output by design.

A single-root partial gives one DOM element to attach attributes to. Choose it when the parent needs a unique `id`, an outer wrapper for ARIA relationships, or a single element for the parent's CSS scope. Choose a multi-root partial when the partial defines a *page region* (header, body and footer) where an extra wrapping `<div>` would produce semantically wrong HTML, and only when the invocation attributes you intend to pass make sense on every root.

## See also

These pages cover related material:

- [PK file format reference](../../reference/pk-file-format.md) for partials and props.
- [How to use a layout partial](../partials/layout.md) for the matching layout pattern with slots.
- [How to control component attribute merging](attribute-merging.md) to predict how invocation attributes combine with each root.
