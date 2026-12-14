---
title: Shipping a real site
description: Compose partials, layouts, slots, metadata, and server actions into a complete blog you can deploy.
nav:
  sidebar:
    section: "tutorials"
    subsection: "learning-path"
    order: 40
---

# Shipping a real site

In this tutorial we build a deployable blog. It has a shared layout, post pages written in Markdown with a table of contents, a post index, and a newsletter sign-up form that uses the layout's footer slot. By the end you have a single-binary build that is ready to copy to a server.

<p align="center">
  <img src="../diagrams/tutorial-04-preview.svg"
       alt="Preview of the finished blog site: a browser at example.com/blog/hello-world showing a site header, a two-column layout with a table of contents on the left and post body on the right, a newsletter sign-up box at the bottom, and a footer note confirming the single-binary build is ready to deploy."
       width="500"/>
</p>

Before starting, complete [Your first page](01-your-first-page.md), [Adding interactivity](02-adding-interactivity.md) and [Server actions and forms](03-server-actions-and-forms.md), because this tutorial builds on the same project.

## Step 1: Refresh the layout partial

Replace `partials/layout.pk` with a layout that links to the blog index.

```piko
<template>
    <header class="site-header">
        <piko:a href="/" class="brand">{{ state.CompanyName }}</piko:a>
        <nav>
            <piko:a href="/">Home</piko:a>
            <piko:a href="/about">About</piko:a>
            <piko:a href="/blog">Blog</piko:a>
        </nav>
    </header>

    <main>
        <piko:slot />
    </main>

    <footer>
        <p>Built with Piko.</p>
        <piko:slot name="footer" />
    </footer>
</template>

<script type="application/x-go">
package main

import "piko.sh/piko"

type Props struct {
    CompanyName     string `prop:"company_name" default:"MyBlog"`
    CurrentPage     string `prop:"current_page"`
    PageTitle       string `prop:"page_title"`
    PageDescription string `prop:"page_description"`
}

type Response struct {
    CompanyName     string
    CurrentPage     string
    PageTitle       string
    PageDescription string
}

func Render(r *piko.RequestData, props Props) (Response, piko.Metadata, error) {
    return Response{
        CompanyName:     props.CompanyName,
        CurrentPage:     props.CurrentPage,
        PageTitle:       props.PageTitle,
        PageDescription: props.PageDescription,
    }, piko.Metadata{}, nil
}
</script>

<style>
    body { font-family: system-ui, sans-serif; max-width: 768px; margin: 0 auto; padding: 2rem; }
    .site-header { display: flex; justify-content: space-between; padding-bottom: 1rem; border-bottom: 1px solid #e5e7eb; }
    .brand { font-weight: 700; text-decoration: none; color: inherit; }
    nav { display: flex; gap: 1rem; }
    footer { margin-top: 4rem; padding-top: 1rem; border-top: 1px solid #e5e7eb; color: #6b7280; }
</style>
```

Reload any existing page to see the new header. The props match the ones from tutorial 01, so every earlier page keeps working, and pages that do not pass `company_name` show "MyBlog" as the brand because of the `default` tag.

For slots and nested layouts, see [how to use a layout partial](../how-to/partials/layout.md). For the directive grammar, see the [directives reference](../reference/directives.md).

## Step 2: Create a Markdown collection for posts

Blog posts live as Markdown files under `content/blog/`, and together they form a collection called `blog`. Create `content/blog/hello-world.md`:

```markdown
---
title: Hello, world
slug: hello-world
date: 2026-01-15
author: Alice Smith
description: A short first post to prove the blog works.
---

# Hello, world

This is the first post on the blog. It is written in **Markdown** and rendered by Piko.

## Why a blog?

A blog is a good first real-world Piko project. It exercises routing, collections, layouts, metadata and content rendering without requiring external services.

## What comes next

The next post will cover how Piko renders this very content.
```

Add one or two more posts with the same front matter fields, so that the index in Step 4 has something to sort.

## Step 3: Create the post page

One page file renders every post, because the `p-collection` attribute tells Piko to create a route for each item in the collection. Create `pages/blog/{slug}.pk`:

```piko
<template p-collection="blog" p-provider="markdown">
    <piko:partial is="layout">
        <article>
            <header>
                <h1 p-text="state.Title"></h1>
                <p class="byline">
                    By <span p-text="state.Author"></span> on <span p-text="state.Date"></span>
                </p>
            </header>

            <aside p-if="len(state.TOC) > 0" class="toc">
                <h2>Contents</h2>
                <ol>
                    <li p-for="section in state.TOC" p-key="section.Slug">
                        <a :href="'#' + section.Slug" p-text="section.Title"></a>
                    </li>
                </ol>
            </aside>

            <div class="post-body">
                <piko:content />
            </div>
        </article>
    </piko:partial>
</template>

<script type="application/x-go">
package main

import (
    "piko.sh/piko"
    layout "myapp/partials/layout.pk"
)

type Post struct {
    Title       string `json:"title"`
    Slug        string `json:"slug"`
    Date        string `json:"date"`
    Author      string `json:"author"`
    Description string `json:"description"`
}

type Response struct {
    Title       string
    Slug        string
    Date        string
    Author      string
    Description string
    TOC         []piko.SectionNode
}

func Render(r *piko.RequestData, props piko.NoProps) (Response, piko.Metadata, error) {
    post := piko.GetData[Post](r)
    toc := piko.GetSectionsTree(r, piko.WithMinLevel(2), piko.WithMaxLevel(3))

    return Response{
        Title:       post.Title,
        Slug:        post.Slug,
        Date:        post.Date,
        Author:      post.Author,
        Description: post.Description,
        TOC:         toc,
    }, piko.Metadata{
        Title:        post.Title + " | MyBlog",
        Description:  post.Description,
        CanonicalURL: "https://myblog.example.com/blog/" + post.Slug,
    }, nil
}
</script>

<style>
    .byline { color: #6b7280; font-style: italic; }
    .toc { background: #f9fafb; padding: 1rem; border-radius: 0.5rem; margin: 1.5rem 0; }
    .toc ol { margin: 0; padding-left: 1.5rem; }
    .post-body { line-height: 1.7; }
    .post-body h2 { margin-top: 2rem; }
</style>
```

Run `go run ./cmd/generator/main.go all` and visit `http://localhost:8080/blog/hello-world`. The post title, the byline, a table of contents listing the H2 and H3 headings, and the rendered Markdown body all appear. Each post gets its own URL, taken from the `slug` field in its front matter.

For `GetData`, `GetSectionsTree`, `<piko:content />` and how the Markdown collection creates routes at build time, see the [collections API reference](../reference/collections-api.md) and [about collections](../explanation/about-collections.md). For the `Metadata` fields, see the [metadata fields reference](../reference/metadata-fields.md).

## Step 4: Build the post index

Readers need a page that lists every post, so we create `pages/blog/index.pk`. The listing page reads all the posts with `piko.GetAllCollectionItems`:

```piko
<template>
    <piko:partial is="layout">
        <h1>All posts</h1>
        <article p-for="post in state.Posts" p-key="post.Slug" class="post-summary">
            <h2>
                <a :href="'/blog/' + post.Slug" p-text="post.Title"></a>
            </h2>
            <p class="byline">By {{ post.Author }} on {{ post.Date }}</p>
            <p p-text="post.Description"></p>
        </article>
    </piko:partial>
</template>

<script type="application/x-go">
package main

import (
    "sort"

    "piko.sh/piko"
    layout "myapp/partials/layout.pk"
)

type PostSummary struct {
    Title       string
    Slug        string
    Date        string
    Author      string
    Description string
}

type Response struct {
    Posts []PostSummary
}

func Render(r *piko.RequestData, props piko.NoProps) (Response, piko.Metadata, error) {
    raw, err := piko.GetAllCollectionItems(r.Context(), "blog")
    if err != nil {
        return Response{}, piko.Metadata{}, err
    }

    posts := make([]PostSummary, 0, len(raw))
    for _, item := range raw {
        posts = append(posts, PostSummary{
            Title:       stringOr(item, "title"),
            Slug:        stringOr(item, "slug"),
            Date:        stringOr(item, "date"),
            Author:      stringOr(item, "author"),
            Description: stringOr(item, "description"),
        })
    }

    sort.Slice(posts, func(i, j int) bool {
        return posts[i].Date > posts[j].Date
    })

    return Response{Posts: posts}, piko.Metadata{
        Title:       "Blog",
        Description: "Recent posts from MyBlog.",
    }, nil
}

func stringOr(item map[string]any, key string) string {
    if v, ok := item[key].(string); ok {
        return v
    }
    return ""
}
</script>

<style>
    .post-summary { padding: 1rem 0; border-bottom: 1px solid #f3f4f6; }
    .post-summary:last-child { border-bottom: none; }
    .byline { color: #6b7280; font-size: 0.9rem; }
</style>
```

Visit `http://localhost:8080/blog/`, and the index shows every post with the newest first.

For querying, filtering and pagination, see [how to query and filter collections](../how-to/collections/querying-and-filtering.md).

## Step 5: Add a newsletter sign-up form

Create `actions/newsletter/subscribe.go` to handle newsletter sign-ups.

```go
package newsletter

import (
    "net/mail"

    "piko.sh/piko"
)

type SubscribeInput struct {
    Email string `json:"email" validate:"required,email"`
}

type SubscribeResponse struct {
    OK bool `json:"ok"`
}

type SubscribeAction struct {
    piko.ActionMetadata
}

func (a *SubscribeAction) Call(input SubscribeInput) (SubscribeResponse, error) {
    if _, err := mail.ParseAddress(input.Email); err != nil {
        return SubscribeResponse{}, piko.ValidationField("email", "Enter a valid email address.")
    }

    a.Response().AddHelper("showToast", "Subscribed. Thanks for signing up.", "success")

    return SubscribeResponse{OK: true}, nil
}
```

Run `go run ./cmd/generator/main.go all` so that the generator picks up the new action.

Next, add the form to the layout's footer slot on the post page. In `pages/blog/{slug}.pk`, put the form inside `<piko:partial is="layout">`, after the closing `</article>` tag. The `p-slot="footer"` attribute sends it to the layout's footer instead of the main content:

```piko
<piko:partial is="layout">
    <article>
        <!-- the post content from Step 3 -->
    </article>

    <form p-slot="footer" id="newsletter-form" p-on:submit.prevent="subscribe($event, $form)" class="signup">
        <label>
            Get new posts by email
            <input type="email" name="email" required />
        </label>
        <button type="submit">Subscribe</button>
    </form>
</piko:partial>
```

Then add the following script block at the end of the same file:

```html
<script lang="ts">
async function subscribe(event: SubmitEvent, form: FormDataHandle): Promise<void> {
    await action.newsletter.Subscribe(form).call();
}
</script>
```

You enabled the toasts module in `internal/piko.go` in [tutorial 03](03-server-actions-and-forms.md#step-3-add-field-level-validation-and-a-success-toast), so no bootstrap change is needed.

After `go run ./cmd/generator/main.go all`, reload `/blog/hello-world`. The footer now carries a sign-up form that submits through the action. Submit a valid address and a success toast appears. Submit an invalid one and the field error renders under the input.

For the full list of action lifecycle and form helpers, see the [server actions reference](../reference/server-actions.md).

## Step 6: Add a sitemap

Search engines find a site's pages through a sitemap, so we turn on sitemap and `robots.txt` generation. Add `WithSEO` to the `baseOptions()` slice in `internal/piko.go`, next to the options that are already there:

```go
piko.WithSEO(piko.SEOConfig{
    Sitemap: piko.SitemapConfig{
        Hostname: "https://myblog.example.com",
    },
}),
```

The hostname goes on `Sitemap.Hostname`. `SEOConfig` also has a `Robots` field for `robots.txt` rules, and leaving `WithSEO` out turns generation off.

Once Air has rebuilt the server, visit `/sitemap.xml`, and every collection route appears in the index.

For the full set of SEO settings, see the [bootstrap options reference](../reference/bootstrap-options.md).

## Step 7: Build the production binary

The last step builds one binary that holds the whole site. Run:

```bash
piko build -o myblog
```

`piko build` runs the generator and then compiles the binary with the `piko_embed` build tag, so the manifest, pages and assets are embedded in it. The manual equivalent is `go run ./cmd/generator/main.go all` followed by `go build -tags piko_embed -o myblog ./cmd/main`. Without the tag, the binary reads `dist/` and `.piko/` from disk instead.

The binary is self-contained, so you can copy it to the server and run:

```bash
./myblog prod
```

Put a reverse proxy such as Caddy, nginx or Cloudflare in front of it to handle TLS.

For production builds, monitoring, analytics and CSS tree-shaking, see [how to build for production](../how-to/deployment/production-build.md), [how to add analytics](../how-to/analytics.md) and the [bootstrap options reference](../reference/bootstrap-options.md).

## Where to next

When you are ready, continue with one of these:

- Next tutorials: [Data-backed pages with the querier](05-data-backed-pages.md) adds a real database, and [Going multilingual](07-going-multilingual.md) translates the blog.
- Reference: [Bootstrap options reference](../reference/bootstrap-options.md), [collections API reference](../reference/collections-api.md) and [metadata fields reference](../reference/metadata-fields.md).
- Explanation: [About PK files](../explanation/about-pk-files.md), [About collections](../explanation/about-collections.md) and [About SSR](../explanation/about-ssr.md).
- How-to: [Production build](../how-to/deployment/production-build.md), [TLS](../how-to/deployment/tls.md), [configuration philosophy](../explanation/about-configuration.md) and [layout partials](../how-to/partials/layout.md).
- Runnable source: [`examples/scenarios/005_blog_with_layout/`](../../examples/scenarios/005_blog_with_layout/) and [`examples/scenarios/015_markdown_blog/`](../../examples/scenarios/015_markdown_blog/).
