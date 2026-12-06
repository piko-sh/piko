---
title: How to nest partials
description: Compose partials by placing them inside other partials and render one partial per item in a loop.
nav:
  sidebar:
    section: "how-to"
    subsection: "partials"
    order: 20
---

# How to nest partials

Partials compose freely, because one partial can include another in its own template, and a loop can render one partial per item. This guide shows both patterns, and it uses a `card` partial that accepts its content through a default slot. [How to project content into a partial with slots](../templates/slots.md) covers default slots, named slots and fallback content, and the [PK file format reference](../../reference/pk-file-format.md) has the full syntax.

## Nest one partial inside another

The examples use a small `card` partial, which wraps whatever its caller places inside it through a default slot:

```piko
<!-- partials/card.pk -->
<template>
  <article class="card">
    <piko:slot />
  </article>
</template>
```

A partial can use another partial inside its own template, so import the child in the script block and invoke it with `<piko:partial is="child-alias">`:

```piko
<!-- partials/dashboard.pk -->
<template>
  <div class="dashboard">
    <piko:partial is="card">
      <h3>Revenue</h3>
      <p>{{ state.Revenue }}</p>
    </piko:partial>

    <piko:partial is="card">
      <h3>Active users</h3>
      <p>{{ state.ActiveUsers }}</p>
    </piko:partial>
  </div>
</template>

<script type="application/x-go">
package main

import (
    "piko.sh/piko"
    card "myapp/partials/card.pk"
)

type Props struct {
    Revenue     string `prop:"revenue"`
    ActiveUsers int    `prop:"active_users"`
}

type Response struct {
    Revenue     string
    ActiveUsers int
}

func Render(r *piko.RequestData, props Props) (Response, piko.Metadata, error) {
    return Response{Revenue: props.Revenue, ActiveUsers: props.ActiveUsers}, piko.Metadata{}, nil
}
</script>
```

Each partial resolves `state` against its own `Render`, so the dashboard's values never mix with the card's, and the compiler still type-checks every prop.

## Render one partial per item

When a page shows a list of similar items, put `p-for` on the partial so that it renders once for each item:

```piko
<template>
  <div class="product-grid">
    <piko:partial
      p-for="product in state.Products"
      p-key="product.SKU"
      is="product-card"
      :sku="product.SKU"
      :name="product.Name"
      :price="product.Price" />
  </div>
</template>
```

Specify `p-key` when looping partials, so that Piko can keep each item's identity stable across updates. The leading colon evaluates each value as an expression, and Piko matches the bare attribute name against the `Props` struct of the `product-card` partial. See [how to pass props to partials](passing-props.md) for the prefix-versus-bare attribute rules.

## See also

These pages cover the related tasks:

- [How to use a layout partial](layout.md).
- [How to pass props to partials](passing-props.md).
- [How to project content into a partial with slots](../templates/slots.md) for every slot pattern.
- [PK file format reference](../../reference/pk-file-format.md).
- [About PK files](../../explanation/about-pk-files.md) for the partial composition model.
