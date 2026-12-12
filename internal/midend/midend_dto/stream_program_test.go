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

package midend_dto

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestStreamCapabilities_BitmaskOperationsAndString(t *testing.T) {
	t.Parallel()

	var empty StreamCapabilities
	assert.False(t, empty.Has(0))
	assert.False(t, empty.Has(CapNeedsArena))
	assert.Equal(t, "none", empty.String())

	combined := empty.With(CapNeedsCSRF).With(CapUsesSVGSprite)
	assert.True(t, combined.Has(CapNeedsCSRF))
	assert.True(t, combined.Has(CapUsesSVGSprite))
	assert.True(t, combined.Has(CapNeedsCSRF|CapUsesSVGSprite))
	assert.False(t, combined.Has(CapNeedsArena))
	assert.False(t, combined.Has(CapNeedsCSRF|CapNeedsArena))
	assert.Equal(t, "needs-csrf|uses-svg-sprite", combined.String())

	all := CapNeedsArena | CapBodyCanFail | CapNeedsCSRF | CapUsesSVGSprite | CapHasComments | CapHasCustomTags
	assert.Equal(t, "needs-arena|body-can-fail|needs-csrf|uses-svg-sprite|has-comments|has-custom-tags", all.String())
}

func TestStreamProgram_LiteralTextAndPureStream(t *testing.T) {
	t.Parallel()

	var nilProgram *StreamProgram
	assert.Equal(t, "", nilProgram.LiteralText(StreamOp{TextOffset: 0, TextLength: 3}))
	assert.False(t, nilProgram.HasCapability(CapNeedsArena))
	assert.False(t, nilProgram.IsPureStream())

	program := &StreamProgram{
		StaticText:   "<div>hello</div>",
		Capabilities: CapUsesSVGSprite,
		HoleCount:    0,
	}

	assert.Equal(t, "<div>", program.LiteralText(StreamOp{TextOffset: 0, TextLength: 5}))
	assert.Equal(t, "hello", program.LiteralText(StreamOp{TextOffset: 5, TextLength: 5}))
	assert.Equal(t, "", program.LiteralText(StreamOp{TextOffset: 5, TextLength: 0}))
	assert.Equal(t, "", program.LiteralText(StreamOp{TextOffset: 100, TextLength: 5}))
	assert.Equal(t, "", program.LiteralText(StreamOp{TextOffset: ^uint32(0), TextLength: 2}))

	assert.True(t, program.HasCapability(CapUsesSVGSprite))
	assert.False(t, program.HasCapability(CapNeedsArena))
	assert.True(t, program.IsPureStream())

	program.HoleCount = 1
	assert.False(t, program.IsPureStream())

	program.HoleCount = 0
	program.Capabilities = program.Capabilities.With(CapNeedsArena)
	assert.False(t, program.IsPureStream())
}

func TestStreamOpKind_StringCoversAllOps(t *testing.T) {
	t.Parallel()

	expected := map[StreamOpKind]string{
		OpLiteral:            "literal",
		OpWriteExpr:          "write-expr",
		OpBoolAttr:           "bool-attr",
		OpClassDynamic:       "class-dynamic",
		OpStyleDynamic:       "style-dynamic",
		OpEventAttrDynamic:   "event-attr-dynamic",
		OpComment:            "comment",
		OpLet:                "let",
		OpIfBegin:            "if-begin",
		OpElseIf:             "else-if",
		OpElse:               "else",
		OpIfEnd:              "if-end",
		OpForBegin:           "for-begin",
		OpForEnd:             "for-end",
		OpPartialCall:        "partial-call",
		OpRegisterSVGSymbols: "register-svg-symbols",
		OpDynamicSVGCall:     "dynamic-svg-call",
		OpLocaleHref:         "locale-href",
		OpCSRFAttrs:          "csrf-attrs",
		OpContentSlot:        "content-slot",
		OpTreeHole:           "tree-hole",
	}

	assert.Len(t, expected, 21)
	for op, name := range expected {
		assert.Equal(t, name, op.String())
	}
	assert.Equal(t, "unknown", StreamOpKind(255).String())
}

func TestStreamExprFormat_StringCoversAllFormats(t *testing.T) {
	t.Parallel()

	expected := map[StreamExprFormat]string{
		ExprFormatEscapedString: "escaped-string",
		ExprFormatRawString:     "raw-string",
		ExprFormatInt64:         "int64",
		ExprFormatUint64:        "uint64",
		ExprFormatFloat64:       "float64",
		ExprFormatBool:          "bool",
		ExprFormatAny:           "any",
		ExprFormatFNVString:     "fnv-string",
		ExprFormatFNVInt64:      "fnv-int64",
		ExprFormatFNVUint64:     "fnv-uint64",
		ExprFormatFNVFloat64:    "fnv-float64",
		ExprFormatFNVAny:        "fnv-any",
		ExprFormatRawBytes:      "raw-bytes",
	}

	for format, name := range expected {
		assert.Equal(t, name, format.String())
	}
	assert.Equal(t, "unknown", StreamExprFormat(255).String())
}

func TestStreamLetKind_StringCoversAllKinds(t *testing.T) {
	t.Parallel()

	expected := map[StreamLetKind]string{
		LetKindExpr:            "expr",
		LetKindFormatInt64:     "format-int64",
		LetKindFormatUint64:    "format-uint64",
		LetKindFormatEscaped:   "format-escaped",
		LetKindFormatFNVInt64:  "format-fnv-int64",
		LetKindFormatFNVString: "format-fnv-string",
	}

	for kind, name := range expected {
		assert.Equal(t, name, kind.String())
	}
	assert.Equal(t, "unknown", StreamLetKind(255).String())
}
