---
title: How to conditionally render elements
description: Show, hide, and chain elements based on template expressions.
nav:
  sidebar:
    section: "how-to"
    subsection: "templates"
    order: 10
---

# How to conditionally render elements

Piko templates render elements conditionally with `p-if`, `p-else-if` and `p-else`, which remove the element from the DOM, and with `p-show`, which hides it with CSS. This guide shows when to use each.

## Render based on a boolean

To render an element only when a condition holds, put `p-if` on it. The element is removed from the DOM when the expression is false:

```piko
<template>
  <p p-if="state.IsLoggedIn">Welcome back</p>
  <p p-if="!state.IsLoggedIn">Please log in</p>
</template>
```

For expressions more complex than negation, use comparison and logical operators:

```piko
<p p-if="state.Count > 0">You have items</p>
<p p-if="state.Status == 'active'">Status is active</p>
<p p-if="state.IsLoggedIn && state.IsPremium">Premium member</p>
<p p-if="state.Count == 0 || state.IsEmpty">No items</p>
```

## Chain alternatives with `p-else-if` and `p-else`

When exactly one of several elements should render, chain the conditions, and only the first matching branch renders:

```piko
<template>
  <div class="status-indicator">
    <p p-if="state.Status == 'ok'" class="text-green">Everything is running smoothly</p>
    <p p-else-if="state.Status == 'warning'" class="text-yellow">Warning: check system logs</p>
    <p p-else-if="state.Status == 'error'" class="text-red">Error: system malfunction</p>
    <p p-else class="text-grey">Status unknown</p>
  </div>
</template>
```

`p-else-if` and `p-else` must immediately follow a `p-if` or another `p-else-if` at the same nesting level.

## Choose between `p-if` and `p-show`

The two directives differ in what happens to the element while it is hidden, so pick the one whose behaviour you want:

| Directive | DOM presence when false | Pick when |
|---|---|---|
| `p-if` | Element removed | Content rarely changes, rendering is expensive, or state on the hidden element should reset |
| `p-show` | Element present, hidden with CSS | Content toggles often, rendering is cheap, or input state must survive the hide |

When a `p-show` expression is false, Piko adds `display: none !important;` to the element, so other CSS rules that set `display` cannot override the hide:

```html
<div p-show="state.IsExpanded" class="details-panel">
  Detailed content
</div>
```

In a `.pk` page or partial, `state` holds the output of the server `Render` function and does not change in the browser. A visibility toggle on a page therefore needs a round trip to the server, so drive it through a query parameter and reload the page, or reload a partial that wraps the section. For a toggle that stays in the browser, move the markup into a `.pkc` client component, where `state` is reactive.

## Keep a hidden element's state with `p-show`

When a section toggles often and the user's input must survive, as with tabs that hold form fields, put the toggle in a client component and hide the inactive panels with `p-show`. In a PKC component, `p-on:` takes a method name or a method call rather than an inline statement, so define a small method for each action:

```piko
<!-- components/tabs.pkc -->
<template>
    <div class="tabs">
        <button p-on:click="showProfile">Profile</button>
        <button p-on:click="showSecurity">Security</button>

        <div p-show="state.tab == 'profile'">
            <slot name="profile"></slot>
        </div>
        <div p-show="state.tab == 'security'">
            <slot name="security"></slot>
        </div>
    </div>
</template>

<script lang="ts">
const state = {
    tab: 'profile'
};

function showProfile() {
    state.tab = 'profile';
}

function showSecurity() {
    state.tab = 'security';
}
</script>
```

Both panels stay mounted, so the fields keep their contents and focus when the user switches tabs and back. `p-show` does not branch, so each panel needs its own expression.

## Branch on enumerated values

When a value can take one of a fixed set of options, a `p-if` chain reads cleanly:

```piko
<div p-if="state.Role == 'admin'">
  <h2>Admin dashboard</h2>
</div>
<div p-else-if="state.Role == 'moderator'">
  <h2>Moderator panel</h2>
</div>
<div p-else-if="state.Role == 'user'">
  <h2>User dashboard</h2>
</div>
<div p-else>
  <h2>Guest view</h2>
</div>
```

When each branch renders a large block, move each block into its own partial and switch between them with `p-if`. The `is` attribute must be a literal alias, because Piko resolves it at build time:

```piko
<piko:partial p-if="state.Role == 'admin'" is="role-admin" />
<piko:partial p-else-if="state.Role == 'moderator'" is="role-moderator" />
<piko:partial p-else is="role-user" />
```

Each branch invokes a different compiled partial. For a long list of roles that you do not want to write out branch by branch, choose inside the partial instead, for example with a single `role.pk` partial whose `Render` switches on `props.Role`.

## See also

These pages cover related material:

- [Directives reference](../../reference/directives.md) for the full syntax.
- [How to loop over data in a template](loops.md).
- [How to control partial refresh behaviour](partial-refresh.md) for reloading a section from the server when a toggle changes.
- [Template syntax reference](../../reference/template-syntax.md) for operators and expressions.
