---
title: How to transform images
description: Resize, re-encode, generate responsive variants, and emit low-quality placeholders with the media service.
nav:
  sidebar:
    section: "how-to"
    subsection: "services"
    order: 90
---

# How to transform images

This guide covers resizing and re-encoding images, building responsive variant sets, and generating low-quality image placeholders (LQIP) with Piko's media service.

## Register an image provider

The media service needs an image provider, which is the library that does the image work, so register one before you transform anything. [How to configure asset transformations](assets.md#register-an-image-provider) shows how to register the libvips provider, or the pure-Go `image_provider_imaging` provider when libvips is not available. The first provider you add to the builder becomes the default unless you call `DefaultProvider`, and the functions below use that default.

## Resize a single image

Create a transform builder from the default service, set the size and format, and run it:

```go
import "piko.sh/piko/wdk/media"

func resize(ctx context.Context, in io.Reader) (*media.TransformedImageResult, error) {
    builder, err := media.NewTransformBuilderFromDefault(in)
    if err != nil {
        return nil, err
    }
    return builder.Size(1200, 0).Fit(media.FitInside).Format("webp").Quality(80).Do(ctx)
}
```

A height of zero keeps the aspect ratio, and `FitInside` keeps the image within the 1200-pixel box.

## Build a responsive set

To build a responsive set, call `GenerateResponsiveVariants` on the media service with a `TransformationSpec` whose `Responsive` field is set, because the transform builder produces one image at a time:

```go
func responsive(ctx context.Context, in io.Reader) ([]media.ResponsiveVariant, error) {
    service, err := media.GetDefaultService()
    if err != nil {
        return nil, err
    }

    spec := media.DefaultTransformationSpec()
    spec.Format = "webp"
    spec.Responsive = &media.ResponsiveSpec{
        Screens:   map[string]int{"sm": 640, "md": 768, "lg": 1024, "xl": 1280},
        Sizes:     "100vw sm:50vw md:33vw lg:25vw",
        Densities: []string{"x1", "x2"},
    }

    return service.GenerateResponsiveVariants(ctx, in, spec)
}
```

`Screens` maps breakpoint names to pixel widths, `Sizes` describes how wide the image is at each breakpoint, and `Densities` lists the pixel-density multipliers to produce. Use the outputs in a `<picture>` element or a `srcset` attribute, which is easy because each variant carries a ready-made `SrcsetEntry`.

## Emit a low-quality placeholder

Placeholders also come from the media service. Set `Placeholder.Enabled = true` on the spec and tune the size, quality and blur:

```go
spec := media.DefaultTransformationSpec()
spec.Placeholder = &media.PlaceholderSpec{
    Enabled:   true,
    Width:     20,
    Quality:   10,
    BlurSigma: 5.0,
}

service, err := media.GetDefaultService()
if err != nil {
    return err
}

dataURL, err := service.GeneratePlaceholder(ctx, in, spec)
```

`GeneratePlaceholder` returns a base64 data URL that you can put straight into a `src` attribute. Render it inline and let the full-size image load over the top.

## Use predefined variants

A predefined variant is a named transformation spec that the media service keeps, and you can list the registered ones by ranging over `media.GetPredefinedVariants()`:

```go
for name := range media.GetPredefinedVariants() {
    fmt.Println(name)
}
```

To reuse one of these specs across pages, call `.UseVariant(name)` on a transform builder.

## See also

- [Media API reference](../reference/media-api.md) for the full API.
- [How to configure asset transformations](assets.md) for integrating transformations into the asset pipeline.
- [How to upload and serve files](file-storage.md) for storing the transformed outputs.
