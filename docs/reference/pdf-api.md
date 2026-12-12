---
title: PDF API
description: PDF rendering from Piko templates with metadata, watermarks, PDF/A compliance, and post-processing transformers.
nav:
  sidebar:
    section: "reference"
    subsection: "services"
    order: 150
---

# PDF API

Render a PK template as a PDF with optional metadata, page labels and stylesheets. Structure tagging is enabled by default. Add transformers to encrypt, sign, redact or watermark the document. See [How to generate PDFs](../how-to/pdf-generation.md) and [About PDF](../explanation/about-pdf.md).

## Service

| Function | Returns |
|---|---|
| `pdf.GetDefaultService() (Service, error)` | Returns the bootstrap-configured service. |
| `pdf.NewRenderBuilder(service) (*RenderBuilder, error)` | Constructs a render builder bound to the given service. |
| `pdf.NewRenderBuilderFromDefault() (*RenderBuilder, error)` | Constructs a render builder bound to the default service. |
| `pdf.NewServiceFromManifest(manifestPath string, opts ...ServiceOption) (*ManifestService, error)` | Builds a standalone service for tests and CLI tools that render without the server. Construction does no I/O. |
| `(*ManifestService).Load(ctx context.Context) error` | Reads the compiled manifest through a read-only sandbox rooted at its directory. Rendering needs a successful load, and later calls replace the loaded manifest. |

The how-to section [render outside the server](../how-to/pdf-generation.md#render-outside-the-server) shows the loading and rendering sequence.

### Service options

`NewServiceFromManifest` accepts the following `ServiceOption` values:

| Option | Purpose |
|---|---|
| `WithFont(family string, weight int, style int, data []byte)` | Registers an extra static TTF or OTF font. NotoSans regular is always registered. |
| `WithVariableFont(family string, weightMin, weightMax int, style int, data []byte)` | Registers an OpenType variable font covering a weight range. |
| `WithExcludeDefaultBold()` | Skips the default NotoSans bold, so the painter synthesises bold. |
| `WithSVGVectorRendering()` | Renders SVG data URIs as native PDF vector paths instead of raster images. |
| `WithLayoutLimits(limits LayoutLimits)` | Sets service-wide layout limits, and unset fields keep the defaults described under [Limits](#limits). |
| `WithMaxImagePixels(pixels int)` | Sets a service-wide cap on the pixel area of any embedded image. Non-positive values keep the default. |
| `WithFontTableCacheLimits(limits FontTableCacheLimits)` | Sets the process-wide cache limits for parsed TrueType tables. Setting both fields to zero leaves the cache alone. Otherwise, applying the limits clears the cache and nonpositive fields use their defaults of 64 entries and 512 KiB. |

## Builder

The fluent `RenderBuilder` composes a single render operation. Its setters are chained, and `Do(ctx)` runs the render. The following table groups the methods by purpose.

| Method group | Methods |
|---|---|
| Template binding | `Template(path)`, `Request(r)`, `Props(propsStruct)` |
| Document | `Lang(language string)`, `EmbedData(files ...EmbeddedFile)` |
| Output structure | `Page(cfg PageConfig)`, `PageLabels(ranges ...PageLabelRange)`, `FontSize(size float64)`, `LineHeight(height float64)` |
| Stylesheets | `Stylesheet(css string)`, which can be called more than once |
| Metadata | `Metadata(meta Metadata)`, `ViewerPreferences(prefs ViewerPreferences)` |
| Watermarks | `Watermark(text string)`, `WatermarkConfig(cfg WatermarkConfig)` |
| Compliance | `PdfA(level PdfALevel)`, `TaggedPDF()`, `Untagged()` |
| SVG rendering | `SVGWriter(writer SVGWriterPort, data SVGDataPort)` |
| Post-processing | `Transformations(registry *TransformerRegistry, config TransformConfig)` |
| Limits | `WithLayoutLimits(limits LayoutLimits)`, `WithMaxImagePixels(pixels int)`, `WithEmbeddedDataLimits(limits EmbeddedDataLimits)` |
| Execution | `Do(ctx) (*Result, error)` |

`Watermark(text)` is the short form, with default styling of 60pt light grey text at 45 degrees, and `WatermarkConfig` gives full control. Tagging is on by default, so `TaggedPDF()` only states it explicitly and `Untagged()` produces a smaller, untagged file. `PdfA(PdfA2A)` always keeps tagging on. `Lang` sets the document's BCP 47 language tag, and `EmbedData` attaches machine-readable payloads, such as JSON, to the document as PDF associated files. The builder has no `Fonts` setter, because the service registers fonts when it is constructed.

## Types

| Type | Purpose |
|---|---|
| `Service` | Orchestrates the render pipeline. |
| `ManifestService` | Standalone `Service` returned by `NewServiceFromManifest`. Adds `Load(ctx)`. |
| `ServiceOption` | Configures a service built by `NewServiceFromManifest`. |
| `LayoutLimits` | Bounds the work of one layout, as described under [Limits](#limits). |
| `Result` | Rendered output, with the fields `Content []byte` (the PDF bytes), `PageCount int` (the number of pages) and `LayoutDump string` (a readable dump of the layout box tree for debugging, which is empty unless requested). |
| `Config` | Full render configuration. |
| `Metadata` | PDF information dictionary, which holds the title, author, subject, keywords, creator, producer and the creation and modification dates. |
| `ViewerPreferences` | Controls reader display flags, such as full-screen mode, a hidden menu bar and the page layout. |
| `WatermarkConfig` | Builder-level watermark settings (text, opacity, rotation and placement) that `WatermarkConfig(cfg)` takes. |
| `PdfAConfig` | Builder-level PDF/A target level. |
| `PdfALevel` | Enumeration of `PdfA2B`, `PdfA2U` and `PdfA2A`. |
| `PageLabelRange` | Custom labelling for a range of pages. |
| `PageLabelStyle` | Enumeration of `LabelDecimal`, `LabelRomanUpper`, `LabelRomanLower`, `LabelAlphaUpper`, `LabelAlphaLower` and `LabelNone`. |
| `PageConfig` | Page dimensions and margins. |
| `FontEntry` | Font embedding descriptor that a service uses when it is constructed. |
| `EmbeddedFile` | A machine-readable payload that `EmbedData` attaches to the document. |
| `PainterConfig` | Low-level painter tuning. |
| `SVGWriterPort` | Renders SVG markup as native PDF vector commands. |
| `SVGDataPort` | Provides raw SVG markup for a given source. |
| `TransformerRegistry` | Holds available PDF post-processing transformers. |
| `TransformerPort` | Interface implemented by post-processing transformers. |
| `TransformerType` | Enumeration of transformer categories. |
| `TransformConfig` | Specifies which post-processing transformers to apply. |

## Constants

| Group | Values |
|---|---|
| PDF/A level | `PdfA2B` (basic), `PdfA2U` (Unicode), `PdfA2A` (accessible, which always keeps tagging on) |
| Page label style | `LabelDecimal`, `LabelRomanUpper`, `LabelRomanLower`, `LabelAlphaUpper`, `LabelAlphaLower`, `LabelNone` |
| Page size | `PageA4`, `PageA3`, `PageLetter` |
| Transformer type | `TransformerContent`, `TransformerCompliance`, `TransformerDelivery`, `TransformerSecurity`, `TransformerCompression` |
| Compression algorithm | `CompressZstd` |

## Pagination CSS

The layouter supports the following CSS properties for controlling page breaks.

| Property | Values |
|---|---|
| `break-before`, `break-after` (aliases `page-break-before`, `page-break-after`) | `auto`, `avoid`, `avoid-page`, `page`, `always`, `left`, `right`, `recto`, `verso`. `column` and `avoid-column` act as `auto`. |
| `break-inside` (alias `page-break-inside`) | `auto`, `avoid`, `avoid-page`. |
| `orphans`, `widows` | An integer, default 2. |
| `box-decoration-break` | `slice`. `clone` acts as `slice`. |

The default stylesheet gives `h1` to `h6` `break-after: avoid` and `break-inside: avoid`. Some boxes never break inside, namely replaced elements, inline blocks, table rows and cells, scrolling, transformed, clipped or masked boxes, floats, absolutely and fixed-positioned boxes, and multi-column containers.

## Limits

Layout limits bound raw HTML expansion, document structure and pagination. Exceeding a limit returns an error, except for `MaxColspan` and `MaxRowspan`, which clamp table-cell spans to their configured maxima.

`LayoutLimits` defines the following fields and errors.

| Field | Default | Error |
|---|---|---|
| `MaxRawHTMLBytes` | 4 MiB (4,194,304 bytes) of raw HTML expanded in one layout | `ErrRawHTMLTooLarge` |
| `MaxNestingDepth` | 512 levels of element nesting | `ErrNestingTooDeep` |
| `MaxBoxNodes` | 200,000 document nodes and layout boxes | `ErrTooManyBoxes` |
| `MaxColspan` | 1,000 | None. Larger `colspan` values are clamped. |
| `MaxRowspan` | 65,534 | None. Larger `rowspan` values are clamped. |
| `MaxTableColumns` | 10,000 columns in one table | `ErrTooManyTableColumns` |
| `MaxGridTracks` | 10,000 tracks on one grid axis | `ErrTooManyGridTracks` |
| `MaxGridCells` | 10,000,000 grid cells examined across one layout | `ErrGridTooLarge` |
| `MaxRepeatCount` | 10,000 for a CSS `repeat()` count | `ErrRepeatCountTooLarge` |
| `MaxPages` | 10,000 pages | `ErrTooManyPages` |

Every layout sentinel wraps `ErrLayoutLimitExceeded`, so one `errors.Is(err, pdf.ErrLayoutLimitExceeded)` check detects any of them. Embedded images have a separate cap on pixel area (width times height), which is 100,000,000 pixels by default, and an image above it fails the render with `ErrImageDimensionsTooLarge`.

Limits resolve per field in the following order. Non-positive values fall through to the next level.

1. The render builder's `WithLayoutLimits` and `WithMaxImagePixels` settings.
2. The service settings from `piko.WithPdfLayoutLimits` and `piko.WithPdfMaxImagePixels`, or the equivalent `NewServiceFromManifest` options.
3. The built-in defaults above.

## Errors

Besides the layout limit errors, the package exports the following sentinel errors.

| Sentinel | Returned when |
|---|---|
| `ErrManifestNotLoaded` | A `ManifestService` renders before `Load` has succeeded. |
| `ErrLayoutLimitExceeded` | Parent of every layout limit error in [Limits](#limits). |
| `ErrImageDimensionsTooLarge` | An embedded image exceeds the pixel-area cap. |
| `ErrTooManyEmbeddedFiles`, `ErrEmbeddedFileTooLarge`, `ErrStructuredMetadataTooLarge` | A payload passed to `EmbedData` or structured metadata exceeds its `EmbeddedDataLimits` field. |
| `ErrEmbeddedFileMetadataTooLong`, `ErrEmbeddedMIMETypeTooLong` | An embedded file's name, description or MIME type is too long. |
| `ErrTransformerNotFound` | A `TransformConfig` enables a transformer name the registry does not hold. |

## Post-processing transformers

Transformers run after the initial render pass. They are registered in a `TransformerRegistry`, and the builder's `Transformations(registry, config)` method attaches the registry to a render. Each transformer has a paired option struct that tunes its behaviour, and the package exports the following constructors.

| Constructor | Purpose |
|---|---|
| `NewEncryptTransformer(opts ...EncryptOption) TransformerPort` | AES-256 CBC encryption of the output PDF. `WithEncryptRandomSource(r)` overrides the source of cryptographic randomness, and production callers need no options. |
| `NewPadesSignTransformer() TransformerPort` | PAdES digital signature. |
| `NewWatermarkTransformer() TransformerPort` | Text or image watermark, configured by `WatermarkOptions`. |
| `NewPdfATransformer() TransformerPort` | PDF/A conversion, configured by `PdfAOptions`. |
| `NewPdfUATransformer() TransformerPort` | PDF/UA enhancement, configured by `PdfUAOptions`. |
| `NewLineariseTransformer() TransformerPort` | Linearisation for fast web view, configured by `LineariseOptions`. |
| `NewObjStmTransformer(opts ...ObjStmOption) TransformerPort` | Object-stream compression, configured by `ObjStmOptions`. Pass `WithObjStmMaxDecompressedStreamSize(limit)` to change the per-stream decompression cap. |
| `NewFlattenTransformer() TransformerPort` | Form, annotation and transparency flattening, configured by `FlattenOptions`. |
| `NewRedactionTransformer(opts ...RedactionOption) TransformerPort` | Region and text-pattern redaction, configured by `RedactionOptions`. Options `WithRedactionMaxPatternLength`, `WithRedactionMaxPatternCount`, `WithRedactionCancellationCheckEvery` and `WithRedactionStringFields` tune its limits. |
| `NewCompressTransformer() (TransformerPort, error)` | Stream compression, configured by `CompressOptions`. Returns an error when the encoder cannot be created. |

After registering a transformer, use its name as the key in `EnabledTransformers` and `TransformerOptions`.

| Constructor | Name |
|---|---|
| `NewEncryptTransformer` | `pdf-encrypt` |
| `NewPadesSignTransformer` | `pades-sign` |
| `NewWatermarkTransformer` | `watermark` |
| `NewPdfATransformer` | `pdfa-convert` |
| `NewPdfUATransformer` | `pdfua-enhance` |
| `NewLineariseTransformer` | `linearise` |
| `NewObjStmTransformer` | `objstm-compress` |
| `NewFlattenTransformer` | `flatten` |
| `NewRedactionTransformer` | `redaction` |
| `NewCompressTransformer` | `compress` |

### Option structs

Set per-render options in `TransformerOptions` under the name of the registered transformer.

#### `EncryptionOptions`

The encryption transformer takes the following fields.

| Field | Type | Purpose |
|---|---|---|
| `Algorithm` | `string` | Encryption algorithm. Only `"aes-256"` is supported, and `"aes-128"` and `"rc4-128"` return an unsupported-algorithm error. |
| `OwnerPassword` | `string` | Owner (permissions) password. |
| `UserPassword` | `string` | User (open) password. |
| `Permissions` | `uint32` | Bitmask of PDF permission flags, as defined in table 22 of the PDF specification. |

#### `PadesSignOptions`

The PAdES signing transformer takes the following fields.

| Field | Type | Purpose |
|---|---|---|
| `PrivateKey` | `crypto.Signer` | Signing key. |
| `Level` | `string` | PAdES conformance level, which is one of `"b-b"`, `"b-t"`, `"b-lt"` and `"b-lta"`. |
| `TimestampURL` | `string` | URL of the time stamping authority, which `"b-t"` and higher levels need. |
| `Reason` | `string` | Stated reason for signing. |
| `Location` | `string` | Stated location of signing. |
| `ContactInfo` | `string` | Contact information for the signer. |
| `CertificateChain` | `[][]byte` | Signing certificate chain in DER encoding, ordered from end-entity to root. |
| `OCSPResponses` | `[][]byte` | Pre-fetched OCSP responses for long-term validation (`"b-lt"` and above). |
| `CRLs` | `[][]byte` | Pre-fetched CRLs for long-term validation (`"b-lt"` and above). |

#### `WatermarkOptions`

The watermark transformer takes the following fields.

| Field | Type | Purpose |
|---|---|---|
| `Text` | `string` | Watermark text. Empty when using image-only watermarks. |
| `ImageData` | `[]byte` | Raw image bytes for an image watermark. Nil for text-only watermarks. |
| `Pages` | `[]int` | Page indices the watermark applies to. Empty means all pages. |
| `FontSize` | `float64` | Font size in points for text watermarks. |
| `ColourR` | `float64` | Red channel in `[0, 1]`. |
| `ColourG` | `float64` | Green channel in `[0, 1]`. |
| `ColourB` | `float64` | Blue channel in `[0, 1]`. |
| `Angle` | `float64` | Rotation angle in degrees. |
| `Opacity` | `float64` | Opacity in `[0, 1]`. |

#### `PdfAOptions`

The PDF/A transformer takes one field.

| Field | Type | Purpose |
|---|---|---|
| `Level` | `string` | PDF/A conformance level, which is one of `"1b"`, `"2b"` and `"3b"`. |

The string `Level` configures the transformer, whereas the builder's `PdfA(level PdfALevel)` setter takes the typed `PdfALevel` constants `PdfA2B`, `PdfA2U`, `PdfA2A`, `PdfA3B`, `PdfA3U` and `PdfA3A`. The accessible levels `PdfA2A` and `PdfA3A` always produce a tagged PDF, even when the builder also calls `Untagged()`.

#### `PdfUAOptions`

`PdfUAOptions` is an empty struct, because the PDF/UA transformer takes no configuration. Passing it enables PDF/UA enhancement.

#### `LineariseOptions`

`LineariseOptions` is an empty struct, because the linearisation transformer takes no configuration.

#### `ObjStmOptions`

`ObjStmOptions` is an empty struct, because the object-stream compression transformer takes no configuration.

#### `FlattenOptions`

The flattening transformer takes the following fields.

| Field | Type | Purpose |
|---|---|---|
| `FormFields` | `bool` | Flattens interactive form fields into static content. |
| `Annotations` | `bool` | Flattens annotations into page content. |
| `Transparency` | `bool` | Flattens transparency groups. |

#### `RedactionOptions`

The redaction transformer takes the following fields.

| Field | Type | Purpose |
|---|---|---|
| `TextPatterns` | `[]string` | Regular expression patterns to match and redact. |
| `Regions` | `[]RedactionRegion` | Page-specific rectangular regions to redact. |
| `StripMetadata` | `bool` | Strips document metadata, such as the author and title. |

#### `CompressOptions`

The compression transformer takes one field.

| Field | Type | Purpose |
|---|---|---|
| `Algorithm` | `CompressAlgorithm` | Compression algorithm. Defaults to `CompressZstd` when empty. |

#### `RedactionRegion`

Each entry in `RedactionOptions.Regions` has the following fields.

| Field | Type | Purpose |
|---|---|---|
| `Page` | `int` | Zero-based page index. |
| `X` | `float64` | Left edge in points. |
| `Y` | `float64` | Bottom edge in points. |
| `Width` | `float64` | Width in points. |
| `Height` | `float64` | Height in points. |

### Registry

One constructor creates an empty registry:

```go
func NewTransformerRegistry() *TransformerRegistry
```

`*TransformerRegistry` exposes four methods:

| Method | Purpose |
|---|---|
| `Register(transformer TransformerPort) error` | Adds a transformer. Returns an error when the transformer is nil, has an empty `Name()` or shares its name with a registered transformer. |
| `Get(name string) (TransformerPort, error)` | Looks up a transformer by name, and returns an error when no transformer holds that name. |
| `Has(name string) bool` | Reports whether the registry holds a transformer with the given name. |
| `GetNames() []string` | Returns all registered transformer names in alphabetical order. |

### Transformer interface

Every transformer implements the `TransformerPort` interface:

```go
type TransformerPort interface {
    Name() string
    Type() TransformerType
    Priority() int
    Transform(ctx context.Context, pdf []byte, options any) ([]byte, error)
}
```

| Method | Purpose |
|---|---|
| `Name()` | Unique identifier (for example `"watermark"`, `"aes-256"`, `"pades-b-b"`, `"linearise"`). |
| `Type()` | Category used for grouping and chain validation. |
| `Priority()` | Execution order, where lower values run first. The conventional ranges are 100 to 199 for content, 200 to 299 for compliance, 300 to 399 for delivery and 400 to 499 for security. |
| `Transform(ctx, pdf, options)` | Applies the transformation. The `options` argument comes from `TransformConfig.TransformerOptions[Name()]`. |

`TransformConfig` is the value passed to the builder through `Transformations(registry, config)`, and it has two fields:

| Field | Type | Purpose |
|---|---|---|
| `EnabledTransformers` | `[]string` | Names of the transformers to apply. The chain sorts them by priority, so the order of this list has no effect. |
| `TransformerOptions` | `map[string]any` | Maps transformer names to their option structs. Each transformer casts the entry to its expected concrete type. |


## Rendering SVG inside a PDF

`SVGWriterPort` renders SVG content as native PDF vector commands, and `SVGDataPort` provides raw SVG markup. A custom SVG converter implements these ports and is attached with the builder's `SVGWriter(writer, data)` method.

## Bootstrap

Piko constructs the default service from the generated PDF manifest when the project has a `pdfs/` directory. `piko.WithPdfLayoutLimits` sets layout limits, and `piko.WithPdfMaxImagePixels` sets the image pixel cap. `PdfLayoutLimits` is the same type as `LayoutLimits`, and [Limits](#limits) gives the defaults and precedence.

The default service registers the bundled Noto Sans regular and bold, followed by any fonts passed to `piko.New` with the following options:

| Option | Purpose |
|---|---|
| `piko.WithPdfFont(family string, weight int, italic bool, data []byte)` | Registers a static TrueType or OpenType face under a CSS `font-family` name. |
| `piko.WithPdfVariableFont(family string, weightMin, weightMax int, italic bool, data []byte)` | Registers an OpenType variable font covering a weight range. |

The following example sets layout limits and an image pixel cap for the default service:

```go
ssr := piko.New(
    piko.WithPdfLayoutLimits(piko.PdfLayoutLimits{
        MaxPages:        500,
        MaxRawHTMLBytes: 1 << 20,
    }),
    piko.WithPdfMaxImagePixels(40_000_000),
)
```

Transformers are registered through a `TransformerRegistry`, as in the following example:

```go
registry := pdf.NewTransformerRegistry()
if err := registry.Register(pdf.NewEncryptTransformer()); err != nil {
    return err
}
if err := registry.Register(pdf.NewPadesSignTransformer()); err != nil {
    return err
}
```

The builder's `Transformations(registry, config)` method then attaches the registry to a render, where `config` is a `TransformConfig` that names the transformers to enable and holds their options.

## See also

- [About PDF](../explanation/about-pdf.md) for why PDFs sit on the same template substrate and when to reach for PDF/A or digital signatures.
- [How to generate PDFs](../how-to/pdf-generation.md) for rendering a PK template and adding metadata, watermarks and encryption.
- [Scenario 027: PDF invoice](../../examples/scenarios/027_pdf_invoice/) for a runnable example.
