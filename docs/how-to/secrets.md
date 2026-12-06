---
title: How to load secrets lazily with Secret[T]
description: Declare a Secret[T], acquire scoped access, release the handle, register a resolver and write a custom one.
nav:
  sidebar:
    section: "how-to"
    subsection: "security"
    order: 20
---

# How to load secrets lazily with Secret[T]

A `Secret[T]` stores a reference to a secret value and resolves the value on demand instead of at start-up. Piko loads the value into memory only when an action needs it, and the holder releases it when finished. This guide shows the common patterns, and the [secrets API reference](../reference/secrets-api.md) describes every type and method. If you only need to turn placeholders into plain values once at start-up, follow [How to expand secret placeholders at start-up](deployment/secrets-resolvers.md) instead, and [About secrets](../explanation/about-secrets.md) compares the two approaches.

## Declare a secret in your application config

Use `piko.Secret[T]` fields where you would otherwise hold a raw string, and fill each one by passing `UnmarshalText` a placeholder that starts with a resolver prefix:

```go
type AppConfig struct {
    OpenAIKey     piko.Secret[string]
    WebhookSecret piko.Secret[string]
    SigningKey    piko.Secret[[]byte]
}

var cfg AppConfig
if err := cfg.OpenAIKey.UnmarshalText([]byte("env:OPENAI_API_KEY")); err != nil {
    return err
}
if err := cfg.WebhookSecret.UnmarshalText([]byte("vault:kv/stripe#webhook_secret")); err != nil {
    return err
}
if err := cfg.SigningKey.UnmarshalText([]byte("aws-secret:myapp/signing-key")); err != nil {
    return err
}
```

`Secret[T]` implements `encoding.TextUnmarshaler`, so in production your configuration loader, such as koanf, viper or envconfig, calls `UnmarshalText` on each field when it reads the placeholder string from the environment, a file or struct tags.

Each prefix maps to a resolver. The `env:`, `file:` and `base64:` resolvers are built in and work without any registration. `env:` reads an environment variable, `file:` reads a file and trims it, and `base64:` decodes the value. `wdk/config` provides resolvers for HashiCorp Vault (`vault:`), AWS Secrets Manager (`aws-secret:`), Azure Key Vault (`azure-kv:`), GCP Secret Manager (`gcp-secret:`) and Kubernetes Secrets (`kubernetes-secret:`), which you register with `piko.WithConfigResolvers` or `config.RegisterResolver`. A registered resolver replaces a built-in one with the same prefix. Write your own resolver only for a source that none of these cover.

Use `Secret[string]` for text and `Secret[[]byte]` for binary secrets. The binary form stores the value in `SecureBytes`, which is memory locked with `mmap` and `mlock`, so the garbage collector cannot copy it.

## Acquire and release

Acquire the value for the shortest time you need it, then read it from the handle:

```go
func (a *CallOpenAIAction) Call(input PromptInput) (Response, error) {
    handle, err := cfg.OpenAIKey.Acquire(a.Ctx())
    if err != nil {
        return Response{}, fmt.Errorf("acquiring openai key: %w", err)
    }
    defer handle.Close()

    apiKey, err := handle.Value()
    if err != nil {
        return Response{}, err
    }

    client := openai.NewClient(apiKey)
    result, err := client.Complete(a.Ctx(), input.Prompt)
    if err != nil {
        return Response{}, err
    }

    return Response{Text: result.Text}, nil
}
```

Always defer `Close()`, because Piko keeps the secret value in memory while any handle is open and releases it when the last handle closes.

## Handle errors

`Acquire` can return the following errors:

| Error | Reason |
|---|---|
| `piko.ErrSecretNotSet` | The secret never received a value, usually because the configuration key is missing. |
| `piko.ErrSecretClosed` | The shutdown sequence has closed the secret. |
| `piko.ErrSecretResolutionFailed` | The resolver returned an error, for example because Vault is unreachable. |
| `piko.ErrNoResolver` | No resolver handles the secret's URI prefix. |

Use `errors.Is` to tell them apart.

## Register a built-in resolver

The store resolvers that `wdk/config` ships, such as the Vault and AWS resolvers, each need a client for their store, so you create and register them yourself before the first `Acquire`. Each resolver package has a `Register` function that builds the resolver and adds it to the global resolver registry, which is where a `Secret[T]` looks up its prefix. The Vault resolver reads `VAULT_ADDR`, `VAULT_TOKEN` and `VAULT_NAMESPACE` from the environment:

```go
import "piko.sh/piko/wdk/config/config_resolver_vault"

if err := config_resolver_vault.Register(); err != nil {
    log.Fatalf("registering vault resolver: %v", err)
}
```

The AWS, Azure, GCP and Kubernetes packages follow the same pattern, although the AWS and GCP versions take a `context.Context` because they authenticate straight away, so you call `config_resolver_aws.Register(ctx)`. [How to expand secret placeholders at start-up](deployment/secrets-resolvers.md#use-the-built-in-wdkconfig-kit) lists the placeholder form each one accepts.

## Write a custom resolver

When none of the built-in resolvers covers your store, write your own. A resolver implements `piko.ConfigResolver`, which has two methods, `GetPrefix` and `Resolve`. The following resolver fetches secrets from an in-house secrets service over HTTP:

```go
package resolvers

import (
    "context"
    "fmt"
    "io"
    "net/http"
    "net/url"
)

type SecretsServiceResolver struct {
    baseURL    string
    httpClient *http.Client
}

func NewSecretsServiceResolver(baseURL string) *SecretsServiceResolver {
    return &SecretsServiceResolver{baseURL: baseURL, httpClient: http.DefaultClient}
}

func (r *SecretsServiceResolver) GetPrefix() string { return "secrets-service:" }

func (r *SecretsServiceResolver) Resolve(ctx context.Context, value string) (string, error) {
    // value is the lookup key with the prefix already stripped, such as "stripe-webhook".
    endpoint := r.baseURL + "/secrets/" + url.PathEscape(value)
    req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
    if err != nil {
        return "", err
    }
    resp, err := r.httpClient.Do(req)
    if err != nil {
        return "", fmt.Errorf("fetching secret %q: %w", value, err)
    }
    defer resp.Body.Close()
    if resp.StatusCode != http.StatusOK {
        return "", fmt.Errorf("fetching secret %q: status %d", value, resp.StatusCode)
    }
    body, err := io.ReadAll(resp.Body)
    if err != nil {
        return "", fmt.Errorf("reading secret %q: %w", value, err)
    }
    return string(body), nil
}
```

The `Resolve` method receives the placeholder value with the prefix stripped and returns the resolved string. Piko converts the result to `[]byte` when the field type is `Secret[[]byte]`.

Register the resolver at bootstrap:

```go
ssr := piko.New(
    piko.WithConfigResolvers(resolvers.NewSecretsServiceResolver(os.Getenv("SECRETS_SERVICE_URL"))),
)
```

## Monitor secret usage

The secret manager reports how many secrets have registered and how many have resolved. In this example, `log` is a `*logger.Logger` from `piko.sh/piko/wdk/logger`:

```go
stats := piko.GetSecretManager().Stats()
log.Info(ctx, "secrets",
    logger.Int("total", stats.TotalSecrets),
    logger.Int("active", stats.ActiveSecrets),
)
```

## See also

- [Secrets API reference](../reference/secrets-api.md) for every type and method.
- [How to expand secret placeholders at start-up](deployment/secrets-resolvers.md) for the placeholder forms each shipped resolver accepts.
- [About secrets](../explanation/about-secrets.md) for when to choose `Secret[T]` over start-up expansion.
- [About configuration](../explanation/about-configuration.md) for the rationale behind resolvers and deploy-time secrets.
- [Bootstrap options reference](../reference/bootstrap-options.md) for `WithConfigResolvers`.
