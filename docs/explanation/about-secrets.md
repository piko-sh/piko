---
title: About secrets
description: The two ways Piko helps you keep credentials out of source, lazy Secret[T] values and placeholder expansion at start-up, and when each one fits.
nav:
  sidebar:
    section: "explanation"
    subsection: "security"
    order: 20
---

# About secrets

A secret is any value that grants access to something, such as a database password, an API key or a signing key. Piko never reads secrets for you from a fixed place, because where they live depends on your platform. Instead it offers two tools that work from the same idea, a placeholder string such as `vault:kv/app#db_password` that names where the value lives, and a resolver that knows how to fetch it. This page explains how the two tools differ and when each one fits.

## Placeholders and resolvers

Both tools start from a placeholder, which is a short string with a prefix. The prefix, such as `env:`, `file:`, `vault:` or `aws-secret:`, picks a resolver, and the rest of the string tells that resolver what to fetch. Because the placeholder is safe to commit, your configuration can name every secret it needs without containing any of them, and the deploy environment decides what each placeholder resolves to.

`wdk/config` ships resolvers for environment variables, files, Base64 values, HashiCorp Vault, AWS Secrets Manager, GCP Secret Manager, Azure Key Vault and Kubernetes Secrets. A resolver is a small interface with a prefix and a `Resolve` method, so a store that none of these covers needs only a few lines of code.

## Expansion at start-up

The simpler tool resolves every placeholder once, in `func main`, before you call `piko.New`. `config.Load` walks your configuration struct, replaces each placeholder with its value and hands you back plain strings, which you then pass to `With*` options such as `WithCSRFSecret`.

This approach suits values that Piko itself needs at start-up, such as a database URL or a CSRF key, because those options take plain values. It also fails early, which is useful, because a missing secret stops the process before it accepts any traffic rather than when the first request needs the value. The cost is that every resolved value stays in ordinary memory for the life of the process, where a heap dump or a careless log line can expose it.

## Lazy `Secret[T]` values

The second tool, `Secret[T]`, holds only the placeholder until code asks for the value. An action calls `Acquire`, receives a handle, reads the value and closes the handle, and Piko releases the value once the last handle closes. A `Secret[[]byte]` keeps its value in locked memory that the operating system does not swap to disk and that the Go garbage collector does not copy.

This approach suits secrets that your own code uses occasionally, such as the key for a third-party API that a few actions call. The value spends less time in memory, a secret that rotates can be refreshed without a restart, and an unused secret is never fetched at all. The cost is that a resolution failure appears at the moment of use rather than at start-up, so each caller must handle the error that `Acquire` returns.

## Choosing between them

Most applications use both. Values that a `With*` option needs belong in start-up expansion, because the option cannot accept a `Secret[T]`. Values that only your actions and services read are a good fit for `Secret[T]`, especially when they are long-lived credentials with wide access.

When you are unsure, start with expansion at start-up, because it is easier to reason about and fails loudly. Move a value to `Secret[T]` when you want to shorten the time it spends in memory or to rotate it without a restart.

## See also

- [How to expand secret placeholders at start-up](../how-to/deployment/secrets-resolvers.md) for `config.Load` and the built-in resolvers.
- [How to load secrets lazily with Secret[T]](../how-to/secrets.md) for acquiring and releasing secret handles.
- [Secrets API reference](../reference/secrets-api.md) for every type, method and error.
- [About configuration](about-configuration.md) for why Piko configures the framework in code.
