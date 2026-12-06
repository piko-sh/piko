---
title: Captcha API
description: Multi-provider captcha verification with normalised scoring.
nav:
  sidebar:
    section: "reference"
    subsection: "services"
    order: 200
---

# Captcha API

Piko's captcha service verifies tokens from Cloudflare Turnstile, Google reCAPTCHA v3, hCaptcha and a built-in HMAC challenge for development. The service normalises provider scores onto a scale from 0.0 to 1.0, so policy code does not need to know which provider produced a token. For the design rationale, see [About captcha](../explanation/about-captcha.md). For task recipes, see [How to protect an action with a captcha](../how-to/captcha.md) and [How to harden a Piko site for production](../how-to/security.md).

## Entry points

The package has two entry points:

```go
func Verify(ctx context.Context, token, remoteIP, action string) error
func GetDefaultService() (ServicePort, error)
```

`Verify` is the usual call site. It looks up the default service, verifies the token and returns a typed error. Piko passes the action label through to providers that support action-based fraud detection, which are reCAPTCHA v3 and Turnstile.

## Types

| Type | Purpose |
|---|---|
| `ServicePort` | Service interface that covers provider selection, rate limiting and score enforcement. |
| `Provider` | Provider interface that each backend adapter implements. |
| `ProviderType` | Enum identifying a provider kind. |
| `VerifyRequest` | Full verification request. The fields are listed below. |
| `VerifyResponse` | Provider response, including the normalised score. The fields are listed below. |
| `ServiceConfig` | Service configuration. The fields are listed below. |
| `CaptchaError` | Typed error that pairs with the error values listed below. |

### Verify-request fields

A `VerifyRequest` holds these fields:

| Field | Type | Purpose |
|---|---|---|
| `Token` | `string` | Captcha response token from the client widget. |
| `RemoteIP` | `string` | Client IP, which Piko forwards to the provider for extra validation. |
| `Action` | `string` | Optional action name for reCAPTCHA v3 and Turnstile, which identifies the form or flow that the token guards. |

### Verify-response fields

A `VerifyResponse` holds these fields:

| Field | Type | Purpose |
|---|---|---|
| `Timestamp` | `time.Time` | When the user solved the challenge. |
| `Score` | `*float64` | Normalised confidence score. `0.0` indicates a likely bot, `1.0` a likely human. The pointer is never nil, because binary providers fill in `1.0` on success and `0.0` on failure. |
| `Action` | `string` | Action that the provider echoes back, which confirms that the token matches the expected action. |
| `Hostname` | `string` | Hostname the provider issued the token for, as the provider reports it. |
| `ErrorCodes` | `[]string` | Provider-specific error codes when verification fails. They are for diagnostics only and are not meant for users. |
| `Success` | `bool` | Whether verification passed. |

### ServiceConfig fields

A `ServiceConfig` holds these fields:

| Field | Type | Default | Purpose |
|---|---|---|---|
| `DefaultScoreThreshold` | `float64` | `0.5` | Minimum score required for score-based providers. Individual actions may override it. |
| `VerifyRateLimit` | `int` | `20` / IP / min | Verification calls per IP per minute. Zero turns the limit off. |
| `ChallengeRateLimit` | `int` | `30` / IP / min | Challenge-token generation calls per IP per minute. Zero turns the limit off. |

The defaults above are Piko's built-in values. `wdk/captcha` does not export a constructor that returns them.

## Provider constants

| Constant | Meaning |
|---|---|
| `ProviderTypeHMACChallenge` | Built-in HMAC challenge, for development only. |
| `ProviderTypeTurnstile` | Cloudflare Turnstile. |
| `ProviderTypeRecaptchaV3` | Google reCAPTCHA v3. |
| `ProviderTypeHCaptcha` | hCaptcha. |

## Score normalisation

Providers report confidence in different ways, so Piko maps them onto a single scale from `0.0` to `1.0`. `VerifyResponse.Score` is a `*float64` that every provider fills in, because the pass-or-fail providers set `1.0` on success and `0.0` on failure instead of leaving the pointer nil. The table shows each provider's mapping:

| Provider | Native signal | Normalised to |
|---|---|---|
| Turnstile | Pass or fail, with no score | `1.0` on success, `0.0` on failure. |
| reCAPTCHA v3 | `0.0-1.0` score | Passed through unchanged. |
| hCaptcha | Pass or fail | `1.0` on success, `0.0` on failure. |
| HMAC challenge | Pass or fail | `1.0` on success, `0.0` on failure. |

Actions read the score through the same `VerifyResponse.Score` field whatever the provider. Score-based policies, which apply to reCAPTCHA v3, compare it against `DefaultScoreThreshold` or an action-specific override.

## Errors

Verification can return `ErrCaptchaDisabled`, `ErrVerificationFailed`,
`ErrTokenMissing`, `ErrTokenExpired`, `ErrProviderUnavailable`,
`ErrProviderMisconfigured` or `ErrScoreBelowThreshold`.

## Providers

Each provider sub-package exposes a `NewProvider` constructor that returns `(captcha.Provider, error)`.

Turnstile, reCAPTCHA v3 and hCaptcha accept these options through
`NewProvider(config Config, options ...Option)`:

| Option | Purpose |
|---|---|
| `WithVerifyTimeout(timeout time.Duration)` | Bounds each verification call, including reading the response. Defaults to 10 seconds. |
| `WithMaxResponseBytes(limit int64)` | Caps the verification response body. Defaults to 64 KiB. A larger response fails with an error wrapping `ErrProviderUnavailable` without truncating the response. |
| `WithTransport(transport http.RoundTripper)` | Sends verification requests through `transport`, for example an egress proxy. Defaults to the standard transport. |

A timeout or body limit of zero or less keeps its default. A nil transport uses the
standard HTTP transport.

### `captcha_provider_turnstile`

The Turnstile provider takes this configuration:

```go
type Config struct {
    SiteKey   string // public key embedded in the widget
    SecretKey string // server-side verification key
}
```

The constructor is `captcha_provider_turnstile.NewProvider(Config, ...Option)`.

### `captcha_provider_recaptcha_v3`

The reCAPTCHA v3 provider takes this configuration:

```go
type Config struct {
    SiteKey      string
    SecretKey    string
    TestKeyScore *float64
}
```

The constructor is `captcha_provider_recaptcha_v3.NewProvider(Config, ...Option)`.

Piko preserves scores from `0.0` to `1.0`, including zero. `TestKeyScore` supplies
the score that Google's test keys leave out. The fallback applies only to
responses from Google's test key hostname. With no applicable fallback, a
successful response without a score returns an error wrapping `ErrScoreMissing`
and `ErrProviderMisconfigured`. `NewProvider` rejects a fallback outside the
inclusive range `0.0` to `1.0` or a fallback of NaN with
`ErrTestKeyScoreOutOfRange`.

### `captcha_provider_hcaptcha`

The hCaptcha provider takes this configuration:

```go
type Config struct {
    SiteKey   string
    SecretKey string
}
```

The constructor is `captcha_provider_hcaptcha.NewProvider(Config, ...Option)`.

### `captcha_provider_hmac_challenge`

The HMAC challenge provider takes this configuration:

```go
type Config struct {
    Clock  clock.Clock   // time source for token generation and TTL checks; defaults to the real system clock when nil
    Secret []byte        // at least 16 bytes
    TTL    time.Duration // defaults to 5 minutes
}
```

The constructor is `captcha_provider_hmac_challenge.NewProvider(Config)`. The provider is deterministic and makes no external calls, so it suits tests and local development, but it is not safe for production.

## Bootstrap options

| Option | Purpose |
|---|---|
| `piko.WithCaptchaProvider(name, provider)` | Registers a provider under `name`. |
| `piko.WithDefaultCaptchaProvider(name)` | Marks the registered provider with `name` as the default. |

## See also

- [How to protect an action with a captcha](../how-to/captcha.md) for wiring Turnstile, integrating with an action, and swapping providers.
- [How to harden a Piko site for production](../how-to/security.md) for the wider rate-limit and CSRF context.
- [About captcha](../explanation/about-captcha.md) for why scores are normalised and how captcha works with other security layers.
- [Scenario 030: CAPTCHA-protected action](../../examples/scenarios/030_captcha/) for a runnable example.
- The source is [`wdk/captcha/`](https://github.com/piko-sh/piko/tree/master/wdk/captcha).
