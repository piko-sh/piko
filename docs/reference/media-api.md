---
title: Media API
description: Image and video processing with transformations, responsive variants, low-quality image placeholders, and streaming transcoding.
nav:
  sidebar:
    section: "reference"
    subsection: "services"
    order: 170
---

# Media API

Use `wdk/media` to resize images, create responsive variants and placeholders, or transcode video with a registered provider. HLS output requires a provider that supports it. The astiav provider supports software transcoding and reports HLS as unsupported. See [How to configure asset transformations](../how-to/assets.md).

## Service

| Function | Returns |
|---|---|
| `media.NewService(defaultTransformerName string) ImageService` | Constructs a new image service. |
| `media.GetDefaultService() (ImageService, error)` | Returns the bootstrap-configured service. |
| `media.GetImageDimensions(ctx, reader)` | The width and height of an image. |

## Transform builder

Image transformations are built with a fluent builder, which the package constructs from an explicit service or from the default one:

```go
func NewTransformBuilder(service ImageService, input io.Reader) *TransformBuilder
func NewTransformBuilderFromDefault(input io.Reader) (*TransformBuilder, error)
```

`TransformBuilder` is a fluent wrapper around `ImageService.TransformStream`. Each setter changes the underlying `TransformationSpec` and returns the builder. `Do` runs the spec and returns a result, and `DoToWriter` streams the output directly to an `io.Writer`.

### Sizing

| Method | Effect |
|---|---|
| `.Width(px int)` | Sets the target width. `0` keeps the aspect ratio from the height. |
| `.Height(px int)` | Sets the target height. `0` keeps the aspect ratio from the width. |
| `.Size(width, height int)` | Sets both axes at once. |
| `.MaxWidth(px int)` | Sets the width and clears the height, so the image scales to fit the width. |
| `.MaxHeight(px int)` | Sets the height and clears the width, so the image scales to fit the height. |
| `.AspectRatio(ratio string)` | Forces an aspect ratio, such as `"16:9"`, `"4:3"` or `"1:1"`. |
| `.WithoutEnlargement()` | Prevents scaling beyond the source's natural size. |

### Fit

The fit mode decides how the image fills the target box, and each shorthand below sets one mode.

| Method | Equivalent to |
|---|---|
| `.Fit(mode FitMode)` | Sets the fit mode explicitly. |
| `.Cover()` | `Fit(FitCover)`. Fills the box, cropping excess. |
| `.Contain()` | `Fit(FitContain)`. Letterboxes to keep the whole image. |
| `.Fill()` | `Fit(FitFill)`. Stretches to exact dimensions. |
| `.Inside()` | `Fit(FitInside)`. Never exceeds bounds. |
| `.Outside()` | `Fit(FitOutside)`. At least covers bounds. |

### Output and modifiers

| Method | Effect |
|---|---|
| `.Format(format string)` | Sets the output format, which is one of `"jpeg"`, `"png"`, `"webp"`, `"avif"` and `"gif"`. |
| `.Quality(q int)` | Sets the compression quality, from `1` to `100`. |
| `.Background(hex string)` | Sets the colour, in `"#RRGGBB"` form, that fills letterbox areas and transparency. |
| `.Provider(name string)` | Uses a named provider instead of the service default. |
| `.WithModifier(key, value string)` | Adds a provider-specific modifier. |
| `.Blur(sigma float64)` | Shorthand that sets the `blur` modifier. |
| `.Greyscale()` | Shorthand that sets the `greyscale` modifier. |

### Variants and specs

| Method | Effect |
|---|---|
| `.WithPredefinedVariants(map[string]TransformationSpec)` | Registers named variants for `UseVariant` to look up. |
| `.UseVariant(name string)` | Replaces the current spec with a registered variant. |
| `.FromSpec(spec TransformationSpec)` | Replaces the current spec with the supplied one. |
| `.Spec() TransformationSpec` | Returns the current spec without running it. |

### Terminals

Two terminal methods run the transformation.

| Method | Effect |
|---|---|
| `.Do(ctx context.Context)` | Runs the transformation and returns a `*TransformedImageResult`. |
| `.DoToWriter(ctx context.Context, w io.Writer) error` | Runs the transformation and streams the output to `w`. |

### Responsive and placeholder generation

Two `ImageService` methods produce responsive variants and low-quality placeholders, and they take a `TransformationSpec` rather than a builder:

```go
service.GenerateResponsiveVariants(ctx, input, baseSpec) // reads baseSpec.Responsive *ResponsiveSpec
service.GeneratePlaceholder(ctx, input, baseSpec)        // reads baseSpec.Placeholder *PlaceholderSpec
```

`TransformationSpec` carries optional `Responsive *ResponsiveSpec` and `Placeholder *PlaceholderSpec` fields that those methods consume.

## Config and spec builders

```go
Image() *ImageConfigBuilder
Variant() *VariantBuilder
GetPredefinedVariants() map[string]TransformationSpec
GetVariantSpec(name string) (TransformationSpec, bool)
```

## Types

### Images

| Type | Purpose |
|---|---|
| `ImageService` | Manages image providers. |
| `ImageTransformerPort` | Interface that an image backend implements. |
| `ImageServiceConfig` | Service defaults. |
| `TransformationSpec` | Named transformation. |
| `FitMode` | Crop or letterbox behaviour, described under [Fit modes](#fit-modes). |
| `ResponsiveSpec` | Generates multi-width variants. |
| `ResponsiveVariant` | One variant in a responsive set. |
| `PlaceholderSpec` | Low-quality image placeholder. |
| `ImageConfig` | Per-request settings. |
| `ImageConfigBuilder`, `VariantBuilder`, `TransformBuilder` | Fluent builders. |
| `TransformedImageResult` | The output data with its metadata. |

### Videos

| Type | Purpose |
|---|---|
| `VideoService` | Manages video providers. |
| `VideoTranscoderPort` | Interface that a video backend implements. |
| `StreamingTranscoderPort` | Extends a video transcoder with `TranscodeHLS` for HLS manifests and segments. |
| `VideoServiceConfig` | Service limits. Set them with `piko.WithVideoServiceConfig`, or through the default provider's config (the astiav provider embeds one). |
| `TranscodeSpec` | Output format and encoding. |
| `ThumbnailSpec` | Describes which frame to extract as a thumbnail. |
| `VideoCapabilities` | Declares what a provider supports. |
| `HLSSpec`, `HLSResult`, `HLSVariant`, `HLSSegment` | HLS streaming. |
| `DASHSpec`, `DASHResult` | DASH streaming. |
| `TranscodeResult` | Output metadata. |

## Fit modes

| Constant | Meaning |
|---|---|
| `FitCover` | Fills the box and crops any excess. |
| `FitContain` | Letterboxes the image so that all of it stays visible. |
| `FitFill` | Stretches the image to the exact box without keeping its aspect ratio. |
| `FitInside` | Keeps the aspect ratio and stays within the box. |
| `FitOutside` | Keeps the aspect ratio and covers the whole box. |

## Errors

The package exports the following sentinel errors, which callers can match with `errors.Is`:

`ErrUnsupportedCodec`, `ErrUnsupportedFormat`, `ErrInvalidResolution`, `ErrInvalidBitrate`, `ErrInvalidFramerate`, `ErrDurationExceedsLimit`, `ErrFileSizeExceedsLimit`, `ErrResolutionExceedsLimit`, `ErrTranscodingFailed`, `ErrInvalidStream`, `ErrContextCancelled`, `ErrTimeout`, `ErrResourceExhausted`, `ErrInvalidHLSSpec`, `ErrSegmentationFailed`.

## Providers

Each backend lives in its own sub-package, as the following table shows.

| Sub-package | Backend |
|---|---|
| `image_provider_vips` | libvips (high performance). |
| `image_provider_imaging` | Pure-Go imaging library. |
| `video_provider_astiav` | ffmpeg through astiav. |

## Bootstrap options

| Option | Purpose |
|---|---|
| `piko.WithImageProvider(name, provider)` | Registers an image provider. |
| `piko.WithDefaultImageProvider(name)` | Marks the default image provider. |
| `piko.WithImage(cfg)` | Registers per-request image defaults. |
| `piko.WithImageService(service)` | Registers a fully configured service. |
| `piko.WithVideoProvider(name, provider)` | Registers a video provider. |
| `piko.WithDefaultVideoProvider(name)` | Marks the default video provider. |
| `piko.WithVideoServiceConfig(config)` | Sets the video service limits, such as resolution, bitrate, input size and timeout. |
| `piko.WithVideoService(service)` | Registers a fully configured service. Build one with `media.NewVideoService`. |

## See also

- [How to configure asset transformations](../how-to/assets.md) for responsive-image recipes.
