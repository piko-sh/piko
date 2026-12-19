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

package ast_adapters

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"piko.sh/periwinkle/wire"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/ast/ast_schema/template_ast_pwk"
	"piko.sh/piko/internal/pwkframe"
)

const (
	// maxPooledEncodedBytes limits the frame size for which the pool retains a builder.
	maxPooledEncodedBytes = 1 << 20
)

var (
	// templateValueBuilderPool lends each encode a builder for exclusive use.
	templateValueBuilderPool = sync.Pool{
		New: func() any {
			return new(templateValueBuilder)
		},
	}

	// errASTSchemaVersionMismatch marks a cache miss caused by a different AST schema.
	errASTSchemaVersionMismatch = errors.New("template AST written with another schema version")

	// errCorruptAST marks invalid AST data that the cache should discard.
	errCorruptAST = errors.New("corrupt AST data")

	// errEmptyASTData indicates the caller passed no bytes to decode.
	errEmptyASTData = fmt.Errorf("%w: cannot decode empty byte slice", errCorruptAST)

	// errExpressionBudgetExceeded reports more expression visits than records in the frame.
	errExpressionBudgetExceeded = fmt.Errorf("%w: expression nodes are reached more than once", errCorruptAST)

	// errUnserialisableWriterPart marks an arbitrary Go value that prevents caching the AST.
	errUnserialisableWriterPart = errors.New("writer part holds an arbitrary value that cannot be cached")

	// errUnknownWriterPartType marks a writer part whose type the format does not define.
	errUnknownWriterPartType = errors.New("writer part has an unknown type")

	// ErrNonPersistedAnnotation identifies a field the annotation format cannot store.
	ErrNonPersistedAnnotation = errors.New("the annotation carries a field the persisted format does not hold")

	// templateFrameEncodeOptions seal every frame with a CRC32C checksum and replace invalid
	// UTF-8. The encoder checks each frame against the registered AST limits.
	//
	// Template sources may hold bytes that are not valid UTF-8. Each run of such bytes is
	// stored as U+FFFD, which is how a browser shows it in a UTF-8 page.
	templateFrameEncodeOptions = wire.ApplyEncodeOptions(
		wire.WithChecksum(true),
		wire.WithInvalidUTF8(wire.UTF8Replace),
	)
)

// AnnotatedTemplate groups a template with its diagnostics and partial invocations.
type AnnotatedTemplate struct {
	// AST is the annotated template.
	AST *ast_domain.TemplateAST

	// Diagnostics holds the diagnostics the annotation reported for the template.
	Diagnostics []*ast_domain.Diagnostic

	// Invocations holds the partial invocations the annotation found, in order.
	Invocations []*ast_domain.PartialInvocationInfo
}

// encodeTemplateFrame appends a checksummed template frame with optional annotation
// results.
//
// Takes destination ([]byte) which receives the frame after its existing bytes, or nil to
// allocate an exact fit.
// Takes rejectNonPersisted (bool) which fails the encode when an annotation carries a
// field the format does not hold.
// Takes template (*ast_domain.TemplateAST) which is the template.
// Takes annotationDiagnostics ([]*ast_domain.Diagnostic) which are the annotation
// diagnostics, or nil.
// Takes invocations ([]*ast_domain.PartialInvocationInfo) which are the partial
// invocations, or nil.
//
// Returns []byte which is destination followed by the frame, owned by the caller.
// Returns error when conversion or encoding fails, or the frame breaks a limit.
func encodeTemplateFrame(
	destination []byte,
	rejectNonPersisted bool,
	template *ast_domain.TemplateAST,
	annotationDiagnostics []*ast_domain.Diagnostic,
	invocations []*ast_domain.PartialInvocationInfo,
) ([]byte, error) {
	builder, ok := templateValueBuilderPool.Get().(*templateValueBuilder)
	if !ok {
		builder = new(templateValueBuilder)
	}
	builder.rejectNonPersisted = rejectNonPersisted
	frame, err := encodeTemplateFrameWith(builder, destination, template, annotationDiagnostics, invocations)
	builder.release()
	if err == nil && len(frame)-len(destination) <= maxPooledEncodedBytes {
		templateValueBuilderPool.Put(builder)
	}
	if err != nil {
		return nil, err
	}
	return frame, nil
}

// encodeTemplateFrameWith builds and encodes a template frame.
//
// The builder's arenas reset on return. The caller releases the remaining references.
//
// Takes builder (*templateValueBuilder) which builds and encodes the frame.
// Takes destination ([]byte) which receives the frame after its existing bytes.
// Takes template (*ast_domain.TemplateAST) which is the template.
// Takes annotationDiagnostics ([]*ast_domain.Diagnostic) which are the annotation
// diagnostics, or nil.
// Takes invocations ([]*ast_domain.PartialInvocationInfo) which are the partial
// invocations, or nil.
//
// Returns []byte which is destination followed by the frame.
// Returns error when conversion or encoding fails.
func encodeTemplateFrameWith(
	builder *templateValueBuilder,
	destination []byte,
	template *ast_domain.TemplateAST,
	annotationDiagnostics []*ast_domain.Diagnostic,
	invocations []*ast_domain.PartialInvocationInfo,
) ([]byte, error) {
	root, err := builder.buildTemplateValue(template, annotationDiagnostics, invocations)
	if err != nil {
		builder.arena.Reset()
		return nil, err
	}
	templateASTDefault.Ensure()
	return builder.arena.EncodeWithOptions(destination, root, templateFrameEncodeOptions)
}

// openTemplateFrame verifies a template frame.
//
// Takes data ([]byte) which is the frame.
//
// Returns template_ast_pwk.TemplateASTView which borrows the verified bytes from data.
// Returns error which is errASTSchemaVersionMismatch for a frame written with another
// schema, or wraps errCorruptAST for any other verification failure.
func openTemplateFrame(data []byte) (template_ast_pwk.TemplateASTView, error) {
	return openFrame(templateASTDefault, data, template_ast_pwk.OpenTemplateAST)
}

// openDiagnosticListFrame verifies a diagnostics frame.
//
// Takes data ([]byte) which is the frame.
//
// Returns template_ast_pwk.DiagnosticListView which borrows the verified bytes from data.
// Returns error which is errASTSchemaVersionMismatch for a frame written with another
// schema or root, or wraps errCorruptAST for any other verification failure.
func openDiagnosticListFrame(data []byte) (template_ast_pwk.DiagnosticListView, error) {
	return openFrame(diagnosticListDefault, data, template_ast_pwk.OpenDiagnosticList)
}

// encodeDiagnosticListFrame encodes diagnostics in a checksummed frame of their own.
//
// Takes diagnostics ([]*ast_domain.Diagnostic) which are the diagnostics; nil entries are
// skipped.
//
// Returns []byte which is the frame, owned by the caller.
// Returns error when a Data value cannot be encoded or the frame breaks a limit.
func encodeDiagnosticListFrame(diagnostics []*ast_domain.Diagnostic) ([]byte, error) {
	builder, ok := templateValueBuilderPool.Get().(*templateValueBuilder)
	if !ok {
		builder = new(templateValueBuilder)
	}
	values, err := builder.buildDiagnostics(diagnostics)
	var frame []byte
	if err == nil {
		diagnosticListDefault.Ensure()
		frame, err = template_ast_pwk.EncodeDiagnosticListWithOptions(nil, &template_ast_pwk.DiagnosticList{Diagnostics: values}, templateFrameEncodeOptions)
	}
	builder.arena.Reset()
	builder.release()
	if err == nil && len(frame) <= maxPooledEncodedBytes {
		templateValueBuilderPool.Put(builder)
	}
	if err != nil {
		return nil, err
	}
	return frame, nil
}

// decodeTemplate verifies a frame and converts its template.
//
// Takes data ([]byte) which is the frame.
// Takes skipRanges (bool) which omits positions unused by the renderer.
//
// Returns *ast_domain.TemplateAST which borrows strings and bytes from data.
// Returns error when the frame cannot be verified, breaks a domain rule, or ctx is
// cancelled.
func decodeTemplate(ctx context.Context, data []byte, skipRanges bool) (*ast_domain.TemplateAST, error) {
	view, err := openTemplateFrame(data)
	if err != nil {
		return nil, err
	}
	return buildTemplateFromView(ctx, &view, skipRanges)
}

// EncodeAST encodes a template in a checksummed frame with its schema fingerprint.
//
// Takes ast (*ast_domain.TemplateAST) which supplies the tree, or nil for an empty tree.
//
// Returns []byte which is the frame, owned by the caller.
// Returns error when DirectBody is set, a direct writer holds an arbitrary value
// (errUnserialisableWriterPart), the frame breaks the AST limits, or encoding fails.
func EncodeAST(ast *ast_domain.TemplateAST) ([]byte, error) {
	return AppendAST(nil, ast)
}

// AppendAST appends a frame in the EncodeAST format to destination.
//
// Takes destination ([]byte) which receives the frame after its existing bytes, or nil to
// allocate an exact fit.
// Takes ast (*ast_domain.TemplateAST) which supplies the tree, or nil for an empty tree.
//
// Returns []byte which is destination followed by the frame.
// Returns error when DirectBody is set, a direct writer holds an arbitrary value
// (errUnserialisableWriterPart), the frame breaks the AST limits, or encoding fails.
func AppendAST(destination []byte, ast *ast_domain.TemplateAST) ([]byte, error) {
	frame, err := encodeTemplateFrame(destination, false, ast, nil, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to encode AST: %w", err)
	}
	return frame, nil
}

// DecodeAST verifies and decodes a template frame.
//
// Corrupt data returns an error without panicking. Keep data unchanged while the template
// uses its strings and byte slices.
//
// Takes data ([]byte) which is the frame.
//
// Returns *ast_domain.TemplateAST which shares storage with data.
// Returns error when data is empty, written with another schema version, corrupt
// (wrapping errCorruptAST), or ctx is cancelled.
func DecodeAST(ctx context.Context, data []byte) (*ast_domain.TemplateAST, error) {
	ast, err := decodeTemplate(ctx, data, false)
	if err != nil {
		return nil, fmt.Errorf("decoding AST: %w", err)
	}
	return ast, nil
}

// DecodeASTForRender omits source positions unused by the renderer.
//
// Expression and diagnostic locations remain available for reporting errors. Keep data
// unchanged while the template uses its strings and byte slices.
//
// Takes data ([]byte) which is the frame.
//
// Returns *ast_domain.TemplateAST which shares storage with data.
// Returns error when data is empty, written with another schema version, corrupt
// (wrapping errCorruptAST), or ctx is cancelled.
func DecodeASTForRender(ctx context.Context, data []byte) (*ast_domain.TemplateAST, error) {
	ast, err := decodeTemplate(ctx, data, true)
	if err != nil {
		return nil, fmt.Errorf("decoding AST for render: %w", err)
	}
	return ast, nil
}

// EncodeAnnotatedTemplate encodes a template with its annotation diagnostics and partial
// invocations in one frame.
//
// A nil AST encodes as an empty template. Unsupported annotation fields cause an error
// that wraps ErrNonPersistedAnnotation.
//
// Takes template (AnnotatedTemplate) which is the template to encode.
//
// Returns []byte which is the frame, owned by the caller.
// Returns error when encoding fails.
func EncodeAnnotatedTemplate(template AnnotatedTemplate) ([]byte, error) {
	ast := template.AST
	if ast == nil {
		ast = &ast_domain.TemplateAST{}
	}
	frame, err := encodeTemplateFrame(nil, true, ast, template.Diagnostics, template.Invocations)
	if err != nil {
		return nil, fmt.Errorf("encoding annotated template: %w", err)
	}
	return frame, nil
}

// DecodeAnnotatedTemplate decodes a template, diagnostics and partial invocations.
//
// Shared annotations and invocations retain their identity. Keep data unchanged while the
// decoded template is in use.
//
// A schema mismatch returns errASTSchemaVersionMismatch. Errors for corrupt data wrap
// errCorruptAST.
//
// Takes data ([]byte) which is the frame.
//
// Returns AnnotatedTemplate which shares storage with data.
// Returns error when data is empty, cannot be decoded, or ctx is cancelled.
func DecodeAnnotatedTemplate(ctx context.Context, data []byte) (AnnotatedTemplate, error) {
	view, err := openTemplateFrame(data)
	if err != nil {
		if errors.Is(err, errASTSchemaVersionMismatch) {
			return AnnotatedTemplate{}, err
		}
		return AnnotatedTemplate{}, fmt.Errorf("decoding annotated template: %w", err)
	}
	builder := newTemplateDomainBuilder(&view, false)
	ast, err := builder.buildTemplate(ctx, &view)
	if err != nil {
		return AnnotatedTemplate{}, fmt.Errorf("decoding annotated template: %w", err)
	}
	diagnostics, err := buildDomainDiagnostics(view.AnnotationDiagnosticsLen(), view.AnnotationDiagnosticsAt)
	if err != nil {
		return AnnotatedTemplate{}, fmt.Errorf("unpacking the diagnostics: %w", err)
	}
	invocations, err := builder.buildInvocationList(&view)
	if err != nil {
		return AnnotatedTemplate{}, fmt.Errorf("unpacking the invocations: %w", err)
	}
	return AnnotatedTemplate{AST: ast, Diagnostics: diagnostics, Invocations: invocations}, nil
}

// EncodeDiagnostics encodes diagnostics in a checksummed frame without a template.
//
// Takes diagnostics ([]*ast_domain.Diagnostic) which are the diagnostics; nil entries are
// skipped.
//
// Returns []byte which is the frame, owned by the caller.
// Returns error when a Data value cannot be encoded or the frame breaks the AST limits.
func EncodeDiagnostics(diagnostics []*ast_domain.Diagnostic) ([]byte, error) {
	frame, err := encodeDiagnosticListFrame(diagnostics)
	if err != nil {
		return nil, fmt.Errorf("encoding diagnostics: %w", err)
	}
	return frame, nil
}

// DecodeDiagnostics verifies and decodes a frame written by EncodeDiagnostics.
//
// Keep data unchanged while the diagnostics use its strings.
//
// Takes data ([]byte) which is the frame.
//
// Returns []*ast_domain.Diagnostic which shares storage with data, or nil for none.
// Returns error when data is empty, written with another schema version or as another
// root, corrupt (wrapping errCorruptAST), or ctx is cancelled.
func DecodeDiagnostics(ctx context.Context, data []byte) ([]*ast_domain.Diagnostic, error) {
	if ctx.Err() != nil {
		return nil, fmt.Errorf("decoding diagnostics: %w", context.Cause(ctx))
	}
	view, err := openDiagnosticListFrame(data)
	if err != nil {
		return nil, fmt.Errorf("decoding diagnostics: %w", err)
	}
	diagnostics, err := buildDomainDiagnostics(view.DiagnosticsLen(), view.DiagnosticsAt)
	if err != nil {
		return nil, fmt.Errorf("decoding diagnostics: %w", err)
	}
	return diagnostics, nil
}

// nonPersistedFieldOf names the first non-persisted field an annotation carries.
//
// Takes annotation (*ast_domain.GoGeneratorAnnotation) which is the annotation.
//
// Returns string which is the field name, or empty when the annotation carries none.
func nonPersistedFieldOf(annotation *ast_domain.GoGeneratorAnnotation) string {
	switch {
	case annotation.DynamicCollectionInfo != nil:
		return "DynamicCollectionInfo"
	case annotation.StaticCollectionLiteral != nil:
		return "StaticCollectionLiteral"
	case annotation.StaticCollectionData != nil:
		return "StaticCollectionData"
	default:
		return ""
	}
}

// buildTemplateFromView converts the template of a verified frame.
//
// Takes view (*template_ast_pwk.TemplateASTView) which is the verified root.
// Takes skipRanges (bool) which omits positions unused by the renderer.
//
// Returns *ast_domain.TemplateAST which borrows strings and bytes from the frame.
// Returns error when a node breaks a domain rule or ctx is cancelled.
func buildTemplateFromView(ctx context.Context, view *template_ast_pwk.TemplateASTView, skipRanges bool) (*ast_domain.TemplateAST, error) {
	builder := newTemplateDomainBuilder(view, skipRanges)
	return builder.buildTemplate(ctx, view)
}

// openFrame verifies a frame with pooled scratch storage and classifies the failure.
//
// Takes root (*pwkframe.RootDefault) which holds the limits registered for the root.
// Takes data ([]byte) which is the frame.
// Takes open (func([]byte, *wire.VerifyLimits) (View, error)) which is the generated
// opener of the expected root.
//
// Returns View which borrows the verified bytes from data.
// Returns error which is errASTSchemaVersionMismatch for a frame written with another
// schema or root, or wraps errCorruptAST for any other verification failure.
func openFrame[View any](root *pwkframe.RootDefault, data []byte, open func([]byte, *wire.VerifyLimits) (View, error)) (View, error) {
	var zero View
	if len(data) == 0 {
		return zero, errEmptyASTData
	}
	view, err := pwkframe.OpenWithScratch(root, data, open)
	if err != nil {
		if pwkframe.IsSchemaMismatch(err) {
			return zero, errASTSchemaVersionMismatch
		}
		return zero, fmt.Errorf("%w: %w", errCorruptAST, err)
	}
	return view, nil
}
