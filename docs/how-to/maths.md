---
title: How to do financial arithmetic with Decimal and Money
description: Tax calculations, invoice splitting, multi-currency conversion, and the error-propagation pattern.
nav:
  sidebar:
    section: "how-to"
    subsection: "services"
    order: 150
---

# How to do financial arithmetic with Decimal and Money

This guide covers the common recipes for handling money in Piko.

## Compute a total with VAT

Never multiply money values with `float64`, because binary floating point cannot represent most decimal amounts exactly. Use `Decimal` instead:

```go
import "piko.sh/piko/wdk/maths"

unitPrice := maths.NewDecimalFromString("19.99")
quantity  := maths.NewDecimalFromInt(3)
vatPercent := maths.NewDecimalFromString("20")

subtotal := unitPrice.Multiply(quantity)
total    := subtotal.AddPercent(vatPercent).Round(2)

if err := total.Err(); err != nil {
    return err
}

// total.MustString() == "71.96"
```

`AddPercent` is shorthand for `Multiply(1 + percent/100)`, and `Round(2)` uses banker's rounding to two decimal places. You only need to check the error at the end of the chain, because any earlier error carries through to `total.Err()`.

## Split an invoice without losing a penny

`BigInt.Allocate` distributes a value across ratios while making sure that the parts add up to the original. Use it when you have to divide a whole number of pennies unevenly:

```go
totalMinor := maths.NewBigIntFromInt(10000) // £100.00 in pence

// Split 1:2:1 between three line items. Allocate takes int64 weights.
parts, err := totalMinor.Allocate(1, 2, 1)
if err != nil {
    return err
}

// parts == [2500, 5000, 2500] (pence)
```

Dividing the total by each share and rounding the results can lose a penny, but `Allocate` guarantees that the parts add up to the input.

## Work in minor units

Store currency in minor units, such as pence or cents, to avoid fractional arithmetic entirely:

```go
cart := maths.NewMoneyFromMinorInt(2499, "GBP")   // £24.99
shipping := maths.NewMoneyFromMinorInt(499, "GBP") // £4.99

total := cart.Add(shipping)
if err := total.Err(); err != nil {
    return err
}

// total == £29.98
```

`Add` refuses to mix currency codes at run time, so adding GBP to USD returns an error instead of a silently wrong value.

## Convert between currencies

To convert through a single base currency, build a set of exchange rates and pass them to `NewConverter`:

```go
rates, err := maths.NewExchangeRates("USD", map[string]maths.Decimal{
    "GBP": maths.NewDecimalFromString("0.79"),
    "EUR": maths.NewDecimalFromString("0.92"),
    "JPY": maths.NewDecimalFromString("149.5"),
})
if err != nil {
    return err
}

converter := maths.NewConverter(rates)

priceUSD := maths.NewMoneyFromString("29.99", "USD")
priceGBP := converter.Convert(priceUSD, "GBP")
```

All conversions go through the base currency, which is `USD` above. When you need an exact cross rate, such as EUR to JPY without rounding twice, use the matrix form:

```go
matrix := maths.NewMatrixConverter(maths.RateMatrix{
    BaseCurrency: "USD",
    Rates: map[string]map[string]maths.Decimal{
        "EUR": {"JPY": maths.NewDecimalFromString("162.5")},
        "JPY": {"EUR": maths.NewDecimalFromString("0.00615")},
    },
})

priceEUR := maths.NewMoneyFromString("49.00", "EUR")
if matrix.CanConvert("EUR", "JPY") {
    priceJPY := matrix.Convert(priceEUR, "JPY")
    fmt.Println(priceJPY.DefaultFormat())
}
```

The matrix form stores direct pair rates for every currency pair, and the conversion does not pass through an intermediate base.

## Sort and aggregate

Each type has helpers that sum, average, compare and sort a set of values. This example uses the `Decimal` helpers:

```go
prices := []maths.Decimal{
    maths.NewDecimalFromString("19.99"),
    maths.NewDecimalFromString("29.99"),
    maths.NewDecimalFromString("9.99"),
}

subtotal := maths.SumDecimals(prices...)
avg      := maths.AverageDecimals(prices...)
cheapest := maths.MinDecimal(prices[0], prices[1:]...)

if err := maths.SortDecimalsReverse(prices); err != nil { // in-place descending sort
    return err
}
```

`BigInt` and `Money` have matching helpers, such as `SumBigInts` and `SortBigInts` for `BigInt`, and `SumMoney` and `SortMoney` for `Money`.

## Use the error-propagation pattern

Every type carries an optional error through a chain of calls. If any step fails, for example because of a parse error, a currency mismatch or a division by zero, the remaining steps do nothing and the chain keeps the first error:

```go
result := maths.NewDecimalFromString("not a number").
    Add(maths.OneDecimal()).
    Multiply(maths.TenDecimal()).
    Round(2)

if err := result.Err(); err != nil {
    return err // reports the initial parse error
}
```

Because the error carries through the chain, you check it once at the end rather than after every step.

On hot paths where memory allocation matters, use the in-place variants `AddInPlace`, `SubtractInPlace` and `MultiplyInPlace`. They change the receiver and skip the allocation at each step, but the code is harder to reason about, so use the ordinary chain unless profiling shows a need.

## Round for display

`Decimal` offers four ways to round, as the following table shows:

| Method | Behaviour |
|---|---|
| `Round(places)` | Rounds half to even, also called banker's rounding. |
| `Ceil()` | Rounds up to the next integer. |
| `Floor()` | Rounds down to the next integer. |
| `Truncate()` | Drops the fractional part, rounding towards zero. |

To show an amount as currency, round it to two places and convert it to a string:

```go
label := total.Round(2).MustString()
```

`Decimal.String()` returns `(string, error)`, so use `MustString()` only when you have already checked the chain's error. `Money` also offers `Format(localeID)`, which adds the currency symbol and the grouping and decimal separators for a locale, and `DefaultFormat()`, which does the same for the `en_GB` locale.

## Register a non-standard currency

To work with a currency that ISO 4217 does not define, such as a cryptocurrency, a test currency or an internal unit, register it at bootstrap:

```go
maths.RegisterCurrency("XTK", maths.CurrencyDefinition{
    NumericCode:   "999",
    Digits:        8,
    DefaultSymbol: "XTK",
})

balance := maths.NewMoneyFromString("0.12345678", "XTK")
```

`NumericCode` is a three-digit code in the style of ISO 4217, so use a private-use value such as `"999"` for a code that ISO does not define. `Digits` sets the number of fractional digits, and `DefaultSymbol` sets the symbol shown in every locale. `RegisterCurrency` returns no error and replaces any earlier registration for the same code, so register each currency once at bootstrap.

## See also

- [Maths API reference](../reference/maths-api.md) for every method.
- [About maths](../explanation/about-maths.md) for the pitfalls of IEEE 754 floating point and the trade-offs of immutable values and error chaining.
