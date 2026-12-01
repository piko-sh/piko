---
title: How to generate a sitemap and robots.txt
description: Turn on SEO generation so Piko serves a correct sitemap.xml and robots.txt.
nav:
  sidebar:
    section: "how-to"
    subsection: "metadata-seo"
    order: 30
---

# How to generate a sitemap and robots.txt

When you enable `piko.WithSEO`, Piko serves `/sitemap.xml` and `/robots.txt`, generated from your pages and configuration. This guide covers turning generation on and getting the two files right for production, and the [SEO API reference](../../reference/seo-api.md) lists every configuration field.

## Enable SEO generation

Pass `piko.WithSEO` with a sitemap hostname, because Piko activates SEO when you supply the option with a non-empty `Sitemap.Hostname`:

```go
ssr := piko.New(
    piko.WithSEO(piko.SEOConfig{
        Sitemap: piko.SitemapConfig{
            Hostname: "https://example.com",
        },
    }),
)
```

Supplying the option is itself the signal that you want SEO, so a hostname is all you need. Piko then serves `/sitemap.xml`, built from the pages it discovers, and `/robots.txt`. To turn SEO off, leave out `piko.WithSEO` entirely rather than setting `Enabled: false`.

Without `piko.WithSEO`, `/robots.txt` returns 404. Crawlers treat a missing `robots.txt` as permission to crawl everything, so Piko logs this outcome at startup.

## Match the sitemap hostname to the canonical base URL

The sitemap `<loc>` elements use `Sitemap.Hostname`, while the canonical and hreflang links on each page use the website's `canonicalBaseUrl`. If the two origins differ, those URLs disagree and search engines may index the wrong one. Piko warns at startup when you configure both and they differ:

```text
SEO: sitemap hostname and canonical base URL differ; sitemap <loc> and page canonical/hreflang will disagree
```

To fix the warning, set both to the same origin:

```go
ssr := piko.New(
    piko.WithWebsiteConfig(piko.WebsiteConfig{
        CanonicalBaseURL: "https://example.com",
    }),
    piko.WithSEO(piko.SEOConfig{
        Sitemap: piko.SitemapConfig{
            Hostname: "https://example.com",
        },
    }),
)
```

When you set only the sitemap hostname, Piko copies it to `canonicalBaseUrl`, so the simplest correct setup is to configure the hostname once and leave the canonical base URL unset.

## Keep a site out of the index

By default `robots.txt` is permissive, with a site-wide `User-agent: *` and `Allow: /`. Two separate settings withhold a site from search. `NeverIndex` belongs to the project and `PreviewDeployment` belongs to one deploy, and neither implies the other. [About indexability](../../explanation/about-indexability.md) explains why Piko asks you to declare this rather than inferring it from the build.

### An internal app: `NeverIndex`

Use `Robots.NeverIndex` for software that must never appear in a search index anywhere, such as an admin console, a staff back office or an internal tool. It is a property of the project, so it lives in source and travels with every build and every deploy of that build:

```go
piko.WithSEO(piko.SEOConfig{
    Sitemap: piko.SitemapConfig{Hostname: "https://admin.example.com"},
    Robots: piko.RobotsConfig{
        NeverIndex: true,
    },
})
```

Generation bakes a site-wide `Disallow: /` into `robots.txt`, every serving process serves the same block, and responses carry `X-Robots-Tag: noindex, nofollow`. No deploy setting, environment variable or run mode loosens it. The one exception is your own `CustomRules`, because a group that grants a named user agent `Allow: /` still applies to that agent, and a crawler obeys the most specific group that matches it. Piko logs the block so that you can see it in the build output:

```text
SEO: robots.neverIndex is set - robots.txt will block all crawlers
```

### A staging or preview deploy: `PreviewDeployment`

Use `Robots.PreviewDeployment` for a copy of a site that is not the live one. It belongs to the *deploy* rather than the build, because Piko reads it when serving `robots.txt` and never writes it into a stored artefact. You can therefore promote one build to staging and to production and get a different answer in each.

Your application decides which deploy is a preview, for example from an environment variable of its own:

```go
piko.WithSEO(piko.SEOConfig{
    Sitemap: piko.SitemapConfig{Hostname: "https://example.com"},
    Robots: piko.RobotsConfig{
        PreviewDeployment: !strings.EqualFold(os.Getenv("APP_ENV"), "production"),
    },
})
```

Set that variable on the running container, not in the build stage. A value that leaks into a build cannot bake a block, which is deliberate, because a baked block is one that no later deploy can lift.

### Check the result

Piko logs the resolved robots policy of every build, so read the build output to confirm which one applies. Keep in mind that a `Disallow` stops a crawl but does not remove a URL that is already in an index, and that a blocked crawler can never read a `noindex` in the page body. Both settings therefore also send `X-Robots-Tag`, which is the header that keeps a site out of an index.

A `dev` or `dev-i` run always writes a blocking `robots.txt` into its local registry, so a development rebuild cannot leave a permissive file behind, and this never touches a production build.

## Tune caching and contents

`Sitemap.CacheMaxAgeSeconds` is a `*int` that sets the `Cache-Control` max-age, in seconds, for the served `sitemap.xml`, its chunks and `robots.txt`. A `nil` pointer keeps the default of 600 seconds, and a value of `0` disables caching. Other fields on `SitemapConfig` control what the sitemap contains:

```go
piko.WithSEO(piko.SEOConfig{
    Sitemap: piko.SitemapConfig{
        Hostname:              "https://example.com",
        CacheMaxAgeSeconds:    new(0),     // disable caching
        IncludeAuthGatedPages: false,      // default excludes login-gated pages
        GitLastMod:            true,       // derive <lastmod> from git, not file mtime
        DiscoverImages:        new(false), // default is true, which includes images
    },
})
```

Each of these fields has a default that suits most sites:

- `IncludeAuthGatedPages` defaults to `false`, so the sitemap builder excludes pages that declare an `AuthPolicy`. Set it to `true` to include them.
- `GitLastMod` defaults to `false`. Set it to `true` to take a static page's `<lastmod>` from its last git commit date instead of the file modification time.
- `DiscoverImages` is a `*bool`. Leave it `nil` for the default of `true`, where the sitemap builder adds images it finds on pages, or pass `new(false)` to omit them.

> **Note.** Do not mount your own `GET /robots.txt` handler. Piko registers `/robots.txt` and `/sitemap.xml` as exact routes on the main router and mounts the application router beneath them, so your handler never runs and Piko serves the generated file. Configure `Robots` instead of writing the file yourself. [Custom handlers](../routing/custom-handlers.md) shows how to serve other static files and mount raw HTTP handlers.

## See also

- [SEO API reference](../../reference/seo-api.md) for every configuration field.
- [How to build a multilingual sitemap](multilingual-sitemap.md) for hreflang and localised URLs.
- [How to set page titles and Open Graph tags](title-and-og.md).
- [About indexability](../../explanation/about-indexability.md) for why Piko does not infer staging from the build.
