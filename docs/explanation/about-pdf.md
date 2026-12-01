---
title: About PDF rendering
description: Why PDFs use the same templates as web pages, when to choose PDF/A or PDF/UA, and the reasons behind signing, encryption and redaction.
nav:
  sidebar:
    section: "explanation"
    subsection: "operations"
    order: 80
---

# About PDF rendering

PDFs are a different medium from HTML. They have a fixed page size, paginated flow and a life beyond the browser tab, because people save, share, print and archive them. Their content is the same as a web page's, though, with headings, paragraphs, tables, figures and data-driven sections, so Piko renders PDFs from the same PK templates that serve HTML pages. This page explains that choice and the features built around it.

## Templates over SDKs

The alternative would be a programmatic PDF SDK, an API that draws rectangles, places text and measures fonts, as Java's iText and Go's `gofpdf` do. The cost is step-by-step code that spells out every layout decision, whereas a template (HTML and CSS) describes the result declaratively in a form most developers already know.

Piko chose templates. The renderer compiles the PK template, runs the CSS engine, builds a box tree, paginates and paints. CSS properties for page breaks (`break-before`, `break-after`, `break-inside` and their `page-break-*` aliases) map cleanly onto the paginated output, and `@page` rules control page size and margins, so the whole process feels familiar to anyone who has styled a print stylesheet in a browser.

The trade-off is that not every PDF feature maps onto CSS. Precise coordinate drawing, interleaved multi-column layouts and some advanced typographic controls need special handling, which Piko supports through embedded SVG and low-level painter settings, but they are escape hatches rather than the default path.

## Reuse of template syntax and i18n

The template model brings one big benefit, because everything the HTML side of Piko offers also works for PDFs, including interpolation with `{{ }}`, conditional rendering with `p-if`, loops with `p-for`, partials and the i18n system. A team that writes a localised email template writes a localised PDF template the same way.

This matters for the common case of transactional PDFs such as invoices, receipts, contracts and shipping labels, which in most respects have the same needs as a web page (dynamic content, localisation, per-tenant branding). Reusing the template system means developers only have one model to learn.

## When to reach for PDF/A

PDF/A is an archival variant of PDF that enforces a set of constraints, requiring embedded fonts, no external references, restricted colour spaces and a declared output intent. The aim is that a PDF/A document renders identically in 2026, 2056 and 2086.

Not every PDF needs to be PDF/A. A shipping label that lives for a week does not, but an invoice that has to satisfy a seven-year retention requirement does, and so does a contract that has to remain valid for decades.

Piko supports PDF/A-2b for basic archival conformance, PDF/A-2u for Unicode-preserving conformance and PDF/A-2a for accessible, tagged conformance, plus the matching PDF/A-3 levels, which also allow embedded source files. The level matters because downstream archival systems, such as records-management software and government submission portals, require a specific one.

The cost of PDF/A is file size and rendering time, because every font has to be embedded and every image has to use a conforming colour space. A PDF/A-2a document also requires a tagged structure (semantic markup for headings, lists and figures), and tagging has its own cost, because the template has to use semantic HTML (`<h1>`, `<ol>`, `<figure>`) instead of styled `<div>` blocks. The accessibility gain is real, but so is the extra care it demands.

## PDF/UA for accessible documents

PDF/UA (Universal Accessibility) is the accessibility variant of PDF, which enforces tagged structure, alternative text on images, a defined reading order and machine-readable metadata. Screen readers use the tags to navigate the document in the same way they use HTML headings to navigate a web page.

PDF/UA and PDF/A-2a overlap heavily, because both require tagged structure, and a document can conform to both. The difference is that PDF/A-2a puts archival stability first (a self-contained file that always renders the same), while PDF/UA puts accessibility first (machine-readable structure for assistive technology). A PDF/A-2a document is not automatically PDF/UA-conformant, but the remaining steps are small.

Piko's tagged-PDF pipeline handles both. Templates that use semantic HTML and set `alt` attributes on images pass most of the conformance checks automatically, while edge cases such as complex table layouts and decorative images may need manual tagging hints.

## Signing and timestamping

A signed PDF carries cryptographic proof of who signed it and when. Two standards are common, the older PKCS #7 baseline and PAdES, the European standard designed for long-term validity, and Piko ships PAdES because it is the stricter superset.

A signature makes sense when the document's author matters and must be provable, as with contracts, audit reports and regulatory filings. An invoice rarely needs a signature, whereas an audit log signed by the finance team has real value.

Timestamping through an independent timestamp authority anchors the signature to a trusted time. Without a timestamp, a signature is only as trustworthy as the signer's clock, but with one, a verifier can prove that the signature existed no later than the stamp, which matters for regulatory deadlines and long-term validity. Long-term PAdES (PAdES-LTV) goes further, adding fresh timestamps over time so that the signature stays verifiable after the signer's certificate expires.

Piko does not require any of these, so each application picks the level that its regulator demands.

## Encryption

PDF encryption protects a document at rest, with AES-256 encrypting the document and a password unlocking it. Conforming readers respect the permission flags (print, copy, modify, annotate), but nothing stops other software from ignoring them, so encryption is useful as one layer of defence rather than the only one.

Encryption suits a PDF that lives in a shared system where the author wants to limit who can read it, such as an invoice emailed to a customer over an untrusted network or a medical report stored on a shared drive. It raises the bar against casual access, but it cannot stop a motivated adversary who has the file and enough time.

## Redaction

Redaction hides sensitive content in a finished PDF. Piko's redaction transformer offers two modes that suit different inputs, and they differ in whether the underlying data leaves the file.

**Region redaction** takes coordinates. The caller names a page area, and the transformer draws a filled black rectangle over it. This hides the content visually, but the text or image data underneath stays in the file and can still be extracted, so region redaction works best alongside text-pattern redaction, for example to hide the length or layout of a redacted value, and should not be relied on alone.

**Text-pattern redaction** takes a pattern (a literal string or regular expression). The transformer walks the decoded content streams and replaces matched text with spaces, and because the replacement spaces match the original byte length, the surrounding text does not reflow. This mode suits cases where the caller knows the sensitive value but not its position, such as a customer's name or account number. It only matches text, so text inside images and glyphs kept in embedded fonts are out of its reach.

Text-pattern redaction is what removes the characters from the file, because it rewrites the content streams themselves, whereas a black rectangle leaves the original characters where a text-extraction script can still find them. The transformer can also strip metadata (`/Info` from the trailer and `/Metadata` from the catalogue) so that document properties do not leak the redacted content.

Redaction suits documents that need to reach a wider audience with specific fields removed, such as legal filings, freedom-of-information responses and internal memos.

## When a PDF is the wrong choice

A PDF is heavy, because it carries a full document's worth of structure, fonts and images, so for short-lived content such as a status update or a one-paragraph receipt, plain HTML or even plain text does the job better.

A PDF also assumes that the reader will open it separately from the website, and that assumption is often wrong. A "download PDF" link on a help page treats the PDF as an archival copy when the reader only wanted a printable version of the page, which the browser's print-to-PDF already provides.

A PDF is the right choice when the document has a life of its own, because people save, forward and archive it, and HTML is the right choice when the document is content on a web page.

## See also

- [PDF API reference](../reference/pdf-api.md) for the render pipeline and transformer surface.
- [How to generate PDFs](../how-to/pdf-generation.md) for templating, metadata, watermarks, PDF/A, encryption and signing.
- [About email rendering](about-email-rendering.md) for the related template-to-non-HTML rendering pattern.
