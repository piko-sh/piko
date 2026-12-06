---
title: Built-in elements
description: The piko:* elements available in PK templates, with their attributes and the HTML they render.
nav:
  sidebar:
    section: "reference"
    subsection: "template-syntax"
    order: 30
---

# Built-in elements

Piko templates can use a small set of elements in the `piko:` namespace. Each one renders as ordinary HTML, usually the element named after the colon, with Piko behaviour added at build time or render time. This page lists every built-in element with its attributes and output. Directives such as `p-if` and `p-for` work on these elements as they do on any other, and the [directives reference](directives.md) describes them.

## Summary

| Element | Renders | Purpose |
|---|---|---|
| [`<piko:partial>`](#pikopartial) | The partial's template | Invokes an imported partial. |
| [`<piko:slot>`](#pikoslot) | The caller's content, or the fallback | Marks where a partial places content from its caller. |
| [`<piko:content>`](#pikocontent) | The rendered Markdown body | Outputs the body of the current collection item. |
| [`<piko:element>`](#pikoelement) | The tag named in `is` | Renders an element whose tag is chosen by an expression. |
| [`<piko:a>`](#pikoa) | `<a>` | A link that follows the i18n routing strategy and navigates without a full reload. |
| [`<piko:img>`](#pikoimg) | `<img>` | An image from the asset pipeline, with optional responsive variants. |
| [`<piko:picture>`](#pikopicture) | `<picture>` | An image with one `<source>` per output format and a fallback `<img>`. |
| [`<piko:svg>`](#pikosvg) | `<svg>` | An SVG file inlined into the page. |
| [`<piko:video>`](#pikovideo) | `<video>` | A video from the asset pipeline, streamed with HLS. |
| [`<piko:captcha>`](#pikocaptcha) | The provider's widget | The widget of the configured captcha provider. |

## `<piko:partial>`

`<piko:partial>` invokes a partial that the page imports in its Go script block. The element is replaced by the partial's template, and any children become slot content.

| Attribute | Description |
|---|---|
| `is` | The import alias of the partial. It must be a static string, because Piko resolves partials when it builds the project, so `:is` is rejected. |
| Any other attribute | Passed to the partial as a prop. A leading `:` evaluates the value as an expression. [How to pass props to partials](../how-to/partials/passing-props.md) describes the matching rules. |

```piko
<piko:partial is="card" :title="state.Title">
  <p>Card body</p>
</piko:partial>
```

## `<piko:slot>`

`<piko:slot>` marks the place in a partial's template where content from the caller appears. Content between the opening and closing tags is the fallback, which Piko renders when the caller provides nothing for that slot.

| Attribute | Description |
|---|---|
| `name` | The slot's name. Without it, the slot is the default slot, which receives every child that has no `p-slot` attribute. |

```piko
<header><piko:slot name="header">Untitled</piko:slot></header>
<main><piko:slot /></main>
```

The caller fills a named slot with `p-slot="name"` on a child element, as [How to project content into a partial with slots](../how-to/templates/slots.md) shows.

## `<piko:content>`

`<piko:content />` outputs the parsed Markdown body of the current collection item as HTML and takes no attributes. The element itself does not appear in the output, so wrap it in a container when you want to style the body. The [collections API reference](collections-api.md) describes where the body comes from.

## `<piko:element>`

`<piko:element>` renders an element whose tag name you choose with an expression, which is useful when a heading level or wrapper tag depends on data.

| Attribute | Description |
|---|---|
| `is` or `:is` | The tag to render. A static `is` names the tag directly, and `:is` evaluates an expression at render time. The tag cannot be `piko:partial`, `piko:slot` or `piko:element`. |

```piko
<piko:element :is="state.HeadingTag">{{ state.Heading }}</piko:element>
```

When `:is` resolves to an empty or reserved tag name, Piko skips the element and reports diagnostic [R006](diagnostics.md#r006) or [R007](diagnostics.md#r007).

## `<piko:a>`

`<piko:a>` renders an `<a>` element. When i18n routing is on, Piko rewrites a relative `href` for the active locale, for example from `/about` to `/fr/about` under the `prefix_except_default` strategy. Piko leaves `href` values that start with `http://`, `https://`, `#`, `mailto:` or `tel:` unchanged. In the browser, Piko's client script handles clicks on the link and swaps in the new page without a full reload.

| Attribute | Description |
|---|---|
| `href` | The link target. It can be bound with `:href`. |
| `lang` | A locale to link to instead of the active one. |
| `data-locale` | A locale to link to instead of the active one, which takes precedence over `lang`. Use it for language switchers. |
| `morph` | Set to `none` to replace the page content outright rather than morphing it during client-side navigation. |
| Any other attribute | Copied to the `<a>` element. |

```piko
<piko:a href="/about">{{ T("nav.about") }}</piko:a>
<piko:a href="/about" data-locale="en">English</piko:a>
```

## `<piko:img>`

`<piko:img>` renders an `<img>` element for an image in your project's assets. When you ask for responsive variants, Piko generates them at build time and writes the `srcset` and `sizes` attributes for you.

| Attribute | Description |
|---|---|
| `src` | The path of the image asset. A path that starts with `@/` is relative to your Go module root, so `@/lib/images/hero.jpg` names `lib/images/hero.jpg` in your project. |
| `profile` | The name of an image profile declared with `piko.WithAssets`. Its settings act as defaults, and attributes on the element override them. |
| `widths` | A comma-separated list of widths to generate. |
| `formats` | A comma-separated list of output formats, such as `webp` or `avif`. The default is `webp`. |
| `densities` | The pixel densities to generate, such as `x1 x2`. |
| `sizes` | The responsive `sizes` value, which can use breakpoint prefixes such as `md:50vw`. |
| `sitemap` | A marker with no value that adds the image to the page's entry in `sitemap.xml`. |
| Any other attribute | Copied to the `<img>` element, so set `alt` here. |

```piko
<piko:img src="@/lib/images/hero.jpg" profile="hero" alt="The harbour at dawn" />
<piko:img src="@/lib/images/banner.jpg" sizes="100vw md:50vw" alt="A banner" />
```

[How to configure asset transformations](../how-to/assets.md) shows how to declare profiles and register an image provider.

## `<piko:picture>`

`<piko:picture>` takes the same attributes as `<piko:img>`, but it renders a `<picture>` element with one `<source>` for each format in `formats`, followed by a fallback `<img>`. Use it when you want the browser to pick a modern format such as AVIF and fall back to an older one where needed.

```piko
<piko:picture src="@/lib/images/hero.jpg" formats="avif,webp" sizes="100vw" alt="The harbour at dawn" />
```

## `<piko:svg>`

`<piko:svg>` reads an SVG file from your assets and writes its markup into the page, so CSS on the page can style the drawing. Attributes on the element, such as `class` or `aria-label`, are merged with the attributes on the file's own `<svg>` root.

| Attribute | Description |
|---|---|
| `src` | The path of the SVG asset. |
| Any other attribute | Merged onto the rendered `<svg>` element. |

```piko
<piko:svg src="@/lib/icons/search.svg" class="icon" aria-hidden="true" />
```

## `<piko:video>`

`<piko:video>` renders a `<video>` element for a video in your project's assets. Piko transcodes the video into HTTP Live Streaming (HLS) segments at several quality levels, and a small player script picks the level that suits the viewer's connection. A video provider must be registered, as [How to configure asset transformations](../how-to/assets.md#serve-videos) describes.

| Attribute | Description |
|---|---|
| `src` | The path of the video asset. |
| `profile` | The name of a video profile declared with `piko.WithAssets`. |
| `qualities` | A comma-separated list of quality levels. The default is `1080p,720p,480p`. |
| `segment-duration` | The length of each HLS segment in seconds. The default is `10`. |
| `poster` | An image to show before playback starts. |
| `poster-widths`, `poster-formats`, `poster-densities`, `poster-sizes` | Responsive settings for the poster image, with the same meaning as the matching `<piko:img>` attributes. |
| `thumbnail`, `thumbnail-time` | A `thumbnail` marker makes Piko generate the poster from a frame of the video, taken at the time in `thumbnail-time`, such as `5s`. |
| `controls`, `autoplay`, `muted`, `loop`, `playsinline`, `preload`, `width`, `height` | Standard video attributes, copied to the `<video>` element. |

```piko
<piko:video src="@/lib/videos/intro.mp4" poster="@/lib/images/intro-poster.jpg" controls muted />
```

## `<piko:captcha>`

`<piko:captcha>` renders the widget of the captcha provider registered with the server. A provider that issues tokens in the browser, such as Turnstile, renders a container that its script fills, and a provider that issues tokens on the server, such as the development HMAC provider, renders a hidden input that already holds the token.

| Attribute | Description |
|---|---|
| `provider` | The name of a registered provider. Without it, Piko uses the default provider. |
| `name` | The name of the form field that carries the token. The default is `_captcha_token`. |
| `action` | The action name to send to the provider, which reCAPTCHA v3 reports back with the score. |
| `theme` | The widget theme, `light` (the default) or `dark`. |
| `size` | The widget size, `normal` (the default) or `compact`. |

```piko
<piko:captcha action="contact_submit" theme="dark" />
```

[How to protect an action with a captcha](../how-to/captcha.md) shows how to verify the token in a server action.

## See also

- [Template syntax reference](template-syntax.md) for the expression language inside attribute values.
- [Directives reference](directives.md) for `p-if`, `p-for`, `p-slot` and the other directives.
- [PK file format reference](pk-file-format.md) for the structure of a `.pk` file.
- [i18n API reference](i18n-api.md#locale-aware-links) for locale-aware links in multilingual sites.
