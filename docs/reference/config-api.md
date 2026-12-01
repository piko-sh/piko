---
title: Config API
description: The wdk/config loader for your own application settings, its passes and struct tags, and the placeholder resolvers it ships.
nav:
  sidebar:
    section: "reference"
    subsection: "bootstrap"
    order: 35
---

# Config API

Use `piko.sh/piko/wdk/config` to load application settings into a Go struct and resolve placeholders such as `vault:secret/app#db_password`. Piko accepts its own server settings through bootstrap options. See [How to expand secret placeholders at start-up](../how-to/deployment/secrets-resolvers.md) and [About configuration](../explanation/about-configuration.md).

## Functions

```go
func Load(ctx context.Context, ptr any, opts LoaderOptions) (*LoadContext, error)
func NewLoader(opts LoaderOptions, options ...LoaderOption) *Loader
func WithDefaultResolvers() LoaderOption
func RegisterResolver(resolver Resolver) error
func NewFileResolver(sandbox safedisk.Sandbox) *FileResolver
func RegisterFlags(ptr any, prefix string) error
func ParseFlags() error
```

| Function | Behaviour |
|---|---|
| `Load` | Creates a loader with the `env:`, `file:` and `base64:` resolvers, fills the struct that `ptr` points to and returns a `LoadContext`. |
| `NewLoader` | Creates a reusable `Loader`. Pass `WithDefaultResolvers()` to add the `env:`, `file:` and `base64:` resolvers. Call `Load(ctx, ptr)` on the loader to fill a struct and `Close()` when you no longer need it. |
| `WithDefaultResolvers` | A `LoaderOption` that adds the `env:`, `file:` and `base64:` resolvers to a loader. |
| `RegisterResolver` | Adds a resolver to the global registry. A loader whose options set `UseGlobalResolvers` uses every resolver in this registry, and so does `piko.Secret[T]` when it resolves a value. A second resolver with the same prefix replaces the first. |
| `NewFileResolver` | Creates a `file:` resolver. When `sandbox` is not nil, the resolver can read files only inside that directory. |
| `RegisterFlags` | Registers the `flag` tags of a struct with the global flag set before `Load` runs, which you need only for custom flag parsing. |
| `ParseFlags` | Parses `os.Args` against the registered flags. `Load` calls it for you when the flags pass runs, and further calls do nothing. |

## `LoaderOptions`

`LoaderOptions` controls what a loader reads and in what order. Every field is optional:

| Field | Type | Description |
|---|---|---|
| `FilePaths` | `[]string` | JSON or YAML files to read, where a later file overrides an earlier one. |
| `StrictFile` | `bool` | Return an error when a file contains a field that the struct does not have. |
| `EnvPrefix` | `string` | A prefix added to every environment variable name. |
| `FlagPrefix` | `string` | A prefix added to every flag name, so `flag:"port"` with prefix `app` becomes `--app.port`. |
| `Resolvers` | `[]Resolver` | Extra resolvers for this loader. |
| `UseGlobalResolvers` | `bool` | Also use every resolver added with `RegisterResolver`. |
| `ResolverCacheTTL` | `*time.Duration` | How long to keep resolved values. Nil selects the 15-second default. A nonpositive duration turns caching off. |
| `ProgrammaticDefaults` | `any` | A struct whose values act as the lowest-priority defaults. |
| `ProgrammaticOverrides` | `any` | A struct whose non-zero fields replace loaded values during the override pass. |
| `Validator` | `StructValidator` | Checks `validate` tags after loading. Without one, the validation pass is skipped. |
| `PassOrder` | `[]Pass` | The passes to run, in order. Leave it empty for the default order. |

## Passes

A loader fills the struct in passes, and a later pass overrides the values an earlier one set. By default, the passes run in this order.

| Pass | Source |
|---|---|
| `PassDefaults` | `default` tags. |
| `PassProgrammatic` | The `ProgrammaticDefaults` struct, which fills only the fields that are still empty. |
| `PassFiles` | The files in `FilePaths`. |
| `PassDotEnv` | A `.env` file in the working directory. |
| `PassEnv` | Environment variables named by `env` tags. |
| `PassFlags` | Command-line flags named by `flag` tags. |
| `PassResolvers` | Placeholder strings, which the matching resolver replaces. |
| Programmatic overrides | Non-zero fields in `ProgrammaticOverrides` replace the loaded values. |
| `PassValidation` | `validate` tags, checked by `Validator`. |

Validation sees the programmatic overrides. Setting `PassOrder` replaces the entire default sequence. The public package does not expose a named constant for the override pass.

## Struct tags

The loader reads the following tags on each struct field:

| Tag | Meaning |
|---|---|
| `json`, `yaml` | The field's name in a configuration file. |
| `default` | The value to use when no other source sets the field. |
| `env` | The environment variable to read. |
| `flag` | The command-line flag to read, before `FlagPrefix` is added. |
| `validate` | Validation rules, which need a `Validator`. |

```go
type AppConfig struct {
    Port        int    `json:"port" env:"APP_PORT" flag:"port" default:"8080"`
    DatabaseURL string `json:"databaseUrl" env:"DATABASE_URL" validate:"required"`
}
```

## `LoadContext`

`Load` returns a `*LoadContext`, which records where each value came from. Its `FieldSources` map records sources such as `env` or `programmatic_override` by field path. Its `Target` field points to the populated struct.

## Resolvers

A resolver turns a placeholder into a value. It implements the following interface, and `Resolve` receives the placeholder with its prefix removed:

```go
type Resolver interface {
    GetPrefix() string
    Resolve(ctx context.Context, value string) (string, error)
}

type BatchResolver interface {
    Resolver
    ResolveBatch(ctx context.Context, values []string) (map[string]string, error)
}
```

A resolver that also implements `BatchResolver` receives all of its placeholders in one call, each with the prefix removed and without duplicates, which suits stores with a batch API.

### Built-in resolvers

For a shared prefix, a resolver in `LoaderOptions.Resolvers` takes precedence. Globally registered resolvers take precedence over the built-ins when `UseGlobalResolvers` is enabled.

| Prefix | Package | Constructor | Example placeholder |
|---|---|---|---|
| `env:` | `wdk/config` | Included by `Load` and `WithDefaultResolvers` | `env:DB_PASSWORD` |
| `file:` | `wdk/config` | Included by `Load` and `WithDefaultResolvers`, or `NewFileResolver(sandbox)` | `file:/run/secrets/db_password` |
| `base64:` | `wdk/config` | Included by `Load` and `WithDefaultResolvers` | `base64:aGVsbG8=` |
| `vault:` | `wdk/config/config_resolver_vault` | `NewResolver()` | `vault:secret/app#db_password` |
| `aws-secret:` | `wdk/config/config_resolver_aws` | `NewResolver(ctx)` | `aws-secret:prod/app-db#password` |
| `gcp-secret:` | `wdk/config/config_resolver_gcp` | `NewResolver(ctx)` | `gcp-secret:projects/my-project/secrets/db-password/versions/latest` |
| `azure-kv:` | `wdk/config/config_resolver_azure` | `NewResolver()` | `azure-kv:my-vault/db-password` |
| `kubernetes-secret:` | `wdk/config/config_resolver_kubernetes` | `NewResolver()` | `kubernetes-secret:default/app-secrets#db_password` |

Each sub-package constructor returns `(*Resolver, error)`, because it builds a client for its store from the environment. Each sub-package also has a `Register` function, which calls `NewResolver` and adds the result to the global registry with `RegisterResolver`. The AWS and GCP versions take a `context.Context`, so you call `Register(ctx)`.

## See also

- [How to expand secret placeholders at start-up](../how-to/deployment/secrets-resolvers.md) for loading a configuration struct and writing a custom resolver.
- [How to load secrets lazily with Secret[T]](../how-to/secrets.md) for resolving a secret only when code needs it.
- [Secrets API reference](secrets-api.md) for `Secret[T]` and its handles.
- [About secrets](../explanation/about-secrets.md) for how the two approaches compare.
