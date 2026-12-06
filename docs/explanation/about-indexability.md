---
title: About indexability
description: Why Piko makes you declare whether a site belongs in search, why it cannot infer that from a build mode, and how the project-level and deploy-level settings differ.
nav:
  sidebar:
    section: "explanation"
    subsection: "operations"
    order: 85
---

# About indexability

Whether a site belongs in a search index depends on two separate questions. Piko answers them in two places, because the two answers become available at different times.

The first question is whether the software is ever meant to be public. An admin console, a staff back office or an internal dashboard must stay out of search in every environment. That is a fixed property of the project, which changes only when the project changes, and `Robots.NeverIndex` records it.

The second question is whether a given deploy is the live one. A public marketing site wants search traffic in production and a block on staging, on a pull-request preview and on a demo server. That is a property of the deploy, so two deploys of the same build can disagree, and `Robots.PreviewDeployment` records it.

Neither answer implies the other, so they are separate fields instead of one flag with a mode attached.

## Why Piko does not guess

Piko cannot make the deploy-level decision for you, because the information does not exist yet when the build writes `robots.txt`.

A generate mode such as `generator all` states what to build rather than where the result will run, so it says nothing about deployment. Inferring a deployment anyway, for example by treating every generated build as non-production, would write a site-wide `Disallow: /` into artefacts that ship to live sites. Those sites would then serve a `robots.txt` that advertises a sitemap and forbids fetching it in the same file.

`NeverIndex` therefore lives in source code, where the fact lives. Piko reads `PreviewDeployment` when it serves `robots.txt`, which is the first moment a deploy exists with an environment around it.

## Why the framework does not read your environment variable

Read the deployment setting in your application and pass it to `PreviewDeployment`. This example treats every environment except production as a preview.

```go
piko.WithSEO(piko.SEOConfig{
    Sitemap: piko.SitemapConfig{Hostname: "https://example.com"},
    Robots: piko.RobotsConfig{
        PreviewDeployment: !strings.EqualFold(os.Getenv("PIKO_ENV"), "production"),
    },
})
```

Supply the environment variable when you start the server. Piko reads `PreviewDeployment` when serving `robots.txt`, so the same image can move from staging to production.

## Serving only ever tightens

The server can add a crawl restriction at request time. A block set with `NeverIndex` at build time remains in effect in every deployment.

## Why robots.txt is not a de-indexing tool

A `Disallow` rule asks a crawler not to fetch a URL. It does not remove a URL that is already in the index, and a search engine can still list a URL that other sites link to. A crawler you have blocked never fetches the page, so it never reads a `noindex` directive in the body either.

`NeverIndex` and `PreviewDeployment` also send `X-Robots-Tag: noindex, nofollow`. A crawler must fetch the response to see that header. For individual pages, use `Metadata.RobotsRule` or the `p-noindex` attribute.

## Absence is not a safe default

A site with no SEO configuration serves no `robots.txt`, so `/robots.txt` answers 404. That is the most permissive outcome available, because the robots exclusion standard treats a missing `robots.txt` as permission to crawl everything.

Neither default is safe when nobody notices it, so Piko keeps the simple one and makes it visible. It logs the indexing setting it resolved for every build, including the permissive case, and warns when a configuration produces no artefacts. The default stays permissive so that a forgotten setting cannot remove a live site from search, and the logging stops that default going unnoticed.

## See also

- [How to generate a sitemap and robots.txt](../how-to/metadata-seo/sitemap-and-robots.md) for the settings themselves.
- [SEO API reference](../reference/seo-api.md) for the full truth table.
- [About configuration](about-configuration.md) for why Piko takes its settings as Go options.
