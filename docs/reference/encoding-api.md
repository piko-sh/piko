---
title: Encoding API
description: Base-36 / Base-58 codecs, the generic Base-X encoder, UUID v7 helpers, and short-UUID strings.
nav:
  sidebar:
    section: "reference"
    subsection: "utilities"
    order: 270
---

# Encoding API

The `piko.sh/piko/wdk/encoding` package provides four groups of helpers:

- A generic Base-X encoder (`*Encoding`) that works with any alphabet without repeated characters.
- Ready-made functions for Base-36 and Base-58, the most common short-string formats.
- UUID v7 generators, which produce sortable IDs.
- Short-UUID helpers that pack a UUID into a compact Base-58 string.

For Base-64, Base-32 and hex, Go's standard library packages `encoding/base64`, `encoding/base32` and `encoding/hex` cover the formats, so this package has no factory functions that duplicate them.

## Base-X encoder

The generic encoder takes any alphabet:

```go
type Encoding struct { /* ... */ }

func NewEncoding(alphabet string) (*Encoding, error)

func (enc *Encoding) EncodeBytes(data []byte) string
func (enc *Encoding) TryEncodeBytes(data []byte) (string, error)
func (enc *Encoding) DecodeBytes(input string) ([]byte, error)
func (enc *Encoding) EncodeUint64(value uint64) string
func (enc *Encoding) DecodeUint64(input string) (uint64, error)

func SetMaxBaseXInputBytes(limit int)
func MaxBaseXInputBytes() int
```

`NewEncoding` rejects an empty alphabet with `ErrAlphabetEmpty` and an alphabet with repeated characters with `ErrAlphabetAmbiguous`. The length of the alphabet sets the base.

The generic encoder's work grows with the square of the input length, so it caps its input at 16 KiB by default. `DecodeBytes` and `TryEncodeBytes` return an error that wraps `ErrBaseXInputTooLarge` for input over the cap, while `EncodeBytes` returns an empty string. `SetMaxBaseXInputBytes` changes the cap for the whole process, and a value of zero or less restores the default. `MaxBaseXInputBytes` returns the current cap. Alphabets with a fast path in the standard library, such as Base-64 and hex, are not capped.

## Alphabet constants

The package defines these alphabets:

| Constant | Alphabet |
|---|---|
| `StdBase64Alphabet` | RFC 4648 standard Base-64 (`A-Z a-z 0-9 + /`). |
| `URLBase64Alphabet` | RFC 4648 URL-safe Base-64 (`A-Z a-z 0-9 - _`). |
| `StdHexAlphabetLower` | `0123456789abcdef`. |
| `StdHexAlphabetUpper` | `0123456789ABCDEF`. |
| `StdBase32Alphabet` | RFC 4648 Base-32 (`A-Z 2-7`). |
| `HexBase32Alphabet` | RFC 4648 extended-hex Base-32 (`0-9 A-V`). |

Callers that need an encoder built from one of these alphabets can pass it straight to `NewEncoding`, as in `NewEncoding(StdBase64Alphabet)`.

## Base-36

These functions use the Base-36 alphabet `0-9 A-Z`, through the ready-made `Base36Encoding`:

```go
func EncodeBytesBase36(data []byte) string
func DecodeBytesBase36(input string) ([]byte, error)
func EncodeUint64Base36(value uint64) string
func DecodeUint64Base36(input string) (uint64, error)
```

## Base-58

These functions use the Base-58 alphabet, through the ready-made `Base58Encoding`:

```go
func EncodeBytesBase58(data []byte) string
func DecodeBytesBase58(input string) ([]byte, error)
func EncodeUint64Base58(value uint64) string
func DecodeUint64Base58(input string) (uint64, error)
```

The Base-58 alphabet leaves out the easily confused `0`, `O`, `I` and `l`, so encoded strings are safe to read aloud or copy by hand.

## UUID v7

UUID v7 values sort by creation time, which makes them cheap to index in a database. These functions create them:

```go
func NewV7At(t time.Time) (uuid.UUID, error)
func NewV7AtFromReader(r io.Reader, t time.Time) (uuid.UUID, error)
func NewV7MinAt(t time.Time) uuid.UUID
func NewV7MaxAt(t time.Time) uuid.UUID
func ResetLastV7timeAt()
```

| Function | Purpose |
|---|---|
| `NewV7At(t)` | A new v7 UUID stamped at `t`. Output stays in ascending order within the process, even when two calls share a millisecond or the supplied times go backwards. |
| `NewV7AtFromReader(r, t)` | Works like `NewV7At`, but reads randomness from `r`, which is useful in tests. |
| `NewV7MinAt(t)` | The lexicographically smallest UUID v7 with timestamp `t`, which suits the lower bound of a range. |
| `NewV7MaxAt(t)` | The lexicographically largest UUID v7 with timestamp `t`, which suits the upper bound of a range. |
| `ResetLastV7timeAt()` | Resets the per-process ordering state. It is meant for tests only. |

## Short-UUID helpers

These helpers pack a UUID into a compact string in three ways:

```go
// Base64URL short string (RFC 4648 URL-safe, 22 chars).
func UUIDToShortString(id uuid.UUID) string
func ShortStringToUUID(s string) (uuid.UUID, error)
func MustShortStringToUUID(s string) uuid.UUID

// Base-58 short string (21-22 chars). Uses the unambiguous Base-58 alphabet.
func UUIDToBase58String(id uuid.UUID) string
func Base58StringToUUID(s string) (uuid.UUID, error)
func MustBase58StringToUUID(s string) uuid.UUID

// Even shorter (drops the variant and version bits and rebuilds them on decode).
// Decoding needs the version. Output is 21 chars.
func UUIDToShorterString(id uuid.UUID) string
func ShorterStringToUUID(s string, version int) (uuid.UUID, error)
func ShorterStringToUUIDv1(s string) (uuid.UUID, error)
func ShorterStringToUUIDv4(s string) (uuid.UUID, error)
func ShorterStringToUUIDv7(s string) (uuid.UUID, error)
func MustShorterStringToUUID(s string, version int) uuid.UUID
```

`UUIDToShortString` and `UUIDToBase58String` use different alphabets and give different strings. `UUIDToShortString` gives the canonical URL-safe form, and `UUIDToBase58String` gives a form that people can read aloud or copy by hand. The "shorter" form saves length at the cost of flexibility, because the encoded string leaves out the version, so the decoder must already know it.

## Errors

The package defines these sentinel errors:

| Sentinel | Meaning |
|---|---|
| `ErrAlphabetEmpty` | The caller passed an empty alphabet to `NewEncoding`. |
| `ErrAlphabetAmbiguous` | The caller passed an alphabet with a repeated character to `NewEncoding`. |
| `ErrBaseXInputTooLarge` | The input to the generic Base-X encoder exceeds the size cap. |

Each error can be matched with `errors.Is`.

## See also

- The source is [`wdk/encoding/`](https://github.com/piko-sh/piko/tree/master/wdk/encoding).
- `encoding/base64`, `encoding/base32` and `encoding/hex` in the Go standard library for those alphabets.
