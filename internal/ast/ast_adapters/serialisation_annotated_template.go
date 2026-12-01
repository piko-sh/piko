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
	"runtime/debug"

	flatbuffers "github.com/google/flatbuffers/go"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/ast/ast_schema"
	"piko.sh/piko/internal/ast/ast_schema/ast_schema_gen"
	"piko.sh/piko/internal/fbs"
	"piko.sh/piko/internal/logger/logger_domain"
)

var (
	// ErrNonPersistedAnnotation identifies a field the annotation format cannot store.
	ErrNonPersistedAnnotation = errors.New("the annotation carries a field the persisted format does not hold")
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

// EncodeAnnotatedTemplate encodes a template, its diagnostics and its invocations with a
// schema hash prefix.
//
// Takes template (AnnotatedTemplate) which is the template to encode.
//
// Returns []byte which contains the encoded template with its schema hash prefix.
// Returns error when encoding fails. Unsupported annotation fields wrap
// ErrNonPersistedAnnotation.
func EncodeAnnotatedTemplate(template AnnotatedTemplate) ([]byte, error) {
	builder, ok := builderPool.Get().(*flatbuffers.Builder)
	if !ok {
		return nil, errors.New("failed to get builder from pool: unexpected type")
	}
	defer func() {
		builder.Reset()
		builderPool.Put(builder)
	}()

	s := &encoder{builder: builder, annotationOffsets: nil, complete: true}
	rootOffset, err := s.buildAnnotatedTemplate(template)
	if err != nil {
		return nil, fmt.Errorf("encoding annotated template: %w", err)
	}
	s.builder.Finish(rootOffset)

	payload := s.builder.FinishedBytes()
	result := make([]byte, fbs.PackedSize(len(payload)))
	ast_schema.PackInto(result, payload)
	return result, nil
}

// DecodeAnnotatedTemplate decodes a template, its diagnostics and its invocations.
//
// Takes data ([]byte) which contains the encoded data.
//
// Returns AnnotatedTemplate which shares storage with data. Keep data unmodified while
// the template is in use.
// Returns error when data is empty or cannot be decoded. A schema mismatch returns
// errASTSchemaVersionMismatch. Corrupt payloads wrap errCorruptAST.
func DecodeAnnotatedTemplate(ctx context.Context, data []byte) (AnnotatedTemplate, error) {
	if len(data) == 0 {
		return AnnotatedTemplate{}, errors.New("cannot decode empty byte slice")
	}
	payload, err := ast_schema.Unpack(data)
	if err != nil {
		if errors.Is(err, fbs.ErrSchemaVersionMismatch) {
			return AnnotatedTemplate{}, errASTSchemaVersionMismatch
		}
		return AnnotatedTemplate{}, fmt.Errorf("failed to unpack versioned annotated template: %w", err)
	}
	template, err := decodeAnnotatedTemplatePayload(ctx, payload)
	if err != nil {
		return AnnotatedTemplate{}, fmt.Errorf("decoding annotated template: %w", err)
	}
	return template, nil
}

// buildAnnotatedTemplate converts an annotated template to its FlatBuffers table.
//
// Takes template (AnnotatedTemplate) which is the template to encode.
//
// Returns flatbuffers.UOffsetT which is the offset of the table.
// Returns error when a part cannot be encoded.
func (s *encoder) buildAnnotatedTemplate(template AnnotatedTemplate) (flatbuffers.UOffsetT, error) {
	astOffset, err := s.buildTemplateAST(template.AST)
	if err != nil {
		return 0, fmt.Errorf("building the template: %w", err)
	}
	diagnosticsOffset, err := buildVectorOfPtrs(s, template.Diagnostics, (*encoder).buildDiagnostic)
	if err != nil {
		return 0, fmt.Errorf("building the diagnostics: %w", err)
	}
	invocationsOffset, err := buildVectorOfPtrs(s, template.Invocations, (*encoder).buildPartialInvocationInfo)
	if err != nil {
		return 0, fmt.Errorf("building the invocations: %w", err)
	}
	ast_schema_gen.AnnotatedTemplateFBStart(s.builder)
	ast_schema_gen.AnnotatedTemplateFBAddAst(s.builder, astOffset)
	ast_schema_gen.AnnotatedTemplateFBAddDiagnostics(s.builder, diagnosticsOffset)
	ast_schema_gen.AnnotatedTemplateFBAddInvocations(s.builder, invocationsOffset)
	return ast_schema_gen.AnnotatedTemplateFBEnd(s.builder), nil
}

// decodeAnnotatedTemplatePayload decodes an unversioned annotated template payload,
// converting any panic raised by the FlatBuffers accessors on corrupt data into an error.
//
// Takes payload ([]byte) which is the FlatBuffers payload without the schema prefix.
//
// Returns template (AnnotatedTemplate) which is the decoded template.
// Returns err (error) which wraps errCorruptAST when the payload is too short, declares
// an impossible vector length, or makes the accessors panic.
func decodeAnnotatedTemplatePayload(ctx context.Context, payload []byte) (template AnnotatedTemplate, err error) {
	if len(payload) < uoffsetTSize {
		return AnnotatedTemplate{}, fmt.Errorf("%w: payload too short (%d bytes)", errCorruptAST, len(payload))
	}

	defer func() {
		if recovered := recover(); recovered != nil {
			template = AnnotatedTemplate{}
			_, l := logger_domain.From(ctx, log)
			l.Warn(ctx, "Recovered from panic while decoding a corrupt annotated template",
				logger_domain.String("recovered", fmt.Sprintf("%v", recovered)),
				logger_domain.String("stack", string(debug.Stack())),
			)
			err = fmt.Errorf("%w: %v", errCorruptAST, recovered)
		}
	}()

	root := ast_schema_gen.GetRootAsAnnotatedTemplateFB(payload, 0)
	d := newDecoder(len(payload), false)
	var astFB ast_schema_gen.TemplateASTFB
	ast, err := d.unpackTemplateAST(context.WithoutCancel(ctx), root.Ast(&astFB))
	if err != nil {
		return AnnotatedTemplate{}, err
	}
	diagnostics, err := unpackPtrVector(d, root.DiagnosticsLength(), root.Diagnostics, (*decoder).unpackDiagnostic)
	if err != nil {
		return AnnotatedTemplate{}, fmt.Errorf("unpacking the diagnostics: %w", err)
	}
	invocations, err := unpackPtrVector(d, root.InvocationsLength(), root.Invocations, (*decoder).unpackPartialInvocationInfo)
	if err != nil {
		return AnnotatedTemplate{}, fmt.Errorf("unpacking the invocations: %w", err)
	}
	return AnnotatedTemplate{AST: ast, Diagnostics: diagnostics, Invocations: invocations}, nil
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
