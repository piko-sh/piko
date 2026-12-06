---
title: About captcha
description: Score normalisation, the four providers, HMAC as a development fallback, and how captcha works with rate limiting and CSRF.
nav:
  sidebar:
    section: "explanation"
    subsection: "security"
    order: 30
---

# About captcha

Captchas guard forms and actions against automated abuse. Piko ships a small captcha service that sits in front of four providers and converts their different signals into one common form. This page explains why the service hides provider differences, why it ships four providers, and how it fits alongside CSRF protection and rate limiting.

## The one-function API

Application code rarely cares which captcha vendor is in use, because what it wants to know is whether a request came from a human. The API reflects this:

```go
err := captcha.Verify(ctx, token, remoteIP, action)
```

A single call takes the request context, the token, the client IP and an action label, and returns one error.

The call deliberately returns no response value, because most callers treat a captcha as a gate that a request either passes, so the action continues, or fails, so the action rejects it. The service interface exposes the detailed response (score, timestamp, provider hostname) for the rare caller that needs it, but the default path reports the verdict through the error alone.

## Score normalisation as a portability trade

Captcha providers report different signals. Turnstile gives a pass or fail verdict, reCAPTCHA v3 gives a numeric score between 0.0 and 1.0, hCaptcha gives a verdict plus an optional risk score, and the HMAC development provider gives a verdict. Exposing all four formats to application code would force every caller to branch on the provider type.

Piko therefore normalises every provider onto the same scale. `VerifyResponse.Score` is a `*float64` where `nil` means "no signal", `0.0` means "likely bot" and `1.0` means "likely human". A pass or fail verdict maps to `1.0` on success and `0.0` on failure, while a numeric score passes through unchanged. Score-based policies compare against `DefaultScoreThreshold` or an action-specific override, so application code does not depend on any one provider.

The cost of normalisation is that the common format drops some provider-specific detail. An hCaptcha Enterprise response with a risk score and a list of score reasons becomes a single normalised score, without the reasons, in the default API, so callers that need the reasons have to reach past `Verify` into the service layer.

The benefit is that swapping Turnstile for reCAPTCHA v3 is a one-line change at start-up, and every action that verifies a captcha continues to work.

## Why four providers ship

Piko ships Turnstile, reCAPTCHA v3, hCaptcha and an HMAC challenge, and each one serves a distinct need.

**Turnstile** is the practical default, because it runs invisibly in most cases, avoids a Google dependency and has a generous free tier. Cloudflare owns the verification endpoint, which matters to some operators but is acceptable to most.

**reCAPTCHA v3** is the established score-based option. It scores every request between 0.0 and 1.0 and leaves applications to decide what to do with the number, but it brings a Google dependency and needs a privacy statement. Sites already in Google's ecosystem often prefer it, because its risk signals feed the same fraud-detection systems that other Google products use.

**hCaptcha** is the privacy-focused alternative, which collects less user data than reCAPTCHA and presents itself as a drop-in replacement. It still shows a challenge in some cases, so it leans more towards a "classic" captcha than Turnstile's invisible model.

**HMAC challenge** is the fallback for development only. It produces a deterministic token from a shared secret with no external API call, which makes it safe for unit tests, integration tests and local development but unsafe for production, because anyone who learns the secret can generate valid tokens.

Together the four cover the operational range, from privacy-first (hCaptcha) and invisible (Turnstile) to score-based (reCAPTCHA) and development use (HMAC), so a fifth provider is rarely worth its maintenance cost.

## Why HMAC is not production-safe

The property that makes the HMAC provider useful in testing is the same one that makes it dangerous in production. A valid token derives deterministically from the shared secret and the token payload, so an attacker who learns the secret, whether through leaked code, an exposed environment variable or repository scanning, can generate valid tokens without ever running the captcha challenge.

Piko states this warning in the provider's documentation, but the code does not check which environment it runs in. An operator can still run HMAC in production and bear the consequences, because Piko's role is to make the risk clear rather than to overrule the operator.

## Action labels as fraud-detection hints

reCAPTCHA v3 and Turnstile accept an action name alongside the token, which tells the provider which form or flow generated the token. The provider echoes the name back in the verification response, so a mismatch between the claimed action and the echoed one is a strong sign of a replayed token.

When an action opts into captcha verification, Piko passes the action name to its provider. Set `CaptchaConfig.Action` to override that name. A direct call to `captcha.Verify` takes the expected action as its last argument.

## Composition with rate limiting and CSRF

Captcha is one layer of the security stack, and each layer answers a different question. Captcha asks whether the request comes from a human, CSRF protection asks whether it comes from the correct origin, and rate limiting asks whether the client is behaving reasonably over time, so the three layers defend against different threats.

An action opts into captcha checks by implementing `CaptchaProtected` and returning a non-nil `CaptchaConfig`. Piko verifies the token before calling the action. Applications that need to choose when to verify can call `captcha.Verify` directly.

The checks run in a fixed order, so the cheapest defences reject bad requests first:

1. CSRF protection and rate limiting run before anything else.
2. Captcha verification follows, either automatically for a `CaptchaProtected` action or through an early `captcha.Verify` call in the action body, before any database work, so a bot fails cheaply.
3. Business validation runs after the captcha gate.
4. The action does its own work.

Declaring the captcha on the action keeps the cost visible and shows which flows the application gates, because no global setting adds a captcha to every form behind the developer's back.

## When not to reach for a captcha

A captcha costs users time and patience, and only some of that cost buys security while the rest is pure friction. Cheaper defences are therefore worth trying first:

- Server-side validation (rejecting malformed input before it reaches a database).
- Rate limiting (rejecting clients that hit an endpoint too often).
- IP-based heuristics (rejecting known bot networks).
- Honeypot fields (hidden form fields that only bots fill in).

A captcha earns its place when automated abuse gets past these cheaper defences. Paid human solvers (captcha farms) can defeat any captcha given time, though, so a captcha cannot stop a determined adversary on its own.

## Failure modes to expect

Captcha verification can fail in three ways that an application has to plan for, and each one leaves a decision with the application rather than with Piko.

A token can expire when the user leaves the form open for a long time, because widgets issue short-lived tokens, so the application has to decide how to ask the user to verify again.

A score can fall below the threshold when the provider judges the request likely to come from a bot. The user may be on a VPN or using a browser the provider distrusts, or may really be a bot, so a real person can fail. The application chooses between challenging again with a more interactive widget and, for borderline scores, letting the action proceed while flagging it for review.

The provider can be unavailable when its API is down, and then the action must choose between failing open (letting the request through) and failing closed (blocking it). Failing closed is the safer default for high-value actions such as financial transactions, while failing open is acceptable for low-value actions such as a newsletter sign-up. The [captcha how-to](../how-to/captcha.md) covers handling these cases in an action.

## See also

- [Captcha API reference](../reference/captcha-api.md) for the full surface.
- [How to captcha](../how-to/captcha.md) for wiring Turnstile, protecting an action and swapping providers.
- [How to harden a Piko site for production](../how-to/security.md) for CSRF and rate-limit context.
- [Scenario 030: CAPTCHA-protected action](../../examples/scenarios/030_captcha/) for a runnable example.
