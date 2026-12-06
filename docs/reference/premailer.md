---
title: Premailer
description: The CSS-inlining, validation, and Outlook-compatibility pipeline that prepares email HTML.
nav:
  sidebar:
    section: "reference"
    subsection: "email"
    order: 310
---

# Premailer

The premailer is the stage of the email pipeline that turns a PML-transformed template into HTML that email clients can display. It resolves CSS variables, expands shorthand properties, inlines CSS into `style` attributes and validates the result against what email clients support. Rules that the premailer cannot inline, such as pseudo-classes and `@media` queries, stay in a `<style>` block in the body. Piko runs the premailer for you whenever it renders an email template.

For the design rationale, including why Piko ships its own premailer instead of using an external library, see [about email rendering](../explanation/about-email-rendering.md).

## Pipeline stages

The premailer runs ten stages in order, and each stage works on the template produced by PML together with the CSS from its `<style>` blocks.

### 1. Collection and validation

The premailer gathers the content of every `<style>` block and marks the original blocks for removal. It also reports HTML elements that email clients do not support, such as `<script>`, `<form>`, `<iframe>` and `<svg>`, as diagnostics.

### 2. Variable resolution

Email clients cannot evaluate CSS custom properties, so the premailer replaces each `var()` reference with a concrete value from its theme. A variable that the theme does not define is reported as a diagnostic.

### 3. CSS parsing and cascade

The premailer parses the CSS, calculates the specificity of each selector and matches selectors against the template's elements. The matches fall into two sets:

- **Inlineable rules** target plain elements, so their declarations can be copied to `style` attributes.
- **Leftover rules** use pseudo-classes (`:hover`, `:focus`), pseudo-elements (`::before`, `::after`), `@media` queries, keyframes or animations. They cannot live inside inline attributes, so a later stage places them separately.

### 4. Shorthand expansion

Outlook and Yahoo Mail ignore most shorthand properties, so the premailer expands them to longhand properties, which these clients handle reliably. The following examples show the expansion:

- `margin: 10px 20px` becomes `margin-top: 10px; margin-right: 20px; margin-bottom: 10px; margin-left: 20px`.
- `border: 1px solid red` becomes `border-width`, `border-style` and `border-color`.
- `background: #fff url(x) no-repeat` becomes its separate background properties.

### 5. Colour normalisation

Hex is the most widely supported colour format, so the premailer converts `rgb()`, `rgba()`, `hsl()` and named colours to `#RRGGBB`, or to `#RRGGBBAA` when the colour is not fully opaque.

### 6. Style inlining

The premailer writes each inlineable declaration into the `style` attribute of every element it matches, in specificity order. Existing inline styles are merged, and `!important` flags keep their priority.

### 7. Link-parameter injection

When link query parameters are configured, the premailer appends them to every `<a>` tag, which is typically used for UTM tags. It parses each URL first, so a parameter that is already present is not added twice.

### 8. Leftover-rule placement

Rules that cannot be inlined are placed in a `<style>` block at the end of the `<body>`, because Gmail strips `<style>` from the `<head>` but keeps it in the `<body>`. By default, the premailer marks every declaration in this block `!important`, so that it takes priority over conflicting styles.

### 9. Pseudo-element resolution

Email clients do not render `::before` and `::after` rules, so the premailer does not inline them. When pseudo-element resolution is on, as it is for PDF layout, the premailer keeps their resolved properties for that later stage to use.

### 10. Cleanup

The premailer removes the original `<style>` tags, strips empty text nodes and comments, normalises link targets and validates the resulting HTML.

## Diagnostics

Validation reports diagnostics at info, warning or error severity for patterns that email clients reject or handle unreliably. The diagnostics appear during development, and a CI job can log them or fail the build on them. The following table lists the categories that the premailer checks.

| Category | Examples |
|---|---|
| Unsupported layout | `display: flex`, `display: grid`, `position: absolute`, `float` |
| Unsupported effects | `transform`, `filter`, `animation`, `@keyframes`, `transition` |
| Unreliable visuals | `background-blend-mode`, `box-shadow` inside Outlook, `object-fit`, `clip-path` |
| Multi-column | `columns`, `column-gap`, `column-rule` |
| Bad HTML | `<script>`, `<form>`, `<iframe>`, `<svg>` |
| Unknown variables | `var(--missing)` |

Each diagnostic carries a severity, a source location (line and column) and a short message, and Piko returns the diagnostics alongside the rendered HTML.

## Settings

Start with `email.DefaultPremailerOptions()`, change the fields you need, then pass the result to `TemplatedEmailBuilder.PremailerOptions`. An empty `Theme` resolves CSS variables against the site theme from `WithWebsiteConfig`. For example, the site theme key `accent` supplies `--g-accent`.

| Setting | Default | Effect |
|---|---|---|
| Theme | Empty | CSS custom-property values used to resolve `var()`. |
| Link query parameters | None | Query parameters appended to every `<a href>`. |
| Make leftover important | `true` | Marks the declarations in the leftover `<style>` block `!important`. |
| Expand shorthands | `true` | Expands shorthand properties such as `margin`, `border` and `background` to longhand properties. |
| Keep `!important` | `true` | Keeps `!important` declarations in both inline styles and the leftover `<style>` block. |
| Remove classes | `false` | Strips `class` attributes from elements after applying styles. |
| Remove IDs | `false` | Strips `id` attributes from elements after applying styles. |
| Resolve pseudo-elements | `false` | Collects `::before` and `::after` rules instead of discarding them. |
| Skip email validation | `false` | Turns off the email-specific HTML and CSS validation, for targets other than email such as PDF layout. |
| Skip HTML attribute mapping | `false` | Turns off the conversion of CSS properties to HTML attributes such as `width` and `bgcolor`. |
| Skip style extraction | `false` | Leaves the original `<style>` tags in place instead of removing them. |
| External CSS | None | Additional CSS merged with the template's `<style>` blocks. |

## Outputs

The premailer produces the email HTML, with inline styles on every matched element and a leftover `<style>` block in the body, together with the list of diagnostics.

The PML stage, not the premailer, collects the images that Piko embeds in the message as CID attachments.

## See also

- [PML components reference](pml-components.md) for the tag vocabulary that the premailer processes.
- [Email API reference](email-api.md) for the service that runs the premailer and sends the output.
- [Email templates how-to](../how-to/email-templates.md) for end-to-end authoring.
- [About email rendering](../explanation/about-email-rendering.md) for the design rationale.
