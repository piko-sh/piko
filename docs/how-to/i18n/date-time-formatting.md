---
title: How to format dates and times for a locale
description: Use TimeVar in translations and the LF format builder for standalone locale-aware date and time rendering.
nav:
  sidebar:
    section: "how-to"
    subsection: "i18n"
    order: 750
---

# How to format dates and times for a locale

Piko gives you two ways to render dates and times in the active locale. Use `TimeVar` to embed a `time.Time` inside a translation string, and use `LF` (the locale-aware format builder) to format a value on its own, outside a translation. Both honour the four standard styles, which are short, medium, long and full. To bind values that are not dates or times, see [how to bind typed variables to translations](variable-binding.md).

## Embed a time in a translation

For a sentence like "Event starts at ${date}", bind a `time.Time` with `TimeVar`:

```piko
{{ T("event.starts").TimeVar("date", state.EventAt) }}
```

`TimeVar` formats with the locale's medium style. For any other style, format the value with `LF` first and pass the result in as a string:

```piko
{{ T("event.starts").StringVar("date", LF(state.EventAt).Long().DateOnly()) }}
```

`LF` returns a `*FormatBuilder` that implements `fmt.Stringer`, so the templater renders it inline.

## Format a date or time standalone

When the formatted value does not sit inside a translation, call `LF` directly. In a template, write:

```piko
<time :datetime="state.EventAt.Format(time.RFC3339)">
  {{ LF(state.EventAt).Long().DateOnly() }}
</time>
```

In Go, call the same builder on the request data:

```go
formatted := r.LF(record.CreatedAt).Short().String()
```

## Pick a formatting style

Each style produces a more verbose rendering than the one before it, and you select one by chaining its method on the `FormatBuilder`:

| Method | Effect | Date example (`en-GB`) | Time example |
|---|---|---|---|
| `Short()` | Compact | `02/01/2026` | `15:04` |
| `Medium()` | Default | `2 Jan 2026` | `15:04:05` |
| `Long()` | Explicit | `2 January 2026` | `15:04:05 GMT` (in winter) or `15:04:05 BST` (in summer) |
| `Full()` | Most verbose | `Monday, 2 January 2026` | `15:04:05 GMT` (in winter) or `15:04:05 BST` (in summer) |

The Long and Full styles render the time-zone abbreviation of the underlying `time.Time` value. For UK times that is `GMT` outside daylight saving and `BST` during it, because the abbreviation follows the value's time zone rather than the locale. If you need a stable suffix, convert to UTC with `UTC()`, or use Short or Medium, which do not show the abbreviation.

To show only the date or only the time, add `DateOnly()` or `TimeOnly()`, and to convert to UTC before formatting, add `UTC()`:

```go
r.LF(t).Short()              // "02/01/2026 15:04"
r.LF(t).Long().DateOnly()    // "2 January 2026"
r.LF(t).Full().TimeOnly()    // "15:04:05 GMT" or "15:04:05 BST", per the value's zone
r.LF(t).UTC().Medium()       // converts to UTC, then medium style
```

## Compare locale-specific patterns

The same `time.Time` renders differently in each locale, with no change to the call site:

| Locale | Short date | Time format |
|---|---|---|
| `en-GB` | DD/MM/YYYY | 24-hour |
| `en-US` | MM/DD/YYYY | 12-hour AM/PM |
| `de-DE` | DD.MM.YYYY | 24-hour |
| `ja-JP` | YYYY/MM/DD | 24-hour |
| `zh-CN` | YYYY/MM/DD | 24-hour |

A single `LF(t).Short()` call renders the right format for whichever locale the request resolves to.

## See also

- [i18n API reference](../../reference/i18n-api.md) for `LF` and the full `*Translation` surface.
- [How to bind typed variables to translations](variable-binding.md) for the broader binder API.
- [How to interpolate variables and reference other keys in translations](template-syntax.md) for the placeholder syntax inside translation strings.
- [About i18n](../../explanation/about-i18n.md) for the design rationale behind locale-aware formatting.
