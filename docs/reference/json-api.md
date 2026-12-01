---
title: JSON API
description: Pluggable JSON encoding with an encoding/json default and optional Sonic backend.
nav:
  sidebar:
    section: "reference"
    subsection: "utilities"
    order: 295
---

# JSON API

Piko uses a package-level JSON facade, so it can swap the underlying encoder. The default is Go's `encoding/json`, and an optional Sonic-based provider is available for projects that need faster encoding and decoding.

## Types

| Type | Purpose |
|---|---|
| `Provider` | Interface that every JSON backend implements. |
| `API` | Frozen handle for encode and decode operations, which finds its backing provider on first use. |
| `Config` | Describes encoding behaviour. |
| `Encoder` | Writes JSON values to an output stream. |
| `Decoder` | Reads JSON values from an input stream. |
| `Pretoucher` | Interface for APIs that can prepare a type's codec before first use, through `Pretouch(t reflect.Type) error`. |

## Functions

```go
func Marshal(v any) ([]byte, error)
func MarshalIndent(v any, prefix, indent string) ([]byte, error)
func MarshalString(v any) (string, error)
func Unmarshal(data []byte, v any) error
func UnmarshalString(s string, v any) error
func ValidString(s string) bool
func NewEncoder(w io.Writer) Encoder
func NewDecoder(r io.Reader) Decoder
func Freeze(config Config) API
func Pretouch(t reflect.Type) error
func StdConfig() API
func DefaultConfig() API
```

| Function | Purpose |
|---|---|
| `Marshal` / `Unmarshal` | Encode and decode against a `[]byte`. |
| `MarshalIndent` | Encodes with indentation for readability. |
| `MarshalString` / `UnmarshalString` | String-typed variants for hot paths that already hold a `string`. |
| `ValidString` | Reports whether a string is well-formed JSON. |
| `NewEncoder` / `NewDecoder` | Streaming encode and decode. |
| `Freeze(config)` | Returns a frozen `API` that resolves its backing provider lazily on first use. |
| `Pretouch` | Pre-compiles the encode and decode paths for the given type, so the first call avoids the cost of reflection. |
| `StdConfig` | Returns an `API` whose behaviour matches the standard library. |
| `DefaultConfig` | Returns the high-performance default `API`. |

## Provider registration

Custom providers satisfy the `Provider` interface and must be activated in code. A provider package has no `init` function, so a blank import does nothing, and `Activate` must run from `main` before any JSON work happens:

```go
import sonicjson "piko.sh/piko/wdk/json/json_provider_sonic"

func main() {
    sonicjson.New().Activate()
}
```

`Activate` replaces the package-level JSON function variables in place. Without the call, Piko uses `encoding/json`.

## Pretouch

`Pretouch` pre-compiles a type's marshal and unmarshal paths before first use, as in this example:

```go
import (
    "reflect"

    "piko.sh/piko/wdk/json"
)

func init() {
    if err := json.Pretouch(reflect.TypeOf(MyType{})); err != nil {
        // Log and continue, because Pretouch is only an optimisation.
    }
}
```

Calling it from package `init`, or early in `main`, for frequently used types avoids the overhead on the first request. The package passes the call to whichever provider is active. If the active provider does not support pre-touching, the call does nothing.

## See also

The package documentation explains the design.

- [`doc.go`](https://github.com/piko-sh/piko/blob/master/wdk/json/doc.go) for why the encoder can be swapped.
