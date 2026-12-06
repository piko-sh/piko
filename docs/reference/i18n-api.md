---
title: i18n API
description: Configuration, request accessors, the Translation builder, date and time formatting, template syntax, locale fallback, and the SEO helper.
nav:
  sidebar:
    section: "reference"
    subsection: "runtime"
    order: 50
---

# i18n API

Piko's internationalisation (i18n) API has three parts, which are configuration through `piko.WithWebsiteConfig`, accessors on `*piko.RequestData` and the `*Translation` fluent builder. Piko derives the search-engine optimisation (SEO) head, meaning the canonical URL and `hreflang` alternates, automatically, as described below. Translations come from JSON files at `locales/<locale>.json` and from per-page `<i18n>` blocks. For task recipes, see the [basic set-up how-to](../how-to/i18n/basic-setup.md), the [routing strategy how-to](../how-to/i18n/routing-strategy.md) and the [pluralisation how-to](../how-to/i18n/pluralisation.md). For the design reasoning, see [About i18n](../explanation/about-i18n.md).

## Configuration

The website configuration holds the i18n settings.

### `piko.I18nConfig`

The struct has three fields:

```go
type I18nConfig struct {
    DefaultLocale string   `json:"defaultLocale"`
    Strategy      string   `json:"strategy"`
    Locales       []string `json:"locales"`
}
```

Its fields hold these values:

| Field | Type | Purpose |
|---|---|---|
| `DefaultLocale` | `string` | Locale served when no other selection applies, for example `"en"`. |
| `Strategy` | `string` | URL strategy, which is one of the values below. |
| `Locales` | `[]string` | Every supported locale code. Each code needs a matching `locales/<code>.json` file. An empty slice turns i18n off. |

The configuration is passed through `WithWebsiteConfig`:

```go
ssr := piko.New(
    piko.WithWebsiteConfig(piko.WebsiteConfig{
        I18n: piko.I18nConfig{
            DefaultLocale: "en",
            Strategy:      "prefix_except_default",
            Locales:       []string{"en", "fr", "de"},
        },
    }),
)
```

### Strategy values

`Strategy` is a string with four valid values, and any other value fails validation:

| Value | Behaviour |
|---|---|
| `"query-only"` | The default. Each page has a single path, and the locale comes from a query parameter or from detection (`/about?lang=fr`). |
| `"prefix"` | Every locale carries a prefix, including the default (`/en/about`, `/fr/about`). |
| `"prefix_except_default"` | The default locale has no prefix, and other locales carry one (`/about`, `/fr/about`). |
| `"disabled"` | Turns locale routing off, so every locale shares the bare route. |

Leaving `Locales` empty, or omitting it, also turns i18n routing off.

> **Note:** Piko exports no `piko.StrategyPrefix*` constants, so code passes the string literal, such as `"prefix_except_default"` or `"query-only"`.

### Per-page opt-in

A page enables multi-locale routing by declaring a `SupportedLocales` function in its `<script type="application/x-go">` block:

```go
func SupportedLocales() []string {
    return []string{"en", "fr", "de"}
}
```

Without `SupportedLocales`, the page produces a single route under the default locale, even when other pages opt in. The router reads the list at build time.

## Request accessors

These methods on `*piko.RequestData` are available in template expressions, where the `r.` prefix is implicit, and in `Render()`:

| Method | Returns | Purpose |
|---|---|---|
| `r.Locale()` | `string` | Active locale for the request, for example `"en-GB"`. |
| `r.DefaultLocale()` | `string` | Configured default locale. |
| `r.T(key, fallbacks...)` | `*Translation` | Looks up `key` in the global store first, then in the per-page `<i18n>` block. Fallbacks are tried in order. |
| `r.LT(key, fallbacks...)` | `*Translation` | Looks up `key` only in the per-page `<i18n>` block. Fallbacks are tried in order. |
| `r.LF(value)` | `*FormatBuilder` | Wraps a value for locale-aware formatting outside a translation. |

Inside templates, the `T` and `LT` shortcuts call `r.T` and `r.LT`:

```piko
<h1>{{ T("nav.home") }}</h1>
<p>{{ LT("page.heading") }}</p>
```

### Fallback arguments

`T` and `LT` have the signature `T(keyAndFallbacks ...string) *Translation`. The first argument is the key, and every later argument is a fallback that the runtime tries in order if the lookup chain fails. A call may supply several fallbacks:

```go
r.T("button.save", "Save")
r.T("page.subtitle", "page.heading", "Welcome")
```

The first non-empty result wins, and the literal key is the final fallback if every earlier fallback also resolves empty.

### `T` versus `LT`

`r.T(key)` walks the global store first and falls back to the page's local store. It suits translations that come from `locales/*.json` and that a page may override locally.

`r.LT(key)` only ever consults the local store. It suits a string that lives in the PK file's own `<i18n>` block, where a global key of the same name must not shadow it.

## The translation builder

`r.T(...)` and `r.LT(...)` return a `*Translation` (alias `piko.Translation`). The builder is mutable, fluent and pooled, and every setter returns the same `*Translation`, so calls chain.

`String()` ends the chain and renders the text. The `*Translation` also implements `fmt.Stringer`, so template expressions render it implicitly:

```piko
{{ T("greeting").StringVar("name", state.User) }}
```

### Variable setters

| Method | Signature | Locale-aware? | Purpose |
|---|---|---|---|
| `StringVar(name, value string)` | `(string, string) *Translation` | No | Binds a string. |
| `IntVar(name string, value int)` | `(string, int) *Translation` | No | Binds a Go `int`. |
| `FloatVar(name string, value float64)` | `(string, float64) *Translation` | Yes | Binds a `float64`, and the locale picks the decimal separator and thousands grouping. |
| `DecimalVar(name string, value maths.Decimal)` | `(string, maths.Decimal) *Translation` | Yes | Binds an arbitrary-precision decimal from `piko.sh/piko/wdk/maths`. |
| `MoneyVar(name string, value maths.Money)` | `(string, maths.Money) *Translation` | Yes | Binds a money value, and the locale picks the currency-symbol position, separators and digit grouping. |
| `BigIntVar(name string, value maths.BigInt)` | `(string, maths.BigInt) *Translation` | Yes | Binds an arbitrary-precision integer with locale grouping. |
| `TimeVar(name string, value time.Time)` | `(string, time.Time) *Translation` | Yes | Binds a `time.Time` with the medium date-time style for the locale. |
| `DateTimeVar(name string, value DateTime)` | `(string, DateTime) *Translation` | Yes | Binds a date or time with an explicit style. See [Date and time formatting](#date-and-time-formatting). |
| `Var(name string, value any)` | `(string, any) *Translation` | No | Binds any value, using `fmt.Stringer` when it is implemented and `%v` otherwise. |

### Pluralisation

This method selects the plural form:

| Method | Signature | Purpose |
|---|---|---|
| `Count(n int)` | `(int) *Translation` | Sets the count used for Common Locale Data Repository (CLDR) plural form selection. Auto-binds `${count}`. |

```go
r.T("cart.items").Count(5).String()
// "5 items" with "one item|${count} items" in en
```

See [How to pluralise translations](../how-to/i18n/pluralisation.md) for the pipe-separated form syntax and per-language rule sets.

### Locale

This method sets the locale for plural rules:

| Method | Signature | Purpose |
|---|---|---|
| `WithLocale(code string)` | `(string) *Translation` | Sets the locale whose plural rules `Count` uses. |

### Terminus

| Method | Signature | Purpose |
|---|---|---|
| `String()` | `() string` | Resolves the key, selects the plural form, renders the template parts and returns the string. It releases the builder back to the pool. |
| `Release()` | `()` | Returns the builder to the pool without rendering. |

The `*Translation` is also `fmt.Stringer`, so passing it directly into a template expression invokes `String()` implicitly.

### Lifecycle

Piko pools the builder. Calling `String()`, directly or through `fmt.Stringer`, releases the builder, as does `Release()`, so a `*Translation` must not be kept after the render that produced it.

## Date and time formatting

Two builders cover locale-aware date and time formatting from user code, `TimeVar` on a `*Translation` and `r.LF(value)` for standalone formatting.

### `TimeVar`

Embeds a `time.Time` inside a translation with the medium style for the active locale:

```go
r.T("event.starts").TimeVar("at", record.StartsAt)
```

A different style comes from formatting outside the translation with `LF` and binding the result with `StringVar`:

```go
formatted := r.LF(record.StartsAt).Long().DateOnly().String()
r.T("event.starts").StringVar("at", formatted)
```

### `LF` (format builder)

`r.LF(value)` returns a `*FormatBuilder` for inline locale-aware formatting, and the bare `LF` and `F` helpers are also available in templates. The builder accepts `time.Time`, `int*`, `uint*`, `float32`, `float64`, `string`, `bool`, `maths.Decimal`, `maths.BigInt`, `maths.Money` and `time.Duration`.

Each style method returns the same builder for chaining:

| Method | Style | Date example (`en-GB`) | Time example |
|---|---|---|---|
| `Short()` | Compact | `02/01/2006` | `15:04` |
| `Medium()` | Default | `2 Jan 2026` | `15:04:05` |
| `Long()` | Explicit | `2 January 2026` | `15:04:05 GMT` |
| `Full()` | Most verbose | `Monday, 2 January 2026` | `15:04:05 GMT` |
| `DateOnly()` | Renders only the date. | | |
| `TimeOnly()` | Renders only the time. | | |
| `UTC()` | Converts to UTC before formatting. | | |
| `Precision(n)` | Sets decimal precision for numeric values. | | |
| `Locale(code)` | Overrides the active locale for this builder only. | | |

`String()` ends the chain, and templates can rely on `fmt.Stringer` instead.

Use `TimeVar` or format a value with `LF` in application code. The `DateTime` argument to `DateTimeVar` is internal to Piko.

## Translation sources

Translations come from global JSON files and from per-page blocks.

### Global JSON files

Each locale has one file at `locales/<locale>.json`, and the runtime ignores files outside this directory. The file's base name is the locale code, so `en.json` becomes `en`:

```json
{
  "nav": {
    "home": "Home",
    "about": "About"
  },
  "items": "no items|one item|${count} items"
}
```

Nested objects flatten to dot-separated keys, so `nav.home` is the lookup key for `"Home"`.

### Per-page `<i18n>` blocks

A `.pk` file declares page-scoped translations in an `<i18n>` block:

```html
<i18n lang="json">
{
  "en": { "heading": "Welcome" },
  "fr": { "heading": "Bienvenue" }
}
</i18n>
```

A file may contain several `<i18n>` blocks, and the compiler merges them.

> **Note:** The compiler honours only `lang="json"` and silently skips blocks declared with any other `lang` attribute.

The block's top-level keys are locale codes, and each locale's value has the same nested-key structure as a global file.

## Template-string syntax

Translation values support three constructs.

### Variable interpolation

`${expression}` evaluates a Piko expression at render time. The expression sees variables bound through the `*Var` setters and the implicit `count` from `Count(n)`, as in these values:

```json
{
  "greeting": "Hello, ${name}!",
  "summary": "${user} has ${count} items"
}
```

Expressions accept operators and property access, such as `${user.firstName}` and `${count + 1}`.

### Linked-message references

`@key.path` embeds another translation. The runtime resolves the reference against the same locale and store and passes all bound variables through:

```json
{
  "common": {
    "appName": "MyApp"
  },
  "welcome": "Welcome to @common.appName, ${name}!"
}
```

The runtime caps recursion at depth 10 to break cycles.

### Backslash escaping

`\$` and `\@` produce literal `$` and `@` characters:

```json
{
  "email": "support\\@example.com",
  "price": "\\${amount}"
}
```

The double backslash is JSON's escape, so the parser sees `\@` and `\$`.

## Pluralisation

Translation values may carry plural forms separated by pipes:

```json
{
  "items": "no items|one item|${count} items"
}
```

`Count(n)` selects the form for the active locale. CLDR rules cover six categories (`zero`, `one`, `two`, `few`, `many` and `other`), and the order of the forms follows the rule set for each locale family.

The number of forms decides how Piko reads them.

| Forms | `ru`, `uk`, `be`, `sr`, `hr`, `bs`, `pl` and `ar` | All other locales (English, German, French, Czech, Japanese and so on) |
|---|---|---|
| 2 | `one`, then everything else | `one`, then everything else |
| 3 | `one` (Arabic also `zero`), `few`, then everything else | a count of exactly `0`, then `one`, then everything else |
| 6 | `zero`, `one`, `two`, `few`, `many`, `other` | `zero`, `one`, `two`, `few`, `many`, `other` |

With the example above, English renders `Count(0)` as "no items", `Count(1)` as "one item" and `Count(5)` as "5 items". See [How to pluralise translations](../how-to/i18n/pluralisation.md) for ordering tables.

A literal pipe inside a form is written as `||`.

## Locale fallback chain

When `r.T(key)` or `r.LT(key)` resolves, the lookup walks through these steps in order:

1. The exact requested locale (for example `en-GB`).
2. The base language (for example `en`).
3. `DefaultLocale` from `I18nConfig`.
4. Each fallback argument passed to `T` or `LT`, in order.
5. The literal key.

`r.T(key)` consults the global store first and the local store second. `r.LT(key)` only consults the local store.

Plural selection and formatting use the request locale when its base language matches the translation. When a French request falls back to an English translation, for example, the translation uses English plural rules and formatting.

## SEO metadata

Piko derives the locale SEO head automatically. When a page declares `SupportedLocales()`, the framework fills `Metadata.Language`, `Metadata.CanonicalURL` and `Metadata.AlternateLinks` from the page's registered per-locale route patterns. It then emits the `<html lang>`, `<link rel="canonical">` and `<link rel="alternate" hreflang="...">` tags with no per-page code:

```go
func SupportedLocales() []string { return []string{"en", "fr", "de"} }

func Render(r *piko.RequestData, props Props) (Response, piko.Metadata, error) {
    // Language, CanonicalURL and AlternateLinks are derived automatically from
    // the page's registered locale routes.
    return Response{}, piko.Metadata{Title: props.PageTitle}, nil
}
```

Each locale variant is its own canonical, so `/fr/about` declares `https://example.com/fr/about` rather than the default-locale URL. The `x-default` alternate points at the default-locale variant.

The canonical origin comes from the configured site URL, which is the SEO sitemap hostname, when it is set, and from the request host otherwise. A page may still set `Metadata.CanonicalURL` or `Metadata.AlternateLinks` itself to override the derived values.

## Locale-aware links

The `<piko:a>` element rewrites its `href` for the active locale:

```piko
<piko:a href="/about">{{ T("nav.about") }}</piko:a>
```

On a French page, that link leads to `/fr/about`. With `data-locale="en"`, the link points at the English variant whatever the active locale, which suits language switchers.

## See also

- [About i18n](../explanation/about-i18n.md) for the design reasoning.
- [How to add translations to a site](../how-to/i18n/basic-setup.md).
- [How to set the i18n routing strategy](../how-to/i18n/routing-strategy.md).
- [How to interpolate variables and reference other keys in translations](../how-to/i18n/template-syntax.md).
- [How to pluralise translations](../how-to/i18n/pluralisation.md).
- [How to bind typed variables to translations](../how-to/i18n/variable-binding.md).
- [How to format dates and times for a locale](../how-to/i18n/date-time-formatting.md).
- [Metadata reference](metadata-fields.md) for `Metadata.AlternateLinks`.

The integration tests are in [`tests/integration/i18n/`](https://github.com/piko-sh/piko/tree/master/tests/integration/i18n).
