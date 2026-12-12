---
title: How to control partial refresh behaviour
description: Pick a reload mode and use element-level morph attributes to keep parent CSS scopes, JS state, and form data through a piko.partials.reload() cycle.
nav:
  sidebar:
    section: "how-to"
    subsection: "templates"
    order: 770
---

# How to control partial refresh behaviour

`piko.partials.reload('name')` refreshes a partial by morphing the existing DOM into the new server response. Most reloads need no configuration, because the default `merge` mode updates the attributes the server sends and keeps any it does not. Use the controls below when root attributes changed by scripts, parent CSS scope chains or runtime initialisation flags need explicit handling.

Pass the partial's `partial_name`, which is its path inside the partials folder without `.pk`, such as `cart` or `admin/table`. Do not pass its import alias. A literal name that matches no partial gets the build warning [`T157`](../../reference/diagnostics.md#t157).

<p align="center">
  <img src="../../diagrams/partial-refresh-levels.svg"
       alt="Four columns, one per reload mode. Merge (default) overwrites server-emitted root attributes and preserves live-only ones, then morphs children. Replace clears live-only root attributes too. Children-only leaves root attributes alone and only morphs children. Attrs-only refreshes root attributes and leaves children alone."
       width="640"/>
</p>

## Pick a reload mode

Choose the mode according to what owns the partial's root element:

| Scenario | `mode` |
|---|---|
| Server controls root attributes, but classes and `data-*` attributes set by scripts should survive | `'merge'` (default) |
| Server fully owns the root, including removing stale attributes | `'replace'` |
| Stable container whose root attributes never change | `'children-only'` |
| Periodic attribute-only refresh (for example, a status badge) | `'attrs-only'` |

The default suits stable containers whose root attributes the server sets. Any attribute you set at runtime with `setAttribute()` survives the reload, as long as the server does not send it:

```ts
piko.partials.reload('cart');
```

## Give the server full authority over the root

When the server response should replace the root completely, including removing attributes it does not send, use `replace`:

```ts
piko.partials.reload('header-status', { mode: 'replace' });
```

Use this for partials whose root attributes come entirely from the server and where leftover client-side attributes would be a bug.

## Keep the container and morph only its children

When the root element is only a stable mount point and its attributes never change, use `children-only`:

```ts
piko.partials.reload('feed', { mode: 'children-only' });
```

## Refresh root attributes without touching children

For polling badges that update a count attribute on the root but should not re-render their contents, use `attrs-only`:

```ts
piko.partials.reload('notification-badge', {
    mode: 'attrs-only',
    args: { since: lastSeen },
});
```

## Tell the server which attributes it owns

When scripts change most of the root and the server owns only specific attributes, list those attributes in `ownedAttrs`:

```ts
piko.partials.reload('cart', {
    ownedAttrs: ['data-count', 'class'],
});
```

Piko copies only `data-count` and `class` from the response and keeps every other live attribute, even attributes the server happened to emit.

## Preserve specific attributes through a refresh

When most of the root refreshes but a small set of runtime flags must survive, list them in `preserveAttrs`:

```ts
piko.partials.reload('cart', {
    preserveAttrs: ['data-initialised', 'aria-expanded'],
});
```

`preserveAttrs` wins over the server's value even in `replace` mode.

## Preserve a specific child element through a refresh

To freeze an element and its subtree inside the partial, mark it with `pk-no-refresh`:

```html
<div>
    <span id="score">{{ state.Score }}</span>
    <span id="client-counter" pk-no-refresh data-count="0">0</span>
</div>
```

To opt a descendant back into morphing inside a `pk-no-refresh` subtree, add `pk-refresh`:

```html
<div pk-no-refresh>
    <span>Preserved</span>
    <span pk-refresh>Updates normally</span>
</div>
```

To preserve only specific attributes on a single element, instead of the whole element, use `pk-no-refresh-attrs` on that element:

```html
<div pk-no-refresh-attrs="data-toggled">
    <!-- everything refreshes except data-toggled -->
</div>
```

These three element-level attributes apply inside the morph, so they work in every mode, whatever the reload mode of the partial's root.

## Drive a refresh from JavaScript

To pass query parameters to the partial during a reload, use `args`:

```ts
piko.partials.reload('cart', { args: { highlight: 'new-item' } });
```

You can combine `args` with a mode and the other options:

```ts
piko.partials.reload('cart', {
    args: { highlight: 'new-item' },
    mode: 'replace',
    preserveAttrs: ['data-client-mounted'],
});
```

## Keep reload arguments in the URL

Set `history` to write reload arguments into the page's query string. A reload leaves the URL alone by default.

```ts
piko.partials.reload('paper-stocks', {
    args: { page: 3 },
    history: 'push',
});
```

- `'push'` adds a history entry, so Back returns to the previous page of results.
- `'replace'` updates the current entry. Use it for filters that change on every keystroke.

Reloading replaces the partial's previous arguments and preserves other query parameters. Back and Forward on the same page restore the saved arguments, including the original arguments before the first push. If the reload fails while the URL still matches its history write, Piko undoes the write.

The router navigates as usual if the destination is another page or the partial is missing. To support deep links, pass the query parameters to the partial when the server renders the page.

The partial needs a `partial_name`. Use up to 16 arguments. Names start with an ASCII letter and use up to 64 ASCII letters, digits, `_`, `.` or `-`. Values may be strings, finite numbers or booleans of up to 512 characters. Piko omits `null` and `undefined` values. The URL may use up to 2048 characters and each history entry can track eight partials. Invalid arguments or exceeded limits log a warning and skip the history write. The reload still runs.

`piko.partials.render()` also accepts `history` when targeting a single element with a `partial_name` or an `id`. Back and Forward render it from the same `src`. A failed history restore reloads the full page.

## Style the loading state

Piko adds the `pk-loading` class to the partial element while the refresh runs, then removes it when the response replaces the content:

```css
.pk-loading {
    opacity: 0.6;
    pointer-events: none;
}
```

## Opt a form out of dirty tracking

Search and filter forms gain nothing from the unsaved-changes warning, so add `pk-no-track` to opt them out:

```html
<form pk-no-track p-on:submit.prevent="action.products.Search($form)">
    <input type="text" name="query" />
    <button type="submit">Search</button>
</form>
```

## See also

These pages cover related material:

- [Directives reference](../../reference/directives.md) for the directive list and the full set of internal `pk-*` attributes.
- [Template syntax reference](../../reference/template-syntax.md) for the expression grammar.
- [How to scope and bridge component CSS](scoped-css.md) for how scope chains travel through the refresh.
- [How to pass props to partials](../partials/passing-props.md) for the prop-binding side of partial composition.
