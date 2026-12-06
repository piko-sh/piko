---
title: Maths API
description: Arbitrary-precision BigInt, Decimal, and Money with fluent operations and error propagation.
nav:
  sidebar:
    section: "reference"
    subsection: "utilities"
    order: 260
---

# Maths API

Piko's maths package provides three numeric types for applications that cannot tolerate IEEE-754 floating-point rounding. `BigInt` handles arbitrary-precision integers, `Decimal` handles decimal numbers with 34 significant digits of precision, and `Money` adds currency awareness on top of `Decimal`. All three types are immutable, so fluent operations return new values. Each value carries an optional error that propagates through the chain and that `Err()` reports. For the rationale, see [about maths](../explanation/about-maths.md), and for task recipes, see [how to do financial arithmetic with Decimal and Money](../how-to/maths.md). The source lives in [`wdk/maths/`](https://github.com/piko-sh/piko/tree/master/wdk/maths).

## Constructors

Each type has its own set of constructors, which the following subsections list one type at a time.

### BigInt

```go
func NewBigIntFromString(s string) BigInt
func NewBigIntFromInt(value int64) BigInt
func NewBigIntFromApd(value apd.BigInt) BigInt
func ZeroBigInt() BigInt
func OneBigInt() BigInt
func TenBigInt() BigInt
func HundredBigInt() BigInt
func ZeroBigIntWithError(err error) BigInt
```

### Decimal

```go
func NewDecimalFromString(s string) Decimal
func NewDecimalFromInt(value int64) Decimal
func NewDecimalFromFloat(value float64) Decimal
func NewDecimalFromApd(value apd.Decimal) Decimal
func ZeroDecimal() Decimal
func OneDecimal() Decimal
func TenDecimal() Decimal
func HundredDecimal() Decimal
func ZeroDecimalWithError(err error) Decimal
```

### Money

The following functions create a `Money` value from an amount and an ISO 4217 currency code:

```go
func NewMoneyFromDecimal(amount Decimal, code string) Money
func NewMoneyFromString(amount string, code string) Money
func NewMoneyFromInt(amount int64, code string) Money
func NewMoneyFromMinorInt(amount int64, code string) Money
func NewMoneyFromFloat(amount float64, code string) Money
func ZeroMoney(code string) Money
func OneMoney(code string) Money
func HundredMoney(code string) Money
func ZeroMoneyWithError(code string, err error) Money
```

`NewMoneyFromMinorInt` accepts minor units (pence for GBP, cents for USD). `RegisterCurrency(code string, definition CurrencyDefinition)` registers a currency outside the built-in ISO 4217 list.

`CurrencyDefinition` is a type alias for [`github.com/bojanz/currency.Definition`](https://pkg.go.dev/github.com/bojanz/currency#Definition), which has the following fields:

| Field | Type | Purpose |
|---|---|---|
| `NumericCode` | `string` | The three-digit ISO 4217 numeric code (for example `"999"`). |
| `Digits` | `uint8` | The number of fraction digits used by the currency (for example `2` for GBP). |
| `DefaultSymbol` | `string` | The default symbol used across all locales. Leave empty when overriding an existing currency to retain the built-in locale-specific symbols. |

## Arithmetic

The three types share a family of arithmetic operations, although not every type has every variant. The `*Int`, `*String` and `*Float` variants accept the operand as that scalar type. The base form takes the same type as the receiver, except that `Money.Multiply`, `Money.Divide`, `Money.Modulus` and `Money.Remainder` take a unitless `Decimal` factor.

| Method | `BigInt` | `Decimal` | `Money` |
|---|---|---|---|
| `Add`, `Subtract`, `Multiply`, `Divide` | Base, `*Int`, `*String`, `*Float` | Base, `*Int`, `*String`, `*Float` | Base, `*Int`, `*String`, `*Float` |
| `Modulus`, `Remainder` | Base, `*Int`, `*String` | Base, `*Int`, `*String`, `*Float` | Base, `*Int`, `*String`, `*Float` |
| `Power` | Base, `*Int`, `*String`, `*Float` | Base, `*Int`, `*String`, `*Float` | Not available |

### Cross-type arithmetic

`BigInt` and `Decimal` can operate on each other directly, and `Money` accepts `Decimal` and `BigInt` operands through the variants in the following table. Every `*Decimal` and `*Float` variant on `BigInt` returns a `Decimal`, because the result may have a fractional part.

| Receiver | Available cross-type variants |
|---|---|
| `BigInt` | `AddDecimal`, `AddFloat`, `SubtractDecimal`, `SubtractFloat`, `MultiplyDecimal`, `MultiplyFloat`, `DivideDecimal`, `DivideFloat`, `PowerDecimal`, `PowerFloat` |
| `Decimal` | `AddDecimal`, `AddBigInt`, `SubtractDecimal`, `SubtractBigInt`, `MultiplyDecimal`, `MultiplyBigInt`, `DivideDecimal`, `DivideBigInt` (plus `Modulus*`, `Remainder*`, `Power*` variants) |
| `Money` | `AddDecimal`, `AddBigInt`, `SubtractDecimal`, `SubtractBigInt`, `MultiplyBigInt`, `DivideBigInt`, `ModulusBigInt` and `RemainderBigInt`, plus `AddMinorInt` and `SubtractMinorInt`, which take an amount in minor units. Adding or subtracting a value in a different currency sets the chain error. |

## Logic and comparison

| Method | Purpose |
|---|---|
| `BigInt.Cmp(other) (int, error)` | Three-way comparison, on `BigInt` only. Returns `-1`, `0` or `1` with the chain error. `Decimal` and `Money` have no `Cmp`, so they compare through the predicates below. |
| `Equals`, `LessThan`, `GreaterThan` | Boolean comparisons that return `(bool, error)`, on `BigInt`, `Decimal` and `Money`. All three types have `*Int` and `*String` variants, and `Decimal` and `Money` also have `*Float` variants. |
| `LessThanOrEqual`, `GreaterThanOrEqual` | Comparisons that return `(bool, error)`, on `Decimal` only. |
| `CheckEquals`, `CheckLessThan`, `CheckGreaterThan` | Plain `bool` forms on all three types. A chain error gives `false`. |
| `MustEquals`, `MustLessThan`, `MustGreaterThan` | Plain `bool` forms that panic when the chain carries an error. |
| `IsZero`, `IsPositive`, `IsNegative` | Sign predicates that return `(bool, error)`. |
| `IsInteger` | Checks whether the value has no fractional part, on `BigInt`, `Decimal` and `Money`. |
| `IsBetween(min, max)` | Inclusive range check. |
| `IsCloseTo(target, tolerance)` | Returns `true` when `\|self - target\| <= tolerance`, on `Decimal` and `Money` only. The `Decimal` form takes `Decimal` arguments and the `Money` form takes `Money` arguments. |
| `IsEven`, `IsOdd`, `IsMultipleOf(divisor)` | Integer-style predicates on `BigInt`, `Decimal` and `Money`, which apply to whole values. |
| `CheckIsZero`, `CheckIsEven`, `CheckIsBetween` and the other `CheckIs*` methods | Plain `bool` forms of every `Is*` predicate. A chain error gives `false`. |
| `MustIsZero`, `MustIsEven`, `MustIsBetween` and the other `MustIs*` methods | Plain `bool` forms of every `Is*` predicate that panic on a chain error. |
| `When(condition, callback)`, `WhenZero`, `WhenPositive`, `WhenNegative`, `WhenEven`, `WhenOdd`, `WhenInteger`, `WhenMultipleOf`, `WhenBetween` | Conditional fluent steps. Each one applies the callback to the value when the condition holds and returns the value unchanged otherwise. `Decimal` and `Money` also have `WhenCloseTo`. |

In summary, the bare-named methods return `(bool, error)`, the `Check*` family returns a plain `bool` with chain errors giving `false`, and the `Must*` family panics on a chain error.

## Fluent transformations

Each of the following methods returns a new value and keeps any earlier chain error. Most return the receiver's type, but the percentage helpers on `BigInt` return a `Decimal`.

| Method | Purpose |
|---|---|
| `Abs()` | Absolute value. |
| `Negate()` | Reverses the sign. |
| `Decimal.Round(places int32)` | Rounds to `places` decimal places using banker's rounding. |
| `Money.RoundToStandard()`, `Money.RoundTo(places uint8, mode currency.RoundingMode)` | Rounds to the currency's standard precision, or to a chosen precision and rounding mode. |
| `Ceil()`, `Floor()`, `Truncate()` | Rounding modes. |
| `AddPercent(p)`, `SubtractPercent(p)`, `GetPercent(p)` | Percentage helpers with `*Int`, `*String` and `*Float` variants. `GetPercent` returns `value * p / 100`. |
| `AsPercentOf(other)` | Expresses the receiver as a percentage of `other` and returns a `Decimal`. |

## Aggregates

Each type has matching aggregate functions. The `Sum*`, `Average*`, `Min*`, `Max*` and `AbsSum*` functions take a variadic list, and the `Sort*` functions sort a slice in place and return an error:

```go
func SumBigInts(bigints ...BigInt) BigInt
func AverageBigInts(bigints ...BigInt) Decimal
func MinBigInt(b1 BigInt, others ...BigInt) BigInt
func MaxBigInt(b1 BigInt, others ...BigInt) BigInt
func AbsSumBigInts(bigints ...BigInt) BigInt
func SortBigInts(bigints []BigInt) error
func SortBigIntsReverse(bigints []BigInt) error

func SumDecimals(decimals ...Decimal) Decimal
func AverageDecimals(decimals ...Decimal) Decimal
func MinDecimal(d1 Decimal, others ...Decimal) Decimal
func MaxDecimal(d1 Decimal, others ...Decimal) Decimal
func AbsSumDecimals(decimals ...Decimal) Decimal
func SortDecimals(decimals []Decimal) error
func SortDecimalsReverse(decimals []Decimal) error

func SumMoney(monies ...Money) Money
func AverageMoney(monies ...Money) Money
func MinMoney(m1 Money, others ...Money) Money
func MaxMoney(m1 Money, others ...Money) Money
func AbsSumMoney(monies ...Money) Money
func SortMoney(monies []Money) error
func SortMoneyReverse(monies []Money) error
```

`AverageBigInts` returns a `Decimal` rather than a `BigInt`, because the average of integers can have a fractional part.

`Allocate(ratios ...int64)` is a method on each numeric type (`BigInt.Allocate`, `Decimal.Allocate` and `Money.Allocate`). It splits the receiver across a set of integer ratios and returns the parts as a slice with an error. Because the parts always sum to the original, dividing an invoice total across line items with `Allocate` leaves no rounding drift.

## In-place mutations

The `*InPlace` methods change the receiver instead of returning a new value, and they are available on `BigInt`, `Decimal` and `Money`. `Money.MultiplyInPlace` takes a `Decimal` factor, and the other methods take the receiver's type:

```go
AddInPlace(other)
SubtractInPlace(other)
MultiplyInPlace(other)
```

## Conversion and extraction

| Method | Purpose |
|---|---|
| `BigInt.ToDecimal()` | Widens a `BigInt` to a `Decimal`. |
| `Decimal.ToBigInt()` | Narrows a `Decimal` to a `BigInt`, truncating the fractional part. |
| `Money.Amount() (Decimal, error)` | Extracts the `Decimal` amount. |
| `Money.CurrencyCode() (string, error)` | Returns the ISO 4217 or custom-registered currency code, with any chain error. |
| `Int64() (int64, error)`, `Float64() (float64, error)` | Converts a `BigInt` or `Decimal` to a Go number. `MustInt64` and `MustFloat64` panic on a chain error. |
| `String() (string, error)` | Canonical string form. Returns the chain error alongside the rendered text. |
| `MustString() string` | Canonical string form, which panics on a chain error. |
| `Err() error` | Returns any error accumulated through the fluent chain. |
| `Must()` | Returns the value, or panics when the chain carries an error. |

## Currency conversion

Exchange rates and converters turn a `Money` value into another currency. The single-base form has the following functions:

```go
func NewExchangeRates(baseCurrency string, rates map[string]Decimal) (ExchangeRates, error)
func InvertRates(original ExchangeRates, newBaseCurrency string) (ExchangeRates, error)
func NewConverter(rates ExchangeRates) *Converter
func (c *Converter) Convert(source Money, targetCode string) Money
```

`Converter` handles conversions through one base currency, and `InvertRates` rebuilds an `ExchangeRates` set against a new base currency without losing precision.

The matrix form gives accurate cross rates, such as EUR to JPY without routing through USD. `RateMatrix` stores a full source-to-target rate map, so its converter handles any pair of supported currencies directly:

```go
type RateMatrix struct {
    Rates        map[string]map[string]Decimal
    BaseCurrency string
}

func NewRateMatrix(baseCurrency string, baseRates map[string]Decimal, overrides map[string]map[string]Decimal) (RateMatrix, error)
func NewMatrixConverter(matrix RateMatrix) *MatrixConverter
func (c *MatrixConverter) Convert(source Money, targetCode string) Money
func (c *MatrixConverter) ConvertAll(sources []Money, targetCode string) ([]Money, error)
func (c *MatrixConverter) Supports(code string) bool
func (c *MatrixConverter) CanConvert(from, to string) bool
```

`NewRateMatrix` sets identity rates for every currency it sees and fills the matrix from `baseRates` and their inverses. It then applies any direct `overrides`, so that cross rates can bypass the base currency.

## Number formatting

Locale-aware formatting of plain numbers uses the following type and functions:

```go
type NumberLocale struct { /* ... */ }
func GetNumberLocale(locale string) NumberLocale
func FormatNumberString(s string, locale NumberLocale) string
```

`NumberLocale` is a struct that describes the formatting rules for a locale. `GetNumberLocale` resolves a locale tag to a populated `NumberLocale` value, and unrecognised locales fall back to `LocaleEnGB`.

### Decimal formatting

`Decimal` has the following formatting methods:

```go
func (d Decimal) Format(locale string) (string, error)
func (d Decimal) MustFormat(locale string) string
```

`Format` keeps full precision while it applies the locale's separators, and `MustFormat` panics on a chain error.

### Money formatting

`Money` has the following formatting methods:

```go
func (m Money) Number() (string, error)               // Full-precision amount, plain digits
func (m Money) MustNumber() string                    // Panics on error
func (m Money) RoundedNumber() (string, error)        // Currency-rounded amount, plain digits
func (m Money) MustRoundedNumber() string             // Panics on error
func (m Money) FormattedNumber() (string, error)      // Default-locale grouped number
func (m Money) MustFormattedNumber() string           // Panics on error
func (m Money) Format(localeID string) (string, error)        // Currency string with symbol for the locale
func (m Money) MustFormat(localeID string) string             // Panics on error
func (m Money) DefaultFormat() string                         // Currency string in en-GB
func (m Money) RoundedDefaultFormat() string                  // Currency-rounded amount in en-GB
```

`Money.Format` formats the amount and currency for the locale. To get a number without a currency symbol, use `Number` for full precision, `RoundedNumber` for currency rounding or `FormattedNumber` to retain the currency’s trailing decimal places.

## Currency registration

One function adds currencies to the built-in list:

```go
func RegisterCurrency(code string, definition CurrencyDefinition)
```

`RegisterCurrency` registers a non-standard currency, such as a cryptocurrency, a test currency or a legacy unit.

## Error propagation

Every `BigInt`, `Decimal` and `Money` value carries an optional error. When an operation in a fluent chain fails, the later operations do nothing and `Err()` reports the error, as the following example shows:

```go
total := maths.NewDecimalFromString("19.99").
    Multiply(quantity).
    AddPercent(taxPercent).
    Round(2)

if err := total.Err(); err != nil {
    return err
}
```

The `Check*` family of predicates returns `false` when the chain carries an error, and the `Must*` family panics.

## Constants

The package exports the following untyped integer constants.

| Constant | Value | Meaning |
|---|---|---|
| `Base10` | `10` | Number base used when parsing number strings. |
| `Value10` | `10` | The value ten, used by `TenBigInt` and `TenDecimal`. |
| `Value100` | `100` | The value one hundred, used by `HundredBigInt` and `HundredDecimal`. |

## See also

- [About maths](../explanation/about-maths.md) for IEEE-754 pitfalls and design rationale.
- [How to do financial arithmetic with Decimal and Money](../how-to/maths.md) for tax calculation, invoice splitting and multi-currency recipes.
- [`doc.go`](https://github.com/piko-sh/piko/blob/master/wdk/maths/doc.go) for allocation and precision rationale in source form.
