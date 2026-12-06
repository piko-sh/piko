---
title: How to encrypt data at rest
description: Encrypt and decrypt strings and streams using Piko's crypto service with manual key rotation.
nav:
  sidebar:
    section: "how-to"
    subsection: "services"
    order: 70
---

# How to encrypt data at rest

This guide covers encrypting single fields, batches of fields and large streams with Piko's crypto service.

## Encrypt a single field

Call `crypto.Encrypt` before you store a sensitive value, and `crypto.Decrypt` after you load it:

```go
package customer

import (
    "context"

    "piko.sh/piko/wdk/crypto"
)

func storeSSN(ctx context.Context, customerID, ssn string) error {
    ciphertext, err := crypto.Encrypt(ctx, ssn)
    if err != nil {
        return err
    }
    return saveSSNCipher(ctx, customerID, ciphertext)
}

func readSSN(ctx context.Context, customerID string) (string, error) {
    ciphertext, err := loadSSNCipher(ctx, customerID)
    if err != nil {
        return "", err
    }
    return crypto.Decrypt(ctx, ciphertext)
}
```

Piko embeds the key ID and provider type in each ciphertext, so `Decrypt` keeps working after a key rotation without any schema change.

## Encrypt a batch of fields at once

When you encrypt many values together, use `EncryptBatch`, which wraps one data key for all the inputs and so costs less with a KMS (key management service) backend:

```go
func storeManySSNs(ctx context.Context, inputs map[string]string) error {
    keys := make([]string, 0, len(inputs))
    plaintexts := make([]string, 0, len(inputs))
    for k, v := range inputs {
        keys = append(keys, k)
        plaintexts = append(plaintexts, v)
    }

    ciphertexts, err := crypto.EncryptBatch(ctx, plaintexts)
    if err != nil {
        return err
    }

    for i, k := range keys {
        if err := saveSSNCipher(ctx, k, ciphertexts[i]); err != nil {
            return err
        }
    }
    return nil
}
```

## Encrypt a stream

For files or large payloads, use the streaming builder. `Stream(ctx)` returns an `io.WriteCloser`, and as you write plaintext into it, the builder writes the encrypted bytes to the destination you passed to `Output`:

```go
import (
    "context"
    "io"

    "piko.sh/piko/wdk/crypto"
)

func encryptUpload(ctx context.Context, in io.Reader, out io.Writer) error {
    builder, err := crypto.NewStreamEncryptBuilderFromDefault()
    if err != nil {
        return err
    }

    encryptor, err := builder.Output(out).Stream(ctx)
    if err != nil {
        return err
    }
    defer encryptor.Close()

    if _, err := io.Copy(encryptor, in); err != nil {
        return err
    }
    return encryptor.Close()
}
```

To encrypt with a specific key, call `KeyID(...)` before `Stream(ctx)`, because otherwise the builder uses the active key of the default service. With the local AES-GCM provider, memory use stays at about 64 KB whatever the file size.

## Register a non-default backend

Piko encrypts with local AES-256-GCM keys by default. To keep keys in a KMS instead, register a provider at bootstrap:

```go
package main

import (
    "context"

    "piko.sh/piko"
    "piko.sh/piko/wdk/crypto/crypto_provider_aws_kms"
)

func main() {
    ctx := context.Background()
    kmsProvider, err := crypto_provider_aws_kms.NewProvider(ctx, crypto_provider_aws_kms.Config{
        KeyID:  "alias/app-data",
        Region: "eu-west-1",
    })
    if err != nil {
        panic(err)
    }

    ssr := piko.New(
        piko.WithCryptoProvider("kms", kmsProvider),
        piko.WithDefaultCryptoProvider("kms"),
    )
    if err := ssr.Run(piko.RunModeProd); err != nil {
        panic(err)
    }
}
```

`Config.KeyID` accepts a key ID, a key Amazon Resource Name (`ARN`), an alias name (`alias/...`) or an alias `ARN`. `Region` is required. The provider caches data keys through the cache service, so also register a cache provider.

## Rotate a key

Piko never creates keys itself, so rotation starts at your key provider and finishes with one call to the crypto service. Rotation needs a KMS provider, because the local AES-GCM provider holds a single key and cannot rotate in place.

First, create the new key at the provider, for example a new KMS key or a new target for an existing alias. Then switch the service over to it:

```go
service, err := crypto.GetDefaultService()
if err != nil {
    return err
}

if err := service.RotateKey(ctx, "old-key-id", "new-key-id"); err != nil {
    return err
}
```

`RotateKey` checks that the provider holds the new key and reports it as active before it switches. If that check fails, the call returns an error and the old key stays active. After a successful call every new encryption uses the new key, while values encrypted under the old key still decrypt. To move a stored value onto the new key, call `DecryptAndReEncrypt` on it, for example as you read it.

Finally, record the change in your configuration, because the service keeps rotation state in memory only. Pass the new key to `piko.WithActiveKeyID` and the old key to `piko.WithDeprecatedKeyIDs`, so that after a restart new values use the new key and old values still decrypt. Alternatively, set the new key in the provider's own `Config.KeyID` and leave `WithActiveKeyID` out, because a provider without an active key uses the key from its own configuration.

Piko does not rotate keys on a schedule. `KeyRotationPolicy` describes a policy for your own tooling to act on, and the crypto service does not read it.

## See also

The following pages cover the crypto service and related settings:

- [Crypto API reference](../reference/crypto-api.md) for every function and option.
- [Secrets API reference](../reference/secrets-api.md) for the inputs the crypto service consumes.
- [How to harden a Piko site for production](security.md) for broader hardening.
