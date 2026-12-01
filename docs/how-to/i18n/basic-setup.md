---
title: How to add translations to a site
description: Create locale files, wire them up, and render translated strings in templates and Render functions.
nav:
  sidebar:
    section: "how-to"
    subsection: "i18n"
    order: 10
---

# How to add translations to a site

This guide walks through adding translations to a Piko project, from creating locale files and configuring the site to rendering translated strings from templates and Go.

## Create locale files

Create one JSON file per locale under `locales/`, which is the directory Piko reads by default. You can change it with `piko.WithI18nSourceDir(...)`:

```text
myapp/
  locales/
    en.json
    fr.json
    de.json
```

Each file maps translation keys to strings. For example, `locales/en.json` might hold:

```json
{
  "greeting": "Hello",
  "farewell": "Goodbye",
  "user": {
    "welcome": "Welcome, ${name}"
  }
}
```

Nested keys flatten to dot notation, so you look up the welcome string as `user.welcome` from both templates and Go.

> **Note:** Piko loads only `.json` files from the directory. The basename (without the extension) is the locale code.

## Configure the site

Pass the i18n configuration through `piko.WithWebsiteConfig` in `func main`, so that Piko knows which locales exist and which one is the default:

```go
ssr := piko.New(
    piko.WithWebsiteConfig(piko.WebsiteConfig{
        Name: "MyApp",
        I18n: piko.I18nConfig{
            DefaultLocale: "en",
            Strategy:      "prefix_except_default",
            Locales:       []string{"en", "fr", "de"},
        },
    }),
)
```

The three fields do the following:

| Field | Purpose |
|---|---|
| `DefaultLocale` | Piko uses this when the URL or host does not pick a specific locale. |
| `Strategy` | Controls how the URL reflects the locale. See [how to set the i18n routing strategy](routing-strategy.md). |
| `Locales` | Supported locale codes. Each code needs a matching `locales/<code>.json` file. |

## Look up translations in templates

Call `T` inside `{{ }}`. It returns a `*Translation`, which renders as a string automatically because it implements `fmt.Stringer`:

```piko
<template>
  <h1>{{ T("greeting") }}</h1>
  <p>{{ T("user.welcome").StringVar("name", state.UserName) }}</p>
</template>
```

`T`, `LT`, `F` and `LF` are available only inside template expressions, so `piko.sh/piko` does not export them as Go functions. In a Go `Render` function, call `r.T` and `r.LT` instead, as the next section shows.

`StringVar` binds a value to the `${name}` placeholder. Each setter takes a specific type, so `IntVar` accepts an `int` and `MoneyVar` accepts a `maths.Money`. [How to bind typed variables to translations](variable-binding.md) lists every setter.

The optional second argument to `T` is a fallback string, which Piko uses when the key is missing in every locale:

```piko
<button>{{ T("button.save", "Save") }}</button>
```

## Look up translations in Go

Call `r.T` (or `r.LT`) from `Render`. Both return a `*Translation`, so finish the chain with `String()` to get a plain string:

```go
type Props struct {
    UserName string `prop:"userName"`
}

func Render(r *piko.RequestData, props Props) (Response, piko.Metadata, error) {
    greeting := r.T("greeting", "Hello").String()

    welcome := r.T("user.welcome").
        StringVar("name", props.UserName).
        String()

    return Response{
        Greeting: greeting,
        Welcome:  welcome,
    }, piko.Metadata{}, nil
}
```

The same builder methods are available from Go and from templates. The only difference is that templates call `String()` for you.

## Component-scoped translations

For strings used only in one `.pk` file, declare them inline in an `<i18n>` block and look them up with `LT`:

```piko
<template>
  <button>{{ LT("button_label") }}</button>
</template>

<i18n lang="json">
{
  "en": { "button_label": "Click me" },
  "fr": { "button_label": "Cliquez ici" }
}
</i18n>
```

`LT` (local translation) looks only in the page's `<i18n>` block, while `T` looks in the global store first and falls back to the local block. Use `LT` when you want to make clear that the string lives in this file.

> **Note:** `<i18n>` blocks honour only `lang="json"`, and Piko ignores other `lang` values such as `yaml` or `json5` without a warning.

## Switch locales in the URL

With `Strategy: "prefix_except_default"`, the same page responds at three URLs:

- `/about` (English, default).
- `/fr/about` (French).
- `/de/about` (German).

Read the active locale with `r.Locale()` and the default locale with `r.DefaultLocale()`.

A page emits multi-locale routes only if it declares `SupportedLocales()` in its Go script block:

```go
func SupportedLocales() []string {
    return []string{"en", "fr", "de"}
}
```

Without it the page produces a single route under the default locale, even when other pages opt in. [How to enable i18n routing for a page](../routing/i18n-page-opt-in.md) covers the details.

## Add another locale to an existing site

To add a third (or fourth) language to a site that already has two, follow these steps:

1. Add the locale code to the `Locales` slice in your `piko.WithWebsiteConfig(piko.WebsiteConfig{I18n: piko.I18nConfig{Locales: ...}})` call.
2. Create `locales/<code>.json` with translations for every key already used by `T(...)` and `LT(...)`.
3. If you use locale-scoped collections, create `content/<collection>/<code>/` and copy each item, translating its body and frontmatter. The slug stays the same so cross-locale links resolve.
4. Redeploy. Every page that already calls `T` or `LT` picks up the new locale with no further code changes.

Missing keys fall back to the default locale, so you can safely roll out a partial translation.

## See also

- [i18n API reference](../../reference/i18n-api.md) for `T`, `LT`, and the `*Translation` surface.
- [About i18n](../../explanation/about-i18n.md) for why locales, fallback chains, and routing work the way they do.
- [How to set the i18n routing strategy](routing-strategy.md).
- [How to interpolate variables and reference other keys in translations](template-syntax.md).
- [How to pluralise translations](pluralisation.md).
- [How to bind typed variables to translations](variable-binding.md).
- [How to format dates and times for a locale](date-time-formatting.md).
- [How to enable i18n routing for a page](../routing/i18n-page-opt-in.md).
- [How to set page titles and Open Graph tags](../metadata-seo/title-and-og.md) for multi-locale SEO.
