---
title: About server-side rendering
description: Why Piko renders HTML on the server by default, and what that choice costs.
nav:
  sidebar:
    section: "explanation"
    subsection: "fundamentals"
    order: 25
---

# About server-side rendering

Piko renders page HTML on the server. A page can include client components that manage their own rendering and interaction in the browser.

## The starting question

There are three common answers to the question of where the HTML is built. A pure SPA ships an empty shell and lets the browser render everything from JavaScript. A hydration framework such as Next.js or Nuxt renders once on the server and again on the client, and then reconciles the two. A pure server-side toolkit such as Rails, Django or Piko builds the HTML on the server and sends it as it is.

<p align="center">
  <img src="../diagrams/rendering-models-comparison.svg"
       alt="Three columns compare SPA (empty shell plus big bundle, slow first paint), SSR with hydration (rendered HTML plus page-sized bundle, fast first paint, whole-page JS), and Piko islands (rendered HTML plus PKC tags, fastest first paint, JS only where the page marks an interactive region)."
       width="600"/>
</p>

Each answer has consequences for search engine optimisation (SEO), the time until the first paint, bundle size, state management and the developer's experience. Piko's answer is the third one, with a small allowance for client-side islands.

## What server rendering gives you

When a request arrives, the router finds the page file and runs its `Render` function, which reads data and returns three values, a typed `Response`, a `piko.Metadata` and an `error`. The template engine substitutes the response into the `.pk` template to produce HTML, adds the metadata as `<head>` tags and uses the error to set the status code, and then the HTTP handler writes the HTML back.

Four benefits follow from this. Search engines see the real content, because the first response already contains it rather than a loading spinner. The browser paints the page as soon as the bytes arrive, because no JavaScript has to run before layout. Previews on social media work, because the Open Graph tags sit in the first response. Assistive technologies such as screen readers can read the page straight away, because they do not have to wait for JavaScript to build it.

Fetching data also gets simpler, because the page runs as a Go function. Data fetching is a function call rather than a client-side hook with its own lifecycle, and since the `Render` function owns its request context, anything the request provides (locale, authentication, cookies) flows naturally into the data fetch. Open Graph tags, the canonical URL and status-code controls live on `piko.Metadata`, which the [metadata fields reference](../reference/metadata-fields.md) describes.

## What server rendering costs

Interactivity that depends on reactive state cannot live in the page template. A counter, a modal, a typeahead search and a drag handle all need to re-render locally without a round trip to the server, and pure server-side rendering cannot meet that need.

Piko fills the gap with PKC files. A PKC component compiles to a Web Component, ships to the browser as JavaScript and handles its own reactivity after the initial page load. The page template places the component inline (`<pp-counter>`), the server renders the placeholder HTML, and the browser starts the component when it arrives. The [client components reference](../reference/client-components.md) gives the PKC file specification.

The division of labour is explicit, because PK files render on the server and PKC files render in the browser, and neither hydrates the other. The browser never re-runs the page template, and the server never runs a PKC component, so the only seam is the HTML the PK file emits with the PKC custom elements already in place. [About reactivity](about-reactivity.md) covers the full PK and PKC split and why islands work.

This is narrower than the hydration model. A Nuxt page where every button, link and form field takes part in one reactive tree that spans server and client has no direct equivalent in Piko, so if a project needs that design, Piko is the wrong tool. For projects where most of the page is static content with specific interactive regions, the split works well.

## Why Piko rejects hydration

Hydration is the middle path between an SPA and server rendering. The server emits HTML, and then the client re-runs the same component tree and attaches event listeners. Its appeal is shared code, with one component model and one reactivity graph. Its cost is that every page ships the JavaScript that re-renders it, and every component pays for both renders.

Piko rejects hydration for two reasons.

The first is type safety. Hydration works when both sides speak the same language, but Piko's server is Go, so hydrating the server's render on a JavaScript client would mean one of two things. Piko would either have to run a Go-to-JavaScript compiler over every page, which is expensive and produces bulky output, or run a separate JavaScript component model for hydration, which loses the compile-time checks that the server render provides. Neither trade is attractive.

The second is download size. A Piko page that needs no interactivity ships only Piko's small core script, which handles navigation and server actions, and no component code. A hydration framework ships the code to re-render every page, even when the page does not need it. For the sites Piko targets, which are pages heavy with content and with interactivity in a few places, that code would be dead weight.

Islands architecture, which Piko follows, confines the JavaScript cost to the parts of the page that are interactive. Each PKC component pays for its own start-up, and a page without PKC components ships no component JavaScript.

## What the compiler sees

Because the generator compiles each page's template against its `Response` struct, renaming `Title` to `Heading` in the struct is a compile error while the template still uses `state.Title`, so a stale reference cannot reach production.

This is invisible to anyone reading the final HTML, but it changes the developer's working loop, because a broken template edit fails at build time rather than at request time, and type errors appear in the compiler output rather than in a browser console.

## See also

- [About PK files](about-pk-files.md) for the single-file format the server renders.
- [About reactivity](about-reactivity.md) for the PK/PKC split and why islands work.
- [About the action protocol](about-the-action-protocol.md) for how PKC islands reach back to the server.
- [PK file format reference](../reference/pk-file-format.md) for the `Render` signature and `RequestData` surface.
- [metadata fields reference](../reference/metadata-fields.md) for SEO tags and status-code handling.
