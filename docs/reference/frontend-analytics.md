---
title: Frontend analytics module
description: Configuration and automatic events emitted by the ModuleAnalytics frontend module.
nav:
  sidebar:
    section: "reference"
    subsection: "frontend"
    order: 10
---

# Frontend analytics module

`piko.ModuleAnalytics` is a built-in frontend module that adds Google Analytics 4 (GA4) and Google Tag Manager (GTM) integration. When enabled, the module tracks page views and routing events automatically and sends custom events from PKC and PK scripts. This page documents the configuration and the events the module emits.

For backend analytics, which covers server-side collectors, `TrackAnalyticsEvent` and action events, see the [analytics API reference](analytics-api.md). The two systems are independent.

## Configuration example

The module is enabled with `WithFrontendModule` and an `AnalyticsConfig`:

```go
ssr := piko.New(
    piko.WithFrontendModule(piko.ModuleAnalytics, piko.AnalyticsConfig{
        TrackingIDs:     []string{"G-XXXXXXXXXX"},
        GTMContainerID:  "GTM-XXXXXXX",
        DebugMode:       false,
        AnonymiseIP:     true,
        DisablePageView: false,
    }),
)
```

## `piko.AnalyticsConfig`

The configuration struct has these fields:

| Field | Type | Default | Purpose |
|---|---|---|---|
| `TrackingIDs` | `[]string` | `nil` | GA4 measurement IDs, for example `"G-XXXXXXXXXX"`. With several IDs, each property receives a copy of every event. |
| `GTMContainerID` | `string` | `""` | GTM container ID, for example `"GTM-XXXXXXX"`. When it is set, the GTM snippet loads and single-page navigation events go to `dataLayer`. |
| `DebugMode` | `bool` | `false` | Logs every dispatched event to the console. |
| `AnonymiseIP` | `bool` | `false` | Enables GA4's IP anonymisation. |
| `DisablePageView` | `bool` | `false` | Turns off automatic page-view tracking. |

When neither `TrackingIDs` nor `GTMContainerID` has a value, the module loads without making any network requests. The two fields can be set together.

## Automatic events

When the module is enabled, it sends the following events. GA4 receives the standard event name through `gtag('event', ...)`, and GTM receives a matching `piko_`-prefixed event through `dataLayer.push`.

| GA4 event | GTM event | When it fires |
|---|---|---|
| `page_view` | `piko_page_view` | On the first page load and on every client-side navigation that happens without a full reload. It does not fire when `DisablePageView` is true. |
| `navigation` | `piko_navigation` | On `navigation:complete` after a successful client-side navigation. It carries `navigation_trigger` and the navigation duration. |
| `exception` | `piko_error` | On `navigation:error` when a client-side navigation fails, and on the runtime `error` hook when a client-side error reaches the catch handler. |
| `server_action` | `piko_action` | After a server action returns a response, whether it succeeded or failed. Its properties include the action name, a success flag and the duration. |
| `modal_view` | `piko_modal_view` | On `modal:open` when a modal becomes visible. Its properties include the modal ID. |

Custom events sent through `piko.analytics.track(name, params)` reach GA4 under `name` and GTM under `piko_<name>`.

## Manual tracking from PKC or PK scripts

`piko.analytics.track(name, params)` is always available in the core runtime. It fires the `analytics:track` hook, which this module sends to GA4 and GTM. Without the module, the call does nothing.

```typescript
piko.analytics.track("button_clicked", {
    button: "checkout",
    plan:   "annual",
});

piko.analytics.track("purchase", {
    transaction_id: order.id,
    value:          order.total,
    currency:       "GBP",
    items:          order.items,
});
```

GA4 receives the event name as given, and GTM receives a matching `piko_<name>` event. The [GA4 event reference](https://developers.google.com/analytics/devguides/collection/ga4/events) documents the full list of GA4 event names and parameters.

## Page-view suppression

`DisablePageView: true` stops the module's automatic `page_view` and `piko_page_view` events. Page views can then be sent by hand through `piko.analytics.track`:

```typescript
piko.analytics.track("page_view", {
    page_path:  window.location.pathname,
    page_title: document.title,
});
```

## Interaction with GTM

When `GTMContainerID` has a value, the module pushes events into the GTM `dataLayer` with the event name prefix `piko_`. The [Automatic events](#automatic-events) table documents the GA4-to-GTM name mapping.

To forward the runtime's lookup failures to your own monitoring as well, use the `diagnostic` hook that the [client components reference](client-components.md#runtime-diagnostics-hook) describes.

## Privacy

`AnonymiseIP` turns GA4's IP anonymisation flag on or off. The module performs no browser fingerprinting beyond what GA4 itself collects, and it does not gate tracking on consent. Cookie-consent flags, such as the `window.gtag` consent state, remain the application's responsibility.

## See also

- [Analytics API reference](analytics-api.md) for backend analytics events and collectors.
- [About analytics](../explanation/about-analytics.md) for why the frontend and backend systems are separate.
- [How to wire backend analytics](../how-to/analytics.md) for backend collector implementation.
- [Scenario 028: analytics ecommerce](../../examples/scenarios/028_analytics_ecommerce/) for a runnable example.
- [Bootstrap options reference](bootstrap-options.md) for `WithFrontendModule`.
