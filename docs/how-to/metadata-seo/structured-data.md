---
title: How to add structured data (Schema.org)
description: Embed JSON-LD blocks for articles, products, events, and organisations.
nav:
  sidebar:
    section: "how-to"
    subsection: "metadata-seo"
    order: 20
---

# How to add structured data (Schema.org)

Structured data describes a page's content to search engines in a machine-readable format. Piko has a typed field for it, `Metadata.StructuredData []string`, and renders each entry as a separate `<script type="application/ld+json">` block in the document head. The renderer drops any entry that is not valid JSON and logs a warning, so a malformed payload cannot break the page.

## Use the typed metadata field

Marshal each Schema.org payload to JSON, then assign the strings to `Metadata.StructuredData`:

```go
import (
    "encoding/json"

    "piko.sh/piko"
)

type Response struct {
    Title string
    Body  string
}

func Render(r *piko.RequestData, props piko.NoProps) (Response, piko.Metadata, error) {
    article, _ := json.Marshal(map[string]any{
        "@context":      "https://schema.org",
        "@type":         "Article",
        "headline":      "Deploying Piko to production",
        "author":        map[string]string{"@type": "Person", "name": "Alice Smith"},
        "datePublished": "2026-01-15",
        "dateModified":  "2026-01-20",
        "publisher":     map[string]any{"@type": "Organization", "name": "MyApp"},
        "image":         "https://example.com/articles/deploying-piko.jpg",
        "description":   "A practical guide to shipping Piko to production.",
    })

    return Response{
            Title: "Deploying Piko to production",
            Body:  "...",
        }, piko.Metadata{
            Title:          "Deploying Piko | MyApp Blog",
            Description:    "A practical guide to shipping Piko to production.",
            StructuredData: []string{string(article)},
        }, nil
}
```

Piko emits each entry in `StructuredData` as its own `<script type="application/ld+json">` block, in order. Pages often carry several entries, for example an `Article` payload alongside a `BreadcrumbList`.

## Product schema

For an e-commerce page, describe the product, its offer and its rating. Here `product` is the record the page loaded:

```go
productJSON, _ := json.Marshal(map[string]any{
    "@context":    "https://schema.org",
    "@type":       "Product",
    "name":        product.Name,
    "description": product.Description,
    "sku":         product.SKU,
    "offers": map[string]any{
        "@type":         "Offer",
        "price":         product.Price,
        "priceCurrency": "GBP",
        "availability":  "https://schema.org/InStock",
    },
    "aggregateRating": map[string]any{
        "@type":       "AggregateRating",
        "ratingValue": product.Rating,
        "reviewCount": product.ReviewCount,
    },
})

return Response{}, piko.Metadata{
    StructuredData: []string{string(productJSON)},
}, nil
```

## Breadcrumb schema

For a navigation trail, list each step with its position:

```go
breadcrumb, _ := json.Marshal(map[string]any{
    "@context": "https://schema.org",
    "@type":    "BreadcrumbList",
    "itemListElement": []map[string]any{
        {"@type": "ListItem", "position": 1, "name": "Home", "item": "https://example.com/"},
        {"@type": "ListItem", "position": 2, "name": "Blog", "item": "https://example.com/blog"},
        {"@type": "ListItem", "position": 3, "name": "Deploying Piko"},
    },
})
```

Combine it with the article payload by putting both strings in the slice:

```go
piko.Metadata{
    StructuredData: []string{string(article), string(breadcrumb)},
}
```

## Organisation schema

Piko reads `StructuredData` only from the page's own `Render` result, so a partial cannot add the payload for you. To emit the same Organisation payload on every page, build it in a shared helper package:

```go
package schema

import "encoding/json"

// Organisation returns the site-wide Organisation payload as JSON-LD.
func Organisation() string {
    payload, _ := json.Marshal(map[string]any{
        "@context": "https://schema.org",
        "@type":    "Organization",
        "name":     "MyApp Limited",
        "url":      "https://example.com",
        "logo":     "https://example.com/logo.png",
        "sameAs": []string{
            "https://twitter.com/MyApp",
            "https://github.com/MyApp",
        },
    })
    return string(payload)
}
```

Then add it to `StructuredData` in each page's `Render`:

```go
piko.Metadata{
    StructuredData: []string{schema.Organisation(), string(article)},
}
```

## Fallback: rendering inside a template

When a page needs to write the JSON-LD block in the template, for example to weave in dynamic state alongside other markup, use `p-html` to inject the payload as raw HTML without escaping:

```piko
<template>
  <script type="application/ld+json" p-html="state.SchemaJSON"></script>
</template>
```

Prefer `Metadata.StructuredData` where you can, because the template approach skips Piko's JSON validation and ordering guarantees. Use it only when the metadata field cannot express what you need.

## Validate before shipping

Search engines ignore missing or malformed properties even when the page renders correctly, so test your JSON-LD with one of these tools before you ship:

- Google's [Rich Results Test](https://search.google.com/test/rich-results).
- [Schema.org validator](https://validator.schema.org).

## See also

- [Metadata fields reference](../../reference/metadata-fields.md).
- [How to set page titles and Open Graph tags](title-and-og.md).
- [Schema.org documentation](https://schema.org/docs/schemas.html) for every available type.
