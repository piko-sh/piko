---
title: How-to guides
description: Goal-directed recipes for building, running and operating a Piko site, grouped by the job you are doing.
nav:
  sidebar:
    section: "how-to"
    subsection: "overview"
    order: 0
---

# How-to guides

Choose a task below. If you are building your first site, start with the [tutorials](../tutorials/index.md). The [reference](../reference/index.md) lists API options, and the [explanations](../explanation/index.md) cover design choices.

## Routing

- [How to add a static route](routing/basic-routes.md)
- [How to add a dynamic route](routing/dynamic-routes.md)
- [How to add a catch-all route](routing/catch-all-routes.md)
- [How to mount custom HTTP handlers](routing/custom-handlers.md)
- [How to apply middleware to a page](routing/page-middleware.md)
- [How to set a cache policy on a page](routing/cache-policy.md)
- [How to control route priority](routing/route-priority.md)
- [How to serve pages from a URL prefix](routing/base-path.md)

## Templates

- [How to conditionally render elements](templates/conditionals.md)
- [How to loop over data in a template](templates/loops.md)
- [How to memoise keyed rows with p-memo](templates/memoise-keyed-rows.md)
- [How to project content into a partial with slots](templates/slots.md)
- [How to control component attribute merging](templates/attribute-merging.md)
- [How to scope and bridge component CSS](templates/scoped-css.md)
- [How to scope keys with p-context](templates/key-scoping.md)
- [How to build a multi-root partial](templates/multi-root-partial.md)
- [How to control partial refresh behaviour](templates/partial-refresh.md)
- [How to add custom error pages](error-pages.md)

## Partials

- [How to use a layout partial](partials/layout.md)
- [How to nest partials](partials/nested.md)
- [How to pass props to partials](partials/passing-props.md)

## Client components

- [How to add reactive state to a client component](client-components/reactivity.md)
- [How to write a client component in GoScript](client-components/goscript.md)
- [How to handle events in a client component](client-components/events.md)
- [How to use the event bus for cross-component messaging](client-components/event-bus.md)
- [How to share state between client components](client-components/share-state-between-components.md)
- [How to react to slotted children](client-components/watch-slotted-children.md)
- [How to use the built-in component libraries](client-components/use-component-libraries.md)
- [How to configure modals and toasts](modals-and-toasts.md)

## Actions

- [How to handle form submissions with actions](actions/forms.md)
- [How to stream action responses with SSE](actions/streaming-with-sse.md)
- [How to override an action's HTTP method](actions/method-override.md)
- [How to cache action responses](actions/caching.md)
- [How to rate-limit an action](actions/rate-limiting.md)
- [How to set resource limits on an action](actions/resource-limits.md)

## Collections

- [How to build a Markdown-driven page](collections/markdown.md)
- [How to back a collection with a custom data source](collections/custom-providers.md)
- [How to filter, sort and paginate collection items](collections/querying-and-filtering.md)

## Database

- [How to write and run database migrations](database/migrations.md)
- [How to write type-safe database queries](database/queries.md)
- [How to swap database engines](database/swapping-engines.md)
- [How to use ClickHouse with Piko](database/clickhouse.md)
- [How to use TimescaleDB with Piko](database/timescaledb.md)
- [How to plug in a custom database engine](database/custom-engine.md)
- [How to define a binary format with a Periwinkle schema](schemas.md)

## Internationalisation

- [How to add translations to a site](i18n/basic-setup.md)
- [How to enable i18n routing for a page](routing/i18n-page-opt-in.md)
- [How to set the i18n routing strategy](i18n/routing-strategy.md)
- [How to interpolate variables and reference other keys in translations](i18n/template-syntax.md)
- [How to pluralise translations](i18n/pluralisation.md)
- [How to bind typed variables to translations](i18n/variable-binding.md)
- [How to format dates and times for a locale](i18n/date-time-formatting.md)

## Metadata and SEO

- [How to set page titles and Open Graph tags](metadata-seo/title-and-og.md)
- [How to add structured data (Schema.org)](metadata-seo/structured-data.md)
- [How to generate a sitemap and robots.txt](metadata-seo/sitemap-and-robots.md)
- [How to emit hreflang and localised URLs in the sitemap](metadata-seo/multilingual-sitemap.md)

## Services

- [How to cache data](cache.md)
- [How to publish and subscribe to server-side events](events.md)
- [How to encrypt data at rest](encryption.md)
- [How to upload and serve files](file-storage.md)
- [How to transform images](image-processing.md)
- [How to configure asset transformations](assets.md)
- [How to write email templates](email-templates.md)
- [How to generate PDFs](pdf-generation.md)
- [How to wire backend analytics](analytics.md)
- [How to wire frontend analytics (GA4 and GTM)](frontend-analytics.md)
- [How to use LLMs, embeddings, and RAG](llm-and-embeddings.md)
- [How to send out-of-band notifications](notifications.md)
- [How to do financial arithmetic with Decimal and Money](maths.md)

## Application lifecycle

- [How to register a lifecycle component](lifecycle.md)
- [How to run background tasks](background-tasks.md)
- [How to add a custom health probe](health-checks.md)

## Security and secrets

- [How to harden a Piko site for production](security.md)
- [How to load secrets lazily with Secret[T]](secrets.md)
- [How to expand secret placeholders at start-up](deployment/secrets-resolvers.md)
- [How to protect an action with a captcha](captcha.md)

## Testing

- [How to test pages, components, and actions](testing.md)
- [How to write browser tests](browser-testing.md)

## Deployment

- [How to build for production](deployment/production-build.md)
- [How to run canary and rolling deploys](deployment/canary-and-rolling-deploys.md)
- [How to terminate TLS directly](deployment/tls.md)
- [How to set up production logging, metrics and alerts](deployment/monitoring.md)
- [How to troubleshoot a deployment](deployment/troubleshooting.md)

## Observability

- [How to log from actions and pages](observability/logging.md)
- [How to enable the monitoring endpoint for piko tui](observability/enable-monitoring.md)
- [How to configure the watchdog](observability/configure-watchdog.md)
- [How to capture continuous profiles](observability/continuous-profiling.md)
- [How to capture a contention diagnostic](observability/contention-diagnostic.md)
- [How to inspect a running app with piko tui](observability/inspect-with-tui.md)
- [How to set a memory limit automatically](observability/automemorylimit.md)
- [How to profile a Piko application](profiling.md)

## Tooling

- [How to set up the Piko LSP in your editor](lsp-setup.md)
- [How to debug your Piko app with breakpoints](debug-with-breakpoints.md)
- [How to run interpreted mode](interpreted-mode.md)
- [How to compile Piko to WebAssembly](wasm.md)
- [How to verify a release download](verify-a-release.md)
