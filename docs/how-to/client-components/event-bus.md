---
title: How to use the event bus for cross-component messaging
description: Emit and subscribe to events that cross component boundaries.
nav:
  sidebar:
    section: "how-to"
    subsection: "client-components"
    order: 30
---

# How to use the event bus for cross-component messaging

Use `piko.bus` to publish an event to subscribers anywhere on the page, including components in separate DOM trees.

## Decide between the bus and an attribute write

Use an attribute write when the message maps to a state field on the receiving component, such as a search query or a selected item, because its reactive state then updates without any wiring, as [How to share state between client components](share-state-between-components.md) shows. Use the bus otherwise, for example for a one-shot signal such as `'cart:flush'` or for a message that several unrelated components need to hear. [About reactivity](../../explanation/about-reactivity.md#what-this-enables-pkc-to-pkc-communication) explains why Piko offers both.

<p align="center">
  <img src="../../diagrams/event-bus-pubsub.svg"
       alt="Component A calls piko.bus.emit with a named event and a payload. The bus delivers synchronously to every registered handler. Components B and C both subscribed to the same event name and each receive the payload. Naming conventions use tag-prefixed, feature-prefixed, and app-prefixed names."
       width="600"/>
</p>

## Emit an event

To publish a message, call `piko.bus.emit` from any component:

```typescript
function notifyUsers() {
    piko.bus.emit('chat:message', {
        user: state.currentUser,
        text: state.draft,
        at: new Date().toISOString(),
    });
}
```

The first argument is the event name, which should carry a prefix so it does not collide with other events, and the second is the payload.

## Subscribe to an event

`piko.bus.on(name, handler)` returns a `() => void` unsubscribe function, so capture it in `onConnected` and call it in `onDisconnected`:

```typescript
let offMessage: (() => void) | undefined;

pkc.onConnected(() => {
    offMessage = piko.bus.on('chat:message', handleMessage);
});

pkc.onDisconnected(() => {
    offMessage?.();
});

function handleMessage(payload: { user: string; text: string; at: string }) {
    state.messages.push(payload);
}
```

Always unsubscribe through the returned function. `piko.bus.off(name)` removes **every** listener for `name` rather than one handler, so the returned function is the only safe way to detach a single subscriber.

## Subscribe once

To run a handler for the first event only, use `piko.bus.once`, which also returns an unsubscribe function:

```typescript
piko.bus.once('app:ready', () => {
    console.log('ready');
});
```

## Naming convention

Use a namespace prefix to keep event names readable and non-overlapping:

| Prefix | Use |
|---|---|
| `<component-tag>:` | Events from a specific component, such as `pp-counter:changed` |
| `app:` | Application-wide events, such as `app:ready` and `app:locale-change` |
| `chat:`, `auth:`, etc. | Feature-area events |

## See also

- [How to share state between components](share-state-between-components.md) for the attribute-write alternative when a message maps to a state field.
- [How to handle events in a client component](events.md) for event handling inside one component.
- [Client components reference](../../reference/client-components.md) for the full client API.
- [About reactivity](../../explanation/about-reactivity.md) for the PK/PKC island model the event bus crosses.
- [How to publish and subscribe to server-side events](../events.md) for the separate message bus that runs on the server.
