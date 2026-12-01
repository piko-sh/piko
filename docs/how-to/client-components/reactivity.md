---
title: How to add reactive state to a client component
description: Declare state, mutate it, and let Piko re-render the component.
nav:
  sidebar:
    section: "how-to"
    subsection: "client-components"
    order: 10
---

# How to add reactive state to a client component

A `.pkc` component re-renders automatically when its `state` object changes.

## Declare state

To give a component state, assign an object to `const state` inside `<script lang="ts">`:

```typescript
const state = {
    count: 0 as number,
    message: 'Hello' as string,
    items: [] as { id: number; text: string; done: boolean }[],
    user: null as { name: string } | null,
    update_count: 0 as number,
};
```

Give each field a type with TypeScript's `as` cast. Piko tracks every property of `state`, so assigning to any of them triggers a re-render.

Use `snake_case` for multi-word state field names, because Piko mirrors each field to an HTML attribute of the same name on the host element, and a camelCase name would become a kebab-case attribute. See the [client components reference](../../reference/client-components.md#state-and-html-attribute-binding) for the binding rules and [how to share state between components](share-state-between-components.md) for what this makes possible.

## Mutate primitive values

Assigning to a simple property triggers a re-render:

```typescript
function increment() {
    state.count++;
}

function setMessage(text: string) {
    state.message = text;
}
```

The template updates immediately.

## Mutate arrays

Arrays in `state` are reactive too, so `push`, `splice`, `pop` and direct index assignment all trigger a re-render:

```typescript
function addItem(text: string) {
    state.items.push({ id: Date.now(), text, done: false });
}

function removeItem(index: number) {
    state.items.splice(index, 1);
}

function replaceItem(index: number, text: string) {
    state.items[index] = { ...state.items[index], text };
}
```

When you render an array with `p-for`, always set `p-key` to a stable identifier:

```piko
<li p-for="(idx, item) in state.items" p-key="item.id">
    {{ item.text }}
</li>
```

Without a key, Piko matches list items by position, so it may reuse the wrong DOM nodes after the list is reordered.

## Mutate objects

Writes to the properties of nested objects are reactive as well:

```typescript
state.user = { name: 'Alice' };
state.user.name = 'Bob';
```

Replacing the whole object, as on the first line, triggers a re-render, and so does updating a single property, as on the second.

## Non-reactive variables

A variable declared outside `state` does not trigger re-renders, which suits short-lived helpers that should not appear in the UI:

```typescript
let lastKeystroke = 0;

function handleKeyup() {
    lastKeystroke = Date.now();
    // Nothing re-renders.
}
```

Promote a value to `state` when you want the template to reflect it.

## Computed values

Piko has no dedicated `computed` primitive, so work out derived values in template expressions, which run on every render:

```html
<template>
    <p>Items: {{ state.items.length }}</p>
    <p>Done: {{ state.items.filter((item) => item.done).length }}</p>
</template>
```

For heavier computations, store the derived value in `state` and update it when inputs change.

## Lifecycle hooks

Register lifecycle callbacks on `pkc`, which refers to the component element. Piko does not pick up functions by name, so call the matching `pkc.on...` method for each hook:

```typescript
pkc.onConnected(() => {
    console.log('mounted');
});

pkc.onDisconnected(() => {
    console.log('unmounted');
});

pkc.onUpdated((changedProperties) => {
    console.log('changed:', Array.from(changedProperties).join(', '));
    if (changedProperties.has('message')) {
        state.update_count++;
    }
});
```

`pkc.onUpdated` receives a `Set<string>` of changed property names, which you can inspect with `.has(name)` and `Array.from(set)`.

`pkc.onBeforeRender(callback)` and `pkc.onAfterRender(callback)` run before and after every render.

`pkc.onCleanup(callback)` registers a teardown function that runs once after `onDisconnected`, and then Piko clears the cleanup queue. This lets you keep set-up and teardown together, because a cleanup registered inside `onConnected` runs at the end of the matching disconnect:

```typescript
pkc.onConnected(() => {
    const interval = window.setInterval(tick, 1000);
    pkc.onCleanup(() => window.clearInterval(interval));
});
```

Start resources inside `onConnected`, as in the example above, so they restart when a component moves or reconnects.

See the [client components reference](../../reference/client-components.md) for the full lifecycle table.

## See also

- [Client components reference](../../reference/client-components.md) for the full file format and lifecycle table.
- [About reactivity](../../explanation/about-reactivity.md) for the design rationale behind state and reruns.
- [How to handle events in a client component](events.md) for handling clicks and form input.
- [How to share state between components](share-state-between-components.md) for cross-PKC communication via attribute writes.
- [How to react to slotted children](watch-slotted-children.md) for slot-driven patterns.
- [How to use the event bus for cross-component messaging](event-bus.md) for cross-component messaging that does not map to a state field.
