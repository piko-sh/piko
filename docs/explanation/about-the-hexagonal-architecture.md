---
title: About swappable providers
description: Why you choose a provider for each Piko service, and how the interfaces behind them, known as the hexagonal architecture, keep each one replaceable.
nav:
  sidebar:
    section: "explanation"
    subsection: "architecture"
    order: 45
---

# About swappable providers

Register providers with `piko.New` to choose the backends your application uses, such as Valkey for caching or S3 for storage.

<p align="center">
  <img src="../diagrams/hexagonal-ports-adapters.svg"
       alt="Piko Core at the centre with six ports around it: cache, storage, and email above, LLM, image, and notification below. Each port has two or three named adapters plugged in, such as Valkey, S3, OpenAI, and libvips."
       width="560"/>
</p>

## What "hexagonal" means here

A port is the Go interface a service expects. An adapter implements that interface for a particular backend. For example, the cache service can read and write keys through an in-memory, Valkey or Redis provider.

Application code wires the adapters at startup, in a single call to `piko.New(...)` that lists the providers the project wants. The [bootstrap options reference](../reference/bootstrap-options.md) lists the full catalogue of `With*` options, and [how to swap database engines](../how-to/database/swapping-engines.md) works through swapping one adapter for another.

## Why it matters in practice

**Test with a local provider.** Register an in-memory provider or a fake to exercise the same action or page without an external service. See the [testing guide](../how-to/testing.md).

**Choose a backend per environment.** A single application can use an in-memory cache in a local build and a shared Redis cache in production.

## The bootstrap as the composition root

Register concrete providers at startup. Pages and actions use the service interface, so backend selection stays in one place.

Choose from the [integrations directory](https://piko.sh/integrations/) or supply your own implementation. The [bootstrap options reference](../reference/bootstrap-options.md) lists the registration options.

## What the pattern does not do

Providers can differ in durability, concurrency guarantees and failure modes. Test the operations your application relies on when switching backends.

For presigned downloads, the storage service can issue an HMAC-signed URL when the provider lacks native signing support. Application code calls `GeneratePresignedDownloadURL` for both disk and cloud storage.

Check the provider’s capabilities before relying on optional operations such as multipart uploads. An in-process cache also has its own counters in each process.

## When to add a new adapter

Supply a custom adapter to connect an unsupported backend or simulate failures in tests. Implement the port for the service you use and register the adapter with the matching option.

Existing examples include the [Redis cache provider](../../wdk/cache/cache_provider_redis/) and the [SMTP email provider](../../wdk/email/email_provider_smtp/).

## See also

- [Bootstrap options reference](../reference/bootstrap-options.md) for every `With*` option and its provider interface.
- [About project structure](about-project-structure.md) for where adapters and bootstraps tend to live in a Piko project.
- [About PK files](about-pk-files.md) for the application code the architecture serves.
- [About reactivity](about-reactivity.md) for how the PK/PKC split fits the architecture.
- [How to swap database engines](../how-to/database/swapping-engines.md) for a worked adapter swap.
- [How to testing](../how-to/testing.md) and [testing API reference](../reference/testing-api.md) for using fake adapters in tests.
