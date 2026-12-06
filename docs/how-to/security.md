---
title: How to harden a Piko site for production
description: Configure the content security policy, trusted proxies, CSRF protection, rate limiting, TLS and secrets.
nav:
  sidebar:
    section: "how-to"
    subsection: "security"
    order: 10
---

# How to harden a Piko site for production

Piko ships defaults for CSRF protection, rate limiting and the content security policy (CSP). This guide shows how to pick the right policy for a project and how to harden the configuration for production, and the [bootstrap options reference](../reference/bootstrap-options.md) lists every option. In a project created with the Piko wizard, the options in this guide go in `baseOptions` in `internal/piko.go`.

## Pick a CSP preset

The CSP controls which resources a page can load, and Piko offers four presets:

| Option | Use when |
|---|---|
| `piko.WithPikoDefaultCSP()` | A balance of safety and convenience, and the recommended starting point. |
| `piko.WithStrictCSP()` | Production sites with no inline scripts, no `eval`, and a locked-down allow-list. |
| `piko.WithRelaxedCSP()` | Older content that cannot meet the strict rules, while you migrate it. |
| `piko.WithAPICSP()` | API-only deployments with no HTML output, which need only a minimal policy. |

To use a preset, pass it when you create the server:

```go
ssr := piko.New(
    piko.WithStrictCSP(),
)
```

With the strict preset, only scripts and styles that carry the response's token may run. Piko adds the token to the scripts and styles it writes. In your own templates, add `{{ .CSPTokenAttr }}` to inline `<script>` and `<style>` elements, and move `style="..."` attributes into a `<style>` block or a stylesheet, because the preset blocks them. The static page cache is off under this preset, as [How to set a cache policy](routing/cache-policy.md) explains.

## Customise the CSP

For fine-grained control, use `piko.WithCSP(configure)` and build the policy in code:

```go
ssr := piko.New(
    piko.WithCSP(func(b *piko.CSPBuilder) {
        b.ScriptSrc(piko.CSPSelf, piko.CSPHost("cdn.example.com"))
        b.StyleSrc(piko.CSPSelf, piko.CSPUnsafeInline)
        b.ImgSrc(piko.CSPSelf, piko.CSPData, piko.CSPHost("images.example.com"))
        b.ConnectSrc(piko.CSPSelf, piko.CSPHost("api.example.com"))
        b.FrameAncestors(piko.CSPNone)
    }),
)
```

The CSP source helpers cover the common keywords, which are `piko.CSPSelf`, `piko.CSPNone`, `piko.CSPUnsafeInline`, `piko.CSPUnsafeEval`, `piko.CSPData`, `piko.CSPBlob` and `piko.CSPHTTPS`. For explicit hosts and schemes, use `piko.CSPHost("cdn.example.com")` and `piko.CSPScheme("wss:")`. Each source is a value of the named type `Source`, so passing a raw string does not compile.

If you already have a policy string, pass it with `piko.WithCSPString(policy)` instead.

## Report CSP violations

To collect violation reports, define a reporting endpoint with `piko.WithReportingEndpoints` and name it in the policy with `ReportToDirective`, because the browser only reports to an endpoint that the CSP names:

```go
ssr := piko.New(
    piko.WithCSP(func(b *piko.CSPBuilder) {
        b.WithStrictPolicy().ReportToDirective("csp-endpoint")
    }),
    piko.WithReportingEndpoints(
        piko.ReportingEndpoint{Name: "csp-endpoint", URL: "https://reports.example.com/csp"},
    ),
)
```

`WithStrictPolicy()` gives the same policy as `piko.WithStrictCSP()`. The browser then sends a report to the endpoint for every blocked resource. Log the reports, alert on new patterns, and tighten the policy as the noise drops.

## Trust your proxies

If Piko sits behind a reverse proxy such as Caddy, nginx or Cloudflare, tell it which proxies to trust so that `r.ClientIP()` returns the real client address:

```go
ssr := piko.New(
    piko.WithTrustedProxies(
        "10.0.0.0/8",
        "172.16.0.0/12",
        "192.168.0.0/16",
    ),
)
```

For Cloudflare, turn on its dedicated support instead:

```go
ssr := piko.New(
    piko.WithCloudflareEnabled(true),
)
```

Piko then trusts the `CF-Connecting-IP` header as well as the trusted-proxy chain.

## Configure CSRF protection

Piko checks a cross-site request forgery (CSRF) token on every action request. Configure the signing secret and the token lifetime:

```go
ssr := piko.New(
    piko.WithCSRFSecret([]byte(os.Getenv("CSRF_SECRET"))),
    piko.WithCSRFTokenMaxAge(24*time.Hour),
    piko.WithCSRFSecFetchSiteEnforcement(true),
)
```

- `WithCSRFSecret` takes a random 32-byte key, which you generate once and keep in your secret manager.
- `WithCSRFTokenMaxAge` defaults to 30 days, so shorten it for extra safety or lengthen it for long-running single-page sessions.
- `WithCSRFSecFetchSiteEnforcement` adds `Sec-Fetch-Site` header checks on top of the token. Because only modern browsers send this header, leave it on unless you must support older browsers.

## Limit request rates

To protect actions from floods of requests, turn on the built-in rate limiter:

```go
ssr := piko.New(
    piko.WithRateLimitEnabled(true),
)
```

The limiter applies to action requests, and an action can declare its own limits by implementing `piko.RateLimitable`, as the [server actions reference](../reference/server-actions.md) describes.

To enforce one limit across instances, [share rate limiter state](actions/rate-limiting.md#share-limits-across-instances) through a remote cache provider.

## Set the Cross-Origin Resource Policy

The `Cross-Origin-Resource-Policy` header controls which sites may load your images, fonts and other subresources. Set it with `WithCrossOriginResourcePolicy`:

```go
ssr := piko.New(
    piko.WithCrossOriginResourcePolicy("same-origin"),
)
```

The header accepts `"same-site"`, `"same-origin"` or `"cross-origin"`, and most projects want `"same-origin"`.

## Configure TLS and HSTS

To serve HTTPS directly from Piko, configure TLS with your certificate and key:

```go
ssr := piko.New(
    piko.WithTLS(
        piko.WithTLSCertFile("/etc/ssl/cert.pem"),
        piko.WithTLSKeyFile("/etc/ssl/key.pem"),
        piko.WithTLSMinVersion("1.3"),
        piko.WithTLSHotReload(true),
        piko.WithTLSRedirectHTTP(80),
    ),
)
```

HTTP Strict Transport Security (HSTS) tells browsers to use only HTTPS for your site. To send it, turn on `piko.WithForceHTTPS(true)`, and Piko adds `Strict-Transport-Security: max-age=31536000; includeSubDomains` to every response. Change the value through the `StrictTransportSecurity` field of `piko.WithSecurityHeaders(...)`, or set the header at your reverse proxy if it terminates TLS. Most production Piko deployments terminate TLS at a reverse proxy, such as Caddy, nginx or a load balancer, instead of in the Piko process, so choose whichever suits how you operate.

## Keep secrets out of the code

Never embed credentials in source code or in any committed file. Use `Secret[T]` with a resolver, and load the placeholder reference from your environment or secret store, as [How to load secrets lazily with Secret[T]](secrets.md) shows.

## See also

- [Bootstrap options reference: Security](../reference/bootstrap-options.md#security).
- [Server actions reference](../reference/server-actions.md) for per-action rate limiting and captcha protection.
- [How to load secrets lazily with Secret[T]](secrets.md).
- [Scenario 013: TLS and HTTPS](../../examples/scenarios/013_tls_https/) for a runnable TLS setup.
- [How to wire frontend analytics](frontend-analytics.md) for GA4 and GTM CSP recipes that extend the strict baseline.
