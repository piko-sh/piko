---
title: How to bind typed variables to translations
description: Bind strings, integers, floats, decimals, money, and big integers to translations with the typed Translation API and method chaining.
nav:
  sidebar:
    section: "how-to"
    subsection: "i18n"
    order: 740
---

# How to bind typed variables to translations

The `Translation` value that `T()` returns has a typed setter for every kind of value the i18n layer renders. Use them instead of formatting values yourself in Go, so that the locale controls grouping separators, decimal points and currency symbols. The Go examples call `r.T` on the request data, and templates call `T` with the same setters.

## Bind numeric variables

Bind Go integers and floats with `IntVar` and `FloatVar`:

```go
r.T("count").IntVar("n", itemCount)
r.T("price").FloatVar("amount", 19.99)
```

`IntVar` and `FloatVar` cover the cases where a Go number maps cleanly onto the locale's numeric format.

## Bind high-precision decimals

For amounts that must round-trip exactly, such as financial calculations and billing, use `DecimalVar`:

```go
import "piko.sh/piko/wdk/maths"

price := maths.NewDecimalFromString("99.99")
r.T("total").DecimalVar("amount", price)
```

The decimal type avoids the binary floating-point error that affects `FloatVar` on values such as `0.1 + 0.2`.

## Bind money with locale-aware currency formatting

Build a `maths.Money` value and bind it with `MoneyVar`:

```go
import "piko.sh/piko/wdk/maths"

price := maths.NewMoneyFromString("49.99", "GBP")
r.T("price.formatted").MoneyVar("price", price)
```

`NewMoneyFromString` takes the amount first and the ISO 4217 currency code second. The other constructors, `NewMoneyFromDecimal`, `NewMoneyFromInt`, `NewMoneyFromMinorInt` and `NewMoneyFromFloat`, are listed in the [maths API reference](../../reference/maths-api.md).

`MoneyVar` formats the value for the active locale, which decides the position of the currency symbol, the decimal separator, the thousands grouping and whether to show the symbol or the ISO code. The same translation key renders `£49.99` in `en-GB` and `49,99 £` in `fr-FR`.

## Bind big integers

For integers too large for `int64`, use `BigIntVar`:

```go
import "piko.sh/piko/wdk/maths"

large := maths.NewBigIntFromString("123456789012345678901234567890")
r.T("bignum").BigIntVar("value", large)
```

`BigIntVar` accepts arbitrary-precision integers and applies locale-aware grouping.

## Chain binders fluently

Every typed setter returns the `Translation`, so the calls chain into a single expression:

```go
result := r.T("summary").
    StringVar("name", user.Name).
    IntVar("items", cart.Count).
    MoneyVar("total", cart.Total).
    String()
```

`String()` renders the final text. Without it, the chain returns the unrendered `*Translation`, which templates render for you through `fmt.Stringer`. In Go code that needs a `string`, such as `Metadata.Title`, call `String()` explicitly.

## Provide a fallback for missing keys

If the key is missing from every store, the second argument to `T` becomes the rendered string:

```go
r.T("missing.key", "Default text").String()
```

A fallback is useful for new keys that have not yet reached every locale file.

## See also

- [I18n API reference](../../reference/i18n-api.md) for the full `Translation` surface and translation lookup order.
- [About i18n](../../explanation/about-i18n.md) for the rationale behind typed setters and Common Locale Data Repository (CLDR) pluralisation.
- [How to format dates and times for a locale](date-time-formatting.md) for `TimeVar`, `DateTimeVar` and the four formatting styles.
- [How to interpolate variables and reference other keys in translations](template-syntax.md) for the `${expression}` and `@key.path` constructs that bound variables fill.
- [Maths API reference](../../reference/maths-api.md) for `Money`, `Decimal` and `BigInt`.
