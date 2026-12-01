---
title: How to write email templates
description: Compose transactional emails with PML, send them through the email service, and test the output.
nav:
  sidebar:
    section: "how-to"
    subsection: "services"
    order: 110
---

# How to write email templates

This guide shows how to write responsive email templates in the Piko mail language (PML), render them with typed props and send them through the email service.

## Place templates in the emails folder

Email templates live under `emails/` at the project root, or inside `src/emails/` if you use a `src/` layout:

```
emails/
  welcome.pk
  password-reset.pk
  order-confirmation.pk
  layout.pk           # shared header/footer
```

Each `.pk` file is a typed template with its own props struct, and the generator compiles it into Go functions in the same way as it compiles page templates.

## Write a template

A template combines PML markup, a Go script that declares the props and a style block. The following welcome email shows each part:

```piko
<template>
  <pml-container>
    <pml-row>
      <pml-col>
        <pml-img
          src="assets/logo.png"
          width="200px"
          alt="Company logo"
          align="center"
        />
      </pml-col>
    </pml-row>

    <pml-row padding="30px 20px">
      <pml-col>
        <pml-p font-size="20px" align="center">
          Welcome, {{ props.Name }}
        </pml-p>

        <pml-p padding="20px 0">
          Thanks for signing up. Click the button below to activate your account.
        </pml-p>

        <pml-button
          href="{{ props.ActivationURL }}"
          background-color="#6F47EB"
          color="#ffffff"
        >
          Activate account
        </pml-button>
      </pml-col>
    </pml-row>
  </pml-container>
</template>

<script type="application/x-go">
package main

import "piko.sh/piko"

type Props struct {
    Name          string `prop:"name"`
    ActivationURL string `prop:"activation_url"`
}

type Response struct {
    Name          string
    ActivationURL string
}

func Render(r *piko.RequestData, props Props) (Response, piko.Metadata, error) {
    return Response{
        Name:          props.Name,
        ActivationURL: props.ActivationURL,
    }, piko.Metadata{
        Title: "Welcome",
    }, nil
}
</script>

<style>
  .button-hover:hover { background-color: #5936C7 !important; }
  @media only screen and (max-width: 480px) {
    .mobile-hide { display: none !important; }
  }
</style>
```

The premailer processes the `<style>` block. It writes rules that can be inlined onto the matching elements, and places pseudo-classes and `@media` queries in a `<style>` block at the bottom of the `<body>`, where Gmail keeps them.

## Send from an action

To send the email, build it in an action with a builder typed to the template's props, then call `Do`:

```go
package actions

import (
    "piko.sh/piko"
    "piko.sh/piko/wdk/email"
)

type WelcomeProps struct {
    Name          string
    ActivationURL string
}

type SendWelcomeAction struct {
    piko.ActionMetadata
}

func (a *SendWelcomeAction) Call(userID int64) error {
    user, err := loadUser(a.Ctx(), userID)
    if err != nil {
        return err
    }

    builder, err := email.NewTemplatedEmailBuilderFromDefault[WelcomeProps]()
    if err != nil {
        return err
    }

    return builder.
        To(user.Email).
        Subject("Welcome to MyApp").
        Props(WelcomeProps{
            Name:          user.Name,
            ActivationURL: "https://myapp.example.com/activate/" + user.ActivationToken,
        }).
        BodyTemplate("emails/welcome.pk").
        Do(a.Ctx())
}
```

The `[WelcomeProps]` type parameter makes `Props` accept only a `WelcomeProps` value. Keep its fields in step with the template's `Props` struct, because the compiler does not compare the two.

## Register an email provider

The builder sends mail through a provider, so register one when you create the server:

```go
package main

import (
    "context"
    "os"

    "piko.sh/piko"
    "piko.sh/piko/wdk/email/email_provider_smtp"
)

func main() {
    ctx := context.Background()
    smtpProvider, err := email_provider_smtp.NewSMTPProvider(ctx, email_provider_smtp.SMTPProviderArgs{
        Host:      "smtp.example.com",
        Port:      587,
        Username:  "noreply@example.com",
        Password:  os.Getenv("SMTP_PASSWORD"),
        FromEmail: "noreply@example.com",
    })
    if err != nil {
        panic(err)
    }

    ssr := piko.New(
        piko.WithEmailProvider("smtp", smtpProvider),
        piko.WithDefaultEmailProvider("smtp"),
    )
    if err := ssr.Run(piko.RunModeProd); err != nil {
        panic(err)
    }
}
```

To use SES, SendGrid, Mailgun, Postmark, Gmail or Mailchimp Transactional instead, change the registration. Each provider has its own constructor, such as `NewSESProvider` or `NewSendGridProvider`, and its own argument struct, and the [email API reference](../reference/email-api.md) lists them all.

## Group sections with a shared background

When a block of rows needs one background colour without doubled padding, wrap the rows in `pml-container`:

```piko
<pml-container background-color="#f5f5f5" padding="20px">
  <pml-row>
    <pml-col>
      <pml-p font-weight="bold">Your order</pml-p>
    </pml-col>
  </pml-row>
  <pml-row>
    <pml-col>
      <pml-p>Details here.</pml-p>
    </pml-col>
  </pml-row>
</pml-container>
```

## Lay out several columns

When you omit `width`, the columns in a row share its width evenly:

```piko
<pml-row padding="20px">
  <pml-col>
    <pml-img src="assets/product-1.jpg" alt="Product 1" />
    <pml-p font-weight="bold">Product One</pml-p>
    <pml-p color="#666">£29.99</pml-p>
  </pml-col>
  <pml-col>
    <pml-img src="assets/product-2.jpg" alt="Product 2" />
    <pml-p font-weight="bold">Product Two</pml-p>
    <pml-p color="#666">£39.99</pml-p>
  </pml-col>
</pml-row>
```

Below the mobile breakpoint, which is 480 px by default, the columns stack vertically. To keep them side by side on mobile, wrap them in `<pml-no-stack>`.

## Add a hero banner

To place content over a background image, use `pml-hero`:

```piko
<pml-hero
  mode="fixed-height"
  height="300px"
  background-url="assets/hero.jpg"
  background-color="#000000"
  vertical-align="middle"
>
  <pml-p align="center" color="#ffffff" font-size="36px" font-weight="bold">
    Summer sale
  </pml-p>
  <pml-button href="https://example.com/shop" background-color="#ff4444">
    Shop now
  </pml-button>
</pml-hero>
```

The compiler generates an Outlook VML fallback automatically, so the background also appears in the Outlook desktop app.

## Serve sharper images on high-density screens

Add `densities` to the image, and the compiler produces a variant for each density:

```piko
<pml-img
  src="assets/banner.jpg"
  densities="1x 2x"
  width="600px"
  alt="Banner"
/>
```

The compiler generates a `srcset` with 1x and 2x variants, so Apple Mail and recent versions of Gmail show the 2x image on high-density screens, while Outlook falls back to the base `src`.

## Embed images in the message

Piko automatically attaches image assets referenced with `src="assets/..."` to the outgoing email as embedded parts, each with a content ID (CID). While it transforms the PML, the compiler rewrites the `src` of the `<img>` tag to `cid:<generated-id>`. Email clients then never need to fetch the image over HTTPS, which helps deliverability and privacy.

The compiler leaves external URLs (`src="https://..."`) unchanged.

## Add preheader text

The preheader is the short preview text that most clients show next to the subject line. To set it, add a hidden `pml-p` at the top of the email:

```piko
<pml-container>
  <pml-row>
    <pml-col>
      <pml-p css-class="preheader" color="#ffffff" font-size="1px" line-height="1px">
        Your account is now active.
      </pml-p>
    </pml-col>
  </pml-row>
  <!-- rest of the email -->
</pml-container>

<style>
  .preheader { display: none !important; visibility: hidden; opacity: 0; overflow: hidden; }
</style>
```

## Add tracking parameters and theme colours

The premailer replaces every `var()` reference with a concrete value before inlining, because email clients cannot evaluate CSS custom properties. By default it resolves them against the site theme from `WithWebsiteConfig`. The theme key `primary` becomes `var(--g-primary)`, the same name the page CSS uses, so email and web share tokens.

For per-template tweaks such as UTM tracking on every link or a different variable map, start from `email.DefaultPremailerOptions()`, change the fields you need and pass the result to `PremailerOptions`:

```go
opts := email.DefaultPremailerOptions()
opts.LinkQueryParams = map[string]string{
    "utm_source":   "newsletter",
    "utm_campaign": "spring",
}

err = builder.
    To("user@example.com").
    Subject("Spring sale").
    BodyTemplate("emails/sale.pk").
    PremailerOptions(opts).
    Do(ctx)
```

Start from the defaults rather than an empty `email.PremailerOptions{}`. A zero value turns off shorthand expansion and the `!important` handling. Leave `Theme` empty to keep the site theme, or set it to map custom property names (without the leading `--`) to values. The [premailer reference](../reference/premailer.md) documents the full option set.

## Add a plain-text alternative

Every email should include a plain-text version, so set one alongside the HTML template:

```go
builder.
    To(user.Email).
    Subject("Welcome").
    BodyTemplate("emails/welcome.pk").
    BodyPlain("Welcome, " + user.Name + ".\n\nActivate at https://myapp.example.com/activate/" + user.ActivationToken).
    Do(a.Ctx())
```

Some providers derive plain text from the HTML automatically, but writing it yourself gives you control over how quotes, links and lists appear.

## Attach a file

To attach a file, pass its name, MIME type and bytes to `Attachment`:

```go
pdfBytes, err := renderInvoicePDF(a.Ctx(), invoiceID)
if err != nil {
    return err
}

builder.
    Attachment("invoice.pdf", "application/pdf", pdfBytes).
    Do(a.Ctx())
```

To embed an inline image that your HTML references as `cid:logo`, build an `email.Attachment` with `Filename`, `MIMEType`, `Content` and `ContentID`, add it to the `Attachments` of an `email.SendParams`, and send that through the email service's `SendBulk`. Most templates do not need this, because Piko already embeds assets referenced as `src="assets/..."`.

## Preview during development

To check a template with different props while you work, add a `Preview` function to its script block that returns named scenarios. The example uses `strings`, so import it in the script block as well:

```go
func Preview() []piko.PreviewScenario {
    return []piko.PreviewScenario{
        {
            Name: "default",
            Props: Props{
                Name:          "Alice",
                ActivationURL: "https://example.com/activate/xyz",
            },
        },
        {
            Name: "long name",
            Props: Props{
                Name:          strings.Repeat("A", 64),
                ActivationURL: "https://example.com/activate/xyz",
            },
        },
    }
}
```

Start the development server with the dev widget turned on (`piko.WithDevWidget()`), then open the template's scenarios from the widget's preview panel.

## Avoid common pitfalls

Email clients support far less HTML and CSS than browsers, so keep the following limits in mind.

The premailer warns when it sees `display: flex` or `display: grid`, because many email clients ignore them, so lay out content with `pml-row` and `pml-col` instead.

Gmail strips `<style>` blocks from `<head>`, so Piko places the remaining rules in a `<style>` block inside `<body>`, where they survive.

Outlook ignores `max-width` on tables, so the PML row wraps its table in a `<div style="max-width">` container.

Shorthand `margin` is unreliable in Yahoo and Outlook, so the premailer expands it to longhand properties.

Email clients do not support CSS variables, so the build step replaces each variable with its value, and changing a variable after the email is built has no effect.

## See also

The following pages cover email rendering and delivery in more depth:

- [PML components reference](../reference/pml-components.md) for every tag and attribute.
- [Premailer reference](../reference/premailer.md) for the CSS-inlining and validation pipeline.
- [Email API reference](../reference/email-api.md) for the service that sends rendered templates.
- [About email rendering](../explanation/about-email-rendering.md) for the design rationale.
- [Scenario 026: email contact form](../../examples/scenarios/026_email_contact/) for a runnable walk-through.
