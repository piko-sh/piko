---
title: How to control component attribute merging
description: Predict and override how Piko merges id, class, and other attributes when invoking a partial.
nav:
  sidebar:
    section: "how-to"
    subsection: "templates"
    order: 720
---

# How to control component attribute merging

Use this guide when you need to set an `id`, add classes or pass extra attributes to a partial's root element from the page that invokes it. Piko merges the invocation's attributes with the partial's root element using three rules, and the sections below show how to use each one.

<p align="center">
  <img src="../../diagrams/attribute-merging.svg"
       alt="The invocation contributes id, class and other attributes, and the partial root contributes its own id, class and aria-label. Three rules combine them. The id from the invocation wins, class merges both lists, and other attributes take the invocation's value on a collision and pass through when only one side defines them. The merged result appears at the bottom."
       width="640"/>
</p>

> **Note:** Piko writes merged attributes in alphabetical order, so `class` always appears before `id` in the output, whatever order either side wrote them in. The example outputs below show that order.

## Override the `id`

To give one instance of a partial its own `id`, set `id` on the invocation, and it replaces the partial's `id`:

```html
<!-- partials/card.pk -->
<template>
    <div id="original-id" class="card">...</div>
</template>

<!-- Invocation -->
<piko:partial is="card" id="custom-id"></piko:partial>

<!-- Output -->
<div class="card" id="custom-id">...</div>
```

Because the parent can override the `id`, it can give each instance a unique value for accessibility attributes such as `aria-labelledby` or for DOM lookups.

## Add classes

To add classes to a partial's root, set `class` on the invocation. Piko joins the classes from the partial and the invocation into one space-separated list:

```html
<!-- partials/card.pk -->
<template>
    <div class="card base-style">...</div>
</template>

<!-- Invocation -->
<piko:partial is="card" class="highlighted special"></piko:partial>

<!-- Output -->
<div class="card base-style highlighted special">...</div>
```

The partial keeps its base styles, and the parent adds to them without rewriting the partial. The partial's classes come first and the invocation's classes follow.

## Override or add other attributes

Any other attribute that appears on both the invocation and the partial root takes the invocation's value, and attributes that appear on only one side pass through unchanged:

```html
<!-- partials/card.pk -->
<template>
    <div class="card" aria-label="Default label">...</div>
</template>

<!-- Invocation -->
<piko:partial is="card" data-testid="my-card" aria-hidden="true"></piko:partial>

<!-- Output -->
<div aria-hidden="true" aria-label="Default label" class="card" data-testid="my-card">...</div>
```

`aria-label` keeps the partial's value because the invocation does not set it, while `data-testid` and `aria-hidden` pass through from the invocation. The output order is alphabetical (`aria-hidden`, `aria-label`, `class`, `data-testid`).

## Attributes Piko consumes

Some attributes on the invocation never reach the rendered root, because Piko uses them for something other than the DOM:

- `is` names the partial to render. Piko reads it at build time and does not emit it.
- `server.*` passes a value to the matching prop on the partial's `Props` struct and is never emitted as an attribute.
- `request.*` sets a prop as a request override, and Piko warns at build time if the partial has no prop of that name.

Piko reserves the `server.` and `request.` prefixes for props, so you cannot use them to put a literal `server.foo` attribute on the rendered element. If you need such an attribute, write it directly inside the partial's template instead.

## See also

These pages cover related material:

- [Template syntax reference](../../reference/template-syntax.md) for expressions and directives.
- [PK file format reference](../../reference/pk-file-format.md) for partials and props.
- [How to scope and bridge component CSS](scoped-css.md) for the styling counterpart of attribute merging.
- [How to pass props to partials](../partials/passing-props.md) for typed prop binding.
