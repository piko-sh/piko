---
title: About analytics
description: The collector interface, the frontend-vs-backend split, enrichment, and privacy trade-offs.
nav:
  sidebar:
    section: "explanation"
    subsection: "operations"
    order: 50
---

# About analytics

Piko records analytics for you, because each page view and each action call becomes a structured event that your registered collectors forward to their destinations. This page explains why the events look the way they do, why the browser and the server report separately, and why Piko fills in some fields before a collector sees them.

## Two channels

Piko has two analytics channels, one on the server and one in the browser. The backend channel runs on the server, where every page request produces one `EventPageView` through the middleware and every action produces one `EventAction`. A backend collector receives the event in Go, enriches it and forwards it to a destination such as GA4, Plausible or a custom warehouse. The frontend channel runs in the browser, where a small client-side module tracks page views in the single-page-app sense (moving between routes without a full reload), JavaScript errors and custom events that the application emits.

The two channels use different event formats and different delivery paths. The browser module sends a small event (a name, parameters and a timestamp) to the providers configured in the browser, while the server builds a full `analytics.Event` for backend collectors. A page load therefore produces one backend event on the server and one frontend event in the browser, and neither channel tries to remove duplicates reported by the other. The server event is authoritative for request-level analytics (response times, error rates and authenticated user identity), while the frontend event is authoritative for user-behaviour analytics (scroll depth, time on page, rage clicks and JavaScript errors).

Splitting the channels keeps each one honest about what it knows. A server-side collector cannot observe scroll depth because the server sees one request. A browser-side collector cannot reliably observe response time because its clock starts after the server has already sent bytes. Giving each channel its own collector interface avoids the pretence that one can do the other's job.

## The collector interface

A backend collector implements the `analytics.Collector` interface from `piko.sh/piko/wdk/analytics`. The interface gives a collector its own lifecycle, so it can batch events, flush them on shutdown and name itself in logs:

```go
type Collector interface {
    Start(ctx context.Context)
    Collect(ctx context.Context, event *analytics.Event) error
    Flush(ctx context.Context) error
    Close(ctx context.Context) error
    Name() string
}
```

Piko does not prescribe how collectors handle batching, retries or credentials. The built-in GA4 and Plausible collectors buffer events in `Collect` and send them when the batch fills or the flush interval passes, retrying failed sends with exponential backoff. The stdout collector works differently, because it writes each event straight to the structured logger as one record, so the output format follows your log sink (text under the default sink, JSON under a JSON sink). A custom collector can choose whichever approach suits its destination.

`Flush` runs during graceful shutdown after the server stops accepting traffic, so any buffered events go out before the process exits. `Close` then releases connections and goroutines after the final flush.

In the browser, application code calls `piko.analytics.track(name, params)`. That call fires an `analytics:track` hook, and the bundled analytics extension listens for it with `pk.hooks.on('analytics:track', ...)` and forwards the event to the configured providers. When the extension is not loaded the call does nothing, so pages can report custom events without depending on a particular analytics provider being present.

## What automatic enrichment adds

A collector does not need to fill every field of `analytics.Event`, because Piko fills in the fields it knows about before the collector runs:

- `ClientIP` from the request, after proxy-aware parsing (which respects `X-Forwarded-For` when the server trusts the proxy).
- `Locale` from the request context.
- `MatchedPattern` from the routing layer, so `/blog/hello-world` appears as `/blog/{slug}`.
- `Hostname` from the request `Host` header.
- `UserID` from an authenticated session, if the application has declared one.

Enrichment respects values the caller sets, so if an action emits an event with `UserID` already filled in, Piko does not overwrite it. Most events therefore get their context for free, while callers who know more can add it themselves.

An action can also promote the automatic page-view event instead of emitting a second one. `SetAnalyticsEventName(ctx, "search.submitted")` renames the page view that the middleware is about to emit, and `AddAnalyticsProperty(ctx, key, value)` attaches extra properties before it goes out. Promotion avoids duplicate events when an action wants to say "this page view is really a search submission".

## Why the property cap

`AddAnalyticsProperty` drops any property past the 64th on an event and logs a warning that names the dropped key. The cap exists because most downstream analytics systems have a similar limit, and because properties are the wrong place for unbounded data. Needing more than 64 properties usually means the data wants a different structure, such as a custom event with its own property set rather than everything piled onto the page view.

## Privacy trade-offs

Analytics and privacy pull in different directions. Piko makes two choices that lean towards privacy and leaves the others to the application.

The first choice is that IP anonymisation belongs to each collector rather than to the middleware, so Piko passes the full client IP on and each collector decides whether to trim it before sending. GA4 has its own IP anonymisation setting. The Plausible collector forwards the IP in an `X-Forwarded-For` header, because Plausible uses it for location and unique-visitor counts. A stdout collector logs whatever Piko passes in. Keeping the choice inside each collector makes each destination's handling of personal data explicit.

The second choice is that the middleware never creates a user identifier, so `UserID` only has a value when the application sets one, usually from an authenticated session. Some collectors still need a visitor key, though. The GA4 collector derives a client ID by hashing the client IP and user agent, which links a visitor's requests for as long as both stay the same, and `WithClientIDFunc` lets you replace that rule.

Piko leaves the remaining choices to the application:

- Whether to set a cookie for user tracking, because Piko does not add one.
- Whether to forward user-agent strings. Each event carries the user agent, and the built-in GA4 and Plausible collectors use it by default, so check the behaviour of each collector you register.
- How to meet region-specific consent rules (GDPR, CCPA). Compliance belongs to the application rather than to Piko, and a common pattern registers the collector conditionally, so that declining consent skips the registration.

## Collector failure is non-fatal

A collector that fails to accept or send an event does not fail the request. Analytics is observability rather than business logic, so losing an event is acceptable in a way that losing an order is not. Piko logs collector errors and carries on, and collectors that need retries implement them internally, as the GA4 collector does.

Analytics counts are therefore a lower bound, because a collector outage drops events. When every record matters, as in a financial audit log, the data belongs in an ordinary service call rather than in analytics.

## Ordering and context

Automatic enrichment depends on the request context, so events emitted from background goroutines outside a request go out without it. A background job that tracks "email sent" has to set `ClientIP` itself or leave it empty.

Within a request, collectors may receive events in a different order from the `TrackAnalyticsEvent` calls, because a worker pool processes events asynchronously. Timestamps with sub-millisecond precision cannot reliably order events from the same request, so when the order matters, the application has to add its own increasing counter as a property.

## When to reach for analytics and when not to

Each of Piko's observability tools answers a different kind of question. Reach for analytics when the question is about aggregate user behaviour, such as which pages get visits, which actions people use and how conversion funnels move, because analytics answers statistical questions about the population.

Reach for tracing (OpenTelemetry spans) when the question is about a specific request, such as which call was slow, which downstream service failed or what the payload looked like, because tracing answers mechanical questions about individual requests.

Reach for structured logging when the question is about an error or an action worth auditing, such as who approved a purchase, which credential failed or what happened at 03:14, because logs answer forensic questions.

Using analytics for forensics fails because of the failure trade-off above, since a dropped event leaves no trace. Using traces or logs for aggregate analysis works, but it costs far more than analytics to store and query.

## See also

- [Analytics API reference](../reference/analytics-api.md) for the backend surface.
- [Frontend analytics reference](../reference/frontend-analytics.md) for the browser-side module.
- [How to analytics](../how-to/analytics.md) for registering collectors, emitting custom events, and batching patterns.
- [Scenario 028: analytics ecommerce](../../examples/scenarios/028_analytics_ecommerce/) for a runnable example.
- [About swappable providers](about-the-hexagonal-architecture.md) for the collector interface in context.
