---
title: How to share state between client components
description: Use HTML attribute writes to drive one PKC's state from another component or from a PK page script.
nav:
  sidebar:
    section: "how-to"
    subsection: "client-components"
    order: 40
---

# How to share state between client components

Piko keeps a PKC's reactive `state` and its host element's HTML attributes in step in both directions. To send state to another component, set the attribute on it, and the receiving component's state updates and the component re-renders. You do not need an event bus, a message format or a JavaScript reference that has to be kept in sync.

## When to use attribute writes versus the event bus

Pick the mechanism by what you want to send:

| You want | Reach for |
|---|---|
| Push a piece of state to another component | `setAttribute` / `toggleAttribute` (this guide) |
| Fan out a one-shot message with a payload | [`piko.bus`](event-bus.md) or [`piko.event.dispatch`](events.md) |
| Bubble a DOM event through ancestors | [`piko.event.dispatch`](events.md) |
| Notify multiple unrelated components of a system change | [`piko.bus`](event-bus.md) |

If the message maps cleanly to a state field, use an attribute write, and otherwise use a bus event or a DOM event.

## Drive a sibling component

Inside one PKC, find the sibling with `document.querySelector` and set its attribute:

```pkc
<template name="pp-search-toolbar">
    <input p-model="state.query" placeholder="Search" p-on:input="emit" />
</template>

<script lang="ts">
    const state = {
        query: '' as string,
    };

    function emit() {
        const results = document.querySelector('pp-search-results') as HTMLElement | null;
        results?.setAttribute('query', state.query);
    }
</script>
```

The `pp-search-results` component reads `query` as state, so it re-renders without any subscription:

```pkc
<template name="pp-search-results">
    <ul>
        <li p-for="item in filtered()" p-key="item.id">{{ item.name }}</li>
    </ul>
</template>

<script lang="ts">
    const state = {
        query: '' as string,
        all_items: [] as { id: number; name: string }[],
    };

    function filtered() {
        return state.all_items.filter(item => item.name.includes(state.query));
    }
</script>
```

## Drive a child component

A parent PKC writes child attributes in the same way, using `pkc.querySelector` or `pkc.querySelectorAll` on the component element to reach the child:

```typescript
function highlight(id: string) {
    pkc.querySelectorAll<HTMLElement>('pp-card').forEach((card) => {
        card.toggleAttribute('selected', card.getAttribute('card_id') === id);
    });
}
```

`pkc.querySelector` and `pkc.querySelectorAll` search the host's *light DOM*, which holds the elements the caller slots in. They do **not** see nodes rendered from the component's own template, because those live inside the shadow root. The example above assumes the caller slots `<pp-card>` elements into the parent, and for nodes inside the parent's own template you would use `pkc.shadowRoot?.querySelector(...)` instead.

`toggleAttribute(name, force?)` is the shortcut for boolean state. Without the second argument it flips whether the attribute is present, and with `true` or `false` it forces the attribute on or off.

## Drive a PKC from a `.pk` page script

PK script blocks can use `pk.refs`, which holds the page's DOM refs, as well as the standard DOM APIs, so you set the attribute on a PKC in the same way:

```pk
<template>
    <pp-counter p-ref="counter" value="0"></pp-counter>
    <button p-on:click="reset">Reset</button>
</template>

<script lang="ts">
    function reset() {
        pk.refs.counter?.setAttribute('value', '0');
    }
</script>
```

The PKC's reactive state updates as if internal code had set it.

## Drive a PKC from a server action's response

After an action's `.call()` resolves in the browser, set attributes on PKCs to show the result:

```typescript
async function save() {
    const result = await action.posts.Update({ id: state.id, body: state.body }).call();
    pk.refs.toast?.setAttribute('message', `Saved at ${result.saved_at}`);
    pk.refs.toast?.toggleAttribute('visible', true);
}
```

## Read state back from a component

To read a value back, call `getAttribute` on the element, which returns the current attribute string:

```typescript
const current = (document.querySelector('pp-search-toolbar') as HTMLElement | null)?.getAttribute('query');
```

`getAttribute` always returns a string. If you need a typed value, expose a method or property on the component that returns it, rather than reading the component's `state`.

## Patterns to avoid

These patterns work against the attribute binding, so avoid them:

- **Reaching into another component's `state` object directly.** A PKC's `state` is private to the component, so read another component's values through its attributes or events rather than through `otherComponent.state.x`.
- **Bus-broadcasting state changes.** If the message is "field X is now Y", an attribute write is more direct than a bus event with a subscriber that then calls `setAttribute`.
- **Polymorphic attribute names.** Pick stable attribute names. With snake_case, the recommended convention, the state field name and the attribute name are the same, so `state.is_loading` is `is_loading` on the element, and renaming one breaks the binding.

## See also

- [Client components reference](../../reference/client-components.md#state-and-html-attribute-binding) for the full attribute-binding rules.
- [About reactivity](../../explanation/about-reactivity.md#what-this-enables-pkc-to-pkc-communication) for the design rationale.
- [How to react to slotted children](watch-slotted-children.md) for parent-to-slotted-children attribute writes.
- [How to use the event bus for cross-component messaging](event-bus.md) for cases where attribute writes do not fit.
