---
title: Crypto API
description: Envelope encryption, key rotation, streaming, and KMS-backed providers.
nav:
  sidebar:
    section: "reference"
    subsection: "services"
    order: 210
---

# Crypto API

Piko's crypto service provides authenticated encryption with manual key rotation through `RotateKey`. Ciphertext envelopes describe themselves, because they embed the key ID and provider type, so decryption works across rotations without migration. The shipped backends are local AES-GCM, AWS KMS and GCP KMS.

## Top-level operations

These functions use the default service that the bootstrap configures:

```go
func Encrypt(ctx context.Context, plaintext string) (string, error)
func Decrypt(ctx context.Context, ciphertext string) (string, error)
func EncryptBatch(ctx context.Context, plaintexts []string) ([]string, error)
func DecryptBatch(ctx context.Context, ciphertexts []string) ([]string, error)
```

Batch calls use one data key for all inputs, which is cheaper for KMS-backed providers.

## Builders

Each builder configures one kind of operation against a given service:

```go
func NewEncryptBuilder(service ServicePort) *EncryptBuilder
func NewDecryptBuilder(service ServicePort) *DecryptBuilder
func NewBatchEncryptBuilder(service ServicePort) *BatchEncryptBuilder
func NewBatchDecryptBuilder(service ServicePort) *BatchDecryptBuilder
func NewStreamEncryptBuilder(service ServicePort) *StreamEncryptBuilder
func NewStreamDecryptBuilder(service ServicePort) *StreamDecryptBuilder
```

Each builder has a `*FromDefault()` variant that uses the service the bootstrap configured. Streaming builders encrypt in 64 KB chunks, so memory use stays at about one chunk whatever the input size.

## Service

```go
func NewService(ctx context.Context, cacheService cache.Service, config *ServiceConfig, opts ...ServiceOption) (ServicePort, error)
func GetDefaultService() (ServicePort, error)
func DefaultServiceConfig() *ServiceConfig
func DefaultKeyRotationPolicy() *KeyRotationPolicy
func WithLocalProviderFactory(factory LocalProviderFactory) ServiceOption
```

The cache service backs the data-key cache, which KMS backends need so that each call does not make a round trip to the KMS.

## Helpers

Two helpers support custom providers:

```go
func IsValidProviderType(pt ProviderType) bool
func NewEncryptionError(op, provider, keyID string, err error) *EncryptionError
```

`IsValidProviderType` reports whether a `ProviderType` value matches one of the recognised constants. `NewEncryptionError` builds an `*EncryptionError` that carries the operation, provider name, key ID and underlying cause, for use in a custom `EncryptionProvider` or when wrapping a third-party SDK error.

## Types

| Type | Purpose |
|---|---|
| `ServicePort` | Service interface. |
| `EncryptionProvider` | Backend interface. |
| `LocalProviderFactory` | Factory for local-only encryption. |
| `ServiceConfig` | Service configuration. |
| `ProviderType` | Identifier for a backend, matching one of the `ProviderType*` constants. |
| `KeyInfo`, `KeyStatus`, `DataKey` | Key-management types. |
| `KeyRotationPolicy` | Descriptive rotation rules for your own tooling. The service does not read it and never rotates keys on a schedule. |
| `EncryptRequest`, `DecryptRequest`, `EncryptResponse`, `DecryptResponse`, `GenerateDataKeyRequest` | Data transfer objects that providers use. |
| `EncryptionError` | Typed error, built with `NewEncryptionError`. |

## Constants

The package defines these constants:

| Group | Values |
|---|---|
| Provider | `ProviderTypeLocalAESGCM`, `ProviderTypeAWSKMS`, `ProviderTypeGCPKMS`, `ProviderTypeAzureKeyVault`, `ProviderTypeHashiCorpVault` |
| Key status | `KeyStatusActive`, `KeyStatusDeprecated`, `KeyStatusDisabled`, `KeyStatusDestroyed` |

Piko reserves `ProviderTypeAzureKeyVault` and `ProviderTypeHashiCorpVault` as constants, but ships no sub-package that implements them. A project that needs either backend can register its own implementation with `WithCryptoProvider`.

## Errors

The package defines these errors: `ErrKeyNotFound`, `ErrInvalidKey`, `ErrInvalidCiphertext`, `ErrDecryptionFailed`, `ErrEncryptionFailed`, `ErrProviderUnavailable`, `ErrInvalidProvider`, `ErrEmptyPlaintext`, `ErrEmptyCiphertext`, `ErrContextMismatch` and `ErrKeyRotationInProgress`.

## Providers

| Sub-package | Backend |
|---|---|
| `crypto_provider_local_aes_gcm` | Local AES-256-GCM. |
| `crypto_provider_aws_kms` | AWS KMS. |
| `crypto_provider_gcp_kms` | GCP KMS. |
| `crypto_streaming` | Streaming envelope helpers. |
| `crypto_signer_ed25519` | Ed25519 signing and verification, with `NewSigner` and `NewVerifier`. |
| `crypto_signer_mldsa` | ML-DSA-65 post-quantum signing and verification, with `NewSignerFromBytes` and `NewVerifierFromBytes`. |

## Bootstrap options

| Option | Purpose |
|---|---|
| `piko.WithCryptoService(service)` | Registers a fully configured service. |
| `piko.WithCryptoProvider(name, provider)` | Registers a provider. |
| `piko.WithDefaultCryptoProvider(name)` | Marks the default provider. |

## See also

- [Secrets API](secrets-api.md) for key material that crypto uses.
- [How to encrypt data at rest](../how-to/encryption.md) for encryption-at-rest patterns.
