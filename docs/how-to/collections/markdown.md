---
title: How to build a Markdown-driven page
description: Read Markdown files with frontmatter, generate routes from them, and render their content.
nav:
  sidebar:
    section: "how-to"
    subsection: "collections"
    order: 10
---

# How to build a Markdown-driven page

This guide shows how to turn a folder of Markdown files into routes, with each file's frontmatter bound to the page's render context.

## Create the content directory

Collections live under `content/`, with one directory per collection:

```
content/
  blog/
    hello-world.md
    second-post.md
```

Each file has YAML frontmatter followed by the Markdown body:

```markdown
---
title: Hello world
slug: hello-world
date: 2026-01-15
author: John Doe
---

# Welcome to my blog

This is the **content** of my first post.
```

The `slug` field becomes the URL segment. If the frontmatter omits `slug`, Piko uses the filename.

## Create the template

Create `pages/blog/{slug}.pk` and declare the collection on its template:

```piko
<template p-collection="blog" p-provider="markdown">
  <article>
    <header>
      <h1 p-text="state.Title"></h1>
      <p class="meta">
        By <span p-text="state.Author"></span> on <span p-text="state.Date"></span>
      </p>
    </header>
    <main>
      <piko:content />
    </main>
  </article>
</template>

<script type="application/x-go">
package main

import "piko.sh/piko"

type Post struct {
    Title  string `json:"title"`
    Slug   string `json:"slug"`
    Date   string `json:"date"`
    Author string `json:"author"`
}

type Response struct {
    Title  string
    Date   string
    Author string
}

func Render(r *piko.RequestData, props piko.NoProps) (Response, piko.Metadata, error) {
    post := piko.GetData[Post](r)

    return Response{
        Title:  post.Title,
        Date:   post.Date,
        Author: post.Author,
    }, piko.Metadata{Title: post.Title + " | Blog"}, nil
}
</script>
```

Piko generates one route per Markdown file at build time:

- `/blog/hello-world`
- `/blog/second-post`

## Render the Markdown body

`<piko:content />` outputs the parsed Markdown body as HTML, so style it with CSS that targets the container element.

## List all posts on an index page

`pages/blog/index.pk` renders the landing page. Use `piko.GetAllCollectionItems` to fetch every item's frontmatter, and then shape it into a typed slice your template can loop over:

```piko
<template>
  <h1>Recent posts</h1>
  <article p-for="(_, post) in state.Posts" p-key="post.Slug">
    <h2><a :href="post.URL" p-text="post.Title"></a></h2>
    <p class="meta">
      By <span p-text="post.Author"></span> on <span p-text="post.Date"></span>
    </p>
  </article>
</template>

<script type="application/x-go">
package main

import (
    "time"

    "piko.sh/piko"
)

type PostSummary struct {
    Title  string
    Slug   string
    URL    string
    Date   string
    Author string
}

type Response struct {
    Posts []PostSummary
}

func Render(r *piko.RequestData, props piko.NoProps) (Response, piko.Metadata, error) {
    items, err := piko.GetAllCollectionItems(r.Context(), "blog")
    if err != nil {
        return Response{}, piko.Metadata{}, err
    }

    posts := make([]PostSummary, 0, len(items))
    for _, item := range items {
        posts = append(posts, PostSummary{
            Title:  stringField(item, "Title"),
            Slug:   stringField(item, "Slug"),
            URL:    stringField(item, "URL"),
            Date:   dateField(item, "date"),
            Author: stringField(item, "author"),
        })
    }

    return Response{Posts: posts}, piko.Metadata{Title: "Blog"}, nil
}

func stringField(item map[string]any, key string) string {
    if value, ok := item[key]; ok {
        if str, ok := value.(string); ok {
            return str
        }
    }
    return ""
}

func dateField(item map[string]any, key string) string {
    if value, ok := item[key].(time.Time); ok {
        return value.Format("2 January 2006")
    }
    return stringField(item, key)
}
</script>
```

`GetAllCollectionItems` returns each item's metadata map without the parsed Markdown body, which keeps the listing page cheap. YAML dates such as `date: 2026-01-15` arrive as `time.Time` and whole numbers as `int64`. See [metadata value types](../../reference/collections-api.md#metadata-value-types).

### Metadata key casing

The standard metadata keys that Piko produces use PascalCase. They are `Title`, `Slug`, `URL`, `Description`, `Tags`, `Draft`, `WordCount`, `ReadingTime`, `Sections`, `CreatedAt`, `UpdatedAt` and `PublishedAt`. Custom frontmatter fields keep their YAML spelling exactly, so if your file says `author:` and `date:`, look them up as `"author"` and `"date"`. One template often reads both kinds, for example `Title` and `author`.

## Sort and filter

Sort and filter the metadata maps with ordinary Go code inside `Render`. This example sorts newest first. A post without a `date` reads as the zero time and sorts last instead of causing a panic:

```go
import (
    "sort"
    "time"
)

sort.Slice(items, func(i, j int) bool {
    first, _ := items[i]["date"].(time.Time)
    second, _ := items[j]["date"].(time.Time)
    return first.After(second)
})
```

For structured filtering with typed operators, see [How to filter, sort and paginate collection items](querying-and-filtering.md).

## Generate a table of contents

To list the current item's headings, pull them out of the Markdown body with `GetSectionsTree`:

```go
sections := piko.GetSectionsTree(r,
    piko.WithMinLevel(2),
    piko.WithMaxLevel(4),
)
```

Each `SectionNode` has `Title`, `Slug`, `Children` and `Level`. Return the tree in your response and render it with nested `p-for` loops, linking each entry to `'#' + section.Slug`, as [Render a table of contents from headings](querying-and-filtering.md#render-a-table-of-contents-from-headings) shows.

## See also

- [Collections API reference](../../reference/collections-api.md) for every function and attribute.
- [About collections](../../explanation/about-collections.md) for why Piko treats content as a typed source.
- [How to filter, sort and paginate collection items](querying-and-filtering.md) for the `Filter` and `SortOption` APIs.
- [How to back a collection with a custom data source](custom-providers.md) for sources other than Markdown.
- [How to add a catch-all route](../routing/catch-all-routes.md) for arbitrary-depth content paths.
- [Scenario 015: markdown blog](../../../examples/scenarios/015_markdown_blog/) for a runnable walkthrough.
