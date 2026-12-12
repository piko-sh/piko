---
title: How to configure asset transformations
description: Register an image or video provider, declare reusable variants, and reference them from templates.
nav:
  sidebar:
    section: "how-to"
    subsection: "services"
    order: 95
---

# How to configure asset transformations

Piko transforms images and videos through pluggable providers. It ships a libvips image provider (`wdk/media/image_provider_vips`) and an astiav video provider (`wdk/media/video_provider_astiav`), plus mock providers for tests. A project registers one or more providers, can declare reusable variants, and then references them from the `<piko:img>` and `<piko:video>` tags in templates.

## Register an image provider

Use the `media.Image()` builder to compose the image configuration. The builder accepts one or more providers and produces an `*ImageConfig` for `piko.WithImage`:

```go
import (
    "log"

    "piko.sh/piko"
    "piko.sh/piko/wdk/media"
    "piko.sh/piko/wdk/media/image_provider_vips"
)

vipsProvider, err := image_provider_vips.NewProvider(image_provider_vips.Config{})
if err != nil {
    log.Fatal(err)
}

imageConfig, err := media.Image().
    Provider("vips", vipsProvider).
    MaxFileSizeMB(50).
    DefaultQuality(85).
    Build()
if err != nil {
    log.Fatal(err)
}

ssr := piko.New(
    piko.WithImage(imageConfig),
)
```

The libvips provider links against the system `libvips` library, so it only compiles when you build with the `vips` tag (`go build -tags vips`). If you want a pure-Go alternative, use `image_provider_imaging` instead, and in tests use `image_provider_mock`, which returns deterministic output without doing any work.

## Declare reusable variants

A variant is a named `TransformationSpec`, which describes one set of transformations such as a size, format and quality. The builder produces specs that you register up front, so runtime callers of the media service can ask for them by name:

```go
imageConfig, err := media.Image().
    Provider("vips", vipsProvider).
    WithVariant("thumb", media.Variant().
        Size(200, 200).
        Format("webp").
        Quality(80).
        Cover().
        Build(),
    ).
    WithVariant("hero", media.Variant().
        MaxWidth(1920).
        Format("avif").
        Quality(82).
        Build(),
    ).
    Build()
```

Besides size, format and quality, `media.Variant()` also offers fit modes, a background colour, an aspect ratio and modifiers such as `Blur` and `Greyscale`. The [media API reference](../reference/media-api.md) lists every method.

If you want sensible defaults plus Piko's predefined variants (`thumb_100`, `thumb_200`, `thumb_400`, `preview_800`, `lqip`), call `FromDefaults()`:

```go
imageConfig, _ := media.Image().
    FromDefaults().
    Provider("vips", vipsProvider).
    Build()
```

## Use an image in a template

Templates refer to image profiles rather than to the variants above, because the `profile=` attribute on `<piko:img>` resolves against the profiles at compile time, while `media.Image().WithVariant(...)` registrations serve only runtime callers of the media service. Declare each profile in Go with `piko.WithAssets`:

```go
ssr := piko.New(
    piko.WithAssets(piko.AssetsConfig{
        Image: piko.ImageAssetsConfig{
            Profiles: map[string][]piko.AssetTransformationStep{
                "thumb": {
                    {
                        Capability: "image-transform",
                        Params: map[string]string{
                            "width":   "200",
                            "height":  "200",
                            "format":  "webp",
                            "quality": "80",
                            "fit":     "cover",
                        },
                    },
                },
            },
        },
    }),
)
```

Then name the profile on the tag:

```piko
<template>
  <piko:img src="@/lib/images/hero.jpg" profile="thumb" alt="A hero image" />
</template>
```

The [bootstrap options reference](../reference/bootstrap-options.md) describes `WithAssets` and the runtime media API.

### Responsive images

To make the compiler emit a `srcset`, add `densities` (together with `width`) or `sizes` to the tag. You can separate densities with spaces, commas or both (`"x1 x2"` or `"x1, x2"`). `sizes` takes viewport widths, and each one can carry a prefix naming a breakpoint from the `Screens` map in `piko.ImageAssetsConfig`. When an image has `sizes` but no `densities`, Piko uses the `DefaultDensities` from the same configuration:

```piko
<template>
  <piko:img src="@/lib/images/hero.jpg" width="600" densities="x1 x2" format="webp" alt="A hero image" />
  <piko:img src="@/lib/images/banner.jpg" sizes="100vw md:50vw" alt="A banner" />
</template>
```

Use a project asset path such as `@/lib/images/hero.jpg` to generate variants. Piko outputs paths such as `/img/hero.jpg`, absolute URLs and data URIs without variants. Requesting responsive variants for one of these sources reports [T112](../reference/diagnostics.md#t112).

`piko build` builds exactly the variants each `srcset` references and fails if one of them is missing. When the build process has no image provider registered, it logs a notice and leaves the variants to be generated by the server the first time they are requested.

## Serve videos

Videos follow the same pattern, so register a video transcoder through `WithVideoProvider`:

```go
import (
    "piko.sh/piko/wdk/media/video_provider_astiav"
)

videoProvider, err := video_provider_astiav.NewProvider(video_provider_astiav.Config{})
if err != nil {
    log.Fatal(err)
}

ssr := piko.New(
    piko.WithVideoProvider("astiav", videoProvider),
    piko.WithDefaultVideoProvider("astiav"),
)
```

The astiav provider links against the system FFmpeg libraries, so it only compiles when you build with `go build -tags ffmpeg`. Once it is registered, reference videos from templates with `<piko:video>`:

```piko
<template>
  <piko:video src="@/lib/videos/intro.mp4" />
</template>
```

## See also

The following pages and packages cover media in more depth:

- [Bootstrap options reference](../reference/bootstrap-options.md) for `WithImage`, `WithImageProvider`, `WithVideoProvider`, `WithAssets` and related options.
- [Media API reference](../reference/media-api.md) for the full image and variant builder API.
- `wdk/media/image_provider_vips`, `image_provider_imaging`, `image_provider_mock` for shipped image providers.
- `wdk/media/video_provider_astiav`, `video_provider_mock` for shipped video providers.
