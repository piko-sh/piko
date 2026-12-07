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

package render_domain

import (
	"context"
	"fmt"
	"maps"
	"math"
	"slices"

	qt "github.com/valyala/quicktemplate"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/safeconv"
)

// writeTextNode writes text content to the output.
//
// If the node has a direct writer with content, it uses that. Otherwise, it writes the
// static text content.
//
// Takes node (*ast_domain.TemplateNode) which contains the text to write.
// Takes qw (*qt.Writer) which receives the output.
func writeTextNode(node *ast_domain.TemplateNode, qw *qt.Writer) {
	if node.TextContentWriter.HasParts() {
		writeDirectWriterParts(node.TextContentWriter, qw)
	} else {
		qw.N().S(node.TextContent)
	}
}

// writeCommentNode writes an HTML comment to the template output.
//
// Takes content (string) which specifies the text to include in the comment.
// Takes qw (*qt.Writer) which is the template writer for output.
func writeCommentNode(content string, qw *qt.Writer) {
	qw.N().Z(commentOpen)
	qw.N().S(content)
	qw.N().Z(commentClose)
}

// logCollectedDiagnostics writes warnings and errors from the render context to the log.
//
// Takes rctx (*renderContext) which holds the collected diagnostics to log.
func logCollectedDiagnostics(ctx context.Context, rctx *renderContext) {
	if len(rctx.diagnostics.Warnings) == 0 && len(rctx.diagnostics.Errors) == 0 {
		return
	}

	_, l := logger_domain.From(ctx, log)

	if len(rctx.diagnostics.Warnings) > 0 {
		for _, w := range rctx.diagnostics.Warnings {
			attrs := []logger_domain.Attr{logger_domain.String("location", w.Location)}
			for k, v := range w.Details {
				attrs = append(attrs, logger_domain.String(k, v))
			}
			l.Warn(ctx, w.Message, attrs...)
		}
	}

	if len(rctx.diagnostics.Errors) > 0 {
		for _, e := range rctx.diagnostics.Errors {
			attrs := []logger_domain.Attr{logger_domain.String("location", e.Location)}
			for k, v := range e.Details {
				attrs = append(attrs, logger_domain.String(k, v))
			}
			l.Error(ctx, e.Message, append(attrs, logger_domain.Error(e.Err))...)
		}
	}
}

// writeEventDirectives writes event attributes in event-name order.
//
// Takes events (map[string][]ast_domain.Directive) which holds the event directives to
// write, grouped by event name.
// Takes prefix ([]byte) which is the attribute prefix to write before each event name.
// Takes qw (*qt.Writer) which is the output writer.
func writeEventDirectives(events map[string][]ast_domain.Directive, prefix []byte, qw *qt.Writer) {
	if len(events) == 0 {
		return
	}
	for _, eventName := range slices.Sorted(maps.Keys(events)) {
		directives := events[eventName]
		for i := range directives {
			qw.N().Z(prefix)
			qw.N().S(eventName)
			if directives[i].Modifier != "" {
				qw.N().Z(dot)
				qw.N().S(directives[i].Modifier)
			}
			qw.N().Z(equalsQuote)
			qw.N().S(directives[i].RawExpression)
			qw.N().Z(quote)
		}
	}
}

// writeDirectWriterParts writes all parts of a DirectWriter to the output buffer.
//
// Used by writeAttributeWriters and text content rendering for consistent output without
// memory allocation. String, EscapeString, Int, Uint, Float, and Bool parts do not
// allocate. WriterPartAny may allocate when it calls Stringer methods.
//
// Takes dw (*ast_domain.DirectWriter) which provides the parts to write.
// Takes qw (*qt.Writer) which receives the output.
func writeDirectWriterParts(dw *ast_domain.DirectWriter, qw *qt.Writer) {
	for i := range dw.Len() {
		part := dw.Part(i)
		if part != nil {
			writeWriterPart(part, qw)
		}
	}
}

var (
	// writerPartHandlers maps each WriterPartType to a handler function that writes the
	// part's value to the quicktemplate writer. Indexed by the uint8 enum value for O(1)
	// dispatch without branching.
	writerPartHandlers = [ast_domain.WriterPartEscapeBytes + 1]func(*ast_domain.WriterPart, *qt.Writer){
		ast_domain.WriterPartString:       func(p *ast_domain.WriterPart, qw *qt.Writer) { qw.N().S(p.StringValue) },
		ast_domain.WriterPartEscapeString: func(p *ast_domain.WriterPart, qw *qt.Writer) { qw.E().S(p.StringValue) },
		ast_domain.WriterPartInt:          writePartInt,
		ast_domain.WriterPartUint:         func(p *ast_domain.WriterPart, qw *qt.Writer) { qw.N().DUL(p.NumValue) },
		ast_domain.WriterPartFloat:        writePartFloat,
		ast_domain.WriterPartBool:         func(p *ast_domain.WriterPart, qw *qt.Writer) { writePartBool(p.BoolValue, qw) },
		ast_domain.WriterPartAny:          func(p *ast_domain.WriterPart, qw *qt.Writer) { writePartAny(p.AnyValue, qw) },
		ast_domain.WriterPartFNVString:    writePartFNVString,
		ast_domain.WriterPartFNVFloat:     writePartFNVFloat,
		ast_domain.WriterPartFNVAny:       func(p *ast_domain.WriterPart, qw *qt.Writer) { writePartFNVAny(p.AnyValue, qw) },
		ast_domain.WriterPartBytes:        func(p *ast_domain.WriterPart, qw *qt.Writer) { qw.N().SZ(p.BytesValue) },
		ast_domain.WriterPartEscapeBytes:  func(p *ast_domain.WriterPart, qw *qt.Writer) { qw.E().SZ(p.BytesValue) },
	}
)

// writePartFNVString writes the FNV-32 hash of a string value to the output.
//
// Takes p (*ast_domain.WriterPart) which contains the string value to hash.
// Takes qw (*qt.Writer) which receives the hashed output.
func writePartFNVString(p *ast_domain.WriterPart, qw *qt.Writer) {
	buffer := ast_domain.GetFNVStringBuf(p.StringValue)
	qw.N().SZ(buffer.Bytes())
	buffer.Release()
}

// writePartInt writes a signed integer part, whose value is stored bit-for-bit in
// NumValue.
//
// Takes p (*ast_domain.WriterPart) which contains the integer value.
// Takes qw (*qt.Writer) which receives the output.
func writePartInt(p *ast_domain.WriterPart, qw *qt.Writer) {
	qw.N().DL(safeconv.Uint64ToInt64Reinterpret(p.NumValue))
}

// writePartFloat writes a float part, whose value is stored as math.Float64bits in
// NumValue, in its shortest round-trip form.
//
// Takes p (*ast_domain.WriterPart) which contains the float value.
// Takes qw (*qt.Writer) which receives the output.
func writePartFloat(p *ast_domain.WriterPart, qw *qt.Writer) {
	qw.N().FPrec(math.Float64frombits(p.NumValue), -1)
}

// writePartFNVFloat writes the FNV-32 hash of a float value to the output.
//
// Takes p (*ast_domain.WriterPart) which contains the float value to hash.
// Takes qw (*qt.Writer) which receives the hashed output.
func writePartFNVFloat(p *ast_domain.WriterPart, qw *qt.Writer) {
	buffer := ast_domain.GetFNVFloatBuf(math.Float64frombits(p.NumValue))
	qw.N().SZ(buffer.Bytes())
	buffer.Release()
}

// writeWriterPart writes a single DirectWriter part to the output.
//
// Dispatches through the writerPartHandlers array indexed by part type for branch-free
// dispatch.
//
// Takes part (*ast_domain.WriterPart) which contains the value to write.
// Takes qw (*qt.Writer) which receives the output.
func writeWriterPart(part *ast_domain.WriterPart, qw *qt.Writer) {
	if int(part.Type) < len(writerPartHandlers) {
		if handler := writerPartHandlers[part.Type]; handler != nil {
			handler(part, qw)
		}
	}
}

// writePartBool writes a boolean value as "true" or "false" to the template writer.
//
// Takes b (bool) which is the value to write.
// Takes qw (*qt.Writer) which is the output destination.
func writePartBool(b bool, qw *qt.Writer) {
	if b {
		qw.N().S("true")
	} else {
		qw.N().S("false")
	}
}

// writePartAny writes any value to a quicktemplate writer.
//
// When v is nil, returns without writing anything.
//
// Takes v (any) which is the value to write.
// Takes qw (*qt.Writer) which receives the output.
func writePartAny(v any, qw *qt.Writer) {
	if v == nil {
		return
	}
	if stringer, ok := v.(fmt.Stringer); ok {
		qw.N().S(stringer.String())
	} else {
		qw.N().S(fmt.Sprint(v))
	}
}

// writePartFNVAny writes the FNV hash of the given value to the template writer.
//
// Takes v (any) which is the value to hash.
// Takes qw (*qt.Writer) which receives the hashed output.
func writePartFNVAny(v any, qw *qt.Writer) {
	buffer := ast_domain.GetFNVAnyBuf(v)
	if buffer.Bytes() != nil {
		qw.N().SZ(buffer.Bytes())
	}
	buffer.Release()
}

// writeAttributeWriters writes all attribute writers to the output.
//
// Each attribute writer is rendered as ` name="value"` where the value is built from
// DirectWriter parts, so dynamic attributes are rendered without extra memory use and
// with smart HTML escaping.
//
// Takes writers ([]*ast_domain.DirectWriter) which contains the DirectWriters with Name
// fields to render as attributes.
// Takes qw (*qt.Writer) which is the output target for rendered content.
func writeAttributeWriters(writers []*ast_domain.DirectWriter, qw *qt.Writer) {
	if len(writers) == 0 {
		return
	}
	writeAttributeWritersExcluding(writers, qw)
}

// writeAttributeWritersExcluding writes attribute writers to the output, skipping any
// with the given names. Used by renderers like piko:img and piko:svg that handle certain
// attributes themselves.
//
// Takes writers ([]*ast_domain.DirectWriter) which contains the attribute writers to
// render.
// Takes qw (*qt.Writer) which receives the rendered output.
// Takes excludeNames (...string) which lists attribute names to skip.
func writeAttributeWritersExcluding(writers []*ast_domain.DirectWriter, qw *qt.Writer, excludeNames ...string) {
	for _, dw := range writers {
		if dw == nil || dw.Len() == 0 || dw.Name == "" {
			continue
		}
		if len(excludeNames) > 0 && shouldExcludeAttribute(dw.Name, excludeNames) {
			continue
		}
		qw.N().Z(space)
		qw.N().S(dw.Name)
		qw.N().Z(equalsQuote)
		writeDirectWriterParts(dw, qw)
		qw.N().Z(quote)
	}
}

// shouldExcludeAttribute checks if an attribute name is in the exclude list. The parser
// lowercases attribute names, so direct comparison is used.
//
// Takes name (string) which is the attribute name to check.
// Takes excludeNames ([]string) which contains names to exclude.
//
// Returns bool which is true if the name matches any excluded name.
func shouldExcludeAttribute(name string, excludeNames []string) bool {
	return slices.Contains(excludeNames, name)
}

// writeNodeAndFragmentAttributes writes node and fragment attributes to the output,
// merging them with clear priority rules.
//
// Node attributes take priority over fragment attributes with the same name. Attribute
// writers (dynamic bindings) take priority over both. Any static attribute that has a
// matching attribute writer is skipped to avoid writing the same attribute twice.
//
// In email mode (rctx.isEmailMode), internal attributes like p-key and partial are
// filtered out as they are only used for web rendering.
//
// The attributes are built in a pooled buffer by ast_domain.AppendElementAttributes and
// written with one call, rather than five writer calls per attribute.
//
// Takes nodeAttrs ([]ast_domain.HTMLAttribute) which provides the main attributes from
// the node.
// Takes fragmentAttrs ([]ast_domain.HTMLAttribute) which provides fallback attributes
// from the fragment.
// Takes attributeWriters ([]*ast_domain.DirectWriter) which provides dynamic attribute
// bindings that replace static attributes.
// Takes qw (*qt.Writer) which is the output writer for the rendered HTML.
// Takes rctx (*renderContext) which provides the rendering mode; may be nil.
func writeNodeAndFragmentAttributes(nodeAttrs, fragmentAttrs []ast_domain.HTMLAttribute, attributeWriters []*ast_domain.DirectWriter, qw *qt.Writer, rctx *renderContext) {
	if len(nodeAttrs) == 0 && len(fragmentAttrs) == 0 {
		return
	}
	buffer, ok := byteBufferPool.Get().(*[]byte)
	if !ok {
		buffer = new(make([]byte, 0, byteBufferInitialCapacity))
	}
	*buffer = ast_domain.AppendElementAttributes((*buffer)[:0], nodeAttrs, fragmentAttrs, attributeWriters, rctx != nil && rctx.isEmailMode)
	qw.N().Z(*buffer)
	if cap(*buffer) > byteBufferMaxRetainedCapacity {
		return
	}
	*buffer = (*buffer)[:0]
	byteBufferPool.Put(buffer)
}
