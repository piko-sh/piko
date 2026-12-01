---
title: Safeconv API
description: Saturating integer type conversions that clamp instead of overflowing.
nav:
  sidebar:
    section: "reference"
    subsection: "utilities"
    order: 290
---

# Safeconv API

The `piko.sh/safeconv` package provides integer type conversions that clamp (saturate) to the destination type's range instead of silently wrapping. Negative values become zero for unsigned destinations, values above the maximum become the maximum, and values below the minimum become the minimum. Using these functions satisfies the `gosec` G115 check, which flags integer conversions that can overflow, without a hand-written bounds check at each narrowing conversion.

## Saturating conversions

Each function has the form `FromTo(n From) To` and returns a clamped value. They neither panic nor allocate. The tables below group the functions by source type.

### From `int`

| Function | Target |
|---|---|
| `IntToUint64(n int) uint64` | `uint64` |
| `IntToUint32(n int) uint32` | `uint32` |
| `IntToUint16(n int) uint16` | `uint16` |
| `IntToUint8(n int) uint8` | `uint8` |
| `IntToInt32(n int) int32` | `int32` |
| `IntToInt16(n int) int16` | `int16` |
| `IntToInt8(n int) int8` | `int8` |
| `IntToUintptr(n int) uintptr` | `uintptr` |

### From `int64`

| Function | Target |
|---|---|
| `Int64ToInt32(n int64) int32` | `int32` |
| `Int64ToInt16(n int64) int16` | `int16` |
| `Int64ToInt8(n int64) int8` | `int8` |
| `Int64ToInt(n int64) int` | `int` |
| `Int64ToUint64(n int64) uint64` | `uint64` |
| `Int64ToUint32(n int64) uint32` | `uint32` |
| `Int64ToUint16(n int64) uint16` | `uint16` |
| `Int64ToUint8(n int64) uint8` | `uint8` |

### From `int32`

| Function | Target |
|---|---|
| `Int32ToInt64(n int32) int64` | `int64` |
| `Int32ToInt(n int32) int` | `int` |
| `Int32ToUint32(n int32) uint32` | `uint32` |

### From `int16`

| Function | Target |
|---|---|
| `Int16ToUint16(n int16) uint16` | `uint16` |
| `Int16ToByte(n int16) byte` | `byte` |

### From `uint`

| Function | Target |
|---|---|
| `UintToUint8(n uint) uint8` | `uint8` |

### From `uint64`

| Function | Target |
|---|---|
| `Uint64ToInt64(n uint64) int64` | `int64` |
| `Uint64ToInt(n uint64) int` | `int` |
| `Uint64ToUint32(n uint64) uint32` | `uint32` |
| `Uint64ToUint16(n uint64) uint16` | `uint16` |
| `Uint64ToUint8(n uint64) uint8` | `uint8` |

### From `uint32`

| Function | Target |
|---|---|
| `Uint32ToInt64(n uint32) int64` | `int64` |
| `Uint32ToInt16(n uint32) int16` | `int16` |
| `Uint32ToByte(n uint32) byte` | `byte` |

### From `uint16`

| Function | Target |
|---|---|
| `Uint16ToInt16(n uint16) int16` | `int16` |
| `Uint16ToUint8(n uint16) uint8` | `uint8` |

### From `uintptr`

| Function | Target |
|---|---|
| `UintptrToInt(n uintptr) int` | `int` |
| `UintptrToInt64(n uintptr) int64` | `int64` |

### From `rune`

| Function | Target |
|---|---|
| `RuneToUint16(r rune) uint16` | `uint16` |
| `RuneToByte(r rune) byte` | `byte` |

## Truncating and reinterpreting conversions

A few functions change the value by design instead of saturating, because some code needs the low bits or the raw bit pattern. `IntToUint32Truncate` and `Uint64ToByteTruncate` keep the low bits of the source, and `Int64ToUint64Reinterpret` and `Uint64ToInt64Reinterpret` reuse its two's-complement bit pattern.

| Function | Behaviour |
|---|---|
| `IntToUint32Truncate(n int) uint32` | Keeps the low 32 bits. |
| `Uint64ToByteTruncate(n uint64) byte` | Keeps the low 8 bits. |
| `Int64ToUint64Reinterpret(n int64) uint64` | Reuses the bit pattern, so `-1` becomes the maximum `uint64`. |
| `Uint64ToInt64Reinterpret(n uint64) int64` | Reuses the bit pattern, so values above the maximum `int64` become negative. |

## Must-variants (panic on overflow)

These functions panic when the value does not fit, so they suit call sites where overflow would be a programming error. The following table lists them:

| Function | Behaviour |
|---|---|
| `MustIntToUint8(n int) uint8` | Panics if `n < 0` or `n > 255`. |
| `MustIntToUint16(n int) uint16` | Panics on overflow. |
| `MustIntToInt16(n int) int16` | Panics on overflow. |
| `MustUintToUint8(n uint) uint8` | Panics on overflow. |
| `MustUint8ToInt8(n uint8) int8` | Panics if `n > 127`. |
| `MustInt8ToUint8(n int8) uint8` | Panics if `n < 0`. |

## Generic conversion

The package also provides one generic function, which accepts any integer-kind type through the following constraint:

```go
type integer interface {
    ~int | ~int8 | ~int16 | ~int32 | ~int64 |
    ~uint | ~uint8 | ~uint16 | ~uint32 | ~uint64 | ~uintptr
}

func ToUint64[T integer](n T) uint64
```

`ToUint64` performs a saturating conversion from any integer-kind type to `uint64`, so negative values become `0`. It exists for libraries that accept integer-kind input of any type, and the typed functions above cover the cases where the source type is known at compile time.

## Semantics

The saturating functions follow the same rules, which the following list summarises:

- Negative to unsigned returns `0`.
- Above the destination maximum returns the destination maximum.
- Below the destination minimum (signed targets) returns the destination minimum.
- The saturating functions never panic, never wrap and never allocate. The `Must*` variants panic on overflow, and the `*Truncate` and `*Reinterpret` variants change the value by design.

## See also

- Source: [`piko.sh/safeconv`](https://github.com/piko-sh/safeconv), a standalone module that Piko depends on.
