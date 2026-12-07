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

package driven_code_emitter_go_stream

import (
	goast "go/ast"
	"go/parser"
	"go/token"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/generator/generator_dto"
	"piko.sh/piko/internal/midend/midend_dto"
)

func TestEmitStreamFile_RodataLiteralsPreGrowAndArenaElision(t *testing.T) {
	t.Parallel()

	program := &midend_dto.StreamProgram{
		StaticText: `<div class="card">`,
		Ops: []midend_dto.StreamOp{
			{Kind: midend_dto.OpLiteral, TextOffset: 0, TextLength: 18},
		},
		BufferHint: midend_dto.StreamBufferHint{
			StaticRootBytes:   256,
			MaxEstimatedBytes: 1024,
		},
		Capabilities: 0,
	}

	sourceBytes, output, err := NewStreamEmitter().EmitStreamFile(
		t.Context(),
		program,
		withTestEmitters(&StreamEmitOptions{
			Request: generator_dto.GenerateRequest{
				PackageName: "page_card",
				SourcePath:  "pages/card.pk",
			},
		}),
	)
	require.NoError(t, err)
	require.NotNil(t, output)

	source := string(sourceBytes)
	assert.False(t, output.UsesArena)
	assert.Equal(t, 0, output.CapturedVarCount)

	assert.Contains(t, source, `_pikoBuf := _pikoEC.Buf`)
	assert.Contains(t, source, `_pikoBuf = slices.Grow(_pikoBuf, 256)`)
	assert.Contains(t, source, `_pikoBuf = append(_pikoBuf, "<div class=\"card\">"...)`)
	assert.Contains(t, source, `_pikoEC.Buf = _pikoBuf`)
	assert.NotContains(t, source, `var _lit`)

	assert.Contains(t, source, `rootAST := pikoruntime.GetTemplateAST()`)
	assert.NotContains(t, source, `GetArena`)
	assert.NotContains(t, source, `SetArena`)
	assert.Contains(t, source, `func pikoDirectBody(_pikoEC *pikoruntime.DirectEmitContext)`)
	assert.Contains(t, source, `rootAST.SetDirectBody(pikoDirectBody, nil)`)

	parsed, parseErr := parser.ParseFile(token.NewFileSet(), "card_gen.go", sourceBytes, 0)
	require.NoError(t, parseErr)
	assert.Equal(t, "page_card", parsed.Name.Name)
}

func TestEmitStreamFile_UsesArenaWhenCapabilitySet(t *testing.T) {
	t.Parallel()

	holeNode := &ast_domain.TemplateNode{
		NodeType: ast_domain.NodeElement,
		TagName:  "piko:captcha",
	}
	program := &midend_dto.StreamProgram{
		Ops: []midend_dto.StreamOp{
			{Kind: midend_dto.OpTreeHole, Node: holeNode},
		},
		HoleCount:    1,
		Capabilities: midend_dto.CapNeedsArena,
	}

	remarks := midend_dto.NewRemarkSink(true, 16)
	sourceBytes, output, err := NewStreamEmitter().EmitStreamFile(
		t.Context(),
		program,
		withTestEmitters(&StreamEmitOptions{
			Remarks: remarks,
			Request: generator_dto.GenerateRequest{
				PackageName: "page_captcha",
				SourcePath:  "pages/captcha.pk",
			},
		}),
	)
	require.NoError(t, err)
	assert.True(t, output.UsesArena)

	source := string(sourceBytes)
	assert.Contains(t, source, `arena := pikoruntime.GetArena()`)
	assert.Contains(t, source, `rootAST := arena.GetTemplateAST()`)
	assert.Contains(t, source, `rootAST.SetArena(arena)`)
	assertFlushBarriersAroundEveryEmitCtxCall(t, sourceBytes)

	collected := remarks.Remarks()
	require.Len(t, collected, 1)
	assert.Equal(t, remarkCodeTreeHole, collected[0].Code)
	assert.Equal(t, midend_dto.RemarkFallback, collected[0].Kind)
}

func TestEmitStreamFile_AllStreamOpKindsAndExprFormats(t *testing.T) {
	t.Parallel()

	staticText := "<div></div><!--note--> disabled"
	program := &midend_dto.StreamProgram{
		StaticText: staticText,
		Ops: []midend_dto.StreamOp{
			{Kind: midend_dto.OpRegisterSVGSymbols},
			{Kind: midend_dto.OpLiteral, TextOffset: 0, TextLength: 5},
			{
				Kind: midend_dto.OpLet,
				Name: "localTitle",
				Expr: &ast_domain.Identifier{Name: "title"},
			},
			{Kind: midend_dto.OpWriteExpr, Format: midend_dto.ExprFormatEscapedString, Expr: &ast_domain.Identifier{Name: "localTitle"}},
			{
				Kind:           midend_dto.OpWriteExpr,
				Format:         midend_dto.ExprFormatEscapedString,
				Expr:           &ast_domain.Identifier{Name: "rawBytes"},
				ExprAnnotation: resolvedTypeAnnotation(&goast.ArrayType{Elt: ident("byte")}),
			},
			{Kind: midend_dto.OpWriteExpr, Format: midend_dto.ExprFormatRawString, Expr: &ast_domain.Identifier{Name: "rawHTML"}},
			{Kind: midend_dto.OpWriteExpr, Format: midend_dto.ExprFormatInt64, Expr: &ast_domain.Identifier{Name: "count"}},
			{Kind: midend_dto.OpWriteExpr, Format: midend_dto.ExprFormatUint64, Expr: &ast_domain.Identifier{Name: "uCount"}},
			{Kind: midend_dto.OpWriteExpr, Format: midend_dto.ExprFormatFloat64, Expr: &ast_domain.Identifier{Name: "price"}},
			{Kind: midend_dto.OpWriteExpr, Format: midend_dto.ExprFormatBool, Expr: &ast_domain.Identifier{Name: "active"}},
			{Kind: midend_dto.OpWriteExpr, Format: midend_dto.ExprFormatAny, Expr: &ast_domain.Identifier{Name: "anyVal"}},
			{Kind: midend_dto.OpWriteExpr, Format: midend_dto.ExprFormatFNVString, Expr: &ast_domain.Identifier{Name: "localTitle"}},
			{Kind: midend_dto.OpWriteExpr, Format: midend_dto.ExprFormatFNVInt64, Expr: &ast_domain.Identifier{Name: "count"}},
			{Kind: midend_dto.OpWriteExpr, Format: midend_dto.ExprFormatFNVUint64, Expr: &ast_domain.Identifier{Name: "uCount"}},
			{Kind: midend_dto.OpWriteExpr, Format: midend_dto.ExprFormatFNVFloat64, Expr: &ast_domain.Identifier{Name: "price"}},
			{Kind: midend_dto.OpWriteExpr, Format: midend_dto.ExprFormatFNVAny, Expr: &ast_domain.Identifier{Name: "anyVal"}},
			{
				Kind:           midend_dto.OpBoolAttr,
				Name:           "disabled",
				TextOffset:     22,
				TextLength:     9,
				Expr:           &ast_domain.Identifier{Name: "active"},
				ExprAnnotation: resolvedTypeAnnotation(ident("bool")),
			},
			{Kind: midend_dto.OpClassDynamic, MetaIndex: 0},
			{Kind: midend_dto.OpStyleDynamic, MetaIndex: 1},
			{Kind: midend_dto.OpEventAttrDynamic, MetaIndex: 2},
			{Kind: midend_dto.OpComment, TextOffset: 11, TextLength: 11},
			{Kind: midend_dto.OpIfBegin, Expr: &ast_domain.Identifier{Name: "active"}, ExprAnnotation: resolvedTypeAnnotation(ident("bool"))},
			{Kind: midend_dto.OpLiteral, TextOffset: 0, TextLength: 5},
			{Kind: midend_dto.OpElseIf, Expr: &ast_domain.Identifier{Name: "other"}, ExprAnnotation: resolvedTypeAnnotation(ident("bool"))},
			{Kind: midend_dto.OpLiteral, TextOffset: 5, TextLength: 6},
			{Kind: midend_dto.OpElse},
			{Kind: midend_dto.OpLiteral, TextOffset: 5, TextLength: 6},
			{Kind: midend_dto.OpIfEnd},
			{Kind: midend_dto.OpForBegin, MetaIndex: 0},
			{Kind: midend_dto.OpWriteExpr, Format: midend_dto.ExprFormatEscapedString, Expr: &ast_domain.Identifier{Name: "item"}},
			{Kind: midend_dto.OpForEnd},
			{Kind: midend_dto.OpPartialCall, MetaIndex: 0},
			{Kind: midend_dto.OpDynamicSVGCall, MetaIndex: 0},
			{Kind: midend_dto.OpLocaleHref, Name: "fr", Expr: &ast_domain.StringLiteral{Value: "/about"}},
			{Kind: midend_dto.OpCSRFAttrs},
			{Kind: midend_dto.OpContentSlot},
			{Kind: midend_dto.OpTreeHole, Node: &ast_domain.TemplateNode{NodeType: ast_domain.NodeElement, TagName: "piko:video"}},
			{Kind: midend_dto.OpLiteral, TextOffset: 5, TextLength: 6},
		},
		ForMetas: []midend_dto.StreamForMeta{
			{
				Iterable:        &ast_domain.Identifier{Name: "items"},
				ItemVar:         "item",
				IndexVar:        "idx",
				StaticBodyBytes: 32,
				HasIndex:        true,
			},
		},
		PartialCalls: []midend_dto.StreamPartialCallMeta{
			{
				Invocation: &annotator_dto.PartialInvocation{
					PartialHashedName: "partial_card",
					InvokerHashedName: "page_all",
					InvocationKey:     "k1",
				},
				InvocationKey:   "k1",
				RunsInBody:      true,
				ReturnsNilError: false,
			},
		},
		AttrMetas: []midend_dto.StreamAttrMeta{
			{
				Name: "class",
				ClassParts: &midend_dto.ClassParts{
					Static: "btn",
					Parts: []midend_dto.ClassPart{
						{
							Class:     "btn-active",
							Condition: &ast_domain.Identifier{Name: "active"},
						},
					},
				},
			},
			{
				Name: "style",
				StyleDeclarations: &midend_dto.StyleDeclarations{
					Declarations: []midend_dto.StyleDeclaration{
						{Property: "color", Value: &ast_domain.StringLiteral{Value: "red"}},
					},
				},
				ShowExpr: &ast_domain.Identifier{Name: "active"},
			},
			{
				Name: "p-on:click",
				EventDirective: &ast_domain.Directive{
					Type: ast_domain.DirectiveOn,
					Expression: &ast_domain.CallExpression{
						Callee: &ast_domain.Identifier{Name: "saveItem"},
						Args: []ast_domain.Expression{
							&ast_domain.Identifier{Name: "$event"},
							&ast_domain.IntegerLiteral{Value: 7},
						},
					},
				},
			},
		},
		StaticSVGSymbols: []midend_dto.StreamStaticSVGSymbol{
			{
				AssetID:      "@/lib/icons/check.svg",
				EscapedID:    "icon-check",
				SymbolMarkup: `<symbol id="icon-check" viewBox="0 0 24 24"><path d="M5 13l4 4L19 7"/></symbol>`,
			},
		},
		DynamicSVGRefs: []midend_dto.StreamDynamicSVGRef{
			{
				SrcExpr:          &ast_domain.Identifier{Name: "iconPath"},
				DirectoryPrefix:  "@/lib/icons/",
				HelperName:       "LookupSVG_lib_icons",
				ExtraStaticAttrs: ` class="icon"`,
				FallbackNode:     &ast_domain.TemplateNode{NodeType: ast_domain.NodeElement, TagName: "piko:svg"},
			},
		},
		BufferHint: midend_dto.StreamBufferHint{
			StaticRootBytes:   128,
			MaxEstimatedBytes: 4096,
		},
		HoleCount:    1,
		Capabilities: midend_dto.CapNeedsArena | midend_dto.CapBodyCanFail | midend_dto.CapNeedsCSRF | midend_dto.CapUsesSVGSprite | midend_dto.CapHasComments,
	}

	prelude := []goast.Stmt{
		defineVar("title", strLit("hi")),
		defineVar("rawBytes", ident("nil")),
		defineVar("rawHTML", strLit("<b></b>")),
		defineVar("count", intLit(3)),
		defineVar("uCount", intLit(4)),
		defineVar("price", intLit(5)),
		defineVar("active", ident("true")),
		defineVar("other", ident("false")),
		defineVar("anyVal", ident("nil")),
		defineVar("items", ident("nil")),
		defineVar("iconPath", strLit("@/lib/icons/check.svg")),
	}
	captureTypes := map[string]goast.Expr{
		"title":    ident("string"),
		"rawBytes": &goast.ArrayType{Elt: ident("byte")},
		"rawHTML":  ident("string"),
		"count":    ident("int"),
		"uCount":   ident("uint"),
		"price":    ident("float64"),
		"active":   ident("bool"),
		"other":    ident("bool"),
		"anyVal":   ident("any"),
		"items":    &goast.ArrayType{Elt: ident("string")},
		"iconPath": ident("string"),
	}

	sourceBytes, output, err := NewStreamEmitter().EmitStreamFile(
		t.Context(),
		program,
		withTestEmitters(&StreamEmitOptions{
			Prelude:      prelude,
			CaptureTypes: captureTypes,
			Request: generator_dto.GenerateRequest{
				PackageName: "page_all",
				SourcePath:  "pages/all.pk",
			},
		}),
	)
	require.NoError(t, err)
	require.NotNil(t, output)

	source := string(sourceBytes)
	assert.NotContains(t, source, "var _lit")
	assert.Contains(t, source, "var _pikoSvgSymbols = [...]pikoruntime.SVGSymbolRef{")
	assert.Contains(t, source, "_pikoEC.RegisterSVGSymbols(_pikoSvgSymbols[:])")
	assert.Contains(t, source, "pikoruntime.AppendHTMLEscaped(_pikoBuf, localTitle)")
	assert.Contains(t, source, "pikoruntime.AppendHTMLEscapedBytes(_pikoBuf, rawBytes)")
	assert.Contains(t, source, "_pikoBuf = append(_pikoBuf, rawHTML...)")
	assert.Contains(t, source, "pikoruntime.AppendIntFast(_pikoBuf, int64(count))")
	assert.Contains(t, source, "pikoruntime.AppendUintFast(_pikoBuf, uint64(uCount))")
	assert.Contains(t, source, "strconv.AppendFloat(_pikoBuf, float64(price), 'f', -1, 64)")
	assert.Contains(t, source, "strconv.AppendBool(_pikoBuf, active)")
	assert.Contains(t, source, "pikoruntime.AppendValueEscaped(_pikoBuf, anyVal)")
	assert.Contains(t, source, "pikoruntime.AppendFNVString(_pikoBuf, localTitle)")
	assert.Contains(t, source, "pikoruntime.AppendFNVInt64(_pikoBuf, int64(count))")
	assert.Contains(t, source, "pikoruntime.AppendFNVUint64(_pikoBuf, uint64(uCount))")
	assert.Contains(t, source, "pikoruntime.AppendFNVFloat64(_pikoBuf, float64(price))")
	assert.Contains(t, source, "pikoruntime.AppendFNVAny(_pikoBuf, anyVal)")
	assert.Contains(t, source, "if !_pikoEC.StripHTMLComments")
	assert.Contains(t, source, "pikoruntime.EncodeActionPayloadBytes2")
	assert.Contains(t, source, "pikoruntime.PutByteBuf")
	assert.Contains(t, source, "LookupSVG_lib_icons(iconPath)")
	assert.Contains(t, source, "_pikoEC.SVGHole(")
	assert.Contains(t, source, "_pikoEC.ResolveLocaleHref(")
	assert.Contains(t, source, "_pikoEC.WriteCSRFAttrs()")
	assert.Contains(t, source, "_pikoEC.FailPartial(")
	assert.Contains(t, source, "pikoruntime.GetContentAST(r.CollectionData())")
	assert.Contains(t, source, "_pikoEC.Nodes(")
	assert.Contains(t, source, "type pikoBodyState struct")
	assert.Contains(t, source, "var pikoBodyStatePool = sync.Pool{")
	assert.Contains(t, source, "func (_pikoState *pikoBodyState) Release()")
	assert.Contains(t, source, "func (_pikoState *pikoBodyState) WriteDirectBody(_pikoEC *pikoruntime.DirectEmitContext)")
	assert.NotContains(t, source, "pikoReleaseBodyState")
	assert.Contains(t, source, "slices.Grow(_pikoBuf,")

	assertFlushBarriersAroundEveryEmitCtxCall(t, sourceBytes)
}

func TestEmitStreamBody_PooledBodyStateNeverFallsBackToClosure(t *testing.T) {
	t.Parallel()

	program := &midend_dto.StreamProgram{
		Ops: []midend_dto.StreamOp{
			{
				Kind:   midend_dto.OpWriteExpr,
				Format: midend_dto.ExprFormatEscapedString,
				Expr:   &ast_domain.Identifier{Name: "untypedSecret"},
			},
		},
	}

	remarks := midend_dto.NewRemarkSink(true, 16)
	prelude := []goast.Stmt{
		defineVar("untypedSecret", strLit("opaque")),
	}

	output, err := EmitStreamBody(
		t.Context(),
		program,
		withTestEmitters(&StreamEmitOptions{
			Prelude: prelude,
			Remarks: remarks,
			Request: generator_dto.GenerateRequest{
				PackageName: "page_bad",
				SourcePath:  "pages/bad.pk",
			},
		}),
	)
	require.ErrorIs(t, err, ErrUnnameableBodyCapture)
	assert.Nil(t, output)

	collected := remarks.Remarks()
	require.Len(t, collected, 1)
	assert.Equal(t, remarkCodeClosureRejected, collected[0].Code)
	assert.Equal(t, midend_dto.RemarkFallback, collected[0].Kind)
}

func TestEmitStreamFile_LoopVariantsAndOverflowGuard(t *testing.T) {
	t.Parallel()

	program := &midend_dto.StreamProgram{
		StaticText: "<li></li>",
		Ops: []midend_dto.StreamOp{
			{Kind: midend_dto.OpForBegin, MetaIndex: 0},
			{Kind: midend_dto.OpLiteral, TextOffset: 0, TextLength: 9},
			{Kind: midend_dto.OpForEnd},
			{Kind: midend_dto.OpForBegin, MetaIndex: 1},
			{Kind: midend_dto.OpWriteExpr, Format: midend_dto.ExprFormatEscapedString, Expr: &ast_domain.Identifier{Name: "val"}},
			{Kind: midend_dto.OpForEnd},
		},
		ForMetas: []midend_dto.StreamForMeta{
			{
				Iterable:        &ast_domain.Identifier{Name: "repeatCount"},
				IndexVar:        "i",
				ItemVar:         "n",
				StaticBodyBytes: 9,
				IsIntRange:      true,
			},
			{
				Iterable:           &ast_domain.Identifier{Name: "labels"},
				IterableAnnotation: resolvedTypeAnnotation(&goast.MapType{Key: ident("string"), Value: ident("string")}),
				IndexVar:           "k",
				ItemVar:            "val",
				StaticBodyBytes:    16,
				IsMap:              true,
			},
		},
	}

	prelude := []goast.Stmt{
		defineVar("repeatCount", intLit(5)),
		defineVar("labels", ident("nil")),
	}
	captureTypes := map[string]goast.Expr{
		"repeatCount": ident("int"),
		"labels":      &goast.MapType{Key: ident("string"), Value: ident("string")},
	}

	sourceBytes, _, err := NewStreamEmitter().EmitStreamFile(
		t.Context(),
		program,
		withTestEmitters(&StreamEmitOptions{
			Prelude:      prelude,
			CaptureTypes: captureTypes,
			Request: generator_dto.GenerateRequest{
				PackageName: "page_loops",
				SourcePath:  "pages/loops.pk",
			},
		}),
	)
	require.NoError(t, err)

	source := string(sourceBytes)
	assert.Contains(t, source, "slices.Sort(")
	assert.Contains(t, source, "slices.Grow(_pikoBuf,")
	assert.Contains(t, source, "<= 466033", "maxLoopPreGrowBytes / 9")
	assert.Contains(t, source, "<= 262144", "maxLoopPreGrowBytes / 16")
	assert.Contains(t, source, "if labels != nil")
}

func TestEmitStreamFile_DynamicClassAndStyleVariants(t *testing.T) {
	t.Parallel()

	program := &midend_dto.StreamProgram{
		Ops: []midend_dto.StreamOp{
			{Kind: midend_dto.OpClassDynamic, MetaIndex: 0},
			{
				Kind:           midend_dto.OpClassDynamic,
				MetaIndex:      1,
				Expr:           &ast_domain.Identifier{Name: "extraClass"},
				ExprAnnotation: resolvedTypeAnnotation(ident("string")),
			},
			{
				Kind:      midend_dto.OpClassDynamic,
				MetaIndex: 2,
				Expr:      &ast_domain.Identifier{Name: "classMap"},
			},
			{Kind: midend_dto.OpStyleDynamic, MetaIndex: 3},
			{
				Kind:      midend_dto.OpStyleDynamic,
				MetaIndex: 4,
				Expr:      &ast_domain.Identifier{Name: "dynStyle"},
			},
		},
		AttrMetas: []midend_dto.StreamAttrMeta{
			{
				Name: "class",
				ClassParts: &midend_dto.ClassParts{
					Parts: []midend_dto.ClassPart{
						{Class: "a", Condition: &ast_domain.Identifier{Name: "flagA"}},
						{Class: "b", Condition: &ast_domain.Identifier{Name: "flagB"}},
					},
				},
			},
			{Name: "class", StaticValue: "base"},
			{Name: "class", StaticValue: "card"},
			{Name: "style", ShowExpr: &ast_domain.Identifier{Name: "visible"}},
			{Name: "style", StaticValue: "margin:0;"},
		},
	}

	prelude := []goast.Stmt{
		defineVar("flagA", ident("true")),
		defineVar("flagB", ident("false")),
		defineVar("extraClass", strLit("wide")),
		defineVar("classMap", ident("nil")),
		defineVar("visible", ident("true")),
		defineVar("dynStyle", strLit("padding:4px;")),
	}
	captureTypes := map[string]goast.Expr{
		"flagA":      ident("bool"),
		"flagB":      ident("bool"),
		"extraClass": ident("string"),
		"classMap":   &goast.MapType{Key: ident("string"), Value: ident("bool")},
		"visible":    ident("bool"),
		"dynStyle":   ident("string"),
	}

	sourceBytes, _, err := NewStreamEmitter().EmitStreamFile(
		t.Context(),
		program,
		withTestEmitters(&StreamEmitOptions{
			Prelude:      prelude,
			CaptureTypes: captureTypes,
			Request: generator_dto.GenerateRequest{
				PackageName: "page_attrs",
				SourcePath:  "pages/attrs.pk",
			},
		}),
	)
	require.NoError(t, err)

	source := string(sourceBytes)
	assert.Contains(t, source, `pikoruntime.MergeClasses("card", classMap)`)
	assert.Contains(t, source, `pikoruntime.MergeStyles("margin:0;", dynStyle)`)
	assert.Contains(t, source, `display:none !important;`)
}

func TestEmitStreamFile_DynamicStringStyleUsesAppendStyleAttrFromString(t *testing.T) {
	t.Parallel()

	program := &midend_dto.StreamProgram{
		StaticText: "<div|>",
		Ops: []midend_dto.StreamOp{
			{Kind: midend_dto.OpLiteral, TextOffset: 0, TextLength: 4},
			{
				Kind:           midend_dto.OpStyleDynamic,
				MetaIndex:      0,
				Expr:           &ast_domain.Identifier{Name: "barStyle"},
				ExprAnnotation: resolvedTypeAnnotation(ident("string")),
			},
			{
				Kind:           midend_dto.OpStyleDynamic,
				MetaIndex:      1,
				Expr:           &ast_domain.Identifier{Name: "barStyle"},
				ExprAnnotation: resolvedTypeAnnotation(ident("string")),
			},
			{Kind: midend_dto.OpLiteral, TextOffset: 5, TextLength: 1},
		},
		AttrMetas: []midend_dto.StreamAttrMeta{
			{Name: "style"},
			{Name: "style", ShowExpr: &ast_domain.Identifier{Name: "visible"}},
		},
	}

	prelude := []goast.Stmt{
		defineVar("barStyle", strLit("width:85%")),
		defineVar("visible", ident("true")),
	}
	captureTypes := map[string]goast.Expr{
		"barStyle": ident("string"),
		"visible":  ident("bool"),
	}

	sourceBytes, _, err := NewStreamEmitter().EmitStreamFile(
		t.Context(),
		program,
		withTestEmitters(&StreamEmitOptions{
			Prelude:      prelude,
			CaptureTypes: captureTypes,
			Request: generator_dto.GenerateRequest{
				PackageName: "page_style_fast",
				SourcePath:  "pages/style_fast.pk",
			},
		}),
	)
	require.NoError(t, err)

	source := string(sourceBytes)
	assert.Contains(t, source, "_pikoBuf = pikoruntime.AppendStyleAttrFromString(_pikoBuf, barStyle)")
	assert.Contains(t, source, "pikoruntime.StylesFromString(barStyle)")
	assert.Contains(t, source, "display:none !important;")
}

func TestEmitSVGCatalogueHelper_GeneratesDeterministicFormattedHelpers(t *testing.T) {
	t.Parallel()

	catalogue := &midend_dto.SVGCatalogueSnapshot{
		DynamicDirectories: map[string]midend_dto.SVGDynamicDirectoryEntry{
			"@/lib/icons/": {
				DirectoryPrefix: "@/lib/icons/",
				HelperName:      "",
				Entries: []midend_dto.SVGAssetEntry{
					{
						AssetID:      "@/lib/icons/z-star.svg",
						EscapedID:    "svg-z-star",
						OpenTagAttrs: `viewBox="0 0 24 24"`,
						Valid:        true,
					},
					{
						AssetID:      "@/lib/icons/a-check.svg",
						EscapedID:    "svg-a-check",
						OpenTagAttrs: `viewBox="0 0 16 16" width="16"`,
						Valid:        true,
					},
					{
						AssetID:      "@/lib/icons/a-check.svg",
						EscapedID:    "svg-a-check-dup",
						OpenTagAttrs: "",
						Valid:        true,
					},
					{
						AssetID: "@/lib/icons/broken.svg",
						Valid:   false,
					},
				},
			},
			"@/assets/brand/": {
				DirectoryPrefix: "@/assets/brand/",
				HelperName:      "LookupSVG_brand",
				Entries: []midend_dto.SVGAssetEntry{
					{
						AssetID:   "@/assets/brand/logo.svg",
						EscapedID: "svg-logo",
						Valid:     true,
					},
				},
			},
		},
	}

	sourceBytes, err := EmitSVGCatalogueHelper("dist", catalogue)
	require.NoError(t, err)
	require.NotEmpty(t, sourceBytes)

	source := string(sourceBytes)
	assert.Contains(t, source, "func LookupSVG_brand(name string) (openMarkup string, symbol pikoruntime.SVGSymbolRef, ok bool)")
	assert.Contains(t, source, "func "+SVGCatalogueHelperName("@/lib/icons/")+"(name string) (openMarkup string, symbol pikoruntime.SVGSymbolRef, ok bool)")
	assert.Contains(t, source, `return "<svg viewBox=\"0 0 16 16\" width=\"16\"", pikoruntime.SVGSymbolRef{AssetID: "@/lib/icons/a-check.svg", EscapedID: "svg-a-check", SymbolMarkup: ""}, true`)
	assert.Contains(t, source, `return "<svg", pikoruntime.SVGSymbolRef{AssetID: "@/assets/brand/logo.svg", EscapedID: "svg-logo", SymbolMarkup: ""}, true`)
	assert.NotContains(t, source, "broken.svg")

	assert.Less(t, strings.Index(source, "LookupSVG_brand"), strings.Index(source, "LookupSVG_lib_icons"))
	assert.Less(t, strings.Index(source, "a-check.svg"), strings.Index(source, "z-star.svg"))

	emptyBytes, emptyErr := EmitSVGCatalogueHelper("dist", nil)
	require.NoError(t, emptyErr)
	assert.Nil(t, emptyBytes)
}

func TestEmitSVGCatalogueHelper_ProjectHelperMatchesAliasAndAssetID(t *testing.T) {
	t.Parallel()

	catalogue := &midend_dto.SVGCatalogueSnapshot{
		DynamicDirectories: map[string]midend_dto.SVGDynamicDirectoryEntry{
			midend_dto.SVGProjectDirectoryPrefix: {
				DirectoryPrefix: midend_dto.SVGProjectDirectoryPrefix,
				HelperName:      midend_dto.SVGProjectHelperName,
				Entries: []midend_dto.SVGAssetEntry{
					{
						AssetID:      "my-piko-app/lib/icons/star-fill.svg",
						RelativePath: "lib/icons/star-fill.svg",
						EscapedID:    "my-piko-app/lib/icons/star-fill.svg",
						OpenTagAttrs: `viewBox="0 0 24 24"`,
						SymbolMarkup: `<symbol id="my-piko-app/lib/icons/star-fill.svg"><path d="M1 1"/></symbol>`,
						Valid:        true,
					},
				},
			},
		},
	}

	sourceBytes, err := EmitSVGCatalogueHelper("svgcatalogue", catalogue)
	require.NoError(t, err)
	source := string(sourceBytes)

	assert.Contains(t, source, "func LookupSVG_project(name string) (openMarkup string, symbol pikoruntime.SVGSymbolRef, ok bool)")
	assert.Contains(t, source, `case "@/lib/icons/star-fill.svg", "my-piko-app/lib/icons/star-fill.svg":`)
}

func TestEmitStreamFile_SVGRegisterSliceBoundsAndNonEmptyLoopGuards(t *testing.T) {
	t.Parallel()

	program := &midend_dto.StreamProgram{
		StaticText: "<svg></svg>",
		Ops: []midend_dto.StreamOp{
			{Kind: midend_dto.OpRegisterSVGSymbols, MetaIndex: 0, MatchIndex: 1},
			{Kind: midend_dto.OpIfBegin, Expr: &ast_domain.Identifier{Name: "items"}, Flags: midend_dto.StreamOpFlagIfNonEmpty},
			{Kind: midend_dto.OpRegisterSVGSymbols, MetaIndex: 1, MatchIndex: 2},
			{Kind: midend_dto.OpIfEnd},
			{Kind: midend_dto.OpIfBegin, Expr: &ast_domain.Identifier{Name: "count"}, Flags: midend_dto.StreamOpFlagIfNonEmpty | midend_dto.StreamOpFlagIfIntRange},
			{Kind: midend_dto.OpRegisterSVGSymbols, MetaIndex: 2, MatchIndex: 3},
			{Kind: midend_dto.OpIfEnd},
			{Kind: midend_dto.OpLiteral, TextOffset: 0, TextLength: 11},
		},
		StaticSVGSymbols: []midend_dto.StreamStaticSVGSymbol{
			{AssetID: "a", EscapedID: "a", SymbolMarkup: `<symbol id="a"/>`},
			{AssetID: "b", EscapedID: "b", SymbolMarkup: `<symbol id="b"/>`},
			{AssetID: "c", EscapedID: "c", SymbolMarkup: `<symbol id="c"/>`},
		},
		Capabilities: midend_dto.CapUsesSVGSprite,
	}

	sourceBytes, output, err := NewStreamEmitter().EmitStreamFile(
		t.Context(),
		program,
		withTestEmitters(&StreamEmitOptions{
			Prelude: []goast.Stmt{
				defineVar("items", ident("nil")),
				defineVar("count", intLit(3)),
			},
			CaptureTypes: map[string]goast.Expr{
				"items": &goast.ArrayType{Elt: ident("string")},
				"count": ident("int"),
			},
			Request: generator_dto.GenerateRequest{
				PackageName: "page_svg_bounds",
				SourcePath:  "pages/svg_bounds.pk",
			},
		}),
	)
	require.NoError(t, err)
	require.NotNil(t, output)
	assert.False(t, output.UsesArena)
	assert.True(t, output.EmitDirectEntry)

	source := string(sourceBytes)
	assert.Contains(t, source, "_pikoEC.RegisterSVGSymbols(_pikoSvgSymbols[0:1])")
	assert.Contains(t, source, "_pikoEC.RegisterSVGSymbols(_pikoSvgSymbols[1:2])")
	assert.Contains(t, source, "_pikoEC.RegisterSVGSymbols(_pikoSvgSymbols[2:3])")
	assert.NotContains(t, source, "_pikoEC.RegisterSVGSymbols(_pikoSvgSymbols[:])")
	assert.Contains(t, source, "if len(items) > 0")
	assert.Contains(t, source, "if count > 0")
	assertFlushBarriersAroundEveryEmitCtxCall(t, sourceBytes)
}

func TestEmitStreamFile_DynamicSVGWithDynamicKey(t *testing.T) {
	t.Parallel()

	program := &midend_dto.StreamProgram{
		Ops: []midend_dto.StreamOp{
			{Kind: midend_dto.OpDynamicSVGCall, MetaIndex: 0},
		},
		DynamicSVGRefs: []midend_dto.StreamDynamicSVGRef{
			{
				SrcExpr:          &ast_domain.Identifier{Name: "src"},
				DirectoryPrefix:  midend_dto.SVGProjectDirectoryPrefix,
				HelperName:       midend_dto.SVGProjectHelperName,
				ExtraClassAttr:   ` class="star-icon"`,
				ExtraStaticAttrs: ` aria-hidden="true"`,
				StaticAttrs: []midend_dto.AttributeEntry{
					{Name: "class", Value: "star-icon"},
					{Name: "aria-hidden", Value: "true"},
				},
				DynamicAttrs: []midend_dto.StreamDynamicSVGAttr{
					{
						Name:      "p-key",
						ValueText: "r.0.",
						ValueOps: []midend_dto.StreamOp{
							{Kind: midend_dto.OpLiteral, TextOffset: 0, TextLength: 4},
							{Kind: midend_dto.OpWriteExpr, Format: midend_dto.ExprFormatInt64, Expr: &ast_domain.Identifier{Name: "idx"}},
						},
					},
				},
				HasDynamicAttrs: true,
			},
		},
		Capabilities: midend_dto.CapUsesSVGSprite,
	}

	sourceBytes, output, err := NewStreamEmitter().EmitStreamFile(
		t.Context(),
		program,
		withTestEmitters(&StreamEmitOptions{
			SVGHelperPackage: "svgcatalogue",
			Prelude: []goast.Stmt{
				defineVar("src", strLit("@/lib/icons/star-fill.svg")),
				defineVar("idx", intLit(0)),
			},
			CaptureTypes: map[string]goast.Expr{
				"src": ident("string"),
				"idx": ident("int"),
			},
			Request: generator_dto.GenerateRequest{
				PackageName: "page_stars",
				SourcePath:  "pages/stars.pk",
				ModuleName:  "my-piko-app",
			},
		}),
	)
	require.NoError(t, err)
	require.NotNil(t, output)
	assert.False(t, output.UsesArena, "dynamic SVG with dynamic p-key must not require a RenderArena")
	assert.True(t, output.EmitDirectEntry, "dynamic SVG component must unlock RenderDirect")

	source := string(sourceBytes)
	assert.Contains(t, source, "svgcatalogue.LookupSVG_project(src)")
	assert.Contains(t, source, "_pikoEC.RegisterSVGSymbol(")
	assert.NotContains(t, source, "[1]pikoruntime.SVGSymbolRef")
	assert.Contains(t, source, `_pikoBuf = append(_pikoBuf, "<svg class=\"star-icon\""...)`)
	assert.Contains(t, source, `[4:]...`)
	assert.Contains(t, source, `pikoruntime.AppendIntFast(_pikoBuf, int64(idx))`)
	assert.Contains(t, source, `pikoruntime.ResolveModulePath(src, "my-piko-app")`)
	assert.Contains(t, source, "_pikoEC.SVGHole(")
	assert.NotContains(t, source, "GetArena")
	assertFlushBarriersAroundEveryEmitCtxCall(t, sourceBytes)
}

func TestEmitStreamBody_ErrorPaths(t *testing.T) {
	t.Parallel()

	t.Run("nil program", func(t *testing.T) {
		t.Parallel()
		_, err := EmitStreamBody(t.Context(), nil, nil)
		require.ErrorIs(t, err, midend_dto.ErrNilStreamProgram)
	})

	t.Run("unknown op kind", func(t *testing.T) {
		t.Parallel()
		program := &midend_dto.StreamProgram{
			Ops: []midend_dto.StreamOp{{Kind: midend_dto.StreamOpKind(250)}},
		}
		_, err := EmitStreamBody(t.Context(), program, withTestEmitters(&StreamEmitOptions{}))
		require.ErrorIs(t, err, ErrUnknownStreamOpKind)
	})

	t.Run("unknown expr format", func(t *testing.T) {
		t.Parallel()
		program := &midend_dto.StreamProgram{
			Ops: []midend_dto.StreamOp{{Kind: midend_dto.OpWriteExpr, Format: midend_dto.StreamExprFormat(99)}},
		}
		_, err := EmitStreamBody(t.Context(), program, withTestEmitters(&StreamEmitOptions{}))
		require.ErrorIs(t, err, ErrUnknownExprFormat)
	})

	t.Run("unbalanced if", func(t *testing.T) {
		t.Parallel()
		program := &midend_dto.StreamProgram{
			Ops: []midend_dto.StreamOp{{Kind: midend_dto.OpIfBegin}},
		}
		_, err := EmitStreamBody(t.Context(), program, withTestEmitters(&StreamEmitOptions{}))
		require.ErrorIs(t, err, midend_dto.ErrUnbalancedControlFlow)
	})

	t.Run("unbalanced for", func(t *testing.T) {
		t.Parallel()
		program := &midend_dto.StreamProgram{
			Ops:      []midend_dto.StreamOp{{Kind: midend_dto.OpForBegin, MetaIndex: 0}},
			ForMetas: []midend_dto.StreamForMeta{{Iterable: &ast_domain.Identifier{Name: "xs"}}},
		}
		_, err := EmitStreamBody(t.Context(), program, withTestEmitters(&StreamEmitOptions{}))
		require.ErrorIs(t, err, midend_dto.ErrUnbalancedControlFlow)
	})

	t.Run("out of bounds meta index", func(t *testing.T) {
		t.Parallel()
		program := &midend_dto.StreamProgram{
			Ops: []midend_dto.StreamOp{{Kind: midend_dto.OpClassDynamic, MetaIndex: 4}},
		}
		_, err := EmitStreamBody(t.Context(), program, withTestEmitters(&StreamEmitOptions{}))
		require.ErrorIs(t, err, ErrOutOfBoundsMetaIndex)
	})

	t.Run("invalid let name", func(t *testing.T) {
		t.Parallel()
		program := &midend_dto.StreamProgram{
			Ops: []midend_dto.StreamOp{{Kind: midend_dto.OpLet, Name: "func"}},
		}
		_, err := EmitStreamBody(t.Context(), program, withTestEmitters(&StreamEmitOptions{}))
		require.ErrorIs(t, err, ErrInvalidLetBinding)
	})

	t.Run("invalid package name", func(t *testing.T) {
		t.Parallel()
		_, _, err := NewStreamEmitter().EmitStreamFile(
			t.Context(),
			&midend_dto.StreamProgram{},
			withTestEmitters(&StreamEmitOptions{Request: generator_dto.GenerateRequest{PackageName: "123bad"}}),
		)
		require.ErrorIs(t, err, ErrInvalidPackageName)
	})

	t.Run("invalid svg catalogue package", func(t *testing.T) {
		t.Parallel()
		_, err := EmitSVGCatalogueHelper("for", &midend_dto.SVGCatalogueSnapshot{})
		require.ErrorIs(t, err, ErrInvalidPackageName)
	})
}

func resolvedTypeAnnotation(typeExpr goast.Expr) *ast_domain.GoGeneratorAnnotation {
	return &ast_domain.GoGeneratorAnnotation{
		ResolvedType: &ast_domain.ResolvedTypeInfo{
			TypeExpression: typeExpr,
		},
	}
}

func assertFlushBarriersAroundEveryEmitCtxCall(t *testing.T, sourceBytes []byte) {
	t.Helper()

	fileAST, err := parser.ParseFile(token.NewFileSet(), "verify.go", sourceBytes, 0)
	require.NoError(t, err)

	var directBody *goast.FuncDecl
	for _, decl := range fileAST.Decls {
		fn, ok := decl.(*goast.FuncDecl)
		if !ok {
			continue
		}
		if (fn.Recv == nil && fn.Name.Name == annotator_dto.CodegenDirectBodyDeclName) ||
			(fn.Recv != nil && fn.Name.Name == methodWriteDirectBody) {
			directBody = fn
			break
		}
	}
	require.NotNil(t, directBody, "expected direct body declaration")
	require.NotEmpty(t, directBody.Body.List)

	lastStmt := directBody.Body.List[len(directBody.Body.List)-1]
	assert.True(t, isFlushBufStmt(lastStmt), "final statement of pikoDirectBody must flush ec.Buf = b")

	var checkBlock func(stmts []goast.Stmt)
	checkBlock = func(stmts []goast.Stmt) {
		for index, stmt := range stmts {
			if callsEmitCtxMethod(stmt) {
				require.Greater(t, index, 0, "ec.* call must be preceded by ec.Buf = b")
				assert.True(t, isFlushBufStmt(stmts[index-1]), "statement before ec.* call must be ec.Buf = b")

				nextIsReturn := index+1 < len(stmts) && isReturnStmt(stmts[index+1])
				if !nextIsReturn {
					require.Less(t, index+1, len(stmts), "non-returning ec.* call must be followed by b = ec.Buf")
					assert.True(t, isReloadBufStmt(stmts[index+1]), "statement after ec.* call must be b = ec.Buf")
				}
			}
			if isReturnStmt(stmt) {
				require.Greater(t, index, 0, "return must be preceded by flush barrier")
				flushed := isFlushBufStmt(stmts[index-1]) ||
					(index >= 2 && callsEmitCtxMethod(stmts[index-1]) && isFlushBufStmt(stmts[index-2]))
				assert.True(t, flushed, "return statement must be preceded by ec.Buf = b")
			}

			switch nested := stmt.(type) {
			case *goast.IfStmt:
				checkBlock(nested.Body.List)
				if elseBlock, ok := nested.Else.(*goast.BlockStmt); ok {
					checkBlock(elseBlock.List)
				} else if elseIf, ok := nested.Else.(*goast.IfStmt); ok {
					checkBlock([]goast.Stmt{elseIf})
				}
			case *goast.RangeStmt:
				checkBlock(nested.Body.List)
			case *goast.BlockStmt:
				checkBlock(nested.List)
			}
		}
	}

	checkBlock(directBody.Body.List)
}

func isFlushBufStmt(stmt goast.Stmt) bool {
	assign, ok := stmt.(*goast.AssignStmt)
	if !ok || assign.Tok != token.ASSIGN || len(assign.Lhs) != 1 || len(assign.Rhs) != 1 {
		return false
	}
	sel, ok := assign.Lhs[0].(*goast.SelectorExpr)
	if !ok {
		return false
	}
	xIdent, xOK := sel.X.(*goast.Ident)
	rhsIdent, rhsOK := assign.Rhs[0].(*goast.Ident)
	return xOK && rhsOK && xIdent.Name == defaultEmitContextVarName && sel.Sel.Name == "Buf" && rhsIdent.Name == localBufVarName
}

func isReloadBufStmt(stmt goast.Stmt) bool {
	assign, ok := stmt.(*goast.AssignStmt)
	if !ok || assign.Tok != token.ASSIGN || len(assign.Lhs) != 1 || len(assign.Rhs) != 1 {
		return false
	}
	lhsIdent, lhsOK := assign.Lhs[0].(*goast.Ident)
	sel, selOK := assign.Rhs[0].(*goast.SelectorExpr)
	if !lhsOK || !selOK {
		return false
	}
	xIdent, xOK := sel.X.(*goast.Ident)
	return xOK && lhsIdent.Name == localBufVarName && xIdent.Name == defaultEmitContextVarName && sel.Sel.Name == "Buf"
}

func isReturnStmt(stmt goast.Stmt) bool {
	_, ok := stmt.(*goast.ReturnStmt)
	return ok
}

func callsEmitCtxMethod(stmt goast.Stmt) bool {
	var call *goast.CallExpr
	var isCall bool
	switch typed := stmt.(type) {
	case *goast.ExprStmt:
		call, isCall = typed.X.(*goast.CallExpr)
	case *goast.AssignStmt:
		if len(typed.Rhs) == 1 {
			call, isCall = typed.Rhs[0].(*goast.CallExpr)
		}
	}
	if !isCall || call == nil {
		return false
	}
	sel, ok := call.Fun.(*goast.SelectorExpr)
	if !ok {
		return false
	}
	xIdent, ok := sel.X.(*goast.Ident)
	return ok && xIdent.Name == defaultEmitContextVarName
}

func TestStreamEmitter_OpLocaleHrefVariants(t *testing.T) {
	t.Parallel()

	stringAnn := resolvedTypeAnnotation(ident("string"))
	intAnn := resolvedTypeAnnotation(ident("int"))

	testCases := []struct {
		name           string
		program        *midend_dto.StreamProgram
		wantSubstrings []string
		forbid         []string
	}{
		{
			name: "static href without lang override",
			program: &midend_dto.StreamProgram{
				StaticText: "/about",
				Ops: []midend_dto.StreamOp{
					{Kind: midend_dto.OpLocaleHref, TextOffset: 0, TextLength: 6},
				},
			},
			wantSubstrings: []string{
				`ResolveLocaleHref("/about", "", false)`,
				`href=\"`,
				`AppendHTMLEscaped`,
			},
		},
		{
			name: "static href with query ampersand and lang override",
			program: &midend_dto.StreamProgram{
				StaticText: "/search?a=1&b=2",
				Ops: []midend_dto.StreamOp{
					{Kind: midend_dto.OpLocaleHref, Name: "fr", TextOffset: 0, TextLength: 15},
				},
			},
			wantSubstrings: []string{
				`ResolveLocaleHref("/search?a=1&b=2", "fr", true)`,
				`href=\"`,
			},
			forbid: []string{` fr=\"`},
		},
		{
			name: "dynamic string href without coercion",
			program: &midend_dto.StreamProgram{
				Ops: []midend_dto.StreamOp{
					{
						Kind:           midend_dto.OpLocaleHref,
						Expr:           &ast_domain.Identifier{Name: "target"},
						ExprAnnotation: stringAnn,
						Format:         midend_dto.ExprFormatEscapedString,
					},
				},
			},
			wantSubstrings: []string{
				`ResolveLocaleHref(target, "", false)`,
				`href=\"`,
			},
			forbid: []string{`ValueToString`},
		},
		{
			name: "dynamic non-string href coerces via ValueToString",
			program: &midend_dto.StreamProgram{
				Ops: []midend_dto.StreamOp{
					{
						Kind:           midend_dto.OpLocaleHref,
						Name:           "de",
						Expr:           &ast_domain.Identifier{Name: "pageNum"},
						ExprAnnotation: intAnn,
						Format:         midend_dto.ExprFormatInt64,
					},
				},
			},
			wantSubstrings: []string{
				`ResolveLocaleHref(pikoruntime.ValueToString(pageNum), "de", true)`,
				`href=\"`,
			},
			forbid: []string{` de=\"`},
		},
	}

	emitter := NewStreamEmitter()
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			output, err := emitter.EmitStreamBody(t.Context(), tc.program, withTestEmitters(&StreamEmitOptions{
				CaptureTypes: map[string]goast.Expr{
					"target":  ident("string"),
					"pageNum": ident("int"),
				},
			}))
			require.NoError(t, err)
			source := renderDeclsSource(t, output.Decls)
			for _, want := range tc.wantSubstrings {
				assert.Contains(t, source, want)
			}
			for _, forbidden := range tc.forbid {
				assert.NotContains(t, source, forbidden)
			}
		})
	}
}

func TestStreamEmitter_UserLoopVarsNamedBAndECDoNotCollide(t *testing.T) {
	t.Parallel()

	program := &midend_dto.StreamProgram{
		StaticText: "<button></button>",
		Ops: []midend_dto.StreamOp{
			{Kind: midend_dto.OpForBegin, MetaIndex: 0},
			{Kind: midend_dto.OpLiteral, TextOffset: 0, TextLength: 8},
			{Kind: midend_dto.OpWriteExpr, Format: midend_dto.ExprFormatEscapedString, Expr: &ast_domain.Identifier{Name: "b"}},
			{Kind: midend_dto.OpLiteral, TextOffset: 8, TextLength: 9},
			{Kind: midend_dto.OpForEnd},
			{Kind: midend_dto.OpForBegin, MetaIndex: 1},
			{Kind: midend_dto.OpWriteExpr, Format: midend_dto.ExprFormatEscapedString, Expr: &ast_domain.Identifier{Name: "ec"}},
			{Kind: midend_dto.OpForEnd},
		},
		ForMetas: []midend_dto.StreamForMeta{
			{Iterable: &ast_domain.Identifier{Name: "buttons"}, ItemVar: "b", StaticBodyBytes: 17},
			{Iterable: &ast_domain.Identifier{Name: "entries"}, ItemVar: "ec", StaticBodyBytes: 8},
		},
	}

	sourceBytes, _, err := NewStreamEmitter().EmitStreamFile(t.Context(), program, withTestEmitters(&StreamEmitOptions{
		Prelude: []goast.Stmt{
			defineVar("buttons", &goast.CompositeLit{Type: &goast.ArrayType{Elt: ident("string")}}),
			defineVar("entries", &goast.CompositeLit{Type: &goast.ArrayType{Elt: ident("string")}}),
		},
		CaptureTypes: map[string]goast.Expr{
			"buttons": &goast.ArrayType{Elt: ident("string")},
			"entries": &goast.ArrayType{Elt: ident("string")},
		},
		Request: generator_dto.GenerateRequest{PackageName: "page_b_ec"},
	}))
	require.NoError(t, err)
	source := string(sourceBytes)
	assert.Contains(t, source, "_pikoBuf := _pikoEC.Buf")
	assert.Contains(t, source, "for _, b := range buttons")
	assert.Contains(t, source, "for _, ec := range entries")
	assert.Contains(t, source, "AppendHTMLEscaped(_pikoBuf, b)")
	assert.Contains(t, source, "AppendHTMLEscaped(_pikoBuf, ec)")
	assert.Contains(t, source, "_pikoEC.Buf = _pikoBuf")
}

func TestStreamEmitter_ForLoopPrunesUnusedLoopVariables(t *testing.T) {
	t.Parallel()

	program := &midend_dto.StreamProgram{
		StaticText: "<li>x</li>",
		Ops: []midend_dto.StreamOp{
			{Kind: midend_dto.OpForBegin, MetaIndex: 0},
			{Kind: midend_dto.OpLiteral, TextOffset: 0, TextLength: 10},
			{Kind: midend_dto.OpForEnd},
			{Kind: midend_dto.OpForBegin, MetaIndex: 1},
			{Kind: midend_dto.OpWriteExpr, Format: midend_dto.ExprFormatInt64, Expr: &ast_domain.Identifier{Name: "onlyIdx"}},
			{Kind: midend_dto.OpForEnd},
			{Kind: midend_dto.OpForBegin, MetaIndex: 2},
			{Kind: midend_dto.OpLiteral, TextOffset: 0, TextLength: 10},
			{Kind: midend_dto.OpForEnd},
			{Kind: midend_dto.OpForBegin, MetaIndex: 3},
			{Kind: midend_dto.OpWriteExpr, Format: midend_dto.ExprFormatEscapedString, Expr: &ast_domain.Identifier{Name: "val"}},
			{Kind: midend_dto.OpForEnd},
		},
		ForMetas: []midend_dto.StreamForMeta{
			{Iterable: &ast_domain.Identifier{Name: "items"}, IndexVar: "unusedIdx", ItemVar: "unusedItem"},
			{Iterable: &ast_domain.Identifier{Name: "items"}, IndexVar: "onlyIdx", ItemVar: "deadItem"},
			{Iterable: &ast_domain.Identifier{Name: "count"}, IndexVar: "deadI", ItemVar: "deadN", IsIntRange: true},
			{
				Iterable:           &ast_domain.Identifier{Name: "labels"},
				IterableAnnotation: resolvedTypeAnnotation(&goast.MapType{Key: ident("string"), Value: ident("string")}),
				IndexVar:           "deadKey",
				ItemVar:            "val",
				IsMap:              true,
			},
		},
	}

	sourceBytes, _, err := NewStreamEmitter().EmitStreamFile(t.Context(), program, withTestEmitters(&StreamEmitOptions{
		Prelude: []goast.Stmt{
			defineVar("items", ident("nil")),
			defineVar("count", intLit(3)),
			defineVar("labels", ident("nil")),
		},
		CaptureTypes: map[string]goast.Expr{
			"items":  &goast.ArrayType{Elt: ident("string")},
			"count":  ident("int"),
			"labels": &goast.MapType{Key: ident("string"), Value: ident("string")},
		},
		Request: generator_dto.GenerateRequest{PackageName: "page_unused_loop_vars"},
	}))
	require.NoError(t, err)
	source := string(sourceBytes)
	assert.Contains(t, source, "for range items")
	assert.Contains(t, source, "for onlyIdx := range items")
	assert.Contains(t, source, "for range count")
	assert.NotContains(t, source, "unusedIdx")
	assert.NotContains(t, source, "unusedItem")
	assert.NotContains(t, source, "deadItem")
	assert.NotContains(t, source, "deadI")
	assert.NotContains(t, source, "deadN")
	assert.NotContains(t, source, "deadKey")
}
