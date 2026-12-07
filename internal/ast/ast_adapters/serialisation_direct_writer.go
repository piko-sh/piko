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
	"fmt"
	"math"
	"slices"

	flatbuffers "github.com/google/flatbuffers/go"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/ast/ast_schema/ast_schema_gen"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/mem"
	"piko.sh/safeconv"
)

// buildWriterPartPayload creates the string or byte vector for a writer part. It must run
// before WriterPartFBStart, as FlatBuffers needs strings and vectors built before the
// table that points to them.
//
// The s field holds the text for string parts and the raw bytes for byte parts. A
// FlatBuffers string is a byte vector with a length prefix, so bytes are read back
// through the []byte accessor. Any parts hold arbitrary Go values and cannot be written.
//
// Takes writerName (string) which names the writer, for error messages.
// Takes index (int) which is the position of the part in the writer.
// Takes part (*ast_domain.WriterPart) which is the part to encode.
//
// Returns flatbuffers.UOffsetT which is the offset of the payload, if there is one.
// Returns bool which is true when the part has a payload.
// Returns error when the part holds an arbitrary value that cannot be cached.
func (s *encoder) buildWriterPartPayload(writerName string, index int, part *ast_domain.WriterPart) (flatbuffers.UOffsetT, bool, error) {
	switch part.Type {
	case ast_domain.WriterPartString, ast_domain.WriterPartEscapeString, ast_domain.WriterPartFNVString:
		return s.builder.CreateString(part.StringValue), true, nil
	case ast_domain.WriterPartBytes, ast_domain.WriterPartEscapeBytes:
		return s.builder.CreateByteString(part.BytesValue), true, nil
	case ast_domain.WriterPartAny, ast_domain.WriterPartFNVAny:
		return 0, false, fmt.Errorf("encoding writer %q part %d of type %d: %w", writerName, index, part.Type, errUnserialisableWriterPart)
	default:
		return 0, false, nil
	}
}

// buildDirectWriter converts a DirectWriter into a FlatBuffer table.
//
// Takes dw (*ast_domain.DirectWriter) which holds the writer parts to convert.
//
// Returns flatbuffers.UOffsetT which is the offset of the built table.
// Returns error when the conversion fails.
func (s *encoder) buildDirectWriter(dw *ast_domain.DirectWriter) (flatbuffers.UOffsetT, error) {
	if dw == nil || dw.Len() == 0 {
		return 0, nil
	}

	nameOff := s.builder.CreateString(dw.Name)

	partOffsets := make([]flatbuffers.UOffsetT, dw.Len())
	for i := range dw.Len() {
		part := dw.Part(i)
		if part == nil {
			continue
		}

		payloadOffset, hasPayload, err := s.buildWriterPartPayload(dw.Name, i, part)
		if err != nil {
			return 0, err
		}

		ast_schema_gen.WriterPartFBStart(s.builder)
		ast_schema_gen.WriterPartFBAddType(s.builder, ast_schema_gen.WriterPartTypeFB(part.Type))
		if hasPayload {
			ast_schema_gen.WriterPartFBAddS(s.builder, payloadOffset)
		}
		switch part.Type {
		case ast_domain.WriterPartInt:
			ast_schema_gen.WriterPartFBAddI(s.builder, safeconv.Uint64ToInt64Reinterpret(part.NumValue))
		case ast_domain.WriterPartUint:
			ast_schema_gen.WriterPartFBAddU(s.builder, part.NumValue)
		case ast_domain.WriterPartFloat, ast_domain.WriterPartFNVFloat:
			ast_schema_gen.WriterPartFBAddF(s.builder, math.Float64frombits(part.NumValue))
		default:
		}
		ast_schema_gen.WriterPartFBAddB(s.builder, part.BoolValue)
		partOffsets[i] = ast_schema_gen.WriterPartFBEnd(s.builder)
	}

	ast_schema_gen.DirectWriterFBStartPartsVector(s.builder, len(partOffsets))
	for _, partOffset := range slices.Backward(partOffsets) {
		s.builder.PrependUOffsetT(partOffset)
	}
	partsVec := s.builder.EndVector(len(partOffsets))

	ast_schema_gen.DirectWriterFBStart(s.builder)
	ast_schema_gen.DirectWriterFBAddName(s.builder, nameOff)
	ast_schema_gen.DirectWriterFBAddParts(s.builder, partsVec)
	return ast_schema_gen.DirectWriterFBEnd(s.builder), nil
}

// unpackDirectWriter converts a FlatBuffer DirectWriterFB into a domain DirectWriter by
// extracting its name and reconstructing its parts.
//
// Takes fb (*ast_schema_gen.DirectWriterFB) which is the serialised writer.
//
// Returns *ast_domain.DirectWriter which is the reconstructed domain object.
// Returns error when deserialisation fails.
func (d *decoder) unpackDirectWriter(ctx context.Context, fb *ast_schema_gen.DirectWriterFB) (*ast_domain.DirectWriter, error) {
	ctx, l := logger_domain.From(ctx, log)
	if fb == nil || fb.PartsLength() == 0 {
		return nil, nil
	}
	if err := d.reserveElements(fb.PartsLength()); err != nil {
		return nil, err
	}

	dw := ast_domain.GetDirectWriter()

	dw.SetName(mem.String(fb.Name()))

	for i := range fb.PartsLength() {
		var partFB ast_schema_gen.WriterPartFB
		if !fb.Parts(&partFB, i) {
			continue
		}

		partType := ast_domain.WriterPartType(partFB.Type())
		switch partType {
		case ast_domain.WriterPartString:
			dw.AppendString(mem.String(partFB.S()))
		case ast_domain.WriterPartEscapeString:
			dw.AppendEscapeString(mem.String(partFB.S()))
		case ast_domain.WriterPartInt:
			dw.AppendInt(partFB.I())
		case ast_domain.WriterPartUint:
			dw.AppendUint(partFB.U())
		case ast_domain.WriterPartFloat:
			dw.AppendFloat(partFB.F())
		case ast_domain.WriterPartFNVFloat:
			dw.AppendFNVFloat(partFB.F())
		case ast_domain.WriterPartBool:
			dw.AppendBool(partFB.B())
		case ast_domain.WriterPartFNVString:
			dw.AppendFNVString(mem.String(partFB.S()))
		case ast_domain.WriterPartBytes:
			dw.AppendBytes(partFB.S())
		case ast_domain.WriterPartEscapeBytes:
			dw.AppendEscapeBytes(partFB.S())
		default:
			writerName := dw.Name
			l.Warn(ctx, "Unknown writer part type during deserialisation",
				logger_domain.Int("part_type", int(partType)),
				logger_domain.String("writer_name", writerName))
			ast_domain.PutDirectWriter(dw)
			return nil, fmt.Errorf("%w: unknown writer part type %d in %q", errCorruptAST, partType, writerName)
		}
	}

	return dw, nil
}
