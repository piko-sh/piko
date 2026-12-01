---
title: About internationalisation
description: Why Piko uses a fluent typed builder over a runtime store, and the trade-offs that follow.
nav:
  sidebar:
    section: "explanation"
    subsection: "architecture"
    order: 50
---

# About internationalisation

Piko's internationalisation (i18n) system combines a runtime translation store with a fluent, typed API for filling in values. Translations live as JSON, the build flattens them into a single store backed by FlatBuffers (a compact binary format that can be read without unpacking), and each request resolves them through a builder that takes typed variables and a plural-aware count. The design is unusual in two ways at once, because the storage resembles a large runtime store (as in Vue i18n, gettext and `golang.org/x/text`) while the call-site API is a fluent typed Go builder, which is more familiar from SQL builders than from translation libraries. This page explains why Piko picked that combination.

<p align="center">
  <img src="../diagrams/i18n-compilation.svg"
       alt="Build time flattens global JSON files and per-page i18n blocks into a FlatBuffer-backed Store with pre-parsed template ASTs, loaded once at server start. Request time uses the T method to return a Translation builder that resolves through the locale fallback chain, selects a Common Locale Data Repository (CLDR) plural form, and renders with locale-aware formatting from typed variable setters."
       width="760"/>
</p>

## The two problems

Conventional i18n libraries follow one of two designs, and each makes a different trade-off.

**A format string with a map** is the dominant pattern, as in `T("key", map[string]any{"name": x})`. It is concise to write and works well for prose, but it moves every error to runtime. A typo in a variable name, a `%s` where the translation expects a number or a missing key all surface as broken UI in production. Reviewing changes is also harder than it should be, because an unbound variable in a long template string stays invisible until rendering.

**Generated typed functions** go the other way, emitting a function such as `t.Greeting(name string) string` for each key so that the compiler checks every call. The cost is that translations then live in two places (the JSON and the regenerated Go), so renaming a key, adding a parameter or shipping a translation update without a redeploy all become larger jobs than they need to be. The model also struggles with plurals and locale-aware number and date formatting, where the typed signature would have to encode each language's plural categories as defined by the Unicode Common Locale Data Repository (CLDR).

Piko's choice sits between the two. Translations stay as data rather than generated Go functions, so translators edit JSON and the dev server picks up changes on save. The API for filling in values is a typed fluent builder, which catches the common mistakes that the format-string approach only reveals at render time.

## The builder

A call to the builder looks like this:

```go
greeting := r.T("user.greeting").
    StringVar("name", user.Name).
    IntVar("count", inboxCount).
    String()
```

`r.T(key)` returns a `*Translation` value. The fluent setters (`StringVar`, `IntVar`, `FloatVar`, `DecimalVar`, `MoneyVar`, `BigIntVar`, `TimeVar`, `DateTimeVar`, `Var` and `Count`) each take typed Go arguments and return the same `*Translation`, so calls can be chained. The final `String()` call resolves the key against the locale store and picks the plural form when the caller has set `Count(n)`. It then walks the parsed template, substitutes the bound variables (with locale-aware formatting for money, dates and floats) and returns the rendered string.

The builder is where the type checking happens. The Go compiler rejects `MoneyVar("price", 19.99)`, because it wants a `maths.Money` and receives a `float64`, so the mistake never reaches render time. A misspelt variable name still falls through to a literal, but the bound names sit together at the call site, which makes such typos quick to spot.

## Why FlatBuffers and a single file

The build step flattens every translation source (the global `locales/<locale>.json` files plus every page's `<i18n>` block) into a single FlatBuffer file. At server start, Piko reads that file once and builds its in-memory store from it, so requests never parse JSON, walk nested maps or parse template strings. The build has already parsed each template into typed parts (literal segments, expression placeholders and linked-message references), and those parts ship in the i18n file alongside the strings.

Storing pre-parsed translations this way lowers runtime cost in three places:

- **Cold start reads one file** instead of walking N JSON files and parsing M template strings.
- **Translation builders are pooled** through `sync.Pool`, so a request that calls `r.T(...).String()` ten times allocates almost nothing.
- **Linked references** (`@common.brand`) resolve by following pointers inside the loaded store, with a depth limit of 10 that breaks cycles.

The trade-off is that translations cannot be edited at runtime in production, because a translation update requires regeneration. In development this goes unnoticed, since the dev server regenerates on save, but a project that needs translators to publish edits without a deploy has to ship JSON in the deploy artefact and reload it itself.

## Why a fluent builder rather than a map

Piko considered two designs for filling in translation values:

```go
// Map shape:
r.T("greeting", map[string]any{"name": x, "count": n})

// Fluent shape:
r.T("greeting").StringVar("name", x).IntVar("count", n).String()
```

The map form is shorter for the common case, but the fluent form is harder to misuse in the cases that matter:

- **Each setter takes a typed value.** `MoneyVar` requires `maths.Money`, so the compiler rejects a bare `float64`, whereas the map form can only check types at runtime.
- **`Count(n)` is easy to discover.** With a map the plural count is just another key, whereas with a builder the presence of `Count` tells the reader that plurals exist.
- **Locale-aware formatting belongs to the value rather than the format string.** `DateTimeVar` selects the formatting style separately from the placeholder, which keeps the translation source readable for people who are not engineers.
- **Pooling is simpler.** Resetting a pooled builder is easier to reason about than resetting an opaque map.

The cost is verbosity, because for a translation that takes one string variable the fluent form is wordier than the map form, and Piko accepts that trade-off.

## CLDR plurals

Piko's plural rules follow the plural categories of the Unicode Common Locale Data Repository (CLDR). A translation declares its plural variants as pipe-separated forms in a single string:

```json
{
  "items": "no items|one item|${count} items"
}
```

`Count(n)` selects the right form for the active locale at render time. English uses two forms (singular versus plural). A third form is an optional zero form placed first, so the example above reads as zero, one and other. Slavic languages use three (one, two to four, five or more), and Arabic has six (zero, one, two, three to ten, eleven to ninety-nine, other). Piko tells the two three-form shapes apart by the locale. Russian, Ukrainian, Belarusian, Serbian, Croatian, Bosnian, Polish and Arabic read three forms as one, few and other, and every other language reads them as zero, one and other. The pipe form is dense, but it keeps the singular and plural variants next to each other, which is what translators want when editing.

Piko does not ship the full International Components for Unicode (ICU) MessageFormat, because its select, ordinal and gender forms add expressive power at the cost of a syntax that translators struggle to edit by hand. CLDR plural rules cover the cases that come up often, and for rarer grammatical rules a project can drop down to plain Go and call `golang.org/x/text` directly.

## Two lookup scopes with T and LT

Piko offers two lookup functions with different scopes. `r.T(key)` searches the global store first and the per-page `<i18n>` block second, while `r.LT(key)` searches only the per-page block, and the difference is deliberate.

Most translations belong to global namespaces (navigation labels, footer text, error messages, validation copy), and `T` is the right tool for those, because a page that uses `T("nav.home")` benefits from the same global key being available everywhere. Some strings, though, live entirely on one page, such as the page's own headline or an inline form label with no global equivalent. Those go in the page's `<i18n>` block, and `LT` makes the local lookup explicit, so a reader knows the string is expected to be local and a missing key shows its fallback.

A page that defines `<i18n>` keys and calls `T("local-key")` still finds them through the local fallback. Because `T` checks the global store first, though, a global key with the same name hides a local one. `LT` reads only the page's own block, so a global key can never replace a local string.

## Routing is separate

The way a URL encodes the locale (`/about?lang=fr` versus `/fr/about` versus `/en/about`) belongs to the router rather than to translation, so Piko keeps the two apart. A page enables multi-locale routing by declaring `SupportedLocales() []string`, and the routing layer produces one route per locale under the configured strategy. Pages without `SupportedLocales` get a single route under the default locale even when other pages opt in.

Piko ships four strategies. `query-only` is the default and serves a single unprefixed path, taking the locale from a query parameter or from detection. `prefix_except_default` leaves the default locale unprefixed and prefixes the others, `prefix` prefixes every locale, and `disabled` makes the router skip locale routing entirely, which suits sites that resolve the locale outside the URL. The choice is a single configuration field, and the page-level `SupportedLocales` opt-in works the same way whichever strategy is active.

## When this design is the wrong fit

The design suits most projects, but two cases stretch it:

**Translator-driven workflows that need runtime updates.** Piko regenerates on deploy, which suits most teams, but some translators commit JSON to a separate repository and expect the site to pick it up without a redeploy. That workflow needs a translation layer that loads at runtime, which Piko does not ship by default.

**Non-UI text from Go libraries.** The `<i18n>` block and the `T` and `LT` functions target strings in templates and `Render` functions. Error messages from a third-party Go package, CLI output from an admin tool and similar text fall outside that scope, so `golang.org/x/text` or a project-local string table suits them better. Both approaches can live in the same project, as separate paths.

## See also

- [i18n API reference](../reference/i18n-api.md) for the full `T` and `LT` API, all `*Var` setters, the `DateTime` builder and the automatically derived SEO head.
- [How to add translations to a site](../how-to/i18n/basic-setup.md) for wiring a project from scratch.
- [How to set the i18n routing strategy](../how-to/i18n/routing-strategy.md) for the URL options.
- [How to pluralise translations](../how-to/i18n/pluralisation.md) for the CLDR (Common Locale Data Repository) pipe form.
- [How to bind typed variables to translations](../how-to/i18n/variable-binding.md) for the typed setters.
- [How to format dates and times for a locale](../how-to/i18n/date-time-formatting.md) for `DateTime` and `TimeVar`.
