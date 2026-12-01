---
title: How to upload and serve files
description: Register a storage provider, upload files from actions, and return presigned download URLs.
nav:
  sidebar:
    section: "how-to"
    subsection: "services"
    order: 80
---

# How to upload and serve files

This guide shows how to upload a file from a server action, return a download link and switch the backend between local disk and S3.

## Register a disk provider for local development

During development, store files in a local directory by registering the disk provider:

```go
package main

import (
    "piko.sh/piko"
    "piko.sh/piko/wdk/storage/storage_provider_disk"
)

func main() {
    diskProvider, err := storage_provider_disk.NewDiskProvider(storage_provider_disk.Config{
        BaseDirectory: "./uploads",
    })
    if err != nil {
        panic(err)
    }

    ssr := piko.New(
        piko.WithStorageProvider("default", diskProvider),
        piko.WithDefaultStorageProvider("default"),
    )
    if err := ssr.Run(piko.RunModeProd); err != nil {
        panic(err)
    }
}
```

## Upload from an action

In the action, open the uploaded file and stream it to storage with an upload builder:

```go
package upload

import (
    "path"

    "github.com/google/uuid"
    "piko.sh/piko"
    "piko.sh/piko/wdk/storage"
)

type UploadInput struct {
    File piko.FileUpload `json:"file"`
}

type UploadResponse struct {
    Key string `json:"key"`
}

type UploadAction struct {
    piko.ActionMetadata
}

func (a *UploadAction) Call(input UploadInput) (UploadResponse, error) {
    reader, err := input.File.Open()
    if err != nil {
        return UploadResponse{}, err
    }
    defer reader.Close()

    builder, err := storage.NewUploadBuilderFromDefault(reader)
    if err != nil {
        return UploadResponse{}, err
    }

    key := "uploads/" + uuid.NewString() + path.Ext(input.File.Name)
    if err := builder.Key(key).ContentType(input.File.ContentType).Do(a.Ctx()); err != nil {
        return UploadResponse{}, err
    }

    return UploadResponse{Key: key}, nil
}
```

The action generates the storage key itself rather than trusting the file name the client sent, so uploads cannot overwrite each other and path characters such as `../` never reach the provider. `piko.FileUpload` has `Name`, `ContentType` and `Size` fields, and `Open()` and `ReadAll()` methods.

## Return a presigned download URL

A presigned URL lets the browser download a file directly from the provider for a limited time. Presigning belongs to the storage service rather than the upload builder, so call `GeneratePresignedDownloadURL` on the service:

```go
import (
    "context"
    "time"

    "piko.sh/piko/wdk/storage"
)

func presignedURL(ctx context.Context, key string) (string, error) {
    service, err := storage.GetDefaultService()
    if err != nil {
        return "", err
    }
    return service.GeneratePresignedDownloadURL(ctx, "default", storage.PresignDownloadParams{
        Repository: "default",
        Key:        key,
        ExpiresIn:  15 * time.Minute,
    })
}
```

Choose an expiry that matches how the link is used, such as a short one for a single download and a longer one for embedded media.

## Swap to S3

To store files in S3, register the S3 provider under the same name instead of the disk provider:

```go
import (
    "context"

    "piko.sh/piko"
    "piko.sh/piko/wdk/storage/storage_provider_s3"
)

ctx := context.Background()
s3Provider, err := storage_provider_s3.NewS3Provider(ctx, &storage_provider_s3.Config{
    Region: "eu-west-1",
    RepositoryMappings: map[string]string{
        "default": "my-app-uploads",
    },
})
if err != nil {
    panic(err)
}

ssr := piko.New(
    piko.WithStorageProvider("default", s3Provider),
    piko.WithDefaultStorageProvider("default"),
)
```

Because the provider keeps the name `default`, the upload and presign code above now uses S3 without any change.

## Encrypt uploads

To encrypt a file before it is stored, add the `crypto-service` transformer to the upload builder. Piko registers this transformer when you configure a crypto provider at bootstrap, as [how to encrypt data at rest](encryption.md) shows:

```go
builder.
    Key(key).
    ContentType(input.File.ContentType).
    Transformer("crypto-service").
    Do(ctx)
```

`Transformer(name string, options ...any)` takes a transformer name and any options that transformer accepts. Piko records the transformer in the file's metadata, so reads reverse the transformation automatically.

## See also

The following pages cover storage and related pipelines:

- [Storage API reference](../reference/storage-api.md) for the full API.
- [How to configure asset transformations](assets.md) for image and video pipelines.
- [Scenario 012: S3 file upload](../../examples/scenarios/012_file_upload/) for a runnable example with direct and presigned flows.
