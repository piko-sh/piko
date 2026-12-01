---
title: How to wire frontend analytics (GA4 and GTM)
description: Enable the analytics frontend module for Google Analytics 4 or Google Tag Manager, adjust the Content Security Policy so the third-party scripts load, and keep your first-party deployment compliant.
nav:
  sidebar:
    section: "how-to"
    subsection: "services"
    order: 125
---

# How to wire frontend analytics (GA4 and GTM)

This guide integrates Google Analytics 4 (GA4) directly, then swaps it for Google Tag Manager (GTM), and shows how to make the Content Security Policy (CSP) accept whichever one you use.

## Pick GA4 direct or GTM

Both integrations use the same Piko frontend module, but their CSP requirements differ a great deal, as the following table shows:

| Integration | When to pick | CSP cost |
|---|---|---|
| `GA4` direct (`TrackingIDs`) | The project only needs Google Analytics 4. No ad tech, no custom tags, no Facebook Pixel. | Small. Add `googletagmanager.com` to `script-src` and the GA4 endpoints to `connect-src`. |
| GTM container (`GTMContainerID`) | Any mix of GA4, Facebook Pixel, Google Ads, custom event tags, or marketing tooling managed by a non-developer. | Large. GTM injects inline event handlers and uses `eval`, so the policy needs `unsafe-inline`, `unsafe-eval`, and a wide host allowlist. |

If you only need GA4, integrate it directly. If the marketing team already manages tags in a GTM account, use GTM and accept the looser CSP. You can use both at once, but that is rarely useful.

## Integrate GA4 on its own

### Enable the module at bootstrap

To load GA4, enable the analytics module with your measurement ID:

```go
ssr := piko.New(
    piko.WithFrontendModule(piko.ModuleAnalytics, piko.AnalyticsConfig{
        TrackingIDs: []string{"G-XXXXXXXXXX"},
        DebugMode:   false,
    }),
)
```

Replace `G-XXXXXXXXXX` with your GA4 Measurement ID. When the slice holds several IDs, the same events go to each property, which helps while you migrate between GA properties.

### Extend the CSP for GA4

GA4's loader lives at `www.googletagmanager.com/gtag/js`, and its event endpoints sit under `*.google-analytics.com` and `*.analytics.google.com`, so extend Piko's default policy to allow them:

```go
piko.WithCSP(func(b *piko.CSPBuilder) {
    b.WithPikoDefaults().
        ScriptSrc(piko.CSPSelf, piko.CSPHost("https://www.googletagmanager.com")).
        ConnectSrc(piko.CSPSelf,
            piko.CSPHost("https://www.google-analytics.com"),
            piko.CSPHost("https://*.google-analytics.com"),
            piko.CSPHost("https://*.analytics.google.com"),
            piko.CSPHost("https://*.googletagmanager.com"),
        )
}),
```

`WithPikoDefaults()` keeps Piko's base policy, which allows no inline or `eval` scripts and restricts `default-src` to the site itself. The `ScriptSrc` and `ConnectSrc` calls add the GA4 hosts on top, so GA4 can load and send events while everything else stays locked down.

### Verify GA4 events are firing

To check that events arrive, turn on debug mode for a while:

```go
piko.AnalyticsConfig{
    TrackingIDs: []string{"G-XXXXXXXXXX"},
    DebugMode:   true,
}
```

Open DebugView in the GA4 console, under **Configure > DebugView**. Then open a page of your site and trigger something that Piko tracks automatically, such as an action or a form submission, and the events appear in DebugView within seconds. Set `DebugMode` back to `false` before you deploy, because debug events clutter DebugView and the real-time reports.

## Integrate through GTM

### Enable the module at bootstrap

To load GTM instead, pass your container ID rather than tracking IDs:

```go
ssr := piko.New(
    piko.WithFrontendModule(piko.ModuleAnalytics, piko.AnalyticsConfig{
        GTMContainerID: "GTM-XXXXXXX",
        DebugMode:      false,
    }),
)
```

Piko's frontend runtime injects the GTM loader and pushes a `dataLayer` event for every page view and action call. The tags a marketer configures in the GTM console, such as GA4, Facebook Pixel, Google Ads or custom events, then fire in response to those events.

### Build the CSP from scratch

GTM needs three permissions that Piko's default policy refuses:

1. **`script-src 'unsafe-inline'`**, because GTM's bootstrap writes inline `<script>` elements that hold the tag configuration.
2. **`script-src 'unsafe-eval'`**, because GTM's built-in tags use `eval` or `new Function(...)` internally.
3. **`script-src-attr 'unsafe-inline'`**, because GTM binds inline event handlers such as `onclick` and `onload` to elements that it adds to the page at runtime.

Because these conflict with `WithPikoDefaults`, build the policy from scratch. The following policy covers a typical deployment that runs GA4, Facebook Pixel and Google Ads through GTM. It allows inline styles and fonts from Google Fonts, inline and `eval` scripts from the tag hosts, inline event handlers, images from any HTTPS host because tracking pixels come from many domains, analytics beacons, and the conversion-linker frames that Google adds for cross-domain tracking:

```go
piko.WithCSP(func(b *piko.CSPBuilder) {
    b.DefaultSrc(piko.CSPSelf).
        StyleSrc(
            piko.CSPSelf,
            piko.CSPUnsafeInline,
            piko.CSPHost("https://fonts.googleapis.com"),
        ).
        ScriptSrc(
            piko.CSPSelf,
            piko.CSPUnsafeInline,
            piko.CSPUnsafeEval,
            piko.CSPHost("https://www.googletagmanager.com"),
            piko.CSPHost("https://tagmanager.google.com"),
            piko.CSPHost("https://connect.facebook.net"),
            piko.CSPHost("https://googleads.g.doubleclick.net"),
            piko.CSPHost("https://www.googleadservices.com"),
        ).
        ScriptSrcAttr(piko.CSPUnsafeInline).
        FontSrc(
            piko.CSPSelf,
            piko.CSPHost("https://fonts.gstatic.com"),
            piko.CSPData,
        ).
        ImgSrc(piko.CSPSelf, piko.CSPData, piko.CSPBlob, piko.CSPHTTPS).
        ConnectSrc(
            piko.CSPSelf,
            piko.CSPHost("https://www.google-analytics.com"),
            piko.CSPHost("https://*.google-analytics.com"),
            piko.CSPHost("https://*.analytics.google.com"),
            piko.CSPHost("https://*.googletagmanager.com"),
            piko.CSPHost("https://www.google.com"),
            piko.CSPHost("https://www.facebook.com"),
            piko.CSPHost("https://*.facebook.com"),
        ).
        FrameSrc(
            piko.CSPSelf,
            piko.CSPHost("https://td.doubleclick.net"),
        )
}),
```

Treat this block as a starting point. Every time a marketer adds a new tag in the GTM console, check the browser console for CSP violations and extend the matching directive.

### Use server-side GTM to reduce third-party exposure

Server-side GTM (sGTM) runs the tag container on a server you control, usually at a first-party subdomain such as `sgtm.example.com`. The browser sends events to your domain, and your sGTM container then forwards them to GA4, Facebook and other destinations. Because of this, your CSP only needs to allow the one subdomain, and you can filter events before they leave your infrastructure. Use the following policy for server-side GTM:

```go
piko.WithCSP(func(b *piko.CSPBuilder) {
    b.DefaultSrc(piko.CSPSelf).
        ScriptSrc(
            piko.CSPSelf,
            piko.CSPUnsafeInline,
            piko.CSPUnsafeEval,
            piko.CSPHost("https://sgtm.example.com"),
        ).
        ScriptSrcAttr(piko.CSPUnsafeInline).
        ConnectSrc(
            piko.CSPSelf,
            piko.CSPHost("https://sgtm.example.com"),
        ).
        FrameSrc(
            piko.CSPSelf,
            piko.CSPHost("https://sgtm.example.com"),
        )
}),
```

Point `GTMContainerID` at the sGTM container, and configure your GTM admin settings to route the loader and beacons through the custom subdomain. [Google's sGTM documentation](https://developers.google.com/tag-platform/tag-manager/server-side) covers the DNS and deployment steps.

## Fix common CSP errors

Three mistakes come up often, and each one shows up as an error in the browser's devtools console:

- **`Refused to execute inline script`** means GTM lacks `script-src 'unsafe-inline'` or `script-src-attr 'unsafe-inline'`. Piko's defaults exclude both, so `WithPikoDefaults()` with extra hosts does not work for GTM, and you need to build the policy from scratch.
- **`Refused to connect to ...`** means a tag configured in GTM is sending a beacon to a domain that is not in `connect-src`. The error names the host, so add it and redeploy.
- **`Refused to load the image ...`** means a tracking pixel comes from a host the policy does not allow. `ImgSrc(piko.CSPSelf, piko.CSPData, piko.CSPBlob, piko.CSPHTTPS)` covers most cases by allowing any HTTPS image, and you can narrow it if your project's policy requires.

After every change, deploy to a staging environment, open devtools and reload the page, because each CSP violation prints in red in the console while the affected feature fails without any other sign.

## Control what the browser sends

`piko.AnalyticsConfig` has two fields that control what the browser sends:

```go
piko.AnalyticsConfig{
    TrackingIDs:     []string{"G-XXXXXXXXXX"},
    AnonymiseIP:     true,  // sets gtag's anonymize_ip flag
    DisablePageView: false, // suppresses the automatic page_view event on every navigation
}
```

`AnonymiseIP` only sets gtag's `anonymize_ip` option, which matters for older Universal Analytics properties. GA4 does not log or store IP addresses and ignores the option, so do not rely on it for GDPR compliance. Set `DisablePageView: true` when you want to send page views yourself, for example one custom event for each logical screen of a single-page app.

The [frontend analytics reference](../reference/frontend-analytics.md) lists every field, including `DebugMode`, and the automatic events `page_view`, `piko_action` and `piko_error`.

## Emit custom events

To send your own event from the browser, call the runtime helper from any PK or PKC template:

```typescript
piko.analytics.track("checkout_started", {
    cart_value: 4999,
    currency: "GBP",
});
```

With a direct integration the event goes to GA4, and with GTM it lands in the `dataLayer`, where marketing tags pick it up.

From a Go action, send the event through the backend collectors instead:

```go
piko.TrackAnalyticsEvent(a.Ctx(), &piko.AnalyticsEvent{
    Type:      piko.EventCustom,
    EventName: "checkout_completed",
})
```

The two channels suit different cases, and [about analytics](../explanation/about-analytics.md) discusses when to use each.

## See also

The following pages cover analytics and CSP in more depth:

- [Frontend analytics reference](../reference/frontend-analytics.md) for every field on `piko.AnalyticsConfig`.
- [Bootstrap options reference](../reference/bootstrap-options.md#content-security-policy) for every CSP helper, including `WithStrictCSP`, `WithRelaxedCSP`, `WithAPICSP`, and `WithCSPString`.
- [How to wire backend analytics](analytics.md) for backend collectors such as Plausible, webhooks and your own.
- [About analytics](../explanation/about-analytics.md) for the design rationale behind the split.
- [Scenario 028: analytics ecommerce](../../examples/scenarios/028_analytics_ecommerce/) for a runnable GA4 example.
