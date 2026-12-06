---
title: How to react to slotted children
description: Attach a slot listener and drive slotted PKCs by writing their attributes.
nav:
  sidebar:
    section: "how-to"
    subsection: "client-components"
    order: 50
---

# How to react to slotted children

A PKC component receives content from its caller through `<slot>` elements. To react when that content is added, removed or reordered, and to drive the slotted elements from the parent, use the slot methods on `pkc`.

## Watch the default slot

`pkc.attachSlotListener(slot_name, callback)` registers a callback that runs once straight away with the current slotted elements, and again on every `slotchange`. Pass `''` for the default slot:

```pkc
<template name="pp-tab-strip">
    <div class="tabs">
        <slot></slot>
    </div>
</template>

<script lang="ts">
    const state = {
        active: '' as string,
    };

    pkc.onConnected(() => {
        pkc.attachSlotListener('', (elements) => {
            for (const tab of elements) {
                tab.toggleAttribute('selected', tab.getAttribute('value') === state.active);
            }
        });
    });
</script>
```

Each call receives a new array of the elements assigned to the slot at that moment, in document order, including elements passed through from a nested slot. The array does not update itself, so keep a reference only until the next call.

## Watch a named slot

To watch a named slot, pass the value of the slot's `name` attribute:

```pkc
<template name="pp-page-shell">
    <header><slot name="header"></slot></header>
    <main><slot></slot></main>
</template>

<script lang="ts">
    const state = {
        density: 'comfortable' as string,
    };

    pkc.onConnected(() => {
        pkc.attachSlotListener('header', (elements) => {
            for (const item of elements) {
                item.setAttribute('density', state.density);
            }
        });
    });
</script>
```

## Drive slotted PKCs by writing their attributes

Slotted children are real DOM elements, so if a slotted element is itself a PKC, setting an attribute on it updates its reactive state through the usual attribute binding (see [how to share state between client components](share-state-between-components.md)):

```typescript
pkc.attachSlotListener('', (elements) => {
    for (const card of elements) {
        card.setAttribute('theme', state.theme);
        card.toggleAttribute('compact', state.compact);
    }
});
```

The slotted PKC re-renders when its attribute changes, so the parent needs no JavaScript reference, event subscription or shared store.

## React to a single slot change

To act only on additions or removals, compare the new list against the previous one:

```typescript
let previous: Element[] = [];

pkc.attachSlotListener('', (elements) => {
    const added = elements.filter((element) => !previous.includes(element));
    const removed = previous.filter((element) => !elements.includes(element));

    added.forEach((element) => element.setAttribute('theme', state.theme));
    removed.forEach((element) => element.removeAttribute('theme'));

    previous = elements;
});
```

The callback runs on every change, including reorders, so keeping the previous list is the simplest way to tell what actually changed.

## Read slotted content on demand

`pkc.getSlottedElements(slot_name?)` returns the current assigned elements without registering a listener:

```typescript
function focusFirst() {
    const tabs = pkc.getSlottedElements();
    (tabs[0] as HTMLElement | undefined)?.focus();
}
```

To check whether a slot has any content, call `pkc.hasSlotContent(slot_name?)`, which returns a boolean:

```typescript
function showFallback() {
    return !pkc.hasSlotContent();
}
```

Both methods return `[]` or `false` before the shadow root exists, so call them from `pkc.onConnected` or later.

## When the slot is itself reactive content

A listener stays bound to the slot element it found when it attached, so if `p-if` removes the `<slot>` and a later render creates a new one, the listener does not follow it. Avoid rendering the `<slot>` itself with `p-if`, and hide the wrapper with `p-show` or CSS instead. You can call `attachSlotListener` before the first render, and Piko attaches the listener once the slot exists.

## See also

- [Client components reference](../../reference/client-components.md#slots) for the full slot API.
- [How to share state between client components](share-state-between-components.md) for the attribute-write pattern this guide builds on.
- [About reactivity](../../explanation/about-reactivity.md#what-this-enables-pkc-to-pkc-communication) for the design rationale.
