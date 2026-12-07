---
title: Client components
description: The .pkc file format, reactive state model, lifecycle hooks, and supported template directives.
nav:
  sidebar:
    section: "reference"
    subsection: "file-formats"
    order: 20
---

# Client components

A `.pkc` file is a client-side reactive component that compiles to a native Web Component with shadow DOM encapsulation. This page documents the file format and the runtime surface. For task recipes, see the [reactivity how-to](../how-to/client-components/reactivity.md) and the [events how-to](../how-to/client-components/events.md).

<p align="center">
  <img src="../diagrams/pkc-component-lifecycle.svg"
       alt="Four-state machine. In the Created state the custom element upgrades and the shadow DOM attaches. In the Mounted state onConnected runs after the first render. In the Running state, state mutations tracked by the reactive proxy cause local re-renders, with onBeforeRender, onAfterRender, and onUpdated firing per render. In the Unmounted state onDisconnected runs before the element leaves the DOM."
       width="760"/>
</p>

## File structure

A `.pkc` file has three sections, `<template>`, `<script lang="ts">` and `<style>`, as in this example:

```pkc
<template name="pp-counter">
    <div>
        <p>Count: {{ state.count }}</p>
        <button p-on:click="increment">Increment</button>
    </div>
</template>

<script lang="ts">
    const state = {
        count: 0 as number,
    };

    function increment() {
        state.count++;
    }
</script>

<style>
    div { padding: 1rem; border: 1px solid #eee; }
</style>
```

## Template attributes

The `<template>` element accepts these attributes:

| Attribute | Values | Purpose |
|---|---|---|
| `name` | kebab-case custom element name | Required. Defines the registered tag, for example `pp-counter`. The Web Components specification requires it to contain a hyphen. |
| `enable` | `"form"` | Opts into form association, so the component exposes itself as a form control. |
| `enable` | `"animation"` | Opts into the animation timeline behaviour required by [`p-timeline:hidden`](directives.md#p-timeline). |

The `enable` attribute takes one or more behaviour names separated by whitespace, for example `enable="form animation"`.

Project components use the reserved `pp-` prefix to avoid collisions with built-in and third-party custom elements.

## Script attributes

The `<script>` element accepts this attribute:

| Attribute | Values | Purpose |
|---|---|---|
| `lang` | `"ts"` | Required. The script is TypeScript. |

## Runtime roots in scope

A reactive `<script lang="ts">` block in a PKC file has three runtime roots available without an import:

| Root | Source | Purpose |
|---|---|---|
| `pkc` | alias for `this`, injected by the compiler | the component element itself, plus its lifecycle hooks (`pkc.onConnected`, `pkc.onDisconnected`, `pkc.onBeforeRender`, `pkc.onAfterRender`, `pkc.onUpdated`, `pkc.onCleanup`) and the standard component DOM API |
| `piko` | global ambient namespace | runtime helpers: `piko.bus`, `piko.event`, `piko.nav`, `piko.form`, `piko.ui`, `piko.actions`, `piko.helpers`, `piko.assets`, `piko.loader`, `piko.modal`, `piko.network`, `piko.partial`, `piko.partials`, `piko.sse`, `piko.timing`, `piko.util`, `piko.trace`, `piko.autoRefreshObserver`, `piko.context`, `piko.hooks`, `piko.analytics` |
| `action` | generated `actions.gen.ts` | typed server actions, called as `action.<package>.<Name>(input).call()` |

## Reactive state

A `const state = { ... }` declaration inside `<script>` defines the reactive scope, and writes to its properties trigger a re-render. Arrays and objects nested in `state` are also reactive, so `push`, `splice` and property assignment all trigger updates.

```typescript
const state = {
    count: 0 as number,
    name: 'Guest' as string,
    is_active: false as boolean,
    items: [] as string[],
    user: null as { name: string; email: string } | null,
};
```

Variables declared outside the `state` object are not reactive, so a `let count = 0` outside `state` compiles and changes but does not trigger a re-render.

### Naming and attribute mapping

State field names map to HTML attributes as follows:

| Field name | Reflected attribute |
|---|---|
| `is_active` | `is_active` |
| `itemCount` | `item-count` |
| `count` | `count` |

`snake_case` field names round-trip unchanged, and `camelCase` field names become `kebab-case` attribute names.

When reading attributes, the component accepts kebab-case, snake_case and the lowercased spelling of a field name. For example, HTML reads `itemCount="3"` as `itemcount`. Each field writes back under its reflected name. If two fields share an alias such as `itemcount`, use the reflected names to select the fields.

For the reasoning, see [About reactivity](../explanation/about-reactivity.md).

### Type annotations

Use an `as TypeName` annotation when a state field starts as `null`. Piko uses the declared type to convert attribute strings. For other initial values it can infer the type, such as `String` from `'Hello'`, `Number` from `0` or `Boolean` from `false`.

## State and HTML attribute binding

The runtime binds state in both directions to the host element's HTML attributes:

| Direction | Trigger | Behaviour |
|---|---|---|
| **State -> attribute** | Writing a state field (`state.value = 'x'`) | The runtime calls `host.setAttribute(field, 'x')`, or `host.toggleAttribute` for booleans, or `host.removeAttribute` for `null` and `undefined`. |
| **Attribute -> state** | External code calls `setAttribute`, `toggleAttribute` or `removeAttribute` on the element, or the page carries the attribute from the start | The runtime coerces the attribute string back to the field's declared type and writes it to state, triggering a re-render. |

The runtime guards against loops, so a state write that updates an attribute does not trigger a second state write.

**Reflection scope**. Only fields of the primitive types `string`, `number` and `boolean` reflect to attributes. Arrays, objects and JSON-typed fields do not reflect, and neither do fields whose names start with an underscore.

**Boolean semantics**. The presence of the attribute means `true`, except for the value `"false"`:

| Attribute form | Coerced state value |
|---|---|
| `<x flag>` | `true` |
| `<x flag="true">` | `true` |
| `<x flag="anything">` | `true` |
| `<x flag="false">` | `false` |
| `<x>` (attribute absent) | `false` |

Writing `state.flag = false` removes the attribute through `host.toggleAttribute`, so the DOM never carries `flag="false"`.

**Null semantics**. Writing `null` or `undefined` to any state field removes the attribute. A field declared `as string | null` round-trips `null` faithfully. A non-nullable field falls back to its default when the attribute is absent.

This binding is the main channel between components. A PKC drives another PKC by calling `setAttribute` on it, and a `.pk` script drives any PKC the same way. See [About reactivity](../explanation/about-reactivity.md#what-this-enables-pkc-to-pkc-communication) for the design reasoning.

## Props

A component has no separate `const props` declaration, because the reactive state in `const state = { ... }` holds both internal values and props that outside code sets. The compiler reads each field's `as Type` annotation and emits a static `propTypes` getter. The runtime uses that getter to coerce attribute strings to typed values when external code calls `setAttribute` on the host element, as with these fields:

```typescript
const state = {
    label: '' as string,
    variant: 'primary' as 'primary' | 'secondary',
    is_disabled: false as boolean,
};
```

Parent templates pass values through plain HTML attributes:

```html
<pp-button label="Save" variant="primary" is_disabled></pp-button>
```

State fields of primitive type (`string`, `number` and `boolean`) reflect in both directions to HTML attributes through the binding described in [State and HTML attribute binding](#state-and-html-attribute-binding). Arrays, objects and JSON-typed fields do not reflect.

## Directives

`.pkc` templates support the directives in this table, and the [directives reference](directives.md) gives their full syntax.

| Directive | Behaviour |
|---|---|
| `p-if`, `p-else-if`, `p-else` | Conditional rendering. |
| `p-show` | Toggles CSS `display` without removing the element from the DOM. |
| `p-for` | Iterates, and pairs with `p-key` for stable identity. |
| `p-on:<event>` | Attaches an event listener. |
| `p-model` | Two-way binding on form inputs. |
| `p-bind:<attr>` or `:<attr>` | Attribute binding. |
| `p-text` | Text content. |
| `p-html` | Raw HTML (unsafe). |
| `p-class` | Dynamic class list. |
| `p-style` | Dynamic inline style. |
| `p-ref` | Creates a ref to a child element. |

## Lifecycle hooks

Lifecycle callbacks are registered by calling methods on `pkc` inside the `<script>` body. Every hook is optional and additive, so calling the same registration method several times queues several callbacks that all fire in order.

| Hook | Fires |
|---|---|
| `pkc.onConnected(callback)` | After the custom element connects to the DOM, once per mount cycle. |
| `pkc.onDisconnected(callback)` | When the element leaves the DOM. It resets, so a re-mount fires `onConnected` again. |
| `pkc.onBeforeRender(callback)` | Immediately before each re-render. |
| `pkc.onAfterRender(callback)` | Immediately after each re-render finishes. |
| `pkc.onUpdated(callback)` | After a re-render commits, when one or more reactive properties changed. The callback receives a `Set<string>` of changed property paths. |
| `pkc.onCleanup(callback)` | After the `onDisconnected` callbacks have run. Cleanups run once, and then the runtime clears the queue. |

The component's top-level code runs once per element. Moving the element keeps its
state and runs `onDisconnected`, the registered cleanups and then `onConnected`, as the
hooks in this example show:

```typescript
pkc.onConnected(() => {
    window.addEventListener('scroll', handleScroll);
    handleScroll();
});

pkc.onDisconnected(() => {
    window.removeEventListener('scroll', handleScroll);
});

pkc.onUpdated((changedProperties) => {
    if (changedProperties.has('count')) {
        piko.bus.emit('counter:changed', { count: state.count });
    }
});
```

## Slots

These slot methods are available on `pkc`, the host element:

| Method | Returns | Purpose |
|---|---|---|
| `pkc.getSlottedElements(slot_name?)` | `Element[]` | Returns elements assigned to the named slot, or the default slot when the caller omits the name. Returns `[]` before the shadow root attaches. |
| `pkc.attachSlotListener(slot_name, callback)` | `void` | Registers a callback that fires whenever the slot's assigned content changes. The callback receives the live array of assigned elements and fires once immediately with the current content. |
| `pkc.hasSlotContent(slot_name?)` | `boolean` | Returns whether the slot has any assigned elements. |

```typescript
pkc.attachSlotListener('', (elements) => {
    for (const tab of elements) {
        tab.toggleAttribute('selected', tab.getAttribute('value') === state.active);
    }
});
```

A PKC drives its slotted children by setting their HTML attributes. When a slotted element is itself a PKC, those attribute writes feed through to its reactive state through the binding described in [State and HTML attribute binding](#state-and-html-attribute-binding).

## Events

Components communicate through attributes, DOM events and the global bus:

| API | Surface |
|---|---|
| `pkc.setAttribute(name, value)` / `pkc.toggleAttribute(name, force?)` | Writes an HTML attribute on the host element. Feeds through to the target component's reactive state through the two-way binding. |
| `piko.event.dispatch(target, name, detail?, options?)` | Dispatches a DOM `CustomEvent` from `target`, which is an element, a CSS selector or a `p-ref` name. The event bubbles by default. |
| `piko.bus.emit(name, detail?)` / `piko.bus.on(name, handler)` / `piko.bus.once(...)` / `piko.bus.off(name?)` | Global pub/sub bus, decoupled from the DOM. |

```typescript
piko.event.dispatch(this, 'pp-counter:change', { count: state.count });
piko.bus.emit('cart:updated', { item_count: 3 });
```

For when to choose each one, see [About reactivity](../explanation/about-reactivity.md).

## Shadow DOM and styling

The compiler scopes `<style>` to the shadow root by default, so styles do not leak out and outer page styles do not leak in. Selectors match as follows:

| Selector | Scope |
|---|---|
| `div { ... }` | Only matches inside the shadow root. |
| `:host { ... }` | The component's host element. |
| `:host(.active) { ... }` | The host element when it carries the matching class. |
| `::slotted(<selector>) { ... }` | Matches elements projected through slots. |

## Form association

With `enable="form"` on the `<template>`, the component takes part in forms and responds to:

- `form.elements[name]` lookup.
- Validation (`checkValidity()`, `reportValidity()`).
- `formdata` submission.
- `reset` events.

Inside the component, `piko.form.setValues(formSelector, values)` sets form field values from code. It takes a CSS selector or an `HTMLFormElement`, plus a record that maps field names to values:

```typescript
piko.form.setValues('#edit-user', {
    name: 'John Doe',
    email: 'john@example.com',
});
```

## Registration

The CLI scans the project's `components/` directory by default, so the compiler picks up local `.pkc` files automatically. `piko.WithComponents` registers components that external Go modules ship:

```go
ssr := piko.New(
    piko.WithComponents(
        piko.ComponentDefinition{
            TagName:    "pp-counter",
            SourcePath: "components/pp-counter.pkc",
            ModulePath: "github.com/myorg/piko-components",
            IsExternal: true,
        },
    ),
)
```

`ComponentDefinition` has these fields:

| Field | Purpose |
|---|---|
| `TagName` | The HTML custom element tag name, which must contain a hyphen. |
| `SourcePath` | Path to the `.pkc` source file. Project-relative for local components, or module-relative for external components. |
| `ModulePath` | Go module path that provides the component. It is empty for local components and required for external ones. |
| `AssetPaths` | Module-root-relative directories whose files the registry should seed alongside the PKC sources. |
| `IsExternal` | Whether the component came from `WithComponents` instead of auto-discovery from the local `components/` folder. |

## Runtime diagnostics hook

When a runtime lookup finds nothing, such as `piko.partials.reload` for a partial that is not on the page, a `pk.refs` name with no matching `p-ref`, or a modal selector that matches nothing, the runtime emits a `diagnostic` hook. The call itself does not throw and returns its usual value, and development builds also log a console warning. A page can forward these diagnostics to its own monitoring:

```typescript
piko.hooks.on('diagnostic', (payload) => {
    myMonitoring.report("piko_diagnostic", payload);
});
```

The hook payload has these fields:

| Field | Type | Meaning |
|---|---|---|
| `kind` | string | `partial-not-found`, `ref-not-found`, `modal-not-found`, `target-not-found`, `fragment-selector-not-found`, `handler-not-found` or `action-not-found`. |
| `name` | string | The name, selector or target that was looked up. |
| `context` | string | The partial ID when the lookup ran inside a partial, otherwise the page path. |
| `source` | string | The API that made the lookup, such as `piko.partials.reload`, `pk.refs` or `openModal`. |
| `timestamp` | number | Unix time in milliseconds. |

Each kind and name fires at most once per page visit, up to 100 diagnostics per visit, and a client-side navigation starts a new visit.

## See also

- [How to add reactive state to a client component](../how-to/client-components/reactivity.md).
- [How to handle events in a client component](../how-to/client-components/events.md).
- [How to use the event bus for cross-component messaging](../how-to/client-components/event-bus.md).
- [Directives reference](directives.md).
- [Scenario 003: reactive counter](../../examples/scenarios/003_reactive_counter/), [Scenario 007: todo app](../../examples/scenarios/007_todo_app/), [Scenario 009: form wizard](../../examples/scenarios/009_form_wizard/).

The integration tests are [`tests/integration/pkc_serving/`](https://github.com/piko-sh/piko/tree/master/tests/integration/pkc_serving) and [`tests/integration/asset_pipeline/`](https://github.com/piko-sh/piko/tree/master/tests/integration/asset_pipeline).
