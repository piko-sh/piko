---
title: How to protect an action with a captcha
description: Wire a captcha provider, integrate it with a server action, and swap between Turnstile, reCAPTCHA v3, hCaptcha, and the HMAC dev backend.
nav:
  sidebar:
    section: "how-to"
    subsection: "security"
    order: 30
---

# How to protect an action with a captcha

This guide walks through adding captcha protection to a Piko server action.

## Register a Turnstile provider at bootstrap

Cloudflare Turnstile is a good default, because it shows no visible challenge to most users and does not depend on Google. Register it in `main.go`:

```go
import (
    "log"
    "os"

    "piko.sh/piko"
    "piko.sh/piko/wdk/captcha/captcha_provider_turnstile"
)

func main() {
    provider, err := captcha_provider_turnstile.NewProvider(captcha_provider_turnstile.Config{
        SiteKey:   os.Getenv("TURNSTILE_SITE_KEY"),
        SecretKey: os.Getenv("TURNSTILE_SECRET_KEY"),
    })
    if err != nil {
        log.Fatal(err)
    }

    ssr := piko.New(
        piko.WithCaptchaProvider("turnstile", provider),
        piko.WithDefaultCaptchaProvider("turnstile"),
    )
    // ... ssr.Run(piko.RunModeProd)
}
```

The site key is public, so it goes into the client widget. The secret key stays on the server, and Piko sends it to Turnstile's verify endpoint.

## Call Verify from the action

To check the token, the server action reads it from the input struct and passes it to `captcha.Verify`:

```go
package contact

import (
    "piko.sh/piko"
    "piko.sh/piko/wdk/captcha"
)

type SubmitInput struct {
    Name         string `json:"name"         validate:"required"`
    Email        string `json:"email"        validate:"required,email"`
    Message      string `json:"message"      validate:"required"`
    CaptchaToken string `json:"captchaToken" validate:"required"`
}

type SubmitResponse struct {
    Ticket string `json:"ticket"`
}

type SubmitAction struct {
    piko.ActionMetadata
}

func (a *SubmitAction) Call(input SubmitInput) (SubmitResponse, error) {
    if err := captcha.Verify(a.Ctx(), input.CaptchaToken, a.ClientIP(), "contact_submit"); err != nil {
        return SubmitResponse{}, piko.ValidationField("captchaToken", "Captcha verification failed. Please try again.")
    }

    // ... existing business logic
    return SubmitResponse{Ticket: "T-12345"}, nil
}
```

When verification fails, `captcha.Verify` returns a typed error such as `ErrTokenMissing`, `ErrTokenExpired` or `ErrScoreBelowThreshold`. Turn it into a validation message on the form field with `piko.ValidationField`, as the example does.

The third argument (`"contact_submit"` above) is the action label. Piko compares it with the action that the widget recorded, so a token issued for a different form fails verification.

## Embed the widget on the form

Turnstile provides a small JavaScript widget that produces the token. Load its script once, in a layout partial or directly in the page, and place the widget inside the form:

```piko
<template>
  <script src="https://challenges.cloudflare.com/turnstile/v0/api.js" async defer></script>

  <form id="contact-form" p-on:submit.prevent="handleSubmit($event, $form)">
    <input type="text" name="name" required />
    <input type="email" name="email" required />
    <textarea name="message" required></textarea>

    <div
      class="cf-turnstile"
      :data-sitekey="state.SiteKey"
      data-action="contact_submit"
    ></div>

    <button type="submit">Send</button>
  </form>
</template>

<script type="application/x-go">
package main

import (
    "os"

    "piko.sh/piko"
)

type Response struct {
    SiteKey string
}

func Render(r *piko.RequestData, props piko.NoProps) (Response, piko.Metadata, error) {
    return Response{SiteKey: os.Getenv("TURNSTILE_SITE_KEY")}, piko.Metadata{Title: "Contact"}, nil
}
</script>

<script lang="ts">
async function handleSubmit(event: SubmitEvent, form: FormDataHandle): Promise<void> {
    const token = form.get("cf-turnstile-response");
    if (!token) {
        return;
    }
    form.set("captchaToken", token);
    await action.contact.Submit(form).call();
}
</script>
```

The widget puts its token into a hidden input named `cf-turnstile-response`, and the client script copies that value into the `captchaToken` field that the action expects.

For the built-in flow, where Piko renders the widget and verifies the token for you, see [Let Piko render and verify the captcha](#let-piko-render-and-verify-the-captcha).

## Let Piko render and verify the captcha

Instead of wiring the widget and calling `captcha.Verify` yourself, place a `<piko:captcha>` element in the form and give the action a `CaptchaConfig` method:

```piko
<form p-on:submit.prevent="handleSubmit($event, $form)">
  <input type="email" name="email" required />
  <piko:captcha />
  <button type="submit">Send</button>
</form>
```

```go
func (SubmitAction) CaptchaConfig() *piko.CaptchaConfig {
    return &piko.CaptchaConfig{}
}
```

`<piko:captcha>` renders the widget of the default provider. When the form submits, Piko verifies the token before `Call` runs and then removes it from the arguments, so your input struct needs no token field. To pick a provider, an action name or a score threshold for this action alone, set `Provider`, `Action` or `ScoreThreshold` in the returned `CaptchaConfig`.

If the token must travel under another field name, set the `name` attribute, for example `<piko:captcha name="botCheck" />`. Piko still finds and verifies the token under that name.

With reCAPTCHA v3 you do not need to set an action name, because Piko binds each token to the action the form calls. If you do set the element's `action` attribute, set the same value as `Action` in `CaptchaConfig`, otherwise verification rejects the token. reCAPTCHA allows only letters, digits, `/` and `_` in an action name, so in the reCAPTCHA admin console an action such as `contact.Submit` appears as `contact_Submit`.

## Swap in reCAPTCHA v3

Every provider sits behind the same verify call, so to switch to reCAPTCHA v3 you only replace the provider registration:

```go
import "piko.sh/piko/wdk/captcha/captcha_provider_recaptcha_v3"

recaptcha, err := captcha_provider_recaptcha_v3.NewProvider(captcha_provider_recaptcha_v3.Config{
    SiteKey:   os.Getenv("RECAPTCHA_SITE_KEY"),
    SecretKey: os.Getenv("RECAPTCHA_SECRET_KEY"),
})
// ...
piko.WithCaptchaProvider("recaptcha", recaptcha),
piko.WithDefaultCaptchaProvider("recaptcha"),
```

The widget then loads Google's script, and the action still calls `captcha.Verify`. reCAPTCHA v3 reports a score from `0.0` to `1.0`. Google's test keys return no score, so if you use them, set `TestKeyScore` in the [provider configuration](../reference/captcha-api.md#providers) to supply one.

To use hCaptcha instead, register `captcha_provider_hcaptcha` in the same way.

## Use the HMAC challenge for local development

For tests and local servers, a third-party captcha only gets in the way, so use the built-in HMAC challenge, which is deterministic and makes no network calls:

```go
import "piko.sh/piko/wdk/captcha/captcha_provider_hmac_challenge"

dev, err := captcha_provider_hmac_challenge.NewProvider(captcha_provider_hmac_challenge.Config{
    Secret: []byte(os.Getenv("DEV_CAPTCHA_SECRET")), // at least 16 bytes
    TTL:    5 * time.Minute,
})
// ...
piko.WithCaptchaProvider("hmac", dev),
piko.WithDefaultCaptchaProvider("hmac"),
```

Do not use the HMAC provider in production or on any public endpoint, because it is not designed to stop bots.

## Tune the score threshold

Score-based providers such as reCAPTCHA v3 reject a token whose score falls below a threshold, which defaults to `0.5`. To change it, pass a threshold to `piko.WithCaptcha` at bootstrap:

```go
ssr := piko.New(
    piko.WithCaptcha(piko.CaptchaOptions{ScoreThreshold: 0.7}),
)
```

To change the threshold for one action instead, set `ScoreThreshold` in that action's `CaptchaConfig`. The [captcha API reference](../reference/captcha-api.md) lists the other captcha options.

## Troubleshoot verification failures

When verification fails, start from the error that `captcha.Verify` returns, which is one of `ErrTokenMissing`, `ErrTokenExpired`, `ErrScoreBelowThreshold` or `ErrProviderUnavailable`. The [captcha API reference](../reference/captcha-api.md) lists every error and how to resolve it. If you need the provider's full `VerifyResponse`, for example to log the score, call the captcha service directly instead of `captcha.Verify`.

## See also

The following pages cover captcha and related protections in more depth:

- [Captcha API reference](../reference/captcha-api.md) for the full API surface.
- [About captcha](../explanation/about-captcha.md) for score normalisation, why four providers ship, and composition with rate limiting.
- [How to harden a Piko site for production](security.md) for CSRF protection and rate limiting.
- [Scenario 030: CAPTCHA-protected action](../../examples/scenarios/030_captcha/) for a runnable example.
