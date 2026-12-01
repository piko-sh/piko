---
title: How to expand secret placeholders at start-up
description: Use the wdk/config resolver kit (or your own) to expand placeholder strings into concrete values before you pass them to Piko.
nav:
  sidebar:
    section: "how-to"
    subsection: "security"
    order: 25
---

# How to expand secret placeholders at start-up

Piko takes its settings through the `With*` options you call in `func main`. Apart from a few variables such as `PIKO_LOG_LEVEL` and `PIKO_PORT`, which set defaults that those options override, it reads no settings from the environment. To keep secrets out of the binary and out of version control, either expand placeholder strings yourself before passing them to the matching option, or pass the placeholder straight to the option and let Piko expand it at bootstrap, as [Let Piko expand placeholders in options](#let-piko-expand-placeholders-in-options) shows.

Piko ships an optional utility at `piko.sh/piko/wdk/config` that handles the placeholder pattern. It includes built-in resolvers for common stores (`env:`, `file:`, `base64:`, AWS Secrets Manager, GCP Secret Manager, Azure Key Vault, Kubernetes Secrets and HashiCorp Vault), and you can write your own resolver, because the `Resolver` interface is small and independent of the rest of the framework. [About configuration](../../explanation/about-configuration.md) describes the bigger picture, and [About secrets](../../explanation/about-secrets.md) compares this approach with lazily loaded `Secret[T]` values.

## The placeholder pattern

A placeholder is a string with a recognised prefix, and each prefix maps to a resolver. The built-in resolvers under `wdk/config` recognise these forms:

```text
env:DB_PASSWORD
file:/run/secrets/db_password
base64:aGVsbG8=
vault:secret/app#db_password
aws-secret:prod/app-db#password
azure-kv:my-vault/db-password
gcp-secret:projects/my-project/secrets/db-password/versions/latest
kubernetes-secret:default/app-secrets#db_password
```

Your application configuration holds these strings. At startup you ask the resolver kit to resolve them, and then you pass the concrete values to Piko.

## Use the built-in `wdk/config` kit

The kit exposes a `Load` convenience function that takes a struct pointer and a `LoaderOptions` value. Pass any extra resolvers you need on `LoaderOptions.Resolvers`, then forward the resolved values to the appropriate `With*` option:

```go
package main

import (
    "context"
    "log"
    "os"

    "piko.sh/piko"
    "piko.sh/piko/wdk/config"
    "piko.sh/piko/wdk/config/config_resolver_vault"
)

type AppConfig struct {
    DatabaseURL   string
    CSRFSecret    string
    PresignSecret string
}

func main() {
    vaultResolver, err := config_resolver_vault.NewResolver()
    if err != nil {
        log.Fatalf("creating vault resolver: %v", err)
    }

    cfg := AppConfig{
        DatabaseURL:   "vault:secret/app#database_url",
        CSRFSecret:    "env:CSRF_SECRET",
        PresignSecret: "file:/run/secrets/presign_secret",
    }

    ctx := context.Background()
    if _, err := config.Load(ctx, &cfg, config.LoaderOptions{
        Resolvers: []config.Resolver{vaultResolver},
    }); err != nil {
        log.Fatalf("resolving config: %v", err)
    }

    ssr := piko.New(
        piko.WithPostgresURL(cfg.DatabaseURL),
        piko.WithCSRFSecret([]byte(cfg.CSRFSecret)),
    )
    mode := piko.RunModeDev
    if len(os.Args) > 1 {
        mode = os.Args[1]
    }
    if err := ssr.Run(mode); err != nil {
        log.Fatal(err)
    }
}
```

`config.Load` registers the dependency-free defaults (`env:`, `file:`, `base64:`) automatically, so the loader resolves the `env:` and `file:` placeholders above without any extra wiring. The heavier resolvers (Vault, AWS, Azure, GCP, Kubernetes) each need their own client, so you construct them and pass them in yourself.

The Vault resolver builds its own client from `VAULT_ADDR`, `VAULT_TOKEN` and `VAULT_NAMESPACE`. Because building the client can fail, its constructor returns `(*Resolver, error)`, and you should always handle the error.

To register resolvers once at process start instead, use the global registry:

```go
if err := config_resolver_vault.Register(); err != nil {
    log.Fatalf("registering vault resolver: %v", err)
}

if _, err := config.Load(ctx, &cfg, config.LoaderOptions{
    UseGlobalResolvers: true,
}); err != nil {
    log.Fatalf("resolving config: %v", err)
}
```

`config_resolver_vault.Register()` is shorthand for calling `NewResolver()` followed by `config.RegisterResolver(...)`. The other built-in resolvers (`config_resolver_aws`, `config_resolver_azure`, `config_resolver_gcp`, `config_resolver_kubernetes`) expose the same `NewResolver` and `Register` pair. The AWS and GCP variants take a `context.Context` as their first argument because they authenticate eagerly, so you call `config_resolver_aws.NewResolver(ctx)` and `config_resolver_aws.Register(ctx)`.

## Let Piko expand placeholders in options

Piko expands placeholder strings passed directly to `With*` options at bootstrap. The `env:`, `file:` and `base64:` resolvers are always available. Register any other resolver with `piko.WithConfigResolvers`:

```go
vaultResolver, err := config_resolver_vault.NewResolver()
if err != nil {
    log.Fatalf("creating vault resolver: %v", err)
}

ssr := piko.New(
    piko.WithConfigResolvers(vaultResolver),
    piko.WithPublicDomain("env:PUBLIC_DOMAIN"),
    piko.WithPostgresURL("vault:secret/app#database_url"),
)
```

Resolvers passed to `WithConfigResolvers` also go into the global resolver registry, so `piko.Secret[T]` fields with the same prefixes resolve through them when acquired. A resolver registered under `env:`, `file:` or `base64:` replaces the built-in one in both places. A resolution failure aborts bootstrap with an error naming the field and placeholder.

## Write a custom resolver

When none of the built-in resolvers fits your secret store, write your own. The `Resolver` interface is deliberately small:

```go
type Resolver interface {
    GetPrefix() string
    Resolve(ctx context.Context, value string) (string, error)
}
```

Implement it for any source that holds your secrets. The example below uses the prefix `myvault:`, because a second resolver with the same prefix replaces the first, so it must not clash with the built-in `vault:` resolver. The resolver depends on a one-method `KVReader` interface rather than on the Vault client directly, which lets a test pass in a fake. In production, pass `client.KVv2("secret")`:

```go
package myvault

import (
    "context"
    "fmt"
    "strings"

    vault "github.com/hashicorp/vault/api"
)

// KVReader is the part of the Vault KV v2 client the resolver uses.
type KVReader interface {
    Get(ctx context.Context, secretPath string) (*vault.KVSecret, error)
}

type Resolver struct {
    kv KVReader
}

func NewResolver(kv KVReader) *Resolver {
    return &Resolver{kv: kv}
}

func (r *Resolver) GetPrefix() string {
    return "myvault:"
}

func (r *Resolver) Resolve(ctx context.Context, value string) (string, error) {
    path, field, ok := strings.Cut(value, "#")
    if !ok {
        return "", fmt.Errorf("myvault: expected path#field, got %q", value)
    }
    secret, err := r.kv.Get(ctx, path)
    if err != nil {
        return "", fmt.Errorf("myvault: %w", err)
    }
    raw, ok := secret.Data[field]
    if !ok {
        return "", fmt.Errorf("myvault: field %q not found at %q", field, path)
    }
    return fmt.Sprint(raw), nil
}
```

If your store can fetch several values in one call, as the AWS Secrets Manager batch APIs can, also implement the optional `config.BatchResolver` interface. Its `ResolveBatch` method returns a map from each input value to its resolved value:

```go
func (r *Resolver) ResolveBatch(ctx context.Context, values []string) (map[string]string, error) {
    resolved := make(map[string]string, len(values))
    // Fetch every requested secret in a single API call and fill resolved.
    return resolved, nil
}
```

The loader uses the batch form when several placeholders share the same prefix.

## Pass resolved values to Piko options

After resolution the values are plain strings, so pass each one to the matching `With*` option:

```go
ssr := piko.New(
    piko.WithPostgresURL(cfg.DatabaseURL),
    piko.WithCSRFSecret([]byte(cfg.CSRFSecret)),
    piko.WithStoragePresignSecret(cfg.PresignSecret),
)
```

If you want to delay materialising a value until just before use, use Piko's `Secret[T]` primitive instead, as the [secrets API reference](../../reference/secrets-api.md) and the [secrets how-to](../secrets.md) describe.

## Custom AWS Secrets Manager resolver example

Piko already ships an AWS Secrets Manager resolver under the `aws-secret:` prefix in `piko.sh/piko/wdk/config/config_resolver_aws`. You might still write your own, for example to inject a pre-configured client or to use a different policy for extracting keys. The example below uses the prefix `aws-sm:` so that it does not collide with the built-in resolver:

```go
package awssecretsmanager

import (
    "context"
    "encoding/json"
    "fmt"
    "strings"

    "github.com/aws/aws-sdk-go-v2/service/secretsmanager"
)

type Resolver struct {
    client *secretsmanager.Client
}

func NewResolver(client *secretsmanager.Client) *Resolver {
    return &Resolver{client: client}
}

func (r *Resolver) GetPrefix() string { return "aws-sm:" }

func (r *Resolver) Resolve(ctx context.Context, value string) (string, error) {
    secretID, field, hasField := strings.Cut(value, "#")

    out, err := r.client.GetSecretValue(ctx, &secretsmanager.GetSecretValueInput{
        SecretId: &secretID,
    })
    if err != nil {
        return "", fmt.Errorf("aws-sm: %w", err)
    }
    if out.SecretString == nil {
        return "", fmt.Errorf("aws-sm: %q has no string value", secretID)
    }
    if !hasField {
        return *out.SecretString, nil
    }
    var parsed map[string]string
    if err := json.Unmarshal([]byte(*out.SecretString), &parsed); err != nil {
        return "", fmt.Errorf("aws-sm: %q is not a JSON object", secretID)
    }
    raw, ok := parsed[field]
    if !ok {
        return "", fmt.Errorf("aws-sm: field %q not found in %q", field, secretID)
    }
    return raw, nil
}
```

Reference the custom resolver with `aws-sm:prod/app-db#password`, although the built-in resolver covers most cases with `aws-secret:prod/app-db#password`.

## Caching

The loader caches resolved values for the duration of one resolution pass, so two placeholders with the same value share one API call. Resolvers do not cache across passes, which means every placeholder is fetched again when you reload.

If a custom resolver talks to a slow backend and you reload often, consider caching inside the resolver, as long as the memory cost is worth it.

## Error handling

If a resolver returns an error, the `config.Load` call fails, and `func main` should exit before calling `piko.New`. Treat resolver errors as fatal, because a missing secret means the server would run misconfigured.

For optional values (secrets that default to empty), let the resolver return the empty string and validate the field yourself.

## Test the resolver

Because the resolver depends on `KVReader`, you can test it with a fake that needs no running Vault:

```go
type fakeKV struct {
    secrets map[string]map[string]any
}

func (f *fakeKV) Get(_ context.Context, secretPath string) (*vault.KVSecret, error) {
    data, ok := f.secrets[secretPath]
    if !ok {
        return nil, fmt.Errorf("no secret at %q", secretPath)
    }
    return &vault.KVSecret{Data: data}, nil
}

func TestVaultResolver_Resolve(t *testing.T) {
    kv := &fakeKV{
        secrets: map[string]map[string]any{
            "app": {"db_password": "hunter2"},
        },
    }
    r := myvault.NewResolver(kv)

    got, err := r.Resolve(context.Background(), "app#db_password")
    if err != nil {
        t.Fatalf("resolve: %v", err)
    }
    if got != "hunter2" {
        t.Fatalf("got %q, want %q", got, "hunter2")
    }
}
```

## See also

- [About configuration](../../explanation/about-configuration.md) for why Piko stays out of the loader business.
- [About secrets](../../explanation/about-secrets.md) for when to choose start-up expansion over `Secret[T]`.
- [How to load secrets lazily with Secret[T]](../secrets.md) for using `Secret[T]` with resolvers at request time.
- [Config API reference](../../reference/config-api.md) for every loader option, pass and built-in resolver.
- [Bootstrap options reference](../../reference/bootstrap-options.md) for the full surface of `With*` options the resolved values can flow into.
- [Secrets API reference](../../reference/secrets-api.md) for Piko's typed `Secret[T]` primitives.
