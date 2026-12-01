---
title: How to set page titles and Open Graph tags
description: Return metadata from Render so pages display correctly in search results and social previews.
nav:
  sidebar:
    section: "how-to"
    subsection: "metadata-seo"
    order: 10
---

# How to set page titles and Open Graph tags

A page's `Render` function returns a `piko.Metadata` value that controls its title, description, canonical URL and social-sharing tags. This guide covers the common fields, and the [metadata reference](../../reference/metadata-fields.md) lists them all.

## Set the title and description

Return the title and description in the `piko.Metadata` value from `Render`:

```go
func Render(r *piko.RequestData, props piko.NoProps) (Response, piko.Metadata, error) {
    return Response{}, piko.Metadata{
        Title:       "About us | MyApp",
        Description: "Learn about our company and mission.",
    }, nil
}
```

Search engines truncate long values and favour distinctive ones, so follow these guidelines:

- Keep titles under 60 characters.
- Keep descriptions between 150 and 160 characters.
- Make both unique per page.
- Front-load primary keywords.

## Set a canonical URL

A canonical URL tells search engines which URL is the authoritative one for a piece of content, which helps when the same page is reachable from several paths:

```go
return Response{}, piko.Metadata{
    Title:        "Deploying Piko",
    CanonicalURL: "https://example.com/docs/deploying-piko",
}, nil
```

## Open Graph tags

Open Graph (OG) tags control how links to the page appear on social media. Add one entry to `OGTags` for each tag:

```go
return Response{}, piko.Metadata{
    Title:       "Deploying Piko",
    Description: "A practical guide to shipping Piko to production.",
    OGTags: []piko.OGTag{
        {Property: "og:type",     Content: "article"},
        {Property: "og:url",      Content: "https://example.com/docs/deploying-piko"},
        {Property: "og:image",    Content: "https://example.com/og-images/deploying-piko.png"},
        {Property: "og:site_name", Content: "MyApp"},
    },
}, nil
```

Piko emits `<meta property="og:..." content="...">` tags in the document head.

## Twitter cards

Use the dedicated `TwitterCards` field, which Piko emits as `<meta name="twitter:..." content="...">` tags in the document head. `MetaTags` also works, but `TwitterCards` is the typed field for these tags:

```go
TwitterCards: []piko.MetaTag{
    {Name: "twitter:card",    Content: "summary_large_image"},
    {Name: "twitter:site",    Content: "@MyApp"},
    {Name: "twitter:creator", Content: "@YourHandle"},
},
```

## Robots directives

Control whether search engines index a page with `RobotsRule`:

```go
piko.Metadata{
    RobotsRule: "noindex,nofollow",
}
```

The common values are `"index,follow"`, `"noindex"`, `"noindex,nofollow"` and `"noarchive"`.

Piko renders the value as `<meta name="robots">` on the page and on the fragment a soft navigation swaps in. It also mirrors the value into the `X-Robots-Tag` response header, so a `HEAD` request and any non-HTML representation carry it too. A value containing `noindex` also drops the page from the sitemap.

To mark a page `noindex` without writing Go, add the `p-noindex` attribute to its `<template>`. That sets `RobotsRule` to `"noindex"` unless the page sets its own rule, so an explicit `RobotsRule` always wins.

To withhold a whole site instead of one page, see [keeping a site out of the index](sitemap-and-robots.md#keep-a-site-out-of-the-index). A `robots.txt` `Disallow` alone does not de-index. It stops the crawl, and a crawler that never fetches the page cannot read its `noindex`.

## Language

Set the document language with `Language`:

```go
piko.Metadata{
    Language: "en-GB",
}
```

Piko applies this as `<html lang="en-GB">`. For multi-locale sites, see the [i18n basic setup guide](../i18n/basic-setup.md).

## Last modified date

`Metadata.LastModified` is a `*time.Time` field. The sitemap builder reads it to populate the `<lastmod>` element for the page in `sitemap.xml`. When the field is `nil`, the builder falls back to the source file's modification time, so most pages need not set it. Set it when the page's freshness differs from the file's modification time, for example on a content-driven page whose real timestamp lives in a database or in front matter:

```go
publishedAt := article.UpdatedAt

return Response{}, piko.Metadata{
    LastModified: &publishedAt,
}, nil
```

Piko does not emit a `Last-Modified` HTTP header or a Schema.org `dateModified` element from the value, so add those yourself if you need them.

## Redirect

To send the browser to another URL, return `ClientRedirect` with a redirect status:

```go
return Response{}, piko.Metadata{
    ClientRedirect: "/new-location",
    RedirectStatus: 301,
}, nil
```

`ServerRedirect` rewrites the response internally without changing the browser URL.

## See also

- [Metadata fields reference](../../reference/metadata-fields.md) for every available field.
- [How to add structured data (Schema.org)](structured-data.md).
- [How to set the i18n routing strategy](../i18n/routing-strategy.md) for `AlternateLinks`.
