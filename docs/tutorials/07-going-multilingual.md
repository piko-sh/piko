---
title: Going multilingual
description: Add English and French to the blog from tutorial 04. Locale files, prefix routing, translated metadata, and locale-scoped content.
nav:
  sidebar:
    section: "tutorials"
    subsection: "learning-path"
    order: 70
---

# Going multilingual

In this tutorial we add French to the blog from [Shipping a real site](04-shipping-a-real-site.md). Visitors reach `/about` in English and `/fr/about` in French, with localised navigation, metadata and post bodies.

<p align="center">
  <img src="../diagrams/tutorial-07-preview.svg"
       alt="Preview of the finished bilingual site: two browser windows side by side. The left shows example.com/about in English with an EN badge, an English heading and English body copy. The right shows example.com/fr/about in French with an FR badge, a French heading and translated body. Each window has a language switcher pointing to the other locale."
       width="500"/>
</p>

Before starting, complete [Shipping a real site](04-shipping-a-real-site.md), because this tutorial translates that blog. The querier and testing tutorials are not prerequisites.

## Step 1: Create global locale files

Strings that appear on every page, such as the navigation labels, live in one JSON file per locale. Create `locales/en.json` at the project root:

```json
{
  "nav": {
    "home": "Home",
    "about": "About",
    "blog": "Blog"
  },
  "footer": {
    "built_with": "Built with Piko."
  },
  "site": {
    "title": "MyBlog",
    "tagline": "Notes on web, code, and coffee."
  },
  "signup": {
    "label": "Get new posts by email",
    "submit": "Subscribe",
    "success": "Subscribed. Thanks for signing up.",
    "invalid_email": "Enter a valid email address."
  }
}
```

Then create `locales/fr.json`:

```json
{
  "nav": {
    "home": "Accueil",
    "about": "À propos",
    "blog": "Blog"
  },
  "footer": {
    "built_with": "Propulsé par Piko."
  },
  "site": {
    "title": "MonBlog",
    "tagline": "Notes sur le web, le code et le café."
  },
  "signup": {
    "label": "Recevoir les nouveaux articles par email",
    "submit": "S'abonner",
    "success": "Inscription réussie. Merci !",
    "invalid_email": "Entrez une adresse email valide."
  }
}
```

Nested JSON keys flatten to dot notation at runtime, so `nav.home` becomes the lookup key.

## Step 2: Declare the locales

Piko needs to know which locales the site supports, and both the server and the generator read that from the website configuration. Add a `Name` and an `I18n` block to the existing `WithWebsiteConfig` call in `baseOptions()` in `internal/piko.go`, keeping the fonts the wizard wrote:

```go
piko.WithWebsiteConfig(piko.WebsiteConfig{
    Name: "MyBlog",
    Fonts: []piko.FontDefinition{
        // keep the fonts the wizard wrote
    },
    I18n: piko.I18nConfig{
        DefaultLocale: "en",
        Strategy:      "prefix_except_default",
        Locales:       []string{"en", "fr"},
    },
}),
```

`Strategy: "prefix_except_default"` maps `/about` to English and `/fr/about` to French. For the other strategies, see [how to choose an i18n routing strategy](../how-to/i18n/routing-strategy.md).

## Step 3: Translate the layout

The layout holds most of the shared text, so we translate it first. Replace the `<template>` and the Go `<script>` in `partials/layout.pk` with the following, and keep its `<style>` block. The new version calls `T()` instead of using fixed strings, and `<piko:a>` rewrites each link for the current locale:

```piko
<template>
  <header class="site-header">
    <piko:a href="/" class="brand">{{ T("site.title") }}</piko:a>
    <nav>
      <piko:a href="/">{{ T("nav.home") }}</piko:a>
      <piko:a href="/about">{{ T("nav.about") }}</piko:a>
      <piko:a href="/blog">{{ T("nav.blog") }}</piko:a>
    </nav>
  </header>

  <main>
    <piko:slot />
  </main>

  <footer>
    <p>{{ T("footer.built_with") }}</p>
    <piko:slot name="footer" />
  </footer>
</template>

<script type="application/x-go">
package main

import "piko.sh/piko"

type Response struct{}

func Render(r *piko.RequestData, props piko.NoProps) (Response, piko.Metadata, error) {
    return Response{}, piko.Metadata{
        Language: r.Locale(),
    }, nil
}
</script>
```

The layout no longer takes props, so remove the `:server.company_name`, `:server.current_page`, `:server.page_title` and `:server.page_description` attributes from the `<piko:partial is="layout">` tags in the pages you built in earlier tutorials, including the scaffolded `pages/index.pk` and `pages/!404.pk`. Otherwise each build warns about unknown props.

The renderer adds `<!DOCTYPE html>`, `<html lang="...">`, `<head>` and `<body>` for you, and fills `<title>` and `<meta name="description">` from the page's `Metadata`. Setting `Metadata.Language` from `r.Locale()` makes the `<html lang>` attribute follow the request locale. Layouts contain only the body markup, so never write the document wrappers by hand.

Reload `/about` and `/fr/about`, and the navigation labels and footer text change.

For the `T` helper and the `piko:a` link rewriting, see the [i18n API reference](../reference/i18n-api.md).

## Step 4: Translate a page from inline i18n

Strings that belong to one page live inline in that page's `<i18n>` block. Two helpers read the translations, and they differ in where they look:

- `T(key)` (template) and `r.T(key)` (Go) walk the global locale files first, then the page's inline `<i18n>` block, and fall back to the literal key. Use `T` for site-wide labels that may also have a page-level override.
- `LT(key)` (template) and `r.LT(key)` (Go) consult only the page's inline `<i18n>` block. Use `LT` for text that belongs to one page and has no place in `locales/*.json`.

Both return a `*Translation` builder. See the [i18n API reference](../reference/i18n-api.md) for every method.

Replace the contents of `pages/about.pk` with:

```piko
<template>
  <piko:partial is="layout">
    <article>
      <h1>{{ LT("heading") }}</h1>
      <p>{{ LT("intro") }}</p>
      <p>{{ LT("body") }}</p>
    </article>
  </piko:partial>
</template>

<script type="application/x-go">
package main

import (
    "piko.sh/piko"
    layout "myapp/partials/layout.pk"
)

type Response struct{}

func Render(r *piko.RequestData, props piko.NoProps) (Response, piko.Metadata, error) {
    return Response{}, piko.Metadata{
        Title:       r.LT("title").String(),
        Description: r.LT("description").String(),
    }, nil
}
</script>

<i18n lang="json">
{
  "en": {
    "title": "About MyBlog",
    "description": "A short history of the blog.",
    "heading": "About MyBlog",
    "intro": "MyBlog is a small, quiet site about web, code, and coffee.",
    "body": "It ships as a single Go binary. The whole system fits in your head."
  },
  "fr": {
    "title": "À propos de MonBlog",
    "description": "Une courte histoire du blog.",
    "heading": "À propos de MonBlog",
    "intro": "MonBlog est un petit site discret sur le web, le code et le café.",
    "body": "Il se déploie comme un binaire Go unique. Tout le système tient dans votre tête."
  }
}
</i18n>
```

Reload `/about` and `/fr/about`, and the heading, intro, body and tab title all switch languages.

For `T`, `LT`, `r.T(...)`, `r.LT(...)` and the `*Translation` builder API, see the [i18n API reference](../reference/i18n-api.md).

## Step 5: Translate strings with variables

Some strings contain values that change, such as a name or a number. We add a welcome line with two variables to the about page. Add this key to the top-level object in `locales/en.json`:

```json
{
  "welcome": "Welcome back, ${name}. You have ${count} new messages."
}
```

Add the French version to the top-level object in `locales/fr.json`:

```json
{
  "welcome": "Bon retour, ${name}. Vous avez ${count} nouveaux messages."
}
```

The about page needs values to fill in, so add two fields to the `Response` in `pages/about.pk` and return them from `Render`:

```go
type Response struct {
    Username     string
    MessageCount int
}

func Render(r *piko.RequestData, props piko.NoProps) (Response, piko.Metadata, error) {
    return Response{Username: "Alice", MessageCount: 3}, piko.Metadata{
        Title:       r.LT("title").String(),
        Description: r.LT("description").String(),
    }, nil
}
```

Then add the welcome line below the body paragraph in the about page's template, binding the variables on the `*Translation` builder:

```piko
<p>
  {{ T("welcome").
       StringVar("name", state.Username).
       IntVar("count", state.MessageCount) }}
</p>
```

Reload `/about` to see "Welcome back, Alice. You have 3 new messages." For the full setter list (`StringVar`, `IntVar`, `FloatVar`, `DecimalVar`, `MoneyVar`, `BigIntVar`, `TimeVar`, `DateTimeVar`) see [how to bind typed variables to translations](../how-to/i18n/variable-binding.md).

For pluralisation, add a key with pipe-separated forms to each locale file and call `.Count(n)` on it:

```json
{
  "messages": "no new messages|one new message|${count} new messages"
}
```

```piko
<p>{{ T("messages").Count(state.MessageCount) }}</p>
```

`Count` selects the right plural variant using Common Locale Data Repository (CLDR) rules. In English and French three forms read as zero, one and other, so a count of `0` shows "no new messages", `1` shows "one new message", and `5` shows "5 new messages". For the order of the forms in each language, see [how to pluralise translations](../how-to/i18n/pluralisation.md).

## Step 6: Localise the blog post content

Each post needs a copy in each language, so move the posts in `content/blog/` into one folder per locale:

```
content/
  blog/
    en/
      hello-world.md
      deployment.md
    fr/
      hello-world.md
      deployment.md
```

Keep the same `slug` in both files so their URLs match after the locale prefix.

The `pages/blog/{slug}.pk` template stays as it was in tutorial 04:

```piko
<template p-collection="blog" p-provider="markdown">
  <piko:partial is="layout">
    <!-- existing post body -->
  </piko:partial>
</template>
```

The post page already sets `Metadata.Title` and `Metadata.Description` from its own `Render`. Add `Language: r.Locale(),` to the `piko.Metadata` it returns, so that the `<html lang>` attribute follows the locale. The layout does not need title or description props, because Piko builds the document `<head>` from the page's metadata.

Visit `/blog/hello-world` and `/fr/blog/hello-world`, and each serves the post body in its own language.

For how the Markdown driver maps folders to locales, see [about collections](../explanation/about-collections.md).

## Step 7: Offer a language switcher

Visitors need a way to change language, so we add a switcher to the layout. The `<piko:a lang="...">` element rewrites a bare path *into* the target locale, but it does not rewrite a path that already carries another locale's prefix. The layout therefore has to work out a "neutral" path before the switcher renders. Update the layout's Go script so that `Render` strips the active locale prefix:

```go
import (
    "strings"

    "piko.sh/piko"
)

type Response struct {
    NeutralPath string
}

func Render(r *piko.RequestData, props piko.NoProps) (Response, piko.Metadata, error) {
    path := r.URL().Path
    if locale := r.Locale(); locale != "" && locale != r.DefaultLocale() {
        path = strings.TrimPrefix(path, "/"+locale)
        if path == "" {
            path = "/"
        }
    }

    return Response{NeutralPath: path}, piko.Metadata{
        Language: r.Locale(),
    }, nil
}
```

Then add the switcher to the footer:

```piko
<nav class="lang-switcher">
  <piko:a :href="state.NeutralPath" lang="en">English</piko:a>
  <piko:a :href="state.NeutralPath" lang="fr">Français</piko:a>
</nav>
```

On both `/about` and `/fr/about`, `state.NeutralPath` is `/about`. With `prefix_except_default`, the English link goes to `/about` and the French link goes to `/fr/about`. Both links work without JavaScript.

For the `lang` attribute and the link rewriting rules, see the [i18n API reference](../reference/i18n-api.md).

## Step 8: Test the localisation

With the dev server running, walk through this checklist:

- Visit `/`. The header reads "MyBlog" and the navigation reads "Home / About / Blog".
- Visit `/fr/`. The header reads "MonBlog" and the navigation reads "Accueil / À propos / Blog".
- Visit `/about`. The page title in the browser tab reads "About MyBlog".
- Visit `/fr/about`. The tab reads "À propos de MonBlog".
- View the page source. The `<html lang>` attribute matches the locale.
- Look at the `<meta name="description">` tag. The text is in the page's language.
- Click "Français" on `/about`. You land on `/fr/about`.
- Visit `/blog/hello-world` and `/fr/blog/hello-world`. Each serves the post body in its own language.

A test can check the same rendering in both languages. The test imports the Go package that the generator writes for the about page, so list `dist/pages/` to find its exact name, as you did for the partial in [tutorial 06](06-testing-what-you-built.md#step-3-write-the-first-component-test):

```bash
ls dist/pages | grep about
# pages_about_a1b2c3d4
```

Then create `pages/about_test.go`, using the printed name as the last segment of the import:

```go
package pages

import (
    "testing"

    "piko.sh/piko"

    about "myapp/dist/pages/pages_about_a1b2c3d4"
)

func TestAbout_Locales(t *testing.T) {
    tester := piko.NewComponentTester(t, about.BuildAST)

    for _, locale := range []string{"en", "fr"} {
        t.Run(locale, func(t *testing.T) {
            req := piko.NewTestRequest("GET", "/about").
                WithLocale(locale).
                Build(t.Context())
            view := tester.Render(req, piko.NoProps{})

            switch locale {
            case "en":
                view.QueryAST("h1").HasText("About MyBlog")
            case "fr":
                view.QueryAST("h1").HasText("À propos de MonBlog")
            }
        })
    }
}
```

Run `go test ./pages/...`, and the test passes for both locales.

## Where to next

When you are ready, continue with one of these:

- Reference: [i18n API reference](../reference/i18n-api.md) for the full `T`, `LT` and `*Translation` API, and the [metadata fields reference](../reference/metadata-fields.md) for `AlternateLinks`.
- Explanation: [About i18n](../explanation/about-i18n.md) for the rationale behind the runtime store and fluent builder.
- How-to: [Choose an i18n routing strategy](../how-to/i18n/routing-strategy.md) for the four strategy options, [add another locale to an existing site](../how-to/i18n/basic-setup.md#add-another-locale-to-an-existing-site), [pluralise translations](../how-to/i18n/pluralisation.md), [bind typed variables](../how-to/i18n/variable-binding.md) and [format dates and times for a locale](../how-to/i18n/date-time-formatting.md).
- Runnable source: [`examples/scenarios/005_blog_with_layout/`](../../examples/scenarios/005_blog_with_layout/) is the closest scenario, so combine it with the i18n configuration from this tutorial.
