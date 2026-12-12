// Copyright 2026 PolitePixels Limited
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

// This project stands against fascism, authoritarianism, and all forms of
// oppression. We built this to empower people, not to enable those who would
// strip others of their rights and dignity.

package pdf

import (
	"errors"
	"fmt"
	"io"

	"piko.sh/piko/internal/bootstrap"
	"piko.sh/piko/internal/layouter/layouter_dto"
	"piko.sh/piko/internal/pdfwriter/pdfwriter_adapters/driven_transform_compress"
	"piko.sh/piko/internal/pdfwriter/pdfwriter_adapters/driven_transform_encrypt"
	"piko.sh/piko/internal/pdfwriter/pdfwriter_adapters/driven_transform_flatten"
	"piko.sh/piko/internal/pdfwriter/pdfwriter_adapters/driven_transform_linearise"
	"piko.sh/piko/internal/pdfwriter/pdfwriter_adapters/driven_transform_objstm"
	"piko.sh/piko/internal/pdfwriter/pdfwriter_adapters/driven_transform_pades"
	"piko.sh/piko/internal/pdfwriter/pdfwriter_adapters/driven_transform_pdfa"
	"piko.sh/piko/internal/pdfwriter/pdfwriter_adapters/driven_transform_pdfua"
	"piko.sh/piko/internal/pdfwriter/pdfwriter_adapters/driven_transform_redaction"
	"piko.sh/piko/internal/pdfwriter/pdfwriter_adapters/driven_transform_watermark"
	"piko.sh/piko/internal/pdfwriter/pdfwriter_domain"
	"piko.sh/piko/internal/pdfwriter/pdfwriter_dto"
)

// Service orchestrates the PDF render pipeline from template execution to PDF output.
type Service = pdfwriter_domain.PdfWriterService

// RenderBuilder configures and executes a single PDF render operation using a fluent
// interface.
type RenderBuilder = pdfwriter_domain.RenderBuilder

// Result contains the rendered PDF bytes and metadata.
type Result = pdfwriter_dto.PdfResult

// Config holds configuration for a PDF rendering operation.
type Config = pdfwriter_dto.PdfConfig

// Metadata holds optional PDF info dictionary fields.
type Metadata = pdfwriter_domain.PdfMetadata

// StructuredMetadata holds machine-readable structured metadata (such as schema.org
// JSON-LD) embedded into the document's XMP packet.
type StructuredMetadata = pdfwriter_domain.StructuredMetadata

// EmbeddedFile describes a machine-readable payload attached to the PDF as an associated
// file.
type EmbeddedFile = pdfwriter_domain.EmbeddedFile

// AFRelationship describes how an embedded associated file relates to the visible
// document.
type AFRelationship = pdfwriter_domain.AFRelationship

// EmbeddedDataLimits bounds the size and count of machine-readable data a render may
// embed.
type EmbeddedDataLimits = pdfwriter_domain.EmbeddedDataLimits

// LayoutLimits bounds a single layout by limiting the raw HTML size, nesting depth, box
// count, table and grid sizes, repeat() counts and page count. Zero fields use the
// built-in defaults.
type LayoutLimits = layouter_dto.LayoutLimits

// FontTableCacheLimits bounds the process-wide cache of parsed TrueType table
// directories. Non-positive fields keep the defaults.
type FontTableCacheLimits = pdfwriter_domain.FontTableCacheLimits

// ViewerPreferences configures how PDF viewers display the document.
type ViewerPreferences = pdfwriter_domain.ViewerPreferences

// WatermarkConfig holds watermark text and styling settings.
type WatermarkConfig = pdfwriter_domain.WatermarkConfig

// PdfALevel represents a PDF/A conformance level.
type PdfALevel = pdfwriter_domain.PdfALevel

// PdfAConfig holds PDF/A conformance settings.
type PdfAConfig = pdfwriter_domain.PdfAConfig

// PageLabelRange defines a page label range for custom page numbering.
type PageLabelRange = pdfwriter_domain.PageLabelRange

// PageLabelStyle identifies a page label numbering style.
type PageLabelStyle = pdfwriter_domain.PageLabelStyle

// PageConfig defines page dimensions and margins.
type PageConfig = layouter_dto.PageConfig

// FontEntry describes a font available for embedding.
type FontEntry = layouter_dto.FontEntry

// PainterConfig holds optional configuration applied to a PdfPainter.
type PainterConfig = pdfwriter_domain.PainterConfig

// SVGWriterPort renders SVG markup as native PDF vector drawing commands.
type SVGWriterPort = pdfwriter_domain.SVGWriterPort

// SVGDataPort provides raw SVG markup for a given source.
type SVGDataPort = pdfwriter_domain.SVGDataPort

// TransformerRegistry holds available PDF post-processing transformers.
type TransformerRegistry = pdfwriter_domain.PdfTransformerRegistry

// TransformerPort is the interface implemented by PDF post-processing transformers.
type TransformerPort = pdfwriter_domain.PdfTransformerPort

// TransformerType categorises a transformer by its role within the rendering chain.
type TransformerType = pdfwriter_dto.TransformerType

// TransformConfig specifies which post-processing transformers to apply.
type TransformConfig = pdfwriter_dto.TransformConfig

// WatermarkOptions configures the watermark transformer.
type WatermarkOptions = pdfwriter_dto.WatermarkOptions

// EncryptionOptions configures the encryption transformer.
type EncryptionOptions = pdfwriter_dto.EncryptionOptions

// PadesSignOptions configures the PAdES signing transformer.
type PadesSignOptions = pdfwriter_dto.PadesSignOptions

// PdfUAOptions configures the PDF/UA transformer.
type PdfUAOptions = pdfwriter_dto.PdfUAOptions

// PdfAOptions configures the PDF/A transformer.
type PdfAOptions = pdfwriter_dto.PdfAOptions

// LineariseOptions configures the linearisation transformer.
type LineariseOptions = pdfwriter_dto.LineariseOptions

// ObjStmOptions configures the object stream transformer.
type ObjStmOptions = pdfwriter_dto.ObjStmOptions

// FlattenOptions configures the flattening transformer.
type FlattenOptions = pdfwriter_dto.FlattenOptions

// RedactionOptions configures the redaction transformer.
type RedactionOptions = pdfwriter_dto.RedactionOptions

// CompressOptions configures the compression transformer.
type CompressOptions = pdfwriter_dto.CompressOptions

// RedactionRegion defines a rectangular region to redact.
type RedactionRegion = pdfwriter_dto.RedactionRegion

// CompressAlgorithm identifies a compression algorithm.
type CompressAlgorithm = pdfwriter_dto.CompressAlgorithm

const (
	// PdfA2B is PDF/A-2b conformance (basic).
	PdfA2B = pdfwriter_domain.PdfA2B

	// PdfA2U is PDF/A-2u conformance (Unicode).
	PdfA2U = pdfwriter_domain.PdfA2U

	// PdfA2A is PDF/A-2a conformance (accessible, auto-enables tagged PDF).
	PdfA2A = pdfwriter_domain.PdfA2A

	// PdfA3B is PDF/A-3b conformance (basic, permits embedded associated files).
	PdfA3B = pdfwriter_domain.PdfA3B

	// PdfA3U is PDF/A-3u conformance (Unicode, permits embedded associated files).
	PdfA3U = pdfwriter_domain.PdfA3U

	// PdfA3A is PDF/A-3a conformance (accessible, auto-enables tagged PDF, permits embedded
	// associated files).
	PdfA3A = pdfwriter_domain.PdfA3A

	// AFSource marks an embedded file as the authoritative source the page was rendered
	// from.
	AFSource = pdfwriter_domain.AFSource

	// AFData marks an embedded file as data referenced by the document.
	AFData = pdfwriter_domain.AFData

	// AFAlternative marks an embedded file as an alternative representation of the document.
	AFAlternative = pdfwriter_domain.AFAlternative

	// AFSupplement marks an embedded file as supplementary material.
	AFSupplement = pdfwriter_domain.AFSupplement

	// AFUnspecified leaves the embedded file relationship unspecified.
	AFUnspecified = pdfwriter_domain.AFUnspecified

	// LabelDecimal uses decimal page numbers (1, 2, 3, ...).
	LabelDecimal = pdfwriter_domain.LabelDecimal

	// LabelRomanUpper uses uppercase Roman numerals (I, II, III, ...).
	LabelRomanUpper = pdfwriter_domain.LabelRomanUpper

	// LabelRomanLower uses lowercase Roman numerals (i, ii, iii, ...).
	LabelRomanLower = pdfwriter_domain.LabelRomanLower

	// LabelAlphaUpper uses uppercase letters (A, B, C, ...).
	LabelAlphaUpper = pdfwriter_domain.LabelAlphaUpper

	// LabelAlphaLower uses lowercase letters (a, b, c, ...).
	LabelAlphaLower = pdfwriter_domain.LabelAlphaLower

	// LabelNone suppresses page number display for the range.
	LabelNone = pdfwriter_domain.LabelNone

	// TransformerContent is the transformer type for content-level changes.
	TransformerContent = pdfwriter_dto.TransformerContent

	// TransformerCompliance is the transformer type for compliance changes.
	TransformerCompliance = pdfwriter_dto.TransformerCompliance

	// TransformerDelivery is the transformer type for delivery-level changes.
	TransformerDelivery = pdfwriter_dto.TransformerDelivery

	// TransformerSecurity is the transformer type for security changes.
	TransformerSecurity = pdfwriter_dto.TransformerSecurity

	// TransformerCompression is the transformer type for compression.
	TransformerCompression = pdfwriter_dto.TransformerCompression

	// CompressZstd selects Zstandard compression.
	CompressZstd = pdfwriter_dto.CompressZstd
)

var (
	// PageA4 is the ISO A4 page size (210mm x 297mm).
	PageA4 = layouter_dto.PageA4

	// PageA3 is the ISO A3 page size (297mm x 420mm).
	PageA3 = layouter_dto.PageA3

	// PageLetter is the US Letter page size (8.5in x 11in).
	PageLetter = layouter_dto.PageLetter
)

var (
	// ErrTooManyEmbeddedFiles is returned when too many associated files are embedded.
	ErrTooManyEmbeddedFiles = pdfwriter_domain.ErrTooManyEmbeddedFiles

	// ErrEmbeddedFileTooLarge is returned when an embedded payload is too large.
	ErrEmbeddedFileTooLarge = pdfwriter_domain.ErrEmbeddedFileTooLarge

	// ErrStructuredMetadataTooLarge is returned when the structured metadata is too large.
	ErrStructuredMetadataTooLarge = pdfwriter_domain.ErrStructuredMetadataTooLarge

	// ErrEmbeddedFileMetadataTooLong is returned when an embedded file name or description
	// is too long.
	ErrEmbeddedFileMetadataTooLong = pdfwriter_domain.ErrEmbeddedFileMetadataTooLong

	// ErrEmbeddedMIMETypeTooLong is returned when an embedded file MIME type is too long.
	ErrEmbeddedMIMETypeTooLong = pdfwriter_domain.ErrEmbeddedMIMETypeTooLong

	// ErrImageDimensionsTooLarge is returned when an image exceeds the pixel-area cap.
	ErrImageDimensionsTooLarge = pdfwriter_domain.ErrImageDimensionsTooLarge

	// ErrLayoutLimitExceeded is the parent of every layout limit error; errors.Is reports
	// whether a render failed because the document breached any LayoutLimits field.
	ErrLayoutLimitExceeded = layouter_dto.ErrLayoutLimitExceeded

	// ErrRawHTMLTooLarge is returned when the raw HTML in a document exceeds
	// LayoutLimits.MaxRawHTMLBytes.
	ErrRawHTMLTooLarge = layouter_dto.ErrRawHTMLTooLarge

	// ErrNestingTooDeep is returned when a document nests deeper than
	// LayoutLimits.MaxNestingDepth.
	ErrNestingTooDeep = layouter_dto.ErrNestingTooDeep

	// ErrTooManyBoxes is returned when a document holds more nodes or boxes than
	// LayoutLimits.MaxBoxNodes.
	ErrTooManyBoxes = layouter_dto.ErrTooManyBoxes

	// ErrTooManyTableColumns is returned when a table has more columns than
	// LayoutLimits.MaxTableColumns.
	ErrTooManyTableColumns = layouter_dto.ErrTooManyTableColumns

	// ErrTooManyGridTracks is returned when a grid axis has more tracks than
	// LayoutLimits.MaxGridTracks.
	ErrTooManyGridTracks = layouter_dto.ErrTooManyGridTracks

	// ErrGridTooLarge is returned when grid placement examines more cells than
	// LayoutLimits.MaxGridCells.
	ErrGridTooLarge = layouter_dto.ErrGridTooLarge

	// ErrRepeatCountTooLarge is returned when a CSS repeat() count exceeds
	// LayoutLimits.MaxRepeatCount.
	ErrRepeatCountTooLarge = layouter_dto.ErrRepeatCountTooLarge

	// ErrTooManyPages is returned when a document needs more pages than
	// LayoutLimits.MaxPages.
	ErrTooManyPages = layouter_dto.ErrTooManyPages

	// ErrTransformerNotFound is returned when a TransformConfig enables a transformer name
	// that the registry does not hold.
	ErrTransformerNotFound = pdfwriter_domain.ErrTransformerNotFound
)

// GetDefaultService returns the PDF writer service initialised by the framework during
// bootstrap.
//
// Returns Service which is the service instance ready for use.
// Returns error when the framework has not been bootstrapped.
func GetDefaultService() (Service, error) {
	service, err := bootstrap.GetPdfWriterService()
	if err != nil {
		return nil, fmt.Errorf("pdf: get default service: %w", err)
	}
	return service, nil
}

// NewRenderBuilder creates a new render builder for composing a PDF render operation.
//
// Takes service (Service) which is the PDF service to use for rendering.
//
// Returns *RenderBuilder which provides a fluent interface for building the render.
// Returns error when service is nil.
func NewRenderBuilder(service Service) (*RenderBuilder, error) {
	if service == nil {
		return nil, errors.New("pdf: service must not be nil")
	}
	return service.NewRender(), nil
}

// NewRenderBuilderFromDefault creates a new render builder using the framework's
// bootstrapped service.
//
// Returns *RenderBuilder which is the configured builder ready for use.
// Returns error when the framework has not been bootstrapped.
func NewRenderBuilderFromDefault() (*RenderBuilder, error) {
	service, err := GetDefaultService()
	if err != nil {
		return nil, fmt.Errorf("pdf: get default service: %w", err)
	}
	return NewRenderBuilder(service)
}

// NewTransformerRegistry creates a new empty transformer registry for registering PDF
// post-processing transformers.
//
// Returns *TransformerRegistry which is ready to accept transformer registrations.
func NewTransformerRegistry() *TransformerRegistry {
	return pdfwriter_domain.NewPdfTransformerRegistry()
}

// EncryptOption configures the encrypt transformer at construction time.
type EncryptOption = driven_transform_encrypt.Option

// WithEncryptRandomSource overrides the cryptographic randomness source used during
// encryption.
//
// Takes r (io.Reader) which supplies random bytes for IVs, salts, and keys.
//
// Returns EncryptOption which can be passed to NewEncryptTransformer.
func WithEncryptRandomSource(r io.Reader) EncryptOption {
	return driven_transform_encrypt.WithRandomSource(r)
}

// NewEncryptTransformer creates an AES-256 PDF encryption transformer. Configure it via
// EncryptionOptions when building the TransformConfig.
//
// Takes opts (...EncryptOption) which override defaults; production callers can omit
// them.
//
// Returns TransformerPort which can be registered with a TransformerRegistry.
func NewEncryptTransformer(opts ...EncryptOption) TransformerPort {
	return driven_transform_encrypt.New(opts...)
}

// NewPadesSignTransformer creates a PAdES digital signature transformer. Configure it via
// PadesSignOptions when building the TransformConfig.
//
// Returns TransformerPort which can be registered with a TransformerRegistry.
func NewPadesSignTransformer() TransformerPort {
	return driven_transform_pades.New()
}

// NewWatermarkTransformer creates the "watermark" transformer for watermarking.
//
// Returns TransformerPort which accepts WatermarkOptions in the transform configuration.
func NewWatermarkTransformer() TransformerPort {
	return driven_transform_watermark.New()
}

// NewPdfATransformer creates the "pdfa-convert" transformer for PDF/A conversion.
//
// Returns TransformerPort which accepts PdfAOptions in the transform configuration.
func NewPdfATransformer() TransformerPort {
	return driven_transform_pdfa.New()
}

// NewPdfUATransformer creates the "pdfua-enhance" transformer for PDF/UA enhancement.
//
// Returns TransformerPort which accepts PdfUAOptions in the transform configuration.
func NewPdfUATransformer() TransformerPort {
	return driven_transform_pdfua.New()
}

// NewLineariseTransformer creates the "linearise" transformer for fast web view.
//
// Returns TransformerPort which accepts LineariseOptions in the transform configuration.
func NewLineariseTransformer() TransformerPort {
	return driven_transform_linearise.New()
}

// ObjStmOption configures the object stream transformer at construction time.
type ObjStmOption = driven_transform_objstm.Option

// WithObjStmMaxDecompressedStreamSize limits each decompressed object stream.
//
// Takes limit (int64) which specifies the size in bytes. Nonpositive values are ignored.
//
// Returns ObjStmOption which applies the setting.
func WithObjStmMaxDecompressedStreamSize(limit int64) ObjStmOption {
	return driven_transform_objstm.WithMaxDecompressedStreamSize(limit)
}

// NewObjStmTransformer creates the "objstm-compress" transformer for object stream
// compression.
//
// Takes opts (...ObjStmOption) which configure the transformer.
//
// Returns TransformerPort which accepts ObjStmOptions in the transform configuration.
func NewObjStmTransformer(opts ...ObjStmOption) TransformerPort {
	return driven_transform_objstm.New(opts...)
}

// NewFlattenTransformer creates the "flatten" transformer for flattening.
//
// Returns TransformerPort which accepts FlattenOptions in the transform configuration.
func NewFlattenTransformer() TransformerPort {
	return driven_transform_flatten.New()
}

// RedactionOption configures the redaction transformer at construction time.
type RedactionOption = driven_transform_redaction.Option

// WithRedactionMaxPatternLength limits the length of each redaction pattern.
//
// Takes limit (int) which specifies the length in bytes. Nonpositive values are ignored.
//
// Returns RedactionOption which applies the setting.
func WithRedactionMaxPatternLength(limit int) RedactionOption {
	return driven_transform_redaction.WithMaxPatternLength(limit)
}

// WithRedactionMaxPatternCount limits the number of patterns per redaction call.
//
// Takes limit (int) which specifies the pattern count. Nonpositive values are ignored.
//
// Returns RedactionOption which applies the setting.
func WithRedactionMaxPatternCount(limit int) RedactionOption {
	return driven_transform_redaction.WithMaxPatternCount(limit)
}

// WithRedactionCancellationCheckEvery sets how often the matcher checks for cancellation.
//
// Takes every (int) which specifies the number of matches between checks. Nonpositive
// values are ignored.
//
// Returns RedactionOption which applies the setting.
func WithRedactionCancellationCheckEvery(every int) RedactionOption {
	return driven_transform_redaction.WithCancellationCheckEvery(every)
}

// WithRedactionStringFields toggles redaction of annotation string fields (/Contents, /T)
// and form XObject content streams. Defaults to true.
//
// Takes enabled (bool) which selects whether string-field redaction runs.
//
// Returns RedactionOption which can be passed to NewRedactionTransformer.
func WithRedactionStringFields(enabled bool) RedactionOption {
	return driven_transform_redaction.WithRedactStringFields(enabled)
}

// NewRedactionTransformer creates the "redaction" transformer for redaction.
//
// Takes opts (...RedactionOption) which configure the transformer.
//
// Returns TransformerPort which accepts RedactionOptions in the transform configuration.
func NewRedactionTransformer(opts ...RedactionOption) TransformerPort {
	return driven_transform_redaction.New(opts...)
}

// NewCompressTransformer creates the "compress" transformer for stream compression.
//
// Returns TransformerPort which accepts CompressOptions in the transform configuration.
// Returns error when the compression encoder cannot be created.
func NewCompressTransformer() (TransformerPort, error) {
	transformer, err := driven_transform_compress.New()
	if err != nil {
		return nil, fmt.Errorf("pdf: create compress transformer: %w", err)
	}
	return transformer, nil
}
