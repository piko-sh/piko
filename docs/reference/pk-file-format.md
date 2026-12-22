---
title: PK file format
description: The structure and syntax of .pk single-file components.
nav:
  sidebar:
    section: "reference"
    subsection: "file-formats"
    order: 10
---

# PK file format

A PK file is a single-file component format that combines an HTML template, Go server logic, CSS and internationalisation in one file. This page describes every section and attribute.

<p align="center">
  <img src="../diagrams/pk-file-anatomy.svg"
       alt="A single PK file on the left contains five blocks: template, Go script, client TypeScript, scoped style, and i18n JSON. Arrows point to the five compiled outputs on the right: rendered HTML, Go in the binary, browser glue JS, scoped CSS, and typed i18n functions."
       width="600"/>
</p>

## File structure

A PK file has up to five sections, all optional except the template:

- `<template>`: HTML markup with Piko directives, which the file needs in order to render.
- `<script type="application/x-go">`: server-side Go code.
- `<script lang="ts">`: frontend TypeScript or JavaScript for page-local glue, without reactive state (see [about PK files](../explanation/about-pk-files.md#what-the-client-script-block-is-for)).
- `<style>`: component-scoped CSS, unless the block carries the `global` attribute.
- `<i18n lang="json">`: translations, keyed by locale.

```piko
<template>
  <h1>{{ state.Title }}</h1>
</template>

<script type="application/x-go">
package main

import "piko.sh/piko"

type Response struct {
    Title string
}

func Render(r *piko.RequestData, props piko.NoProps) (Response, piko.Metadata, error) {
    return Response{Title: "Hello"}, piko.Metadata{}, nil
}
</script>

<style>
h1 { color: blue; }
</style>

<i18n lang="json">
{
  "en": { "greeting": "Hello" },
  "fr": { "greeting": "Bonjour" }
}
</i18n>
```

The sections can appear in any order, and a file can hold several `<style>` blocks and several `<i18n>` blocks.

## Template section

The `<template>` section contains your HTML markup with Piko directives and interpolation.

### Interpolation

Double curly braces interpolate values from the `state` object, which holds the data returned from `Render`:

```html
<h1>{{ state.Title }}</h1>
<p>{{ state.Description }}</p>
<span>Count: {{ state.Count }}</span>
```

The [directives reference](directives.md) lists every available directive, such as `p-if`, `p-for`, `p-on` and `p-class`.

### Inline SVG and MathML

You can write `<svg>` and `<math>` elements straight into the template. Text inside them, such as an SVG `<title>` or `<text>`, may contain quotes and `<` characters. Every `<svg>` and `<math>` element must have a closing tag or be self-closing (`<svg/>`). An unclosed one would swallow the rest of the file, so the compiler stops with an error that names the element and where it starts.

## Script section

The `<script type="application/x-go">` section contains the page's Go server logic. The parser also accepts `type="application/go"`, `lang="go"` and `lang="golang"` as equivalent.

### Package declaration

The package name is either `main` or the name of the component's directory:

```go
<script type="application/x-go">
package main
// or
package card
</script>
```

### Response struct

A struct named `Response` declares the shape of the data that the template receives through `state`:

```go
type Response struct {
    Title    string
    Posts    []Post
    UserID   int
    IsAdmin  bool
}
```

Components that return no data declare `piko.NoResponse` as the response type:

```go
func Render(r *piko.RequestData, props piko.NoProps) (piko.NoResponse, piko.Metadata, error) {
    return piko.NoResponse{}, piko.Metadata{}, nil
}
```

### Render function

`Render` is the entry point. It receives request data and props, and it returns the response value, the metadata and an optional error:

```go
func Render(r *piko.RequestData, props piko.NoProps) (Response, piko.Metadata, error) {
    posts, err := domain.GetRecentPosts(10)
    if err != nil {
        return Response{}, piko.Metadata{}, err
    }

    return Response{
        Title: "Blog",
        Posts: posts,
    }, piko.Metadata{
        Title:       "My Blog",
        Description: "Latest blog posts",
    }, nil
}
```

### RequestData methods

`*piko.RequestData` exposes the following accessors, grouped by purpose. The first group describes the request itself:

| Method | Description |
|--------|-------------|
| `Context()` | Returns the request context |
| `Method()` | HTTP method, such as GET or POST |
| `Host()` | Request host |
| `URL()` | A copy of the parsed request URL |
| `ClientIP()` | Real client IP resolved by the trusted proxy chain |
| `RequestID()` | Unique identifier for the request |
| `Auth()` | Authentication context, or nil if unauthenticated |
| `CSPTokenAttr()` | Per-request CSP nonce attribute for inline scripts and styles |

The following accessors read path, query and form parameters:

| Method | Description |
|--------|-------------|
| `PathParam(key)` | URL path parameter value |
| `QueryParam(key)` | First query parameter value |
| `QueryParamValues(key)` | All query parameter values |
| `FormValue(key)` | First form field value |
| `FormValues(key)` | All form field values |
| `PathParams()` | A copy of all path parameters |
| `QueryParams()` | A copy of all query parameters |
| `FormData()` | A copy of all form data |
| `RangePathParams(cb)` | Iterates over path parameters until the callback returns false |
| `RangeQueryParams(cb)` | Iterates over query parameters until the callback returns false |
| `RangeFormData(cb)` | Iterates over form fields until the callback returns false |

The following accessors read and set cookies:

| Method | Description |
|--------|-------------|
| `Cookie(name)` | Returns the named cookie or `http.ErrNoCookie` |
| `Cookies()` | A copy of all request cookies |
| `SetCookie(cookie)` | Adds a cookie to the HTTP response |

The following accessors cover the locale and collection data:

| Method | Description |
|--------|-------------|
| `Locale()` | Current request locale |
| `DefaultLocale()` | Fallback locale |
| `CollectionData()` | Pre-fetched collection data for `p-collection` pages |
| `WithCollectionData(data)` | Returns a copy with the collection data set |
| `WithDefaultLocale(locale)` | Returns a copy with the default locale set |

The following accessors look up translations and format values:

| Method | Description |
|--------|-------------|
| `T(key, fallback...)` | Global translation lookup |
| `LT(key, fallback...)` | Local translation lookup, scoped to the component |
| `LF(value)` | Returns a `FormatBuilder` for locale-aware formatting |

The [metadata fields reference](metadata-fields.md) describes every metadata field, including SEO, Open Graph, redirect and status fields.

### Optional functions

The generator recognises five optional top-level functions by exact name. They are `Middlewares`, `CachePolicy`, `SupportedLocales`, `AuthPolicy` and `Preview`, and each must return exactly one value. A function with any other name compiles, and the generator ignores it. The following example shows each function, where `requireAuth` stands for any `func(http.Handler) http.Handler` middleware in your application:

```go
func Middlewares() []func(http.Handler) http.Handler {
    return []func(http.Handler) http.Handler{requireAuth}
}

func CachePolicy() piko.CachePolicy {
    return piko.CachePolicy{
        Enabled:       true,
        MaxAgeSeconds: 60,
    }
}

func SupportedLocales() []string {
    return []string{"en", "fr", "de"}
}

func AuthPolicy() piko.AuthPolicy {
    return piko.AuthPolicy{Required: true}
}

func Preview() []piko.PreviewScenario {
    return []piko.PreviewScenario{
        {Name: "default", Props: piko.NoProps{}},
    }
}
```

`Middlewares` wraps the page in HTTP middleware, `CachePolicy` sets the page's cache settings, `SupportedLocales` limits the locales the page serves, `AuthPolicy` sets its authentication requirements, and `Preview` supplies sample props for previewing the component in dev mode.

Props, with their struct tags, validation, defaults, coercion and query binding, are covered in the [passing props to partials how-to](../how-to/partials/passing-props.md).

## Style section

The `<style>` section contains the component's CSS, as in the following example:

```html
<style>
h1 {
    color: var(--g-colour-primary);
    font-size: 2rem;
}

.card {
    background: white;
    border-radius: 0.5rem;
    padding: 1rem;
}
</style>
```

A file may contain several `<style>` blocks, and the compiler processes each one in turn, so a scoped block and a `global` block can sit side by side:

```html
<style>
div { border: 1px solid black; }
</style>
<style>
div { background: white; }
</style>
```

Styles are scoped to the component by default. The `global` attribute opts a whole block out of scoping:

```html
<style global>
body { margin: 0; }
</style>
```

The [scoped CSS how-to](../how-to/templates/scoped-css.md) covers `:global()` and `:deep()` for escaping the scope one selector at a time.

The [i18n reference](i18n-api.md) describes the `<i18n>` block and the translation functions `T()` and `LT()`.

Importing and using partials, with import paths and the `is` attribute, is covered in [how to use a layout partial](../how-to/partials/layout.md).

## Client-side scripts

Additional `<script>` blocks declare client-side JavaScript:

```html
<script type="application/javascript">
const app = {
    init() {
        console.log('App initialised');
    }
};
</script>

<script type="module">
import { utils } from './utils.js';
export function setup() {
    utils.configure();
}
</script>
```

### Runtime roots in scope

A `<script lang="ts">` block in a PK file has three runtime roots available without import:

| Root | Source | Purpose |
|---|---|---|
| `pk` | per-page context, injected by the compiler | refs (`pk.refs`, `pk.createRefs`) and lifecycle hooks (`pk.onConnected`, `pk.onDisconnected`, `pk.onBeforeRender`, `pk.onAfterRender`, `pk.onUpdated`, `pk.onCleanup`) |
| `piko` | global ambient namespace | runtime helpers, namely `piko.ready`, `piko.bus`, `piko.partial`, `piko.partials`, `piko.nav`, `piko.form`, `piko.ui`, `piko.event`, `piko.actions`, `piko.helpers`, `piko.assets`, `piko.loader`, `piko.modal`, `piko.network`, `piko.sse`, `piko.timing`, `piko.util`, `piko.trace`, `piko.autoRefreshObserver`, `piko.context`, `piko.hooks`, `piko.analytics` |
| `action` | generated `actions.gen.ts` | typed server actions, called as `action.<package>.<Name>(input).call()` |

The global `piko` namespace does not expose `refs`. Element references are read and populated through `pk.refs` on the per-page context, or through `pk.createRefs(scope)`.

## See also

- [Directives](directives.md) for every directive available in a PK template.
- [Built-in elements](built-in-elements.md) for the `piko:` elements, such as `<piko:partial>` and `<piko:img>`.
- [How to use a layout partial](../how-to/partials/layout.md) for building reusable partials.
