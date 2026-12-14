---
title: Runtime symbols
description: Go packages and functions available inside PK template expressions and the interpreted-mode runtime.
nav:
  sidebar:
    section: "reference"
    subsection: "bootstrap"
    order: 20
---

# Runtime symbols

Piko compiles template expressions to Go. In interpreted mode (`dev-i`), [Pipit](https://github.com/piko-sh/pipit) executes that code using its standard-library symbol tables and Piko runtime symbols from `wdk/interp/interp_piko_symbols`.

The package manifests are [`pipit-symbols-stdlib.yaml`](https://github.com/piko-sh/pipit/blob/master/pipit-symbols-stdlib.yaml) and [`piko-symbols-runtime.yaml`](https://github.com/piko-sh/piko/blob/master/piko-symbols-runtime.yaml). Local project packages can also compile from source, but a registered native package takes precedence over compiling the same package from source.

## Standard-library packages

The table below lists standard-library packages commonly used in templates. Pipit's [standard-library manifest](https://github.com/piko-sh/pipit/blob/master/pipit-symbols-stdlib.yaml) lists the full set. Expressions use package-qualified names such as `strings.ToUpper(state.Name)`.

| Package | Typical uses in templates |
|---|---|
| `bytes` | Byte-slice manipulation. |
| `context` | Context values (rarely used inside templates directly). |
| `encoding/base64` | Encode or decode base64. |
| `encoding/json` | Marshal into inline JSON-LD. |
| `errors` | Check for specific error types. |
| `fmt` | `Sprintf` and friends for formatted output. |
| `html` | HTML escaping beyond what interpolation already provides. |
| `io` | Reader/writer interfaces (rarely used). |
| `math` | Arithmetic helpers such as `Ceil`, `Floor` and `Abs`. |
| `os` | Environment access. |
| `path` | URL and file path manipulation. |
| `regexp` | Regex matching and replacement. |
| `sort` | Sort slices in place. |
| `strconv` | String-to-number and number-to-string conversions. |
| `strings` | String manipulation with functions such as `Contains`, `Split` and `ToUpper`. |
| `sync` | Concurrency primitives (rarely used inside templates). |
| `time` | `time.Now()`, duration parsing, formatting. |

## Generic packages

For generic packages, Pipit pre-compiles a fixed set of element types, which the following sections list. Calls with other element types fall back to a slower reflection-based path where Pipit provides one, and the rest need a non-generic equivalent such as `sort.Slice`.

### `slices`

Pipit pre-compiles the `slices` functions for the following element types: `string`, `int`, `int8`, `int16`, `int32`, `int64`, `uint`, `uint8` (`byte`), `uint16`, `uint32`, `uint64`, `float32`, `float64`, `bool`.

Some functions need ordered elements, so they exclude `bool`:

| Function | Element types |
|---|---|
| `slices.BinarySearch` | all the above except `bool` |
| `slices.Compare` | all the above except `bool` |
| `slices.IsSorted` | all the above except `bool` |
| `slices.Max` | all the above except `bool` |
| `slices.Min` | all the above except `bool` |
| `slices.Sort` | all the above except `bool` |

### `maps`

Pipit pre-compiles the `maps` functions for the key types `string`, `int`, `int32` and `int64`, and for the value types `string`, `int`, `int32`, `int64`, `float64`, `bool` and `any`.

### `cmp`

Pipit pre-compiles the `cmp` functions for the following element types: `string`, `int`, `int8`, `int16`, `int32`, `int64`, `uint`, `uint8` (`byte`), `uint16`, `uint32`, `uint64`, `float32`, `float64`.

## Piko runtime packages

The Piko tree vendors the following packages into `wdk/interp/interp_piko_symbols`.

### `piko.sh/piko`

This package holds the top-level Piko types and helpers. It carries the build tag `!js`, so WebAssembly targets, where the server runtime is unavailable, exclude it. The following pages document its symbols:

- [Server actions reference](server-actions.md) for `ActionMetadata`, `ValidationField` and the cookie helpers.
- [Metadata fields reference](metadata-fields.md) for `Metadata`, `OGTag` and `MetaTag`.
- [SEO API reference](seo-api.md) for `AlternateLink`.
- [Collections API reference](collections-api.md) for `GetData`, `GetSections` and `GetAllCollectionItems`.
- [Errors reference](errors.md) for error types.

### `piko.sh/piko/wdk/binder`

This package binds form values, JSON and maps into typed Go structs. Each entry point takes a context, a destination pointer and the source payload, as the following table shows.

| Symbol | Signature |
|---|---|
| `binder.Bind` | `Bind(ctx, dest any, src map[string][]string, opts ...Option) error`, which binds URL and form values. |
| `binder.BindMap` | `BindMap(ctx, dest any, src map[string]any, opts ...Option) error`, which binds a generic map. |
| `binder.BindJSON` | `BindJSON(ctx, dest any, src []byte, opts ...Option) error`, which binds a JSON payload. |
| `binder.IgnoreUnknownKeys`, `binder.WithMaxSliceSize`, `binder.WithMaxPathDepth`, `binder.WithMaxPathLength`, `binder.WithMaxFieldCount`, `binder.WithMaxValueLength` | Per-call `Option` constructors. |
| `binder.RegisterConverter`, `binder.SetMaxFormFields`, and related helpers | Process-wide configuration. Call once at bootstrap. |

### `piko.sh/piko/wdk/logger`

This package provides structured logging on top of `log/slog`. It exposes the context helpers and attribute constructors that the following table lists.

| Symbol | Purpose |
|---|---|
| `logger.From(ctx, fallback)` | Returns the logger stored on `ctx`, falling back to `fallback`. |
| `logger.WithLogger(ctx, log)` | Stores a logger on `ctx` for downstream retrieval. |
| `logger.MustFrom(ctx)` | Like `From`, but panics if no logger is present. |
| `logger.GetLogger(name)` | Retrieves a named package/component logger. |
| `logger.String`, `logger.Int`, `logger.Int64`, `logger.Uint64`, `logger.Float64`, `logger.Bool`, `logger.Time`, `logger.Duration`, `logger.Error`, `logger.Field`, `logger.Strings` | Attribute constructors for structured fields. |
| `logger.LevelTrace`, `logger.LevelDebug`, `logger.LevelInfo`, `logger.LevelNotice`, `logger.LevelWarn`, `logger.LevelError` | Level constants. |
| `logger.AddPrettyOutput`, `logger.AddJSONOutput`, `logger.AddFileOutput`, `logger.WithLevel`, `logger.WithJSON`, `logger.WithNoColour` | Output configuration. |

A template script block typically fetches the logger from the request context and logs with typed attributes:

```go
ctx, log := logger.From(r.Context(), logger.GetLogger("page"))
log.Info(ctx, "rendering", logger.String("path", r.URL().Path))
```

### `piko.sh/piko/wdk/runtime`

This package holds the runtime collection, section, navigation and search helpers. It mirrors the top-level `piko.*` collection symbols for use inside generated code and interpreted scripts. See [Collections API reference](collections-api.md) for the full surface.

Its common entry points are `GetData[T]`, `GetSections`, `GetSectionsTree`, `GetAllCollectionItems`, `BuildNavigationFromMetadata`, `SearchCollection`, `QuickSearch`, `FetchCollection`, `RegisterRuntimeProvider`, `Filter`/`FilterGroup`/`SortOption`/`PaginationOptions` and the `FilterOp*` / `Sort*` constants.

### `piko.sh/piko/wdk/schema`

Use the [verification presets](schemas.md#reading-frames-safely) to open frames and `IsTruncated` or `IsSchemaMismatch` to classify errors.

### `piko.sh/periwinkle/wire`

The Periwinkle runtime provides frame headers, error types and options such as `wire.WithMaxBytes` and `wire.WithChecksum`.

Use compiled development mode (`piko dev`) for projects that import generated schema packages. Interpreted mode (`piko dev-i`) does not support those imports.

### `piko.sh/safeconv`

This package provides saturating integer conversions. It exposes about 40 typed conversions (for example `IntToUint8` and `Int64ToInt32`), their panicking `Must*` variants, and the generic `ToUint64[T integer]`. See [safeconv API reference](safeconv-api.md) for the full list.

## Register custom symbols

`(*SSRServer).WithSymbols` registers native package symbols before `Run`. Each map entry associates an import path with its exported names and reflection values, as in the following example.

```go
import (
    "reflect"

    "piko.sh/piko"
    "piko.sh/piko/wdk/interp/interp_provider_pipit"

    "myapp/util"
)

func main() {
    server := piko.New()
    server.WithInterpreterProvider(interp_provider_pipit.NewProvider())

    server.WithSymbols(map[string]map[string]reflect.Value{
        "myapp/util": {
            "FormatPrice": reflect.ValueOf(util.FormatPrice),
            "Currency":    reflect.ValueOf((*util.Currency)(nil)),
        },
    })

    // server.Run(piko.RunModeDevInterpreted)
}
```

`WithSymbols` and `WithInterpreterProvider` are methods on `*SSRServer`. Interpreted mode requires a provider, but additional symbols are optional. Compiled `dev` and `prod` builds resolve the same identifiers at compile time.

`piko extract generate` produces symbol tables from `piko-symbols.yaml`, and its default output package, `internal/piko_symbols`, exports the map as `piko_symbols.Symbols`. See [how to run interpreted mode](../how-to/interpreted-mode.md#add-native-package-symbols) for discovery, generation, and registration steps.

## See also

- [Template syntax reference](template-syntax.md).
- [Schemas reference](schemas.md) for the generated packages that use `wdk/schema` and `periwinkle/wire`.
- [About interpreted mode](../explanation/about-interpreted-mode.md) for when `dev-i` and custom symbols matter.
- [PK file format reference](pk-file-format.md).
- [Collections API reference](collections-api.md) for the full `piko.sh/piko/wdk/runtime` surface.
- [How to build a Markdown-driven page](../how-to/collections/markdown.md) for a worked `GetData` / `GetSections` flow.
- [How to handle form submissions with actions](../how-to/actions/forms.md) for `ActionMetadata` and `ValidationField` in context.
- Source files: [`pipit-symbols-stdlib.yaml`](https://github.com/piko-sh/pipit/blob/master/pipit-symbols-stdlib.yaml), [`piko-symbols-runtime.yaml`](https://github.com/piko-sh/piko/blob/master/piko-symbols-runtime.yaml).
