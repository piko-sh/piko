---
title: PML components
description: Every `PML` component, its attributes, and the HTML it renders.
nav:
  sidebar:
    section: "reference"
    subsection: "email"
    order: 300
---

# PML components

`PML` (`Piko Mail Language`) is the tag vocabulary used inside email `.pk` templates. Each `PML` tag renders to email-safe HTML with a table-based layout, automatic Outlook VML fallbacks for buttons and backgrounds, and responsive behaviour on mobile. This page documents every tag and its attributes. For task recipes, see the [email templates how-to](../how-to/email-templates.md), and for the rendering pipeline that wraps this vocabulary, see the [premailer reference](premailer.md).

## Layout hierarchy

PML enforces a parent-child structure that mirrors the HTML tables it emits:

```
(implicit body root)
├── <pml-container>           # Optional grouping wrapper
│   ├── <pml-row>
│   │   ├── <pml-col>
│   │   │   ├── <pml-p>
│   │   │   ├── <pml-button>
│   │   │   ├── <pml-img>
│   │   │   ├── <pml-br>
│   │   │   ├── <pml-hr>
│   │   │   └── <pml-ul> / <pml-ol>
│   │   │       └── <pml-li>
│   │   └── <pml-no-stack>
│   │       └── <pml-col>
│   └── <pml-hero>            # Same content children as pml-col
├── <pml-row>                 # Rows can live directly under the implicit root
└── <pml-hero>                # So can heroes
```

`pml-body` is **not** a tag you write. It is the name that the parent rules use for the implicit root, so when `pml-row`, `pml-container` and `pml-hero` list `pml-body` as an allowed parent, it means that they may appear at the top level of the template. The sections [Structural components](#structural-components), [Hero](#hero), [Content components](#content-components) and [List components](#list-components) below cover the thirteen registered components.

Piko rejects templates that break this structure at build time.

## Structural components

Structural components build the table skeleton of the email, and each subsection below describes one tag.

### `pml-container`

`pml-container` groups several `pml-row` elements under a shared background without adding extra padding. It accepts the following attributes.

| Attribute | Type | Default | Effect |
|---|---|---|---|
| `background-color` | colour | | Container background. |
| `background-url` | string | | Background image, which also triggers the Outlook VML fallback. |
| `background-repeat` | `repeat` \| `no-repeat` | `repeat` | |
| `background-size` | string | `auto` | |
| `background-position` | string | `top center` | |
| `border` | string | | Shorthand border. |
| `border-radius` | unit | | |
| `direction` | `ltr` \| `rtl` | `ltr` | |
| `full-width` | boolean | `false` | Spans the viewport instead of 600 px. |
| `padding` | unit | `0` | Overrides the row default so grouped sections do not double-pad. |
| `text-align` | `left` \| `center` \| `right` | `center` | |

**Renders as** a nested `<table>` with `<tbody>`, `<tr>` and `<td>` elements, in the same way as a `pml-row` with `stack-children="true"`.

**Allowed parents**: `pml-body`.  
**Allowed children**: `pml-row`, `pml-hero`.

### `pml-row`

`pml-row` is a horizontal strip of content. Its columns sit side by side on desktop and stack on mobile, and it accepts the following attributes.

| Attribute | Type | Default | Effect |
|---|---|---|---|
| `background-color` | colour | | |
| `background-url` | string | | Triggers a `<v:rect>` VML block for Outlook. |
| `background-repeat` | `repeat` \| `no-repeat` | `repeat` | |
| `background-size` | string | `auto` | |
| `background-position` | string | `top center` | Accepts `background-position-x` and `background-position-y` overrides. |
| `border` | string | | |
| `border-radius` | unit | | |
| `css-class` | string | | Added to the wrapper. |
| `direction` | `ltr` \| `rtl` | `ltr` | |
| `full-width` | boolean | `false` | Makes the background span the viewport while the content stays within 600 px. |
| `padding` | unit | `20px 0` | Outer padding. |
| `padding-top/-right/-bottom/-left` | unit | | Individual overrides. |
| `stack-children` | boolean | `false` | When `true`, places each child in its own full-width table row, as `pml-container` does, instead of wrapping the children side by side for Outlook. |
| `text-align` | `left` \| `center` \| `right` | `center` | |
| `text-padding` | unit | `4px 4px 4px 0` | Padding applied around text-only cells. |

**Renders as** an outer `<table>` in full-width mode, or otherwise a boxed `<div>` and table, with Outlook `<!--[if mso | IE]>` conditionals that wrap each child column in a `<tr>` and `<td>`.

**Allowed parents**: `pml-body`, `pml-container`.  
**Allowed children**: `pml-col`, `pml-no-stack`.

### `pml-col`

`pml-col` is a vertical cell inside a row, and it accepts the following attributes.

| Attribute | Type | Default | Effect |
|---|---|---|---|
| `background-color` | colour | | Outer-cell background. |
| `inner-background-color` | colour | | Inner-content background. |
| `border` | string | | |
| `inner-border` | string | | Applied to the gutter table. |
| `border-radius` | unit | | |
| `inner-border-radius` | unit | | |
| `padding` | unit | `0` | |
| `vertical-align` | `top` \| `middle` \| `bottom` | `top` | |
| `width` | unit or `%` | auto | When omitted, the row splits its width equally among the columns. |
| `direction` | `ltr` \| `rtl` | `ltr` | |
| `css-class` | string | | |

**Renders as** a `<div>` with `display: inline-block`. The parent `pml-row` inserts Outlook conditional tables, so that columns stay side by side in Outlook.

**Responsive behaviour.** The compiler emits a CSS class named `pml-col-N` (for example `pml-col-50` when `width="50%"`). On viewports below the mobile breakpoint, that class forces `display: block` with full width.

**Allowed parents**: `pml-row`, `pml-no-stack`.  
**Allowed children**: `pml-p`, `pml-button`, `pml-img`, `pml-br`, `pml-ul`, `pml-ol`, `pml-hr`.

### `pml-no-stack`

`pml-no-stack` opts its `pml-col` children out of mobile stacking, and it takes no attributes.

| Attribute | Type | Default | Effect |
|---|---|---|---|
| No attributes. | | | |

**Allowed parents**: `pml-row`.  
**Allowed children**: `pml-col`.

## Hero

The hero is a single component that sits at the top level or inside a container.

### `pml-hero`

`pml-hero` is a full-width banner that layers content over a background image, and it accepts the following attributes.

| Attribute | Type | Default | Effect |
|---|---|---|---|
| `mode` | `fluid-height` \| `fixed-height` | | `fixed-height` requires `height`. |
| `height` | unit | | Required for `fixed-height`. |
| `background-url` | string | | |
| `background-width` | unit | | Image intrinsic width. |
| `background-height` | unit | | Image intrinsic height. |
| `background-position` | string | `center` | |
| `background-size` | string | `cover` | |
| `background-color` | colour | | Fallback background behind the image. |
| `container-background-color` | colour | | |
| `inner-background-color` | colour | | |
| `padding` | unit | | Outer padding. |
| `inner-padding` | unit | | Content padding. |
| `vertical-align` | `top` \| `middle` \| `bottom` | | |
| `align` | `left` \| `center` \| `right` | | |
| `border-radius` | string | | |

**Allowed parents**: `pml-body`, `pml-container`.  
**Allowed children**: `pml-p`, `pml-button`, `pml-img`, `pml-br`, `pml-hr`, `pml-ul`, `pml-ol`.

## Content components

Content components hold the text, images and controls of the email, and each subsection below describes one tag.

### `pml-p`

`pml-p` is a paragraph with text styling, and it accepts the following attributes.

| Attribute | Type | Default | Effect |
|---|---|---|---|
| `align` | `left` \| `center` \| `right` \| `justify` | `left` | |
| `color` | colour | `#000000` | |
| `background-color` | colour | | |
| `font-family` | string | `Ubuntu, Helvetica, Arial, sans-serif` | |
| `font-size` | unit | `13px` | |
| `font-style` | string | `normal` | |
| `font-weight` | string | `normal` | |
| `line-height` | string | `1` | |
| `padding` | unit | `10px 25px` | |

**Renders as** a `<td>` inside a wrapper `<table>`. The renderer passes inline HTML such as `<b>`, `<i>`, `<a>` and `<span>` through unchanged.

**Allowed parents**: `pml-col`, `pml-hero`.

### `pml-button`

`pml-button` is a call-to-action button that generates a VML `<v:roundrect>` fallback for Outlook. It accepts the following attributes.

| Attribute | Type | Default | Effect |
|---|---|---|---|
| `href` | string | | Required for a linked button. |
| `target` | string | `_blank` | |
| `rel` | string | | |
| `title` | string | | |
| `align` | `left` \| `center` \| `right` | `center` | |
| `background-color` | colour | `#414141` | |
| `container-background-color` | colour | | Applied to the button's container cell. |
| `color` | colour | `#ffffff` | Text colour. |
| `border` | string | `none` | |
| `border-radius` | unit | `3px` | |
| `font-family` | string | `Ubuntu, Helvetica, Arial, sans-serif` | |
| `font-size` | unit | `13px` | |
| `font-weight` | string | `normal` | |
| `height` | unit | | |
| `width` | unit | | |
| `inner-padding` | unit | `10px 25px` | Padding around the text. |
| `padding` | unit | `10px 25px` | Outer padding on the container cell. |
| `line-height` | unit | `120%` | |
| `text-decoration` | string | `none` | |
| `text-transform` | string | `none` | |
| `vertical-align` | `top` \| `middle` \| `bottom` | `middle` | |

**Allowed parents**: `pml-col`, `pml-hero`.  
**Children.** Plain text or inline HTML, such as `span`, `strong` and `em`. Complex nested HTML does not survive the VML fallback, so button labels work best when they are simple.

### `pml-img`

`pml-img` is an image, optionally linked, with responsive and high-DPI support. It accepts the following attributes.

| Attribute | Type | Default | Effect |
|---|---|---|---|
| `src` | string | | Required. |
| `alt` | string | | |
| `href` | string | | Wraps the image in an `<a>`. |
| `target`, `rel`, `title`, `name` | string | | |
| `width` | unit | `auto` | |
| `height` | unit | `auto` | |
| `max-height` | unit | | |
| `align` | `left` \| `center` \| `right` | `center` | |
| `border` / `border-*` | string | `none` | |
| `border-radius` | unit | | |
| `padding` | unit | `10px 25px` | |
| `padding-*` | unit | | |
| `container-background-color` | colour | | |
| `font-size` | unit | `0` | |
| `fluid-on-mobile` | boolean | `false` | Makes the image 100 % wide below the mobile breakpoint. |
| `full-width` | boolean | `false` | Always 100 % wide. |
| `srcset` | string | | Browser-native responsive-image `srcset`. |
| `sizes` | string | | |
| `densities` | string | | Shorthand for a `srcset`, so `"x1 x2"` generates one at 1x and 2x. |
| `profile` | string | | Asset transform profile name for the Piko asset pipeline. |

**CID embedding.** When the template renders for an email, the pipeline rewrites `src` references to project assets as `cid:` URLs and attaches the assets to the outgoing message.

**Allowed parents**: `pml-col`, `pml-hero`.

### `pml-br`

`pml-br` is a line break or a vertical spacer, depending on where it appears. It accepts the following attributes.

| Attribute | Type | Default | Effect |
|---|---|---|---|
| `height` | unit | `20px` | Spacer height when used inside a column. |
| `padding` | unit | | |
| `css-class` | string | | |

**Rendering depends on the parent**, as follows:

- Inside `pml-col` or `pml-hero`: renders as a `<table>` with an empty `<td>` styled to the given `height`.
- Inside `pml-p` or `pml-li`: renders as a plain `<br>`.

**Allowed parents.** Any.

### `pml-hr`

`pml-hr` is a horizontal rule, and it accepts the following attributes.

| Attribute | Type | Default | Effect |
|---|---|---|---|
| `border` | string | `4px solid #000000` | Shorthand for the colour, width and style. |
| `border-color` | colour | | |
| `border-width` | unit | | |
| `border-style` | string | | |
| `padding` | unit | `10px 25px` | |
| `align` | `left` \| `center` \| `right` | `center` | |
| `css-class` | string | | |

**Allowed parents**: `pml-col`, `pml-hero`.

## List components

The list components render bulleted and numbered lists, and each subsection below describes one tag.

### `pml-ul`

`pml-ul` is an unordered list. It shares its rendering with `pml-ol` and accepts the following attributes.

| Attribute | Type | Default | Effect |
|---|---|---|---|
| `align`, `color`, `font-family`, `font-size`, `line-height`, `padding` | inherited | | Same set as `pml-p`. |

**Allowed parents**: `pml-col`, `pml-hero`, `pml-li` (for nested lists).  
**Allowed children**: `pml-li`.

### `pml-ol`

`pml-ol` is an ordered list, and it accepts the following attributes.

| Attribute | Type | Default | Effect |
|---|---|---|---|
| `list-style` | `ordered` \| `unordered` | `ordered` | Selects the list rendering. `pml-ul` shares the same rendering but always uses `unordered`. |
| `align`, `color`, `font-family`, `font-size`, `line-height`, `padding` | inherited | | |

**Allowed parents**: `pml-col`, `pml-hero`, `pml-li` (for nested lists).  
**Allowed children**: `pml-li`.

### `pml-li`

`pml-li` is a list item, and it has no attributes of its own.

| Attribute | Type | Default | Effect |
|---|---|---|---|
| Inherits text styling from the parent list. | | | |

**Allowed parents**: `pml-ul`, `pml-ol`.

## Outlook VML fallbacks

Two tags automatically emit Microsoft-specific VML markup wrapped in `<!--[if mso | IE]>` conditionals:

| Component | VML emitted | Purpose |
|---|---|---|
| `pml-row` with `background-url` | `<v:rect>` with `<v:fill>` | Renders the background image in Outlook desktop. |
| `pml-button` with `href` | `<v:roundrect>` with `<v:textbox>` | Renders a clickable pill button in Outlook desktop. |

Outside Outlook, the conditionals are invisible comments.

## Mobile breakpoint

The default breakpoint is 480 px, and below it the following changes apply:

- `pml-col` elements stack at full width, unless they sit inside `pml-no-stack`.
- `pml-img` with `fluid-on-mobile="true"` stretches to 100 % width.

Piko does not currently provide an option to change the breakpoint.

## See also

- [Email templates how-to](../how-to/email-templates.md) for composing emails end-to-end.
- [Premailer reference](premailer.md) for the CSS-inlining and validation pipeline.
- [Email API reference](email-api.md) for the service that sends rendered templates.
- [About email rendering](../explanation/about-email-rendering.md) for the design rationale and MJML comparison.
- [Scenario 026: email contact form](../../examples/scenarios/026_email_contact/) for a runnable example.
