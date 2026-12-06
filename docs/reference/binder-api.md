---
title: Binder API
description: Bind form data, maps, and JSON into Go structs with security-bounded decoding.
nav:
  sidebar:
    section: "reference"
    subsection: "utilities"
    order: 220
---

# Binder API

The binder converts form data, JSON bodies and argument maps into typed action parameters. You can limit field count, path and value length, nesting depth and slice size.

## Entry points

The binder has three entry points, one for each input format:

```go
func Bind(ctx context.Context, destination any, source map[string][]string, opts ...Option) error
func BindMap(ctx context.Context, destination any, source map[string]any, opts ...Option) error
func BindJSON(ctx context.Context, destination any, source []byte, opts ...Option) error
```

`BindJSON` rejects input larger than 4 MiB. That error maps to 413 `PAYLOAD_TOO_LARGE` and matches `errors.Is(err, binder.ErrBindJSONTooLarge)`. JSON arrays, and scalar values other than `null`, map to 400 `BAD_REQUEST`. The response does not expose decoder details.

## Options

Each option changes the behaviour of a single call and leaves the process-wide defaults alone:

```go
func IgnoreUnknownKeys(ignore bool) Option
func WithMaxSliceSize(size int) Option
func WithMaxPathDepth(depth int) Option
func WithMaxPathLength(length int) Option
func WithMaxFieldCount(count int) Option
func WithMaxValueLength(length int) Option
func WithDocumentScaleLimits() Option
func WithValidation(validate bool) Option
```

| Option | Effect |
|---|---|
| `IgnoreUnknownKeys(ignore)` | Allows unknown keys when `true`, and reports them as errors when `false`. |
| `WithMaxSliceSize(size)` | Sets the maximum number of elements in any one slice. |
| `WithMaxPathDepth(depth)` | Sets the maximum nesting depth of a field path. |
| `WithMaxPathLength(length)` | Sets the maximum length of a field path. |
| `WithMaxFieldCount(count)` | Sets the maximum number of fields in the input. |
| `WithMaxValueLength(length)` | Sets the maximum length of a single value. |
| `WithDocumentScaleLimits()` | Raises the field-count, slice-size and value-length limits to document scale (100,000 fields, 50,000 slice elements and 4 MiB per value), for input such as inline markup or a data URI. |
| `WithValidation(validate)` | Validates the destination after binding succeeds. It has no effect unless a struct validator is installed with `SetStructValidator`. |

## Validation

The binder can check a bound struct against its `validate:"..."` tags, using these declarations:

```go
type StructValidator interface {
    Struct(s any) error
}

func SetStructValidator(v StructValidator)

type ValidationFailedError struct {
    Err    error
    Fields map[string][]string
}

var ErrValidationFailed error
```

`SetStructValidator` installs the validator that calls with `WithValidation(true)` use. When the destination breaks one of its tags, the call returns a `*ValidationFailedError`, which matches `errors.Is(err, binder.ErrValidationFailed)`. Its `Err` field holds the validator's own error, and `Fields` holds messages keyed by form field name when the validator can supply them.

## Action input source

`ActionInputSource` picks the map that one action input binds from:

```go
func ActionInputSource(arguments map[string]any, key string) map[string]any
```

For an action with one parameter, a nested map under its name supplies the fields. A missing key uses the whole argument map. A present key with any other type supplies an empty map. Actions with multiple parameters use `ActionNestedInputSource` for each name, so a missing key also supplies an empty map.

## Custom converters

`RegisterConverter` registers a conversion for a custom type:

```go
func RegisterConverter(typ any, converter ConverterFunc)
```

A custom type might be a typed ID or a time-zone-aware datetime. `ConverterFunc` has the signature `func(value string) (reflect.Value, error)`, so it takes the raw string input and returns a `reflect.Value` that carries the typed value, plus an error if the conversion fails.

## Global defaults

```go
func SetMaxFormFields(count int)
func SetMaxFormPathLength(length int)
func SetMaxFormValueLength(length int)
func SetMaxFormPathDepth(depth int)
func SetMaxSliceSize(size int)
func SetIgnoreUnknownKeys(ignore bool)
```

A per-call `Option` still overrides the matching default.

## Defaults

The binder starts with these limits:

| Limit | Default | Purpose |
|---|---|---|
| `MaxFormFields` | 1000 | Prevents hash-flooding. |
| `MaxFormPathLength` | 4096 | Bounds CPU from long paths. |
| `MaxFormValueLength` | 65536 | Bounds memory per field. |
| `MaxFormPathDepth` | 32 | Prevents stack overflow from deep nesting. |
| `MaxSliceSize` | 1000 | Bounds slice allocations. |
| `IgnoreUnknownKeys` | false | Rejects unknown keys unless a caller opts in. |

## See also

- [Server actions reference](server-actions.md) for the action dispatch surface.
- [How to handle form submissions with actions](../how-to/actions/forms.md) for task recipes.
