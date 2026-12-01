---
title: About PK files
description: Why Piko uses single-file components and what the trade-offs are.
nav:
  sidebar:
    section: "explanation"
    subsection: "architecture"
    order: 10
---

# About PK files

A PK file is one file holding up to five languages. HTML lives in the template, Go in the server script, optional TypeScript or JavaScript in a client script, CSS in the style, and JSON in the i18n block. That choice can look surprising at first, because Go projects tend to keep each concern in its own file. This page explains why Piko chose the single-file format and what that decision costs.

The structure of a PK file, with an arrow from each block to its compiled output, is in the [PK file anatomy diagram](../reference/pk-file-format.md). This page is about the reasoning behind that structure.

## The five sections

Every PK component has up to five sections, and a file that uses all of them looks like this:

```piko
<template>
  <!-- HTML with Piko directives -->
</template>

<script type="application/x-go">
  // Go: Render function, types, helpers
</script>

<script lang="ts">
  // Optional: small frontend interactivity for this page.
  // No reactive state lives here; that belongs in a .pkc component.
</script>

<style>
  /* CSS, scoped to this component */
</style>

<i18n lang="json">
  { "en": { "greeting": "Hello" } }
</i18n>
```

Every section is optional, so a template-only file is valid, but a script-only file is not, because it has nothing to render.

The `<i18n>` block must carry `lang="json"`. Piko silently ignores a block with any other `lang` value, such as `yaml`, and also a block with no `lang` attribute, so always write translations in JSON and set the attribute.

### What the client script block is for

The TypeScript or JavaScript block is a small escape hatch for frontend behaviour that is specific to one PK page. Typical uses include wiring a click handler that does not need reactive state, updating a CSS class based on scroll position, or calling a server action and showing its result. It has native access to the Piko client runtime, so calling `action.contact.Submit({...}).call()` or subscribing to `piko.bus` works without any setup. Three runtime roots are in scope, which are `pk` for the per-page context (refs and lifecycle), `piko` for the global runtime helpers (bus, nav, form, event and the rest), and `action` for typed server actions.

The client script block does not own reactive state. It has no `state` proxy, and nothing re-renders when its variables change. As soon as a piece of interactivity needs reactive state, a keyed loop or two-way form binding, it belongs in a `.pkc` client component rather than in a PK script block.

Treat the client script block as the place for linking glue, which means a short run of lines that connect an element to an action or to the event bus. If it grows past that, extract a PKC component.

### Why the style block scopes per component

Piko scopes a `<style>` block to its component, so its selectors match only the elements that the component's template emits and never the rest of the page. The two formats reach this in different ways. PK rewrites selectors to match an attribute that Piko adds to the component's elements, while PKC relies on the shadow DOM of the Web Component it compiles to. Either way, two components can both define `.card` without their styles clashing. For the exact scoping rules, see [pk-file format reference](../reference/pk-file-format.md#style-section) and [client components reference](../reference/client-components.md#shadow-dom-and-styling).

### Why script tags use mixed conventions

The Go block identifies itself with a MIME type, `<script type="application/x-go">`, while the TypeScript block uses a short attribute, `<script lang="ts">`. This inconsistency is deliberate.

`lang="go"` works exactly like `type="application/x-go"`, and both render the same. Editors and language servers, however, differ in which form they recognise without extra plugin configuration. `application/x-go` is the more reliable spelling for Go-aware tooling, and `lang="ts"` is the more reliable spelling for TypeScript-aware tooling. Piko's convention follows what each ecosystem expects instead of enforcing one spelling.

## Why a single file

Three reasons led Piko to the single-file format.

The first is **locality of reference**. The markup, the data types, the styling and the translations that describe one component all change together. Putting them in one file means that a change to "the product card" is a change to one file, rather than an edit split across `components/product-card/index.go`, `components/product-card/ProductCard.tmpl`, `components/product-card/ProductCard.css`, and `i18n/en/product-card.json`. Files that change together belong together.

The second is **direct compilation against the right types**. The Go in the script block declares the types that the template binds to. The compiler reads the script first, builds a table of its types and then checks the template expressions against those types. A template reference to `state.Count` that the script has not declared fails the build, and the error points at the template line. Piko could still do this if the script lived in a separate file, but the compiler would first have to resolve a reference across the file boundary, so keeping the script inline is simpler and produces better error messages.

The third is **a familiar model for people coming from Vue**. Vue's single-file component (SFC) has been a successful format for nearly a decade, so developers arriving from that world recognise PK straight away and do not have to learn a new mental model. Piko deliberately borrows the SFC convention, even though the implementations differ in every other way.

## What the single file costs

The format comes with four real costs, and each one is worth knowing before a project grows.

Large PK files can become unwieldy. A product page with rich behaviour might reach 500 lines across template, script and style, and there is no syntax for splitting one PK file into several. The way out is to split a big page into partials, which are themselves PK files. When a file grows past a thousand lines, it is a sign that it wants to be two files.

Mixing several languages in one file confuses tooling. Editors need dedicated support to colour tokens and navigate a PK file correctly. The Piko language server (LSP) and the bundled editor extensions handle this, but a plain text editor shows a PK file as one large block of HTML. For this reason, Piko treats editor support as a hard requirement rather than an optional extra.

Tests cannot import one section without the others. When a Go test wants to check the business logic in the `Render` function, it has to import the whole file. Piko's test harness handles this, as the [testing how-to](../how-to/testing.md) shows, but a function-level unit test is still less convenient than it would be if the Go lived in a plain `.go` file, which is one more reason to keep domain logic out of PK files.

The single file also mixes template-compilation errors with Go-compilation errors. An incorrect directive surfaces as an error during the Piko generator pass rather than during `go build`, which is easy to learn but adds a step for newcomers.

## The script is Go, and the expression language is a Go-like DSL

The script section is plain Go. The types it declares are the same types the template references, and because the script is pure Go, any Go language feature works there.

The expression language inside `{{ ... }}` and directive attributes (`{{ state.Count }}`, `p-if="state.Role == 'admin'"`) is a separate and smaller language, a Go-like domain-specific language (DSL). One DSL covers both PK and PKC templates. When a PK template compiles, the DSL becomes Go, and when a PKC template compiles, the same DSL becomes JavaScript, so you write templates in one syntax and Piko picks the target.

The DSL looks like Go because that makes turning it into Go straightforward. It also adds conveniences that plain Go lacks, including ternary expressions, `~=` loose equality, `~expr` truthy coercion, `??` nullish coalescing and template literals. The [template syntax reference](../reference/template-syntax.md) lists every operator with examples.

The DSL also leaves some Go features out on purpose, so struct literals, function declarations and most block constructs are not allowed. The reason is partly practical, because struct definitions inside a template attribute would be unreadable, and partly a commitment to keeping the expression parser small enough to reason about.

Template expressions in Vue or React run on the client at runtime against whatever form the data happens to take. Piko's DSL compiles ahead of time against the types declared in the script (Go for PK, TypeScript for PKC), so if the data's type changes, the template stops compiling. The cost is that some patterns, such as dynamic keys and untyped maps, are harder to express. The benefit is that the template cannot silently render nothing when a field is missing.

## What belongs in the script block

The script block is for the transformations and logic that prepare data for the template, which makes it the wrong place for domain logic. Fetching from a database, calling an external API, enforcing business rules, and running long-lived computations all belong in plain Go packages that the script block calls into.

Good uses of the script block include the following:

- Decoding collection data into a typed struct.
- Deriving display fields (formatting a date, computing a total).
- Conditionally setting metadata (title, canonical URL) based on the data.

Poor uses of the script block include these:

- Writing an entire authentication flow inside `Render`.
- Performing multi-step database transactions.
- Maintaining long-lived shared state between requests.

Keep the script block thin. The `Render` function should read as "here is what this page displays, given its data", and if it reads as "here is how this business operates", move the logic into a Go package and call it.

## When a PK file is not the right fit

A PK file suits most pages, but three cases call for a plain `.go` file or a different kind of component:

- For pure business logic with no template, write a plain Go package and call it from the `Render` function.
- For a client-only interactive component, write a `.pkc` file instead. PKC compiles to a Web Component with reactive TypeScript state and has its own single-file format.
- For a long-form static document, consider a Markdown collection with a PK template that renders the body.

## See also

- [PK file format reference](../reference/pk-file-format.md) for the exact syntax of each section.
- [About reactivity](about-reactivity.md) for how PK (server) and PKC (client) divide responsibility.
- [About swappable providers](about-the-hexagonal-architecture.md) for the surrounding Piko design.
- [About Piko vs Vue](about-piko-vs-vue.md) for the SFC lineage and where it diverges.
