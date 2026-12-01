---
title: How to use a layout partial
description: Build a shared layout partial and wrap pages with it.
nav:
  sidebar:
    section: "how-to"
    subsection: "partials"
    order: 10
---

# How to use a layout partial

A layout partial contains the parts that every page shares, such as the navigation and the footer, and each page wraps its content in it. Piko writes the document `<head>` itself from each page's `piko.Metadata`, so the layout holds only body markup. This guide shows how to build a layout and wrap a page with it.

## Create the layout partial

Create the layout under `partials/`. The `<piko:slot />` element marks where each page's content goes:

```piko
<!-- partials/layout.pk -->
<template>
  <header>
    <nav>
      <piko:a href="/">Home</piko:a>
      <piko:a href="/about">About</piko:a>
    </nav>
  </header>

  <main>
    <piko:slot />
  </main>

  <footer>
    <p>&copy; 2026 MyApp</p>
  </footer>
</template>

<script type="application/x-go">
package main

import "piko.sh/piko"

func Render(r *piko.RequestData, props piko.NoProps) (piko.NoResponse, piko.Metadata, error) {
    return piko.NoResponse{}, piko.Metadata{}, nil
}
</script>
```

Do not write `<!DOCTYPE html>`, `<html>`, `<head>` or `<body>` in the layout. Piko adds them around every page and fills `<title>` and `<meta name="description">` from the page's `Metadata`.

## Wrap a page with the layout

To use the layout, import the partial by its file path and wrap the page's content in `<piko:partial>`. The page sets its own title in the `Metadata` that `Render` returns:

```piko
<!-- pages/about.pk -->
<template>
  <piko:partial is="layout">
    <h1>About our company</h1>
    <p>Piko powers this site.</p>
  </piko:partial>
</template>

<script type="application/x-go">
package main

import (
    "piko.sh/piko"
    layout "myapp/partials/layout.pk"
)

func Render(r *piko.RequestData, props piko.NoProps) (piko.NoResponse, piko.Metadata, error) {
    return piko.NoResponse{}, piko.Metadata{Title: "About us"}, nil
}
</script>
```

The import path is the Go module path plus the relative path to the `.pk` file. The name before the path is the Go alias, and the `is="..."` attribute uses that alias.

## Pass values to the layout

When the layout needs values from the page, such as a heading or the name of the current section, declare them as props on the layout and set them as attributes on `<piko:partial>`. For example, `section="Blog"` passes a literal string, and `:section="state.Section"` passes the result of an expression. See [how to pass props to partials](passing-props.md) for struct tags, defaults, prefixes and type conversion.

## See also

These pages cover the related tasks:

- [How to nest partials](nested.md) for using partials inside other partials.
- [How to pass props to partials](passing-props.md) for struct tags, defaults and query binding.
- [PK file format reference](../../reference/pk-file-format.md) for the full file format.
- [About PK files](../../explanation/about-pk-files.md) for why partials are first-class PK files.
