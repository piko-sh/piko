---
title: How to handle events in a client component
description: Attach click, input and keyboard handlers, bind form inputs and dispatch custom events.
nav:
  sidebar:
    section: "how-to"
    subsection: "client-components"
    order: 20
---

# How to handle events in a client component

Client components respond to DOM events with the `p-on` directive, and they send custom events with `piko.event.dispatch`, which bubbles through the DOM, or `piko.bus.emit`, which publishes on the global event bus.

## Attach a click handler

Use `p-on:click` to bind a function. The value names a function declared at the top level of the `<script>` block:

```pkc
<template name="pp-button">
    <button p-on:click="handleClick">Click me</button>
</template>

<script lang="ts">
    function handleClick() {
        console.log('clicked');
    }
</script>
```

## Read the event object

To read the DOM event, accept an `event` argument in the handler:

```typescript
function handleClick(event: MouseEvent) {
    event.preventDefault();
    console.log(event.clientX, event.clientY);
}
```

## Pass custom arguments

To pass your own values to a handler, write the call inline in the directive:

```piko
<template>
    <ul>
        <li p-for="item in state.items" p-key="item.id">
            <button p-on:click="remove(item.id)">Remove</button>
        </li>
    </ul>
</template>

<script lang="ts">
    function remove(id: number) {
        state.items = state.items.filter(item => item.id !== id);
    }
</script>
```

To receive the DOM event as well, pass `$event` as the last argument:

```html
<button p-on:click="handle(item.id, $event)">Handle</button>
```

```typescript
function handle(id: number, event: MouseEvent) {
    console.log(id, event.clientX);
}
```

## Bind form inputs with `p-model`

`p-model` sets up two-way binding on a form control:

```pkc
<template>
    <input type="text" p-model="state.name" />
    <p>Hello, {{ state.name }}</p>
</template>

<script lang="ts">
    const state = {
        name: '' as string,
    };
</script>
```

`p-model` works on `<input>`, `<textarea>`, `<select>`, checkboxes and radio buttons, and the component re-renders on each input event. For a checkbox, bind a boolean field:

```html
<input type="checkbox" p-model="state.agreed" />
```

For a radio group, bind every button in the group to the same field:

```html
<input type="radio" value="small" p-model="state.size" />
<input type="radio" value="medium" p-model="state.size" />
```

## Handle keyboard events

The supported event modifiers are `prevent`, `stop`, `once`, `self`, `passive` and `capture`. There are no key-name modifiers, so check the key inside the handler:

```html
<input type="text" p-on:keyup="onKey" />
```

```typescript
function onKey(event: KeyboardEvent) {
    if (event.key === 'Enter') {
        submit();
    }
}
```

## Dispatch a custom event

You can send a custom event in two ways, and which one to use depends on who needs to hear it:

```typescript
function submit() {
    // 1. DOM-bubbling event: an ancestor listens with p-event:pp-form:submit
    piko.event.dispatch(pkc, 'pp-form:submit', {
        name: state.name,
        agreed: state.agreed,
    });

    // 2. Global pub/sub: listeners can be anywhere, even outside the DOM tree
    piko.bus.emit('pp-form:submit', { name: state.name, agreed: state.agreed });
}
```

`piko.event.dispatch(target, name, detail?, options?)` takes a target, which can be an element, a CSS selector or a `p-ref` name, and fires a real `CustomEvent` that bubbles up through the DOM. `piko.bus.emit` does not use the DOM at all and reaches every subscriber.

By convention, custom event names use the component tag as a prefix, as in `pp-form:submit` and `pp-counter:changed`.

Pass `pkc`, the component element, as the target, so the event starts at the component wherever `submit` is called from. This matters in the keyboard example above, where `onKey` calls `submit()` as a plain function.

## Listen to a custom event in the template

`p-event:` listens for a custom event from a child component, in the same way that `p-on:` listens for DOM events:

```pkc
<template name="parent-component">
    <pp-form p-event:pp-form:submit="handleSubmit($event)"></pp-form>
</template>

<script lang="ts">
    function handleSubmit(event: CustomEvent<{ name: string; agreed: boolean }>) {
        console.log(event.detail);
    }
</script>
```

The directive listens on the child's host element and receives the same `CustomEvent` that `piko.event.dispatch` fires. The modifiers `prevent`, `stop`, `once`, `self`, `passive` and `capture` work as they do with `p-on:`.

Prefer `p-event:` for custom events, because `p-on:` treats a `:` in the event name as the start of a modifier.

## Listen to a custom event from JavaScript

To react to a `piko.bus` event from script, subscribe in `onConnected` and unsubscribe in `onDisconnected`, as [How to use the event bus](event-bus.md#subscribe-to-an-event) shows. Keep the function that `piko.bus.on` returns and call it to unsubscribe, because `piko.bus.off(name)` removes every listener for that name.

## Prevent event bubbling or default behaviour

To stop an event from bubbling or to cancel its default action, add a modifier to the directive:

```html
<button p-on:click.stop="handle">Stop propagation</button>
<a p-on:click.prevent="handle">Prevent default</a>
<button p-on:click.once="handle">Fire once</button>
```

You can chain modifiers, as in `p-on:click.stop.prevent`.

## See also

- [Client components reference](../../reference/client-components.md) for the full directive list.
- [About reactivity](../../explanation/about-reactivity.md) for where event handlers fit in the PK/PKC split.
- [How to add reactive state to a client component](reactivity.md) for the state that handlers change.
- [How to share state between components](share-state-between-components.md) for passing state to another component through attribute writes.
- [How to react to slotted children](watch-slotted-children.md) for responding to changes in slotted content.
- [How to use the event bus for cross-component messaging](event-bus.md) for cross-component messaging that does not map to a state field.
