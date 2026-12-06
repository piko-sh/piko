---
title: Built-in Piko components
description: The components Piko ships and how to register them.
nav:
  sidebar:
    section: "reference"
    subsection: "components"
    order: 10
---

# Built-in Piko components

Piko ships five categories of components under the `piko.sh/piko/components` package, plus an `All()` helper that combines four of them. Each category has an opt-in helper that returns a list of component definitions, which callers pass to `piko.WithComponents(...)` when the server is built. The helpers are defined in [`components/components.go`](https://github.com/piko-sh/piko/blob/master/components/components.go).

## Categories

| Helper | Category | Components |
|---|---|---|
| `components.Piko()` | Core demo components | `piko-counter`, `piko-card` |
| `components.Example()` | Documentation examples | `example-greeting` |
| `components.M2()` | Material 2 data tables | `m2-data-table`, `m2-data-table-row`, `m2-data-table-cell`, `m2-data-table-header`, `m2-data-table-pagination` |
| `components.M3E()` | Material 3 Expressive library (46 components) | See [M3E components reference](m3e-components.md) |
| `components.Dev()` | Dev-mode overlay | `piko-dev-widget`, which `WithDevWidget()` registers automatically |
| `components.All()` | Every category except `Dev` | The combined result of `Piko()`, `Example()`, `M2()` and `M3E()` |

## Registration

Categories are registered when the server is built, as in the following example:

```go
import "piko.sh/piko/components"

ssr := piko.New(
    piko.WithComponents(components.Piko()...),
    piko.WithComponents(components.M3E()...),
)
```

The helpers return `[]piko.ComponentDefinition`, so each one is spread into `WithComponents` with `...`. Unused components do not ship to the browser when CSS and JS tree-shaking are active.

## `piko-counter`

`piko-counter` is a minimal reactive counter that demonstrates state and event handling. Two buttons increment and decrement an internal counter, and the current value reflects to the host element's `count` attribute, as the following markup shows:

```html
<piko-counter></piko-counter>
<piko-counter count="10"></piko-counter>
```

| Attribute | Type | Default | Purpose |
|---|---|---|---|
| `count` | `number` | `0` | Initial value, which reflects in both directions with the internal `state.count`. External writes through `setAttribute("count", ...)` update the displayed value. |

The component declares no other props, and the `+` and `-` buttons change `state.count` directly. Its source is [`components/piko/piko-counter.pkc`](https://github.com/piko-sh/piko/blob/master/components/piko/piko-counter.pkc).

## `piko-card`

`piko-card` is a simple card wrapper with a named `header` slot, a default content slot and an optional `footer` slot:

```html
<piko-card>
    <h3 slot="header">Card title</h3>
    <p>Card body content.</p>
    <div slot="footer">Footer content</div>
</piko-card>
```

Its source is [`components/piko/piko-card.pkc`](https://github.com/piko-sh/piko/blob/master/components/piko/piko-card.pkc).

## `example-greeting`

`example-greeting` is a small example component that the documentation uses. Its source is [`components/example/example-greeting.pkc`](https://github.com/piko-sh/piko/blob/master/components/example/example-greeting.pkc).

## M2 data tables

The M2 category is a small set of data-table components, which together render tabular data with sorting and pagination.

| Tag | Purpose |
|---|---|
| `m2-data-table` | Table container. |
| `m2-data-table-header` | Column header cell with sorting controls. |
| `m2-data-table-row` | Row container. |
| `m2-data-table-cell` | Body cell. |
| `m2-data-table-pagination` | Pager footer. |

[Scenario 006: data table](../../examples/scenarios/006_data_table/) is a runnable example, and the source files live under [`components/m2/`](https://github.com/piko-sh/piko/tree/master/components/m2).

## M3E components

The Material 3 Expressive library has 46 components, and the [M3E components reference](m3e-components.md) lists them all.

## Piko dev widget

The dev widget is an in-browser overlay that shows request timing, hot-reload status and warnings. `piko.WithDevWidget()` enables the overlay and registers `components.Dev()` automatically. Its source is [`components/dev/piko-dev-widget.pkc`](https://github.com/piko-sh/piko/blob/master/components/dev/piko-dev-widget.pkc).

## See also

- [How to use the built-in component libraries](../how-to/client-components/use-component-libraries.md) for registering a library and theming it.
- [M3E components reference](m3e-components.md) for the Material 3 set.
- [Client components reference](client-components.md) for writing your own PKC components.
- [Bootstrap options reference](bootstrap-options.md) for `WithComponents` and `WithDevWidget`.
