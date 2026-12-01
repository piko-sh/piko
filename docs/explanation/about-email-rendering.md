---
title: About email rendering
description: Why Piko ships PML and a dedicated premailer instead of using MJML or another tool.
nav:
  sidebar:
    section: "explanation"
    subsection: "architecture"
    order: 70
---

# About email rendering

Piko treats email templates as ordinary PK files, which live under `emails/`, accept typed props and render through the same template pipeline as web pages. Piko also ships a set of email-specific tags called PML and a premailer, a tool that prepares the rendered HTML for real email clients. This page explains why Piko built that stack instead of adopting an external tool such as MJML, and where the two approaches differ.

<p align="center">
  <img src="../diagrams/email-pipeline.svg"
       alt="In the top row, a PK email file with PML tags compiles through the Go build with typed props, runs through the Piko premailer (parse, variables, inline, VML, leftovers, cleanup), and emits Outlook-safe HTML. In the bottom row, MJML runs a Node toolchain with an untyped template plus the juice inliner, and the Go app needs a separate step to consume that output."
       width="600"/>
</p>

## Email is not the web

Browsers render HTML consistently, but email clients do not, because each major client supports a different subset of CSS. Classic Outlook, still the leading desktop client, renders through Microsoft Word, and Gmail and Yahoo inject their own stylesheets on top of yours. Any serious email-sending system therefore has to:

1. Lay content out with nested tables, because tables are the only layout primitive Outlook renders reliably.
2. Inline CSS into `style` attributes, because Gmail strips `<style>` in `<head>` and webmail clients sanitise aggressively.
3. Emit Microsoft-specific VML fallbacks for backgrounds and buttons, because Outlook ignores CSS for those.
4. Validate against the feature matrix, because a flexbox property that looks right in development collapses without warning in production.

Microsoft's new Outlook uses a web rendering engine and handles modern CSS much better, but organisations adopt it slowly because it lacks some features of the classic client. Classic Outlook will stay common for years, so these constraints still apply.

Any product that wants to help with email has to accept all four constraints, so the real question is whether to build the tools into the framework or bring them in from outside.

## The case for integrating

MJML (mjml.io) is the most widely used open-source email template language, and it does its job well. Go projects can use MJML today by invoking its CLI, piping a template through Node and parsing the result, but that path has three costs that Piko chose not to pay.

The first cost is a split toolchain. Piko compiles PK templates into Go code at build time, so if emails used MJML, the pipeline would need a Node runtime, a separate parser, a separate asset-linking step and a separate preview mode. The project would then carry two template languages (PK for web, MJML for email) that share no components, themes or props, and every new contributor would have to learn both systems.

The second cost is the loss of typing. MJML templates insert data through untyped placeholders, whereas Piko templates compile against Go structs, so a prop type that drifts from the template's usage becomes a compiler error rather than a rendering bug at runtime. For transactional email, where a broken template sends a broken message to a real customer, that compile-time check matters.

The third cost is weaker CSS integration. Piko already has a CSS parser (esbuild's) and already resolves CSS variables against a theme, so a premailer built on that tooling can reuse the parser, share the theme and the shorthand-expansion code, and stay in step with the rest of the generator. An external premailer would have to reimplement all of that.

## What PML is

PML is a set of tags used inside email PK templates. The tags (`pml-row`, `pml-col`, `pml-button`, `pml-img`, `pml-hero` and others) render to table-based HTML that Outlook understands, plus VML (Microsoft's Vector Markup Language) fallbacks for the parts Outlook ignores. The [PML components reference](../reference/pml-components.md) documents every tag.

PML is deliberately small. Thirteen components cover layout (rows, columns, containers and no-stack groups), content (paragraphs, buttons, images, heroes, horizontal rules and line breaks) and lists, and more specialised designs are built from those primitives inside a regular `<table>` or wrapped in a PKC component.

## How PML differs from MJML

| Dimension | PML | MJML |
|---|---|---|
| Template language | Lives inside PK files and uses Piko's full template syntax (`{{ props.Name }}`, `p-if`, `p-for`, i18n, partials). | A standalone format with a more limited interpolation layer. |
| Types | Props are Go structs, so the compiler checks every field. | Interpolation carries no type information. |
| Toolchain | Runs in the Go build. | Requires a Node runtime. |
| CSS pipeline | The premailer shares the parser and theme with the rest of Piko. | Uses Juice, a separate JS premailer. |
| VML fallbacks | Auto-generated for `pml-button` pills, `pml-row` background images, and `pml-hero` backgrounds. | Covers buttons, with less thorough background support. |
| Responsive breakpoint | Defaults to 480 px and is configurable per project with `piko.WithPMLBreakpoint("600px")`. | Defaults to 480 px and is configurable through the `<mj-breakpoint>` head tag. |
| Component surface | Thirteen primitives, with anything more specialised built from those or written as raw HTML. | A larger built-in set, including navbar, carousel, accordion, raw and social icons. |

Piko gives up component breadth in exchange for integration with the rest of the framework, while MJML offers a mature, specialised tool for projects that only need email.

## How the premailer differs

Piko's premailer runs in ten stages, which the [premailer reference](../reference/premailer.md) describes in detail. The stages are collection, variable resolution, parsing and cascade, shorthand expansion, colour normalisation, inlining, link-parameter injection, leftover placement, pseudo-element resolution and cleanup. Because the premailer reuses Piko's CSS tooling, email and web pages interpret CSS the same way.

Three of its design decisions are worth explaining.

First, variable resolution runs before inlining. Email clients cannot evaluate `var()`, so the premailer replaces every custom property with the value from a theme map, and because that map comes from the same source as the rest of the site's theme, email and web share design tokens.

Second, leftover rules (pseudo-classes and `@media` queries) move into a `<style>` block in the `<body>` rather than the `<head>`, because Gmail strips `<style>` from `<head>` and a block in `<body>` survives. An option marks these declarations `!important` so that they override Gmail's injected styles after an email is forwarded.

Third, the validation stage is strict, reporting flexbox, grid, animations, transforms, shadows, gradients, position and float as diagnostics. These diagnostics are meant to catch problems early in development, and they do not block sending.

The premailer reuses the generator's CSS parser, so projects that generate templates and bundle CSS in the same build do not parse their CSS twice. The cost of inlining grows with the number of rules multiplied by the number of matched nodes, but for typical transactional email (fewer than 200 nodes and fewer than 100 rules) the stage runs in under a millisecond.

## Where the trade-offs bite

The integrated approach has costs in three places.

Component breadth is the first cost, because projects that want a rich library of pre-built email blocks (navbars, carousels, accordions) find PML sparse compared with MJML. Filling the gap means writing raw HTML or PKC components, which works but takes more markup.

External tooling is the second. Some commercial email-testing tools plug into MJML directly, whereas with Piko the integration runs through rendered HTML, which those tools also support, and there is no Piko-specific plugin ecosystem.

Migration is the third. A team that already has MJML expertise and MJML templates cannot adopt Piko without porting its templates, because although the templates look similar, the attributes and the expected parent-child relationships differ.

Piko accepts these trade-offs as the cost of a typed, integrated email stack that runs entirely in Go.

## When emails belong elsewhere

Piko's email system targets transactional messages such as password resets, order confirmations, invoice receipts and newsletter welcomes. Marketing campaigns with heavy visual design, A/B-tested subject lines and segmentation logic belong in a dedicated email service provider (SendGrid Marketing, Mailchimp, Customer.io), so Piko's role there is to trigger the event that calls the provider rather than to render the marketing HTML itself.

The split matters because the two kinds of email are checked in different ways. Transactional email is tested against golden HTML in CI, while campaign email is tested with inbox-preview services, deliverability heuristics and A/B metrics. Piko's premailer is built for the first kind and does not try to serve the second.

## See also

- [PML components reference](../reference/pml-components.md).
- [Premailer reference](../reference/premailer.md).
- [Email API reference](../reference/email-api.md) for the service that dispatches rendered templates.
- [How to write email templates](../how-to/email-templates.md) for authoring recipes.
- [Scenario 026: email contact form](../../examples/scenarios/026_email_contact/) for a runnable example.
