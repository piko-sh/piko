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
	goast "go/ast"
	"runtime/debug"
	"sync"

	flatbuffers "github.com/google/flatbuffers/go"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/ast/ast_schema"
	"piko.sh/piko/internal/ast/ast_schema/ast_schema_gen"
	"piko.sh/piko/internal/fbs"
	"piko.sh/piko/internal/logger/logger_domain"
)

const (
	// maxDecodeDepth bounds decoder recursion so a cycle in a corrupt FlatBuffer cannot
	// exhaust the stack.
	maxDecodeDepth = 20000

	// maxDecodeBytes caps the encoded AST payload size accepted by DecodeAST and
	// DecodeASTForRender so an oversized or hostile cache entry cannot trigger excessive
	// allocation.
	maxDecodeBytes = 64 << 20

	// maxPooledBuilderCap caps the FlatBuffers builder backing buffer retained in
	// builderPool so a single large template does not pin megabytes indefinitely.
	maxPooledBuilderCap = 256 * 1024
)

var (
	// builderPool provides a pool of FlatBuffers builders to reduce allocation overhead
	// during AST serialisation. Builders are reset before being returned to the pool.
	builderPool = sync.Pool{
		New: func() any {
			return flatbuffers.NewBuilder(8192)
		},
	}

	// errASTSchemaVersionMismatch indicates the cached AST was encoded with a different
	// schema version. The caller should treat this as a cache miss and regenerate the AST.
	errASTSchemaVersionMismatch = fbs.ErrSchemaVersionMismatch

	// errCorruptAST indicates the encoded AST is structurally invalid, for example because
	// it was truncated or a byte was flipped on disk. The caller should treat this as a
	// cache miss and discard the data.
	errCorruptAST = errors.New("corrupt AST data")

	// errUnserialisableWriterPart indicates a direct writer part holds an arbitrary Go value
	// that cannot be written to the cache. The caller should leave the AST uncached.
	errUnserialisableWriterPart = errors.New("writer part holds an arbitrary value that cannot be cached")
)

// encoder holds the state for converting Go types to FlatBuffers format.
type encoder struct {
	// builder holds the FlatBuffers builder used to encode data.
	builder *flatbuffers.Builder

	// annotationOffsets maps shared annotations to their encoded tables.
	annotationOffsets map[*ast_domain.GoGeneratorAnnotation]flatbuffers.UOffsetT

	// complete rejects annotations with fields the format cannot store.
	complete bool
}

// decoder holds state for converting FlatBuffers data to Go types.
//
// The FlatBuffer wrapper fields (locFB, rangeFB, etc.) are reused across unpacking calls
// to avoid per-accessor heap allocations. Each FlatBuffer accessor's Init method
// overwrites two fields (Bytes, Pos) and the unpacker reads values immediately into
// stack-allocated value types, making reuse safe.
type decoder struct {
	// typeExpressions caches immutable Go type expressions by their text for one decode.
	typeExpressions map[string]goast.Expr

	// annotations preserves sharing when multiple slots reference the same annotation table.
	annotations map[flatbuffers.UOffsetT]*ast_domain.GoGeneratorAnnotation

	// depthErr holds the first nesting error so callers can return it without repeated
	// wrapping.
	depthErr error

	// locFB is a reusable wrapper for decoding LocationFB accessors.
	locFB ast_schema_gen.LocationFB

	// rangeFB is a reusable wrapper for decoding RangeFB accessors.
	rangeFB ast_schema_gen.RangeFB

	// dirFB is a reusable wrapper for decoding DirectiveFB accessors.
	dirFB ast_schema_gen.DirectiveFB

	// expressionNodeFB is a reusable wrapper for decoding ExpressionNodeFB accessors.
	expressionNodeFB ast_schema_gen.ExpressionNodeFB

	// goAnnotFB is a reusable wrapper for decoding GoGeneratorAnnotationFB accessors.
	goAnnotFB ast_schema_gen.GoGeneratorAnnotationFB

	// rtAnnotFB is a reusable wrapper for decoding RuntimeAnnotationFB accessors.
	rtAnnotFB ast_schema_gen.RuntimeAnnotationFB

	// dwFB is a reusable wrapper for decoding DirectWriterFB accessors.
	dwFB ast_schema_gen.DirectWriterFB

	// identFB is a reusable wrapper for decoding IdentifierFB accessors.
	identFB ast_schema_gen.IdentifierFB

	// resolvedFB is a reusable wrapper for decoding ResolvedTypeInfoFB accessors.
	resolvedFB ast_schema_gen.ResolvedTypeInfoFB

	// symbolFB is a reusable wrapper for decoding ResolvedSymbolFB accessors.
	symbolFB ast_schema_gen.ResolvedSymbolFB

	// pdsFB is a reusable wrapper for decoding PropDataSourceFB accessors.
	pdsFB ast_schema_gen.PropDataSourceFB

	// partialFB is a reusable wrapper for decoding PartialInvocationInfoFB accessors.
	partialFB ast_schema_gen.PartialInvocationInfoFB

	// propValFB is a reusable wrapper for decoding PropValueFB accessors.
	propValFB ast_schema_gen.PropValueFB

	// tableFB is a reusable generic FlatBuffers table for union decoding.
	tableFB flatbuffers.Table

	// remainingElements is how many more vector elements the payload can still hold. Every
	// element of a vector in a well-formed buffer occupies at least uoffsetTSize bytes and
	// the encoder never shares sub-tables, so the sum of all vector lengths decoded from one
	// payload cannot exceed len(payload)/uoffsetTSize.
	remainingElements int

	// depth is how many template nodes, expressions and annotations enclose the table being
	// decoded.
	depth int

	// maxDepth is the deepest nesting the decoder accepts before reporting corrupt data.
	maxDepth int

	// skipRanges when true omits location and range fields during decoding.
	skipRanges bool
}

// buildFunc is a function type that builds a FlatBuffers table from a Go struct pointer.
// T is the Go domain struct type.
type buildFunc[T any] func(s *encoder, item *T) (flatbuffers.UOffsetT, error)

// unpackerFunc is a function type that converts a FlatBuffers table to a Go struct.
// FBType is the FlatBuffers type and GoType is the Go domain type.
type unpackerFunc[FBType any, GoType any] func(d *decoder, fb *FBType) (GoType, error)

// unpackerPtrFunc is a function type that converts a FlatBuffers table to a Go pointer
// struct. FBType is the FlatBuffers type and GoType is the target Go type.
type unpackerPtrFunc[FBType any, GoType any] func(d *decoder, fb *FBType) (*GoType, error)

// reserveElements claims room for a vector of the given length from the payload's element
// budget, rejecting lengths that the payload cannot possibly hold.
//
// Takes length (int) which is the vector length read from the buffer.
//
// Returns error wrapping errCorruptAST when length is negative or exceeds the elements
// the payload has left.
func (d *decoder) reserveElements(length int) error {
	if length < 0 || length > d.remainingElements {
		return fmt.Errorf("%w: vector length %d exceeds the %d elements the payload can hold",
			errCorruptAST, length, d.remainingElements)
	}
	d.remainingElements -= length
	return nil
}

// descend enters one more level of node, expression or annotation nesting.
//
// Returns error which wraps errCorruptAST at the nesting limit. Later calls return the
// same error.
func (d *decoder) descend() error {
	if d.depthErr != nil {
		return d.depthErr
	}
	if d.depth >= d.maxDepth {
		d.depthErr = fmt.Errorf("%w: nesting exceeds the maximum decode depth of %d", errCorruptAST, d.maxDepth)
		return d.depthErr
	}
	d.depth++
	return nil
}

// ascend leaves a level entered by descend.
func (d *decoder) ascend() {
	d.depth--
}

// EncodeAST converts an in-memory TemplateAST to its versioned FlatBuffers byte
// representation. The output includes a 32-byte schema hash prefix for automatic cache
// invalidation when the schema changes between Piko versions.
//
// Takes ast (*ast_domain.TemplateAST) which is the template AST to encode.
//
// Returns []byte which contains the encoded FlatBuffers data with schema hash prefix.
// Returns error when the builder pool returns an unexpected type or encoding fails.
func EncodeAST(ast *ast_domain.TemplateAST) ([]byte, error) {
	builder, ok := builderPool.Get().(*flatbuffers.Builder)
	if !ok {
		return nil, errors.New("failed to get builder from pool: unexpected type")
	}

	s := &encoder{builder: builder, annotationOffsets: nil, complete: false}
	rootOffset, err := s.buildTemplateAST(ast)
	if err != nil {
		putBuilder(builder)
		return nil, fmt.Errorf("failed to encode AST: %w", err)
	}
	s.builder.Finish(rootOffset)

	payload := s.builder.FinishedBytes()
	result := make([]byte, fbs.PackedSize(len(payload)))
	ast_schema.PackInto(result, payload)

	putBuilder(builder)

	return result, nil
}

// putBuilder resets and pools builders whose buffers fit within maxPooledBuilderCap.
//
// Takes builder (*flatbuffers.Builder) which may be nil.
func putBuilder(builder *flatbuffers.Builder) {
	if builder == nil || cap(builder.Bytes) > maxPooledBuilderCap {
		return
	}
	builder.Reset()
	builderPool.Put(builder)
}

// DecodeAST decodes a versioned FlatBuffers payload into a TemplateAST.
//
// Invalid payloads return an error wrapping errCorruptAST; length checks and panic
// recovery protect decoding.
//
// Takes data ([]byte) which contains the encoded FlatBuffers data.
//
// Returns *ast_domain.TemplateAST which is the decoded AST structure.
// Returns error when the data is empty, cannot be unpacked, or is corrupt.
//
// Returns errASTSchemaVersionMismatch if the data was encoded with a different schema
// version.
//
// The returned AST shares data's storage. Do not modify data while the AST is in use.
func DecodeAST(ctx context.Context, data []byte) (*ast_domain.TemplateAST, error) {
	ast, err := decodeVersionedAST(ctx, data, false)
	if err != nil {
		return nil, fmt.Errorf("decoding AST: %w", err)
	}
	return ast, nil
}

// DecodeASTForRender decodes a TemplateAST without source locations and ranges.
//
// Invalid payloads return an error wrapping errCorruptAST.
//
// Takes data ([]byte) which contains the encoded FlatBuffers data.
//
// Returns *ast_domain.TemplateAST which is the decoded AST structure.
// Returns error when the data is empty, cannot be unpacked, or is corrupt.
//
// Returns errASTSchemaVersionMismatch if the data was encoded with a different schema
// version.
//
// The returned AST shares data's storage. Do not modify data while the AST is in use.
func DecodeASTForRender(ctx context.Context, data []byte) (*ast_domain.TemplateAST, error) {
	ast, err := decodeVersionedAST(ctx, data, true)
	if err != nil {
		return nil, fmt.Errorf("decoding AST for render: %w", err)
	}
	return ast, nil
}

// decodeVersionedAST strips the schema hash prefix from data and decodes the remaining
// FlatBuffers payload into a TemplateAST.
//
// Takes data ([]byte) which contains the versioned FlatBuffers data.
// Takes skipRanges (bool) which omits location and range fields when true.
//
// Returns *ast_domain.TemplateAST which is the decoded AST structure.
// Returns error when the data is empty, has a different schema version, or is corrupt.
func decodeVersionedAST(ctx context.Context, data []byte, skipRanges bool) (*ast_domain.TemplateAST, error) {
	if len(data) == 0 {
		return nil, errors.New("cannot decode empty byte slice")
	}
	if len(data) > maxDecodeBytes {
		return nil, fmt.Errorf("%w: encoded AST size %d exceeds maximum %d bytes", errCorruptAST, len(data), maxDecodeBytes)
	}

	payload, err := ast_schema.Unpack(data)
	if err != nil {
		if errors.Is(err, fbs.ErrSchemaVersionMismatch) {
			return nil, errASTSchemaVersionMismatch
		}
		return nil, fmt.Errorf("failed to unpack versioned AST data: %w", err)
	}

	return decodeASTPayload(ctx, payload, skipRanges)
}

// decodeASTPayload decodes an unversioned FlatBuffers payload into a TemplateAST,
// converting any panic raised by the FlatBuffers accessors on corrupt data into an error.
//
// The recovered panic and its stack are logged once at warning level; the returned error
// carries only the panic value.
//
// Takes payload ([]byte) which is the FlatBuffers payload without the schema prefix.
// Takes skipRanges (bool) which omits location and range fields when true.
//
// Returns ast (*ast_domain.TemplateAST) which is the decoded AST structure.
// Returns err (error) which wraps errCorruptAST when the payload is too short, declares
// an impossible vector length, or makes the accessors panic.
func decodeASTPayload(ctx context.Context, payload []byte, skipRanges bool) (ast *ast_domain.TemplateAST, err error) {
	ctx, l := logger_domain.From(ctx, log)
	if len(payload) < uoffsetTSize {
		return nil, fmt.Errorf("%w: payload too short (%d bytes)", errCorruptAST, len(payload))
	}

	defer func() {
		if recovered := recover(); recovered != nil {
			ast = nil
			l.Warn(ctx, "Recovered from panic while decoding corrupt AST data",
				logger_domain.String("recovered", fmt.Sprintf("%v", recovered)),
				logger_domain.String("stack", string(debug.Stack())),
			)
			err = fmt.Errorf("%w: %v", errCorruptAST, recovered)
		}
	}()

	root := ast_schema_gen.GetRootAsTemplateASTFB(payload, 0)
	d := newDecoder(len(payload), skipRanges)
	return d.unpackTemplateAST(context.WithoutCancel(ctx), root)
}

// newDecoder creates a decoder whose element budget is derived from the payload size.
//
// Takes payloadLength (int) which is the length of the FlatBuffers payload in bytes.
// Takes skipRanges (bool) which omits location and range fields when true.
//
// Returns *decoder which is ready to unpack the payload.
func newDecoder(payloadLength int, skipRanges bool) *decoder {
	d := &decoder{}
	d.typeExpressions = make(map[string]goast.Expr)
	d.annotations = make(map[flatbuffers.UOffsetT]*ast_domain.GoGeneratorAnnotation)
	d.remainingElements = payloadLength / uoffsetTSize
	d.maxDepth = maxDecodeDepth
	d.skipRanges = skipRanges
	return d
}
