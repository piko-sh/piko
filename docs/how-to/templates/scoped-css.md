---
title: How to scope and bridge component CSS
description: Use automatic CSS scoping, escape it with :global() or :deep(), and stack multiple style blocks.
nav:
  sidebar:
    section: "how-to"
    subsection: "templates"
    order: 730
---

# How to scope and bridge component CSS

Piko scopes each component's `<style>` block automatically, so a `.card` in one partial does not collide with a `.card` in another. This guide shows how to reach past that scope when you need to.

## Style elements inside a child partial

The default scope does not reach into a nested partial. To target elements rendered by a nested partial from the parent's stylesheet, wrap the selector in `:deep()`:

```css
:deep(.child-component-class) {
    /* Targets elements inside child partials of this component. */
}
```

Use `:deep()` sparingly. Reaching across the scope boundary couples the parent's styles to the child's internal structure, so a refactor inside the child can break the parent.

## Apply a rule globally

For selectors that must apply across the whole document, such as styles for third-party libraries or global resets, wrap the selector in `:global()`:

```css
:global(.external-lib-class) {
    /* Applies globally, ignoring the scope. */
}
```

To opt the whole block out of scoping, use `<style global>`.

## Stack multiple `<style>` blocks

A single `.pk` file can hold more than one `<style>` block, and Piko joins them in order:

```html
<style>
    .layout { display: grid; }
</style>

<style>
    .header { background: #333; }
</style>
```

Two blocks help when one set of rules comes from a generator, such as theme tokens or a grid system, and another is written by hand for the page.

## See also

These pages cover related material:

- [About PK files](../../explanation/about-pk-files.md#why-the-style-block-scopes-per-component) for the scoping mechanism.
- [Directives reference](../../reference/directives.md) for `p-class` and `p-style`.
- [Template syntax reference](../../reference/template-syntax.md) for the surrounding template grammar.
- [How to control component attribute merging](attribute-merging.md) for the matching attribute-side rules.
