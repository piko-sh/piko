---
title: About maths
description: Why Piko ships BigInt, Decimal and Money types, the floating-point pitfalls they avoid, the error-chaining trade-offs and the case for fair rounding.
nav:
  sidebar:
    section: "explanation"
    subsection: "utilities"
    order: 70
---

# About maths

Go's built-in numeric types are a poor fit for money. `float64` loses precision on the everyday additions a billing system performs, while `int64` is safe but inconvenient, because every amount lives in minor units (such as pence) and currency conversion becomes awkward. Third-party libraries exist, but they vary in how pleasant they are to use, so Piko ships its own `BigInt`, `Decimal` and `Money` types to fill the gap.

## The floating-point problem

In Go's `float64`, which follows the IEEE-754 floating-point standard, `0.1 + 0.2` evaluates to `0.30000000000000004` rather than `0.3`. The difference is small and invisible on most inputs, so most code can ignore it, but financial code cannot. A VAT calculation that drops a hundredth of a penny per transaction drifts into a meaningful amount over millions of transactions, and regulators expect the totals to be exact, whatever the cause of the error.

More bits do not solve the problem, because even 80-bit long doubles have more precision but still lose it on some inputs. The only fix is a number format that represents decimal fractions exactly, which is what a decimal type does.

Piko's `Decimal` uses 34 digits of precision backed by the `apd` library, and every operation is exact within that precision. Rounding happens only when the caller asks for it. `Decimal.Round(places)` applies banker's rounding (round half to even), the separate `Decimal.Floor()`, `Decimal.Ceil()` and `Decimal.Truncate()` methods cover the other directions, and `Money.RoundTo(places, mode)` offers a wider set of rounding modes (including half-up and half-down) for currency amounts. No floating-point drift creeps in behind the caller's back.

## Why three types

If `Decimal` is exact, it is fair to ask why Piko ships `BigInt` and `Money` as well.

`BigInt` exists because some values are genuinely integers, such as a loyalty-point balance, a share count or a quantity, and the operations on them should reflect that. Using `Decimal` for these is legal but awkward, because comparisons against integer literals need `NewDecimalFromInt` and the reader cannot tell at a glance that the value has no fractional part.

`Money` exists because an amount without a currency is a dangerous value, since adding 100 USD to 100 GBP does not give 200 of anything. Every `Money` operation checks that the currencies match, and conversions require an explicit converter, so a value from `NewMoneyFromString("100", "GBP")` cannot accidentally become 100 USD through a missed conversion.

The three types work together. A `Decimal` can multiply a `BigInt`, a `Money` can add another `Money` of the same currency, and a `Money` can be multiplied by a `Decimal` or `BigInt` scalar, for example when applying a tax rate to a price. The methods enforce each type's rules while still letting calculations combine them.

## Immutability and fluent chains

Every operation returns a new value rather than changing the old one, so a fluent chain reads naturally:

```go
total := subtotal.Multiply(quantity).AddPercent(vatPercent).Round(2)
```

Immutability means a caller can pass a value to another function without worrying that it will change, but it also means every chain allocates more memory than an in-place alternative would. For hot paths where allocation matters, the `*InPlace` variants change the receiver directly. The immutable chain stays the default because it combines more predictably.

## Error chaining instead of return tuples

Go code typically returns `(value, error)` and checks the error at each step, which would make a numeric chain painful to write if every method worked that way:

```go
a, err := maths.NewDecimalFromString(s)
if err != nil { return err }
b, err := a.Multiply(quantity)
if err != nil { return err }
c, err := b.AddPercent(vatPercent)
if err != nil { return err }
total, err := c.Round(2)
if err != nil { return err }
```

Piko's types carry the error inside the value instead. A failure at any step skips the rest of the chain but keeps the error for a single check at the end:

```go
total := maths.NewDecimalFromString(s).
    Multiply(quantity).
    AddPercent(vatPercent).
    Round(2)

if err := total.Err(); err != nil { return err }
```

The trade-off is that the error sits on the value rather than in the call signature, so a caller who forgets to call `Err()` never sees it. A linter that checks for `Err()` after fluent chains is one safeguard. The pattern also includes `Must()` for initialisation or test code, where a panic on error is acceptable.

The predicate methods follow the same pattern in three variants. `IsZero()` returns `(bool, error)`, so the caller sees any chain error. `CheckIsZero()` returns a plain bool that is false when the chain holds an error, which suits code that treats an error as "not zero", and `MustIsZero()` panics on a chain error.

## Allocate for fair rounding

Splitting £1.00 across three line items in equal shares is a trap, because £1.00 / 3 is £0.33 after rounding and three times £0.33 is £0.99. The customer then sees an invoice whose line items add up to a penny less than the total.

`BigInt.Allocate(ratios...)` solves this by guaranteeing that the parts sum to the input. It divides by the ratios using integer division and adds whatever remains to the last part, so splitting 100 in the ratio 1:1:1 produces `[33, 33, 34]`, which sums to 100. `Decimal` and `Money` offer the same method.

The rule for which item gets the extra penny is deterministic, so two runs on the same input produce the same output. That matters for reproducibility, because a re-run of a nightly invoice job must not produce different line-item amounts.

## Currency conversion through a base or a matrix

Single-base conversions define every rate relative to one base currency (typically USD or EUR), so a GBP-to-JPY conversion first converts GBP to USD and then USD to JPY, with each step applying its own rounding. For most retail applications this is fine.

For applications that care about cross-rate precision, such as foreign-exchange systems or multi-currency accounting, routing through a base introduces error, and a direct GBP-to-JPY rate is more accurate than the two-step chain.

Piko therefore offers both. `NewConverter` takes rates against a single base and converts through it, while `NewMatrixConverter` takes a full currency matrix and converts directly between any pair, so each application can choose according to the precision it needs.

## Why `MinorInt` matters

`NewMoneyFromString("29.99", "GBP")` works, but it has to parse a string, whereas `NewMoneyFromMinorInt(2999, "GBP")` skips the parse and stores the value directly as 2999 pence. Databases typically store currency as an integer number of minor units for the same reason, because integers have no fractional drift and no locale ambiguity, so the `MinorInt` constructor is the natural way in from a database column.

`NewMoneyFromFloat` exists, but it is rarely the right choice, because it accepts the precision cost of converting a float to a decimal at the boundary. That cost is usually acceptable when the input is an amount a person typed, but not when the float came from a fraction stored in a database.

## The performance question

Exact decimal arithmetic is slower than `float64`, because each `Add` and each `Round` allocates memory. For a VAT calculation in an order path the cost is invisible, but for a Monte Carlo simulation over a million decimals it matters.

The package offers two ways to reduce that cost. The `*InPlace` methods change the receiver and skip the allocation, and the aggregate helpers (`SumDecimals`, `AverageDecimals`) reuse intermediate values.

For true numerical computing, such as statistics or machine-learning preprocessing, `float64` or a specialised library is the better choice, because Piko's maths package is built for money and counts rather than scientific computing.

## See also

- [Maths API reference](../reference/maths-api.md) for the full method surface.
- [How to use the maths package](../how-to/maths.md) for tax, invoice splitting and multi-currency recipes.
- [`wdk/maths/doc.go`](https://github.com/piko-sh/piko/blob/master/wdk/maths/doc.go) for the precision and allocation rationale in source form.
