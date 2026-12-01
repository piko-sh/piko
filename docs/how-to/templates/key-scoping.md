---
title: How to scope keys with p-context
description: Use p-context to reset the key namespace inside a section so child p-key values do not collide with siblings or with other instances of the same partial.
nav:
  sidebar:
    section: "how-to"
    subsection: "templates"
    order: 750
---

# How to scope keys with p-context

The `p-context` directive starts a new key namespace. Inside it, Piko reads `p-key` values relative to the context, so two sections of a template can use the same key without colliding.

## Wrap a section in a context

Add `p-context` to the element that should start a new key namespace:

```html
<template>
    <section p-context="'user-profile'">
        <h1 p-text="state.Name"></h1>
        <div p-key="'details'">
            <p p-text="state.Email"></p>
        </div>
    </section>
</template>
```

The `details` key resolves under the `user-profile` context. A separate section in the same template with `p-context="'order-summary'"` can also use `p-key="'details'"` without a collision, because each section has its own namespace.

## Use a dynamic context

The context can be any expression that evaluates to a string, so one template can create a separate scope for each item in a list:

```html
<template>
    <article
        p-for="(_, post) in state.Posts"
        p-key="post.ID"
        p-context="'post-' + post.ID"
    >
        <h2 p-text="post.Title"></h2>
        <div p-key="'body'" p-html="post.Body"></div>
    </article>
</template>
```

Each post gets its own context, so the inner `body` key sits under the post ID instead of the parent template.

## When to add a context

Add `p-context` in any of these situations:

- A partial mounts twice on the same page and the inner `p-key` values would otherwise collide.
- A partial is refreshed with `piko.partials.reload`, and its keyed children must stay matched to the right instance.
- Each component in a dynamic list carries keyed children of its own.

A flat template with unique keys does not need `p-context`, so add it only once a collision appears.

## See also

These pages cover related material:

- [Directives reference](../../reference/directives.md) for `p-key` and the directive list.
- [Template syntax reference](../../reference/template-syntax.md) for the expression grammar.
- [How to control partial refresh behaviour](partial-refresh.md) for how key scopes interact with morph-based refresh.
