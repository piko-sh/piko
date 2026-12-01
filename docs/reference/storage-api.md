---
title: Storage API
description: Object-storage service, upload and request builders, and provider registration.
nav:
  sidebar:
    section: "reference"
    subsection: "services"
    order: 110
---

# Storage API

Piko's storage service wraps object-storage backends (local disk, S3-compatible, GCS) behind one fluent builder. Uploads and reads flow through optional stream transformers that compress or encrypt content in-line. For task recipes, see the [assets how-to](../how-to/assets.md), and for the source, see [`wdk/storage/facade.go`](https://github.com/piko-sh/piko/blob/master/wdk/storage/facade.go).

## Service

The `storage` package provides two ways to obtain a service:

| Function | Returns |
|---|---|
| `storage.NewService(defaultProviderName string, opts ...ServiceOption) Service` | Constructs a new service with a named default provider. |
| `storage.GetDefaultService() (Service, error)` | Returns the service the bootstrap built from `WithStorageProvider` options. |

### Service methods

Besides the builders, a `Service` exposes direct operations. Each takes a context and a provider name, where an empty name selects the default provider. The following table lists the object operations:

| Method | Returns | Purpose |
|---|---|---|
| `PutObject(ctx, provider, *PutParams)` | `error` | Upload one object. |
| `GetObject(ctx, provider, GetParams)` | `(io.ReadCloser, error)` | Read one object as a stream. |
| `StatObject(ctx, provider, GetParams)` | `(*ObjectInfo, error)` | Read an object's metadata without its content. |
| `CopyObject(ctx, provider, CopyParams)` | `error` | Copy an object on the server side. |
| `RemoveObject(ctx, provider, GetParams)` | `error` | Delete one object. |
| `GetObjectHash(ctx, provider, GetParams)` | `(string, error)` | Return the object's content hash. |
| `PutObjects(ctx, provider, *PutManyParams)` | `error` | Upload several objects in one operation. |
| `RemoveObjects(ctx, provider, RemoveManyParams)` | `error` | Delete several objects in one operation. |
| `GeneratePresignedUploadURL(ctx, provider, PresignParams)` | `(string, error)` | Create a temporary signed URL for a direct client upload. |
| `GeneratePresignedDownloadURL(ctx, provider, PresignDownloadParams)` | `(string, error)` | Create a temporary signed URL for a direct client download. |
| `Migrate(ctx, *MigrateParams)` | `(*BatchResult, error)` | Move objects from one provider to another. |

The service also manages its providers, transformers and repositories through the following methods:

| Method | Purpose |
|---|---|
| `RegisterProvider`, `SetDefaultProvider`, `HasProvider`, `GetProviders`, `ListProviders` | Register and inspect providers. |
| `RegisterTransformer`, `HasTransformer`, `GetTransformers` | Register and inspect stream transformers. |
| `RegisterDispatcher`, `FlushDispatcher` | Attach the background dispatcher and flush its queue. |
| `RegisterPublicRepository`, `RegisterPrivateRepository`, `IsPublicRepository`, `GetRepositoryConfig` | Mark repositories as public (permanent URLs) or private (presigned URLs). |
| `GetPublicBaseURL`, `BuildPublicURL` | Build URLs for public objects. |
| `GetStats`, `Close` | Read service statistics and shut the service down. |

## Builders

The package builds uploads and requests through the following constructors:

```go
func NewUploadBuilder(service Service, reader io.Reader) (*UploadBuilder, error)
func NewUploadBuilderFromDefault(reader io.Reader) (*UploadBuilder, error)
func NewRequestBuilder(service Service, repository, key string) (*RequestBuilder, error)
func NewRequestBuilderFromDefault(repository, key string) (*RequestBuilder, error)
```

Both builders share `.Provider(name)` and `.Transformer(name, options...)`, and both clone through `.Clone()`, but they differ in their other methods and in the calls that run the operation.

### `UploadBuilder`

`UploadBuilder` handles PUT operations. Its configuration methods are `.Key(key)`, `.Repository(repo)`, `.ContentType(mime)`, `.Size(bytes)`, `.Metadata(map)`, `.CAS(algorithm, expectedHash...)`, `.Multipart(config)`, `.Transformer(name, options...)` and `.Dispatch()`, which queues the upload asynchronously. `.Do(ctx)` runs the upload, and `.Build()` returns a reusable `PutObjectSpec` for batch uploads.

### `RequestBuilder`

`RequestBuilder` handles read, stat, remove and hash operations on a `(repository, key)` pair fixed at construction. Its configuration methods are `.ByteRange(start, end)`, `.Transformer(name, options)` and `.DispatchRemove()`, which deletes asynchronously. The following methods run the operation:

| Method | Returns |
|---|---|
| `Get(ctx)` | `(io.ReadCloser, error)`. Caller closes the stream. |
| `Stat(ctx)` | `(*ObjectInfo, error)`. Metadata only. |
| `Remove(ctx)` | `error`. Deletes the object. |
| `Hash(ctx)` | `(string, error)`. Returns the content hash. |

`.Key(...)`, `.ContentType(...)` and `.Do(ctx)` belong to `UploadBuilder`, so `RequestBuilder` does not have them.

## Types

| Type | Purpose |
|---|---|
| `Service` | Entry point. Manages providers and resolves operations. |
| `ProviderPort` | Interface that a provider implements (GET, PUT, DELETE, PRESIGN). |
| `DispatcherPort` | Interface for background upload dispatchers. |
| `StreamTransformerPort` | Interface for pipeline transformers (compression, encryption). |
| `UploadBuilder` | Fluent builder for PUT operations. |
| `RequestBuilder` | Fluent builder for read, stat, remove and hash operations. |
| `ObjectInfo` | Metadata that `Stat` and `StatObject` return. |
| `BatchResult` / `BatchFailure` | The per-object outcome of a batch operation, which a provider's `PutMany` and `RemoveMany` and the service's `Migrate` return. |

The operations take the following parameter structs: `PutParams`, `GetParams`, `CopyParams`, `PresignParams`, `PresignDownloadParams`, `PutManyParams`, `RemoveManyParams`, `MigrateParams`, `MultipartUploadConfig`, `ByteRange`.

## Dispatcher and resilience

Upload bursts go through an optional dispatcher, which `DispatcherConfig` configures. Retries, rate limits and circuit breakers take their configuration from `RetryConfig`, `ProviderRateLimitConfig` and `CircuitBreakerConfig`, and the dispatcher reports its statistics in `DispatcherStats`.

## Transformers

| Sub-package | Role |
|---|---|
| `storage_transformer_gzip` | Gzip (DEFLATE) compression on upload, with automatic decompression on read. |
| `storage_transformer_zstd` | Zstandard compression on upload, with automatic decompression on read. |
| `storage_transformer_crypto` | AES encryption with envelope keying. |

A builder attaches a transformer through `.Transformer(name, options...)`. Each transformer reports its kind through `TransformerType`, which has the constants `TransformerCompression`, `TransformerEncryption` and `TransformerCustom`.

## Providers

| Sub-package | Backend |
|---|---|
| `storage_provider_disk` | Local filesystem. |
| `storage_provider_s3` | Generic S3-compatible (AWS S3, MinIO, any S3-API service). |
| `storage_provider_r2` | Cloudflare R2, through dedicated bindings. |
| `storage_provider_gcs` | Google Cloud Storage. |

The disk provider syncs each write before `Put` returns by default. Set `Config.Durability` to `storage_provider_disk.DurabilityDeferred` to batch syncs for write-heavy jobs. The provider then syncs on `Flush` (type-assert it to `storage_provider_disk.Flusher`) and on `Close`. A power or kernel failure before either may lose the unsynced writes.

## Bootstrap options

| Option | Purpose |
|---|---|
| `piko.WithStorageProvider(name, provider)` | Registers a provider under a name. |
| `piko.WithDefaultStorageProvider(name)` | Marks a registered provider as the default. |
| `piko.WithStorageDispatcher(cfg)` | Enables the background dispatcher. |
| `piko.WithStoragePresignBaseURL(url)` | Overrides the base URL for pre-signed download responses. |
| `piko.WithStoragePublicBaseURL(url)` | Sets the public URL prefix for publicly readable objects. |

## Constants

The package defines the following name constants:

| Name | Value |
|---|---|
| `StorageNameDefault` | Name for the Piko default provider. |
| `StorageNameSystem` | Name reserved for system-managed storage. |
| `StorageRepositoryDefault` | Default repository (bucket/directory) name. |

## See also

- [How to configure asset transformations](../how-to/assets.md) for responsive-image recipes that use the storage service.
- [How to harden a Piko site for production](../how-to/security.md) for encryption-at-rest with the crypto transformer.
- [Scenario 012: S3 file upload](../../examples/scenarios/012_file_upload/) for a runnable example.
