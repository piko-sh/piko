---
title: How to generate PDFs
description: Render a PK template to PDF and stream it back to the browser.
nav:
  sidebar:
    section: "how-to"
    subsection: "services"
    order: 115
---

# How to generate PDFs

Piko renders PDFs from PK templates with the same template engine that renders HTML, so you write a PDF much as you write a page.

## Write a template for PDF output

PDF templates use the same PK syntax as HTML pages, and four conventions make their layout predictable:

- A single root element, typically `<main>` or `<article>`, so that the PDF has one logical page body.
- Explicit widths and padding on containers, because the renderer honours CSS dimensions.
- Page breaks set with `break-before`, `break-after` and `break-inside`, or their `page-break-*` aliases.
- Print-oriented typography, with sizes in points and no viewport-relative units such as `vw`, `vh`, `vmin` or `vmax`.

```piko
<template>
    <main class="invoice">
        <header>
            <h1>Invoice {{ state.Invoice.Number }}</h1>
            <p>{{ state.Invoice.Date }}</p>
        </header>

        <section class="lines">
            <table>
                <thead>
                    <tr><th>Description</th><th>Amount</th></tr>
                </thead>
                <tbody>
                    <tr p-for="line in state.Invoice.Lines" p-key="line.ID">
                        <td>{{ line.Description }}</td>
                        <td>{{ line.Amount }}</td>
                    </tr>
                </tbody>
            </table>
        </section>

        <footer class="total">
            Total: {{ state.Invoice.Total }}
        </footer>
    </main>
</template>

<script type="application/x-go">
package main

import (
    "fmt"

    "piko.sh/piko"
)

type Invoice struct {
    Number string
    Date   string
    Lines  []InvoiceLine
    Total  string
}

type InvoiceLine struct {
    ID          int64
    Description string
    Amount      string
}

type Response struct {
    Invoice Invoice
}

func Render(r *piko.RequestData, props piko.NoProps) (Response, piko.Metadata, error) {
    invoice, err := loadInvoice(r.PathParam("id"))
    if err != nil {
        // loadInvoice returns piko.NotFound("invoice", id) when no invoice matches,
        // so Piko shows the 404 page for a missing invoice and the 500 page otherwise.
        return Response{}, piko.Metadata{}, fmt.Errorf("loading invoice: %w", err)
    }
    return Response{Invoice: invoice}, piko.Metadata{}, nil
}
</script>

<style>
    @page { size: A4; margin: 20mm; }
    .invoice { font-family: "DejaVu Sans", sans-serif; font-size: 11pt; }
    .lines { margin: 2rem 0; }
    .lines table { width: 100%; border-collapse: collapse; }
    .lines th, .lines td { padding: 0.5rem; border-bottom: 1px solid #ccc; }
    .total { text-align: right; font-weight: bold; font-size: 12pt; }
</style>
```

## Return the PDF from an action

To let the browser download the PDF, return it from an action as base64 text, which the client then decodes into a file:

```go
package invoices

import (
    "encoding/base64"

    "piko.sh/piko"
)

type DownloadInput struct {
    ID string `json:"id" validate:"required"`
}

type DownloadAction struct {
    piko.ActionMetadata
}

type DownloadResponse struct {
    PDF      string `json:"pdf"`      // base64-encoded bytes
    Filename string `json:"filename"`
}

func (a *DownloadAction) Call(input DownloadInput) (DownloadResponse, error) {
    pdfBytes, err := renderInvoicePDF(a.Ctx(), input.ID)
    if err != nil {
        return DownloadResponse{}, piko.NewError("could not render invoice", err)
    }

    return DownloadResponse{
        PDF:      base64.StdEncoding.EncodeToString(pdfBytes),
        Filename: "invoice-" + input.ID + ".pdf",
    }, nil
}
```

Actions return values that Piko serialises as JSON, which is why the PDF travels as base64 text that the client decodes to start the download. The [`generate.go` action in Scenario 027](https://github.com/piko-sh/piko/tree/master/examples/scenarios/027_pdf_invoice/src/actions/invoice/generate.go) shows the full round trip.

## Store the PDF with the storage service

A PDF that you keep for a long time, such as an audit log or an invoice stored for years, belongs in an object store instead of being rendered on every request. Upload it with the storage service, then hand the user a short-lived download link:

```go
import (
    "bytes"
    "time"

    "piko.sh/piko/wdk/storage"
)

service, err := storage.GetDefaultService()
if err != nil {
    return err
}

key := "invoices/" + invoice.ID + ".pdf"

builder, err := storage.NewUploadBuilderFromDefault(bytes.NewReader(pdfBytes))
if err != nil {
    return err
}
if err := builder.
    Key(key).
    ContentType("application/pdf").
    Size(int64(len(pdfBytes))).
    Do(a.Ctx()); err != nil {
    return err
}

url, err := service.GeneratePresignedDownloadURL(a.Ctx(), storage.StorageNameDefault, storage.PresignDownloadParams{
    Repository: storage.StorageRepositoryDefault,
    Key:        key,
    ContentType: "application/pdf",
    ExpiresIn:  10 * time.Minute,
})
if err != nil {
    return err
}

a.Response().AddHelper("redirect", url)
```

## Render through the fluent builder

For finer control over rendering, create a render builder with `pdf.NewRenderBuilderFromDefault` and set each option yourself:

```go
import "piko.sh/piko/wdk/pdf"

builder, err := pdf.NewRenderBuilderFromDefault()
if err != nil {
    return err
}

result, err := builder.
    Template("pdfs/invoice.pk").
    Props(invoiceProps).
    Metadata(pdf.Metadata{
        Title:   "Invoice " + invoiceID,
        Author:  "Acme Ltd.",
        Subject: "Invoice",
        Creator: "Piko",
    }).
    Page(pdf.PageA4).
    Do(ctx)
if err != nil {
    return err
}

// Use result.Content ([]byte) and result.PageCount (int).
```

`Template` takes the template's path within the project, such as `pdfs/invoice.pk`. Piko predefines `pdf.PageA4`, `pdf.PageA3` and `pdf.PageLetter` as `PageConfig` values. The builder also accepts a watermark, PDF/A settings, page labels and a chain of post-processing transformers, which the following sections cover.

## Set metadata

The fields you set with `Metadata` appear in the document properties pane of a PDF reader:

```go
builder.Metadata(pdf.Metadata{
    Title:    "Annual report 2026",
    Author:   "Finance team",
    Subject:  "Statutory filing",
    Keywords: "annual,report,2026,statutory",
    Creator:  "Piko",
})
```

Piko always records itself as the PDF producer. To control how readers open the document, for example in full-screen mode, with a given page layout or with the menu bar hidden, set `ViewerPreferences`.

## Add a watermark

For a quick text-only watermark, pass the text to `Watermark`:

```go
builder.Watermark("DRAFT")
```

For finer control over opacity, angle and size, use `WatermarkConfig`:

```go
builder.WatermarkConfig(pdf.WatermarkConfig{
    Text:     "DRAFT",
    Opacity:  0.2,
    Angle:    45,
    FontSize: 120,
})
```

The watermark appears on every page, and it is diagonal and semi-transparent by default.

## Produce a PDF/A archive-ready file

PDF/A is the ISO standard for long-term archiving, and PDF/A-2b is its most common level. Pass the level to `PdfA`, which also embeds a default sRGB output intent:

```go
builder.PdfA(pdf.PdfA2B)
```

`PdfA(level)` accepts a `PdfALevel` such as `pdf.PdfA2B`, `pdf.PdfA2U` or `pdf.PdfA2A`, or one of the PDF/A-3 levels. To use a custom ICC colour profile, configure the `PdfA` transformer as the [PDF API reference](../reference/pdf-api.md) describes.

For an accessible PDF/A file, with tagged headings, a reading order and alternative text on figures, target `pdf.PdfA2A` or `pdf.PdfA3A` instead. Both levels force tagged PDF output on, even if the builder also calls `Untagged()`, so the template must provide semantic markup such as `<h1>`, `<ol>` and `alt` attributes.

## Encrypt the output

To password-protect the output, register the encryption transformer and pass `EncryptionOptions` under the transformer's name in the `TransformConfig`:

```go
import "piko.sh/piko/wdk/pdf"

registry := pdf.NewTransformerRegistry()
registry.Register(pdf.NewEncryptTransformer())

builder.Transformations(registry, pdf.TransformConfig{
    EnabledTransformers: []string{"pdf-encrypt"},
    TransformerOptions: map[string]any{
        "pdf-encrypt": pdf.EncryptionOptions{
            Algorithm:     "aes-256",
            OwnerPassword: ownerPw,
            UserPassword:  userPw,
            Permissions:   pdfPermissionPrint,
        },
    },
})
```

`Permissions` is a 32-bit bitmask that follows table 22 of the PDF specification. Combine the bits for the operations you want to allow, such as printing, copying, modifying or annotating. `OwnerPassword` unlocks all permissions regardless of the bitmask. `UserPassword` opens the PDF with the permission flags applied. Leave it empty to produce a document that opens without a prompt but still enforces the permission flags.

## Sign the PDF

PAdES (PDF Advanced Electronic Signatures) signs the document with a certificate. To sign, register the signing transformer and pass your key and certificate chain:

```go
import "piko.sh/piko/wdk/pdf"

chain, signer, err := loadSignerChain() // [][]byte certificate chain + crypto.Signer key
if err != nil {
    return err
}

registry := pdf.NewTransformerRegistry()
registry.Register(pdf.NewPadesSignTransformer())

builder.Transformations(registry, pdf.TransformConfig{
    EnabledTransformers: []string{"pades-sign"},
    TransformerOptions: map[string]any{
        "pades-sign": pdf.PadesSignOptions{
            PrivateKey:       signer,
            CertificateChain: chain,
            Level:            "b-t",
            TimestampURL:     "https://tsa.example.com",
            Reason:           "Invoice authorisation",
            Location:         "London, UK",
        },
    },
})
```

`CertificateChain` is the DER-encoded certificate chain, ordered from the end-entity certificate to the root, and `PrivateKey` must implement `crypto.Signer`. The `Level` field selects the PAdES conformance level, which is one of `"b-b"`, `"b-t"`, `"b-lt"` and `"b-lta"`. Levels above `b-b` need a working `TimestampURL`, which ties the signature to an independent trusted time and so keeps it valid in the long term.

## Redact regions

For documents with private information to strip before sharing (credit-card numbers, names), the redaction transformer blanks out rectangular regions:

```go
registry := pdf.NewTransformerRegistry()
registry.Register(pdf.NewRedactionTransformer())

builder.Transformations(registry, pdf.TransformConfig{
    EnabledTransformers: []string{"redaction"},
    TransformerOptions: map[string]any{
        "redaction": pdf.RedactionOptions{
            Regions: []pdf.RedactionRegion{
                {Page: 0, X: 120, Y: 600, Width: 200, Height: 20},
                {Page: 1, X: 120, Y: 400, Width: 200, Height: 20},
            },
        },
    },
})
```

Page indices are zero-based. Redaction runs after the render and burns the fill colour over the content. The original text is no longer recoverable from the PDF.

## Limit the work of a render

To cap the size of reports that contain user-supplied HTML, set limits on the render builder. This example allows up to 256 KiB of raw HTML, 50 pages and 25 million pixels per embedded image:

```go
import (
    "errors"

    "piko.sh/piko"
    "piko.sh/piko/wdk/pdf"
)

result, err := builder.
    Template("pdfs/report.pk").
    Props(reportProps).
    WithLayoutLimits(pdf.LayoutLimits{
        MaxRawHTMLBytes: 256 << 10,
        MaxPages:        50,
    }).
    WithMaxImagePixels(25_000_000).
    Do(ctx)
if errors.Is(err, pdf.ErrLayoutLimitExceeded) {
    return piko.NewError("the report is too large to render", err)
}
if err != nil {
    return err
}
```

Leave a field at zero to keep the service limit. To apply your limits across the application, pass `piko.WithPdfLayoutLimits(piko.PdfLayoutLimits{...})` and `piko.WithPdfMaxImagePixels(pixels)` to `piko.New`. The [PDF API reference](../reference/pdf-api.md#limits) lists the defaults and errors.

## Render outside the server

To render from a test or a command-line tool, generate the project manifest first with `piko generate`. Then create the service with `pdf.NewServiceFromManifest` and call `Load` before rendering:

```go
service, err := pdf.NewServiceFromManifest("dist/manifest.bin")
if err != nil {
    return err
}
if err := service.Load(ctx); err != nil {
    return err
}

result, err := service.NewRender().
    Template("pdfs/invoice.pk").
    Props(invoiceProps).
    Do(ctx)
```

Check the render error before using `result`. Rendering before a successful `Load` returns `pdf.ErrManifestNotLoaded`, and you need to call `Load` again after rebuilding the manifest.

## Debug PDF layout

When a PDF does not look the way you expect, the following steps usually find the cause:

- Render the same template as HTML first. If the HTML layout is wrong, the PDF layout is too.
- Inspect the rendered HTML in the browser's print preview (`Ctrl+P`) to see how the print CSS applies.
- Reduce a problem to a minimal template, because layout bugs often come from complex flex or grid trees that render differently in the PDF engine.
- To validate PDF/A output, open it in a dedicated verifier such as veraPDF or Adobe Acrobat Preflight.

## See also

- [PDF API reference](../reference/pdf-api.md) for every method, option and transformer.
- [About PDF](../explanation/about-pdf.md) for when to choose PDF/A, digital signatures or redaction.
- [Scenario 027: PDF invoice](../../examples/scenarios/027_pdf_invoice/) for a complete example you can run.
- [How to write email templates](email-templates.md) for the related pattern of rendering templates to email.
