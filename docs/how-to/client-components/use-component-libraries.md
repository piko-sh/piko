---
title: How to use the built-in component libraries
description: Register the M3E component library, use its components in a page and theme them with CSS custom properties.
nav:
  sidebar:
    section: "how-to"
    subsection: "client-components"
    order: 55
---

# How to use the built-in component libraries

Use Material 3 Expressive (M3E) buttons, text fields, tabs and dialogs by registering the built-in library.

## Register the library

In a wizard project, add the library to the existing options in `baseOptions` in `internal/piko.go`. Both the generator and the server use these options.

```go
import "piko.sh/piko/components"

func baseOptions() []Option {
    return []Option{
        // ... the options the wizard created ...
        piko.WithComponents(components.M3E()...),
    }
}
```

`components.M3E()` returns a slice, so spread it into `WithComponents` with `...`. You can pass `WithComponents` more than once to register several libraries, such as `components.M2()` for data tables. Piko leaves out the code of any component that no page uses, so registering the whole library does not make your pages heavier.

## Use a component in a page

Each component is a custom element, so write its tag in any page or partial template as you would an HTML element. Attributes set the component's state, and content between the tags fills its slots:

```piko
<template>
  <form>
    <m3e-text-field label="Email" type="email"></m3e-text-field>
    <m3e-button variant="filled">Subscribe</m3e-button>
    <m3e-button variant="outlined" href="/privacy">Privacy policy</m3e-button>
  </form>
</template>
```

The component's `.pkc` file under [`components/m3e/`](https://github.com/piko-sh/piko/tree/master/components/m3e) lists the attributes and slots it accepts. `m3e-button`, for example, accepts `variant` values of `filled`, `filled-tonal`, `elevated`, `outlined` and `text`, and an `href` turns it into a link.

## Change the colours and shapes

The M3E components read their colours, shapes and motion timings from CSS custom properties whose names start with `--m3e-`, and each one falls back to a built-in default. Custom properties pass into a component's shadow DOM, so set them on `:root` in a stylesheet that every page loads, such as the `<style>` block of your layout partial. Piko never scopes `:root`, so the values apply to the whole page:

```css
:root {
    --m3e-primary: #0b6e4f;
    --m3e-primary-container: #b7f2d6;
    --m3e-shape-md: 6px;
}
```

To theme one part of a page differently, set the same properties on a container element instead, and only the components inside it pick up the new values.

## See also

- [M3E components reference](../../reference/m3e-components.md) for every component and its theming properties.
- [Built-in Piko components reference](../../reference/piko-components.md) for the other libraries and their helpers.
- [Client components reference](../../reference/client-components.md) for the PKC format the components are written in.
- [How to scope and bridge component CSS](../templates/scoped-css.md) for how Piko scopes the rest of your styles.
