---
title: About reactivity
description: How Piko divides server rendering from client reactivity and what that implies for the mental model.
nav:
  sidebar:
    section: "explanation"
    subsection: "architecture"
    order: 20
---

# About reactivity

Piko ships two component formats. `.pk` files produce server-rendered HTML, and `.pkc` files produce client-side Web Components, and the split between them is deliberate. This page explains how the two formats relate and why Piko rejects the full-page hydration model that most React and Vue setups use.

<p align="center">
  <img src="../diagrams/pk-vs-pkc-lifecycle.svg"
       alt="Two swim lanes. The PK lane runs only on the server: request, Render, HTML sent, browser paints once, done. The PKC lane runs only in the browser: HTML arrives with a PKC tag, the component boots, state mutations trigger local re-renders, and the loop continues on every interaction."
       width="600"/>
</p>

The two lanes never share a reactive graph. A PK page renders once on the server, while a PKC component owns its state in the browser. When a PK page needs interactivity, it embeds a PKC tag, and the PKC component then runs independently of the page it sits inside.

## The two formats at a glance

A PK file runs on the server. Its `Render` function returns a `Response` value, and the template uses that value to produce HTML, which the server sends to the browser for display. The PK file does nothing after that, so the browser sees static HTML.

A PKC file runs in the browser. It compiles to a native Web Component that carries its own reactive state, re-renders when the state changes, and responds to events. The server knows about PKC components (it serves the JavaScript bundle) but does not run them.

A page can mix the two freely. A server-rendered product page might carry interactive quantity selectors, a blog post might include a reactive counter, and a form might combine client-side validation with a server action. The [reactivity how-to](../how-to/client-components/reactivity.md) shows the counter pattern, and the [forms how-to](../how-to/actions/forms.md) covers the action-backed form pattern from start to finish.

## Why split the two

Piko keeps the two formats separate for three reasons.

The first reason is **cost**. Server rendering is cheap, because it needs only one `Render` call and one HTML response. Hydration, where the client rebuilds the server's render tree so that it can re-render the whole page, is expensive, so Piko avoids it entirely, and [about SSR](about-ssr.md) covers the full argument. The server's HTML arrives and stays. Only the islands of the page that need interactivity ship component JavaScript, and each island reacts on its own.

The second reason is **clarity of responsibility**. A PK file is server state made visible, and its `Render` function owns the data's types. A PKC file is client state made interactive, and its `state` object belongs to it alone. When a field lives in both worlds, such as a server-rendered list that the client can filter, the boundary is explicit, because the server renders the initial state and the client takes over from there. No shared reactive graph spans the network.

The third reason is **typed signatures all the way down**. A PK file's Go types bind directly to its template expressions. A PKC file's TypeScript state binds directly to its template expressions. Neither format introduces an intermediate reactive layer that could lose the type information, so a server change that renames `state.CategoryId` to `state.CategoryID` fails the template compile immediately.

## Where the seam lives

The seam lives at the HTTP boundary. The server emits HTML and the browser receives it, so any later interactivity comes from the PKC components the server placed in that HTML, plus the server actions those components call.

> **Note:** If you are coming from Next.js or Nuxt, be aware that Piko has no hydration step. The server's render is final HTML that the browser displays as it is, and PKC components start independently inside it. The two never share a reactive graph or a render pass.

This is the opposite of the "everything is a React component" model. In React, the server pre-renders the same component tree that the browser then re-renders. In Piko, the server renders components built for the server and the browser runs components built for the browser, and the two meet only in the HTML that crosses the network.

## What PKC reactivity actually does

A PKC component's `state` object is reactive, so writing to one of its fields re-renders the part of the DOM that the component owns. The mechanism is deliberately coarse rather than fine-grained.

When the component is created, Piko wraps `state` in a JavaScript `Proxy`, which lets it notice every write, including writes to nested objects. Any write to any field schedules a render, and Piko does not track which fields the template read. Writes made in the same synchronous run of code share one render at the next microtask, which builds a new virtual DOM tree, compares it with the previous one and patches only the differences.

The result is one re-render per microtask, whichever field changed and whether or not the template used it. The comparison at the end is what keeps the work in proportion to what actually changed in the rendered output. Vue's and Solid's signal-style reactivity works differently, because reads build a dependency graph for each node and only those nodes re-evaluate. Piko accepts a whole-component re-render and relies on the virtual DOM patch to keep the DOM changes small.

The scope of a re-render is the component, never the whole page, and a PKC component cannot reach into another component's state. Instead, it dispatches events through `piko.event.dispatch` for events that bubble through the DOM, or through `piko.bus` ([how to event bus](../how-to/client-components/event-bus.md)) for page-wide publish and subscribe. It can also write another component's HTML attributes directly, as [PKC-to-PKC communication](#what-this-enables-pkc-to-pkc-communication) below describes.

## Why PKC uses a small virtual DOM

A PKC file becomes a custom element, which the browser treats as a Web Component. The reactive update logic inside the element runs through a small virtual DOM, written for Piko, that compares successive renders and applies the smallest DOM patch it can. Two reasons led to that choice.

A targeted compare-and-patch is faster than re-rendering the whole subtree on every state change. Simply rewriting the DOM loses the structural information that a virtual DOM gives the comparison, and adding a single list item should not tear down and rebuild every other item. The virtual DOM is the data structure that lets the patch touch only what changed.

The virtual DOM is also intentionally small. It has none of the priorities, suspense or concurrent mode of React's reconciliation algorithm. Its only job is to compare one component's subtree with its previous render and patch the differences, scheduled so that a burst of synchronous state writes becomes one render. The runtime stays small, so it adds little to the page's download.

An alternative was a runtime without a virtual DOM in the Svelte mould, where the compiler emits direct DOM changes and skips the comparison entirely. The Piko team prototyped that design. The gain it offers, removing the comparison on each render, is real but does not matter for the work Piko targets. Because a Piko page arrives already rendered by the server, the browser paints it without waiting for JavaScript, and PKC reactivity runs afterwards as a progressive enhancement on the interactive parts, away from the critical path. Skipping a single subtree comparison on a button click does not measurably change anything the user sees.

Compiling to a virtual DOM per component also keeps the line between frontend and backend clear. With no shared reactive abstraction, nothing tempts code to reach across the network, and the frontend's only contract with the backend is the HTTP boundary.

## Why state and HTML attributes bind two-way

A PKC component's reactive `state` binds in both directions to the host element's HTML attributes. Writing to `state.item_count` sets the attribute `item_count` on the custom element, and when outside code sets that attribute through the DOM API, the value flows back into `state`. The runtime guards against loops, so a state change that came from an attribute does not write back to the same attribute.

Three reasons led to that choice.

The first is that **the attribute shows the live state**. For primitive fields, the attribute on the element always matches the value the component renders with, so inspecting the element in the browser's DevTools shows its current state, and changing the attribute there re-renders the component. That makes debugging direct. Arrays and objects stay internal unless you opt in, as the [client components reference](../reference/client-components.md#state-and-html-attribute-binding) describes.

The second is that **outside code can drive a component without a JavaScript handle**. Anything that can call `setAttribute`, `toggleAttribute` or `removeAttribute` on the element drives its state. That covers a parent template, a partial reload that swaps the element's attributes, a server action's response and a `.pk` page's `<script lang="ts">` block. It also covers plain JavaScript that a developer adds to the page and, most importantly, other PKC components on the same page. A PKC has no public method API to keep in sync, because its attributes are its public interface, and the runtime's job is to turn attribute writes back into typed state.

The third is that **the state's TypeScript type is also its serialisation contract**. Because attributes are strings, the runtime needs to know each field's type to convert the string back to the correct value. You add an `as TypeName` annotation to each state field (`count: 0 as number`, `value: '' as string`, `flags: [] as string[]`), and the compiler reads that annotation to record each field's type, which the runtime then uses to pick the right conversion. Without the annotation, a `null` initialiser is ambiguous, because it could be `null | number` or `null | string`, so the convention is to always annotate. The compiler does infer the type when the initialiser is a literal, so `'Hello'` infers `String`, `0` infers `Number` and `false` infers `Boolean`.

## How the binding behaves

The binding follows a few fixed rules for attribute names, for which field types reflect to attributes, and for how booleans and `null` travel between state and attribute. The [client components reference](../reference/client-components.md#state-and-html-attribute-binding) lists them. The one design choice worth understanding here is the `snake_case` naming convention. The runtime converts a camelCase field name by lowercasing capitals and inserting hyphens, so `itemCount` would become the attribute `item-count`, and anyone reading the code would have to remember that rule. A `snake_case` field such as `item_count` keeps exactly the same name as the attribute in both directions, so there is no conversion rule to remember.

## What this enables: PKC-to-PKC communication

Because the attribute API is the public surface, PKC components on the same page communicate by writing each other's attributes. A toolbar PKC that holds a search query can set the `query` attribute on a results-list PKC, and the results-list reacts because its state binds to that attribute. This needs no event-bus subscription or shared store, only one call to `setAttribute`. The same pattern handles messages from parent to child, between siblings and from a page script to a component.

Slot relationships extend the pattern. A PKC can call `pkc.attachSlotListener(slot_name, elements => { ... })` to receive a callback whenever its slotted content changes, and the callback receives the live list of assigned elements. The PKC then drives those elements with `setAttribute` or `toggleAttribute`, which writes through to the element's state when the slotted element is itself a PKC. A tab-strip PKC can flip `selected` on each tab PKC slotted into it without ever holding a JavaScript reference to them.

The same surface is available from outside the component system. A `.pk` page's `<script lang="ts">` block can change any PKC on the page through plain DOM APIs (`pk.refs.my_widget.setAttribute('value', '42')`). The binding fires, the state updates and the component re-renders, so code outside the component system has nothing PKC-specific to learn.

The general rule is that **if you can describe a piece of state as an HTML attribute, you can set it from anywhere on the page**. The reactive system on the inside makes that one-line `setAttribute` feel like a method call, and the component handles the rest.

## What server actions add

A PKC component cannot save to a database, so server actions bridge the gap. The PKC component calls `action.customer.Upsert({...}).call()`, the browser posts to the server, the server runs the typed `Call` method, and the PKC component receives the typed response. PKC reactive scripts have three runtime roots in scope, which are `pkc` (an alias for `this`, the component element), `piko` for the global runtime helpers, and `action` for typed server actions.

Server actions are remote procedure calls (RPC) over HTTP with typed request and response shapes, rather than general request or route handlers. They are the standard way for a client component to call server code, although a component can still fetch a custom handler mounted on `AppRouter` or reload a partial. The [action protocol page](about-the-action-protocol.md) covers the design in detail.

## The cost of the split

PKC and PK components cannot share code directly, so a function that belongs to both must live in two places, once in a `.go` file that the PK script can reach and once in a `.ts` file bundled with the PKC. This is a real cost for large applications. In practice, most "shared" logic is actually server-only, because it talks to a database or calls an external API, so it belongs on one side of the seam, and the code that does get duplicated is usually validation rules and formatters.

## When to reach for PK, when to reach for PKC

The choice comes down to whether a component has to respond to the user between server round trips:

- Use **PK** for everything that does not need reactivity in the browser, such as blog posts, product listings, dashboards that reload on navigation and even most forms. PK pages are cheap to render, cheap to cache and friendly to search engines by default.
- Use **PKC** when a component genuinely needs to respond to the user between server round trips, such as a live search bar, a form wizard, a reactive counter or a chat interface. Do not reach for PKC just because modern sites use JavaScript. Reach for it when a state change would otherwise need a page reload.

## See also

- [About PK files](about-pk-files.md) for the server-rendered component format.
- [About the action protocol](about-the-action-protocol.md) for how PKC talks to the server.
- [Client components reference](../reference/client-components.md) for the PKC file format.
- [How to reactivity](../how-to/client-components/reactivity.md).
