---
title: About Piko, Vue, and Nuxt
description: Where Piko borrows from Vue and Nuxt, where it deliberately diverges, and what each choice costs.
nav:
  sidebar:
    section: "explanation"
    subsection: "comparisons"
    order: 10
---

# About Piko, Vue, and Nuxt

Piko's template syntax looks a lot like Vue's, so developers who come to Piko from Vue find much of it familiar. `p-if` plays the role of `v-if`, `p-for` plays the role of `v-for`, and single-file components keep template, script and style together the same way Vue SFCs (single-file components) do. Both the similarities and the differences underneath them are deliberate, and this page walks through each.

A closer comparison than Vue itself is [Nuxt](https://nuxt.com), which pairs Vue with server-side rendering (SSR), file-based routing and an opinionated project layout. Piko overlaps more with Nuxt than with bare Vue, because both are opinionated full-stack frameworks built around SFC-style components and conventional folder layouts. The comparisons below name Nuxt or Vue specifically where the difference matters.

## What Piko borrows

Piko takes its component model and template directives from Vue, and its routing and project layout from Nuxt.

**Single-file components, from Vue.** The five-section PK file (template, Go script, optional client script, style, i18n) takes its structure from Vue's SFC, for the same reason, because markup, logic and styling that change together should live together.

**Directives for control flow, from Vue.** `p-if`, `p-else-if`, `p-else`, `p-for`, `p-show`, `p-model`, `p-on` and `p-bind` mirror Vue's `v-*` directives, and `p-class` covers what Vue does with a `:class` binding (the [directives reference](../reference/directives.md) has the complete list and behaviour). The directive names map closely, but the expressions inside them use Piko's Go-like expression language, so porting a Vue template means rewriting its expressions as well as renaming directives.

**Scoped styles by default, from Vue.** A `<style>` block inside a PK file applies only to its component, mirroring Vue's `<style scoped>` behaviour. Both use attribute scoping, although Piko relaxes inheritance in some cases, so the developer experience is the same.

**Reactive client components, from Vue.** PKC files are Piko's client-side reactive components. As in Vue, each component declares its state inline and writes to state fields trigger re-renders, and reactivity is scoped to the component rather than to a global store.

**File-based routing, from Nuxt.** Piko derives routes from the `pages/` directory, as Nuxt does (the [routing rules reference](../reference/routing-rules.md) gives the exact rules for turning file names into URLs). Bare Vue projects typically declare routes in a TypeScript array through Vue Router, so Piko's convention follows Nuxt rather than Vue itself.

**An opinionated project layout, from Nuxt.** Nuxt expects `pages/`, `components/`, `composables/` and other conventional folders, while Piko expects `pages/`, `partials/`, `components/`, `actions/` and `content/`. The folder names differ, but the principle of convention over configuration is the same.

## Where Piko diverges

Under the familiar syntax, Piko makes different choices about where code runs and how it is checked.

**The server script is Go rather than JavaScript or TypeScript.** A PK file's `<script type="application/x-go">` block is pure Go, so the types declared there flow into the template and the compiler checks every expression against them. Nuxt runs the server script in a Node.js environment using the Vue runtime, whereas Piko runs it as compiled Go code with no runtime template engine.

**Template expressions are type-checked when they compile.** Vue also compiles SFC templates ahead of time into JavaScript render functions, but their expressions are JavaScript and the compiler does not check them against server-side types. Piko uses one Go-like expression language across PK and PKC templates, translates it to Go for PK templates and to JavaScript for PKC templates, and type-checks both, which trades some dynamism for compile-time safety.

**PKC components use a small in-house virtual DOM and a microtask render scheduler.** A PKC file produces a custom element, and the browser treats it as a Web Component. The render and update logic inside the element runs through a per-component virtual DOM, which compares successive `render()` outputs and applies the smallest DOM patch, with updates batched into a microtask. The virtual DOM is intentionally minimal, without priorities, suspense or a concurrent mode, and it compares one component subtree against its previous render and patches the differences. The web-component wrapper supplies lifecycle hooks, shadow DOM and form association, while the virtual DOM keeps updates fast and the runtime small. Vue and React both ship larger reconciliation engines aimed at app-wide trees, but Piko keeps the engine scoped to one component, because components coordinate through events and server actions rather than a shared reactive graph.

**Piko rejects hydration.** Hydration is the step in which client-side JavaScript takes over server-rendered HTML. A Vue single-page app (SPA) ships the JavaScript needed to re-render the whole page on the client, and Nuxt ships both the server-rendered HTML and the hydration JavaScript. Piko does neither, because server-rendered PK pages arrive as HTML and stay as HTML, and only the PKC islands embedded in the page ship JavaScript, each running on its own. This removes the cost of hydration entirely, at the price of giving up one unified component tree across server and client.

**Two component formats.** Vue has one component model, in which components run the same way on server and client (SSR in Nuxt adapts that model rather than adding a format). Piko has two formats, PK for the server and PKC for the client, so the boundary is explicit and you choose which side a component lives on when you name the file.

**No reactivity graph across the network.** Vue's Composition API and Pinia treat reactive state the same way whether it lives on the server or the client. In Piko, server state lives in PK render functions and client state lives in PKC components, and the two meet at the HTTP boundary through server actions and nowhere else. The [server actions reference](../reference/server-actions.md) documents the contract, and the [forms how-to](../how-to/actions/forms.md) walks through a contact form from end to end.

**Services are wired in one place at start-up.** A Nuxt application wires services through modules and plugins, whereas a Piko application passes them to `piko.New` as `With*` options (the [bootstrap options reference](../reference/bootstrap-options.md) lists every option), and the rest of the code sees them as interfaces. Piko's approach costs more at the start and less over time, while Nuxt's favours quick prototyping.

## What each choice costs

Each of those differences has a price, and it is worth knowing before choosing Piko.

**Compile-time types cost flexibility.** A dynamic page that needs to render fields the compiler does not know about at build time has a harder time in Piko than in Vue or Nuxt. Escape hatches (`map[string]any`, `piko:content`, `p-html`) exist, but they feel like workarounds.

**Rejecting hydration limits how much of a page can be interactive.** A Nuxt page where every piece of text can become clickable, editable and reactive pushes you towards "the whole page is a Nuxt app", whereas a Piko page expects most of the page to be static and specific regions to be interactive. If an application genuinely needs whole-page interactivity, Piko's split feels limiting.

**Two formats cost duplication.** Validation logic that runs on both server and client has to exist in two places, once in Go for the action and once in TypeScript for the PKC component. Nuxt can share that code because both ends run JavaScript, but Piko keeps the boundary explicit.

**File-based routing makes dynamic paths harder.** A route that depends on a database lookup rather than the file system is harder to build in Piko than in Vue Router. Collections cover most of this gap, but edge cases remain.

## When Vue or Nuxt is the right choice

Piko is not a drop-in replacement for Vue or Nuxt, and they remain the better choice when:

- The application is fundamentally a single-page app with server-side data fetching, where SSR is an optimisation rather than the model (Vue with Vue Router).
- The application is fundamentally server-rendered with uniform hydration across the page (Nuxt).
- The development team has deep JavaScript or TypeScript expertise and no Go expertise.
- The interactivity is rich enough that the cost of hydration is worth paying for a single programming model.
- The deployment target is a Node.js environment the team already operates.

## When Piko is the right choice

Piko is the better choice when:

- The application is fundamentally server-rendered with islands of interactivity.
- Compile-time type safety across templates is worth more than runtime flexibility.
- Go is already the server language and a separate Node.js server process is unwelcome.
- Deployment is a single Go binary instead of a bundled SPA or a Node.js server.

## See also

- [About PK files](about-pk-files.md) for the single-file format in detail.
- [About reactivity](about-reactivity.md) for the split between PK and PKC.
- [About the action protocol](about-the-action-protocol.md) for how the client reaches the server.
- [About swappable providers](about-the-hexagonal-architecture.md) for the dependency-injection model.
