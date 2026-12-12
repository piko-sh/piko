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
	"context"
	goast "go/ast"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/generator/generator_dto"
	"piko.sh/piko/internal/midend/midend_dto"
)

func TestEmitFoldedStyleDeclarations_NoMapAllocation(t *testing.T) {
	t.Parallel()

	t.Run("dynamic and static declarations lower straight into b", func(t *testing.T) {
		t.Parallel()

		program := &midend_dto.StreamProgram{
			Ops: []midend_dto.StreamOp{
				{Kind: midend_dto.OpStyleDynamic, MetaIndex: 0},
				{Kind: midend_dto.OpStyleDynamic, MetaIndex: 1},
				{Kind: midend_dto.OpStyleDynamic, MetaIndex: 2},
				{Kind: midend_dto.OpStyleDynamic, MetaIndex: 3},
			},
			AttrMetas: []midend_dto.StreamAttrMeta{
				{
					Name: "style",
					StyleDeclarations: &midend_dto.StyleDeclarations{
						Declarations: []midend_dto.StyleDeclaration{
							{Property: "background-color", Value: &ast_domain.Identifier{Name: "bg"}},
							{Property: "color", Value: &ast_domain.StringLiteral{Value: "red"}},
							{Property: "padding", Value: &ast_domain.StringLiteral{Value: "8px"}},
							{Property: "ignored", Value: &ast_domain.StringLiteral{Value: "   "}},
						},
					},
				},
				{
					Name: "style",
					StyleDeclarations: &midend_dto.StyleDeclarations{
						Declarations: []midend_dto.StyleDeclaration{
							{Property: "color", Value: &ast_domain.Identifier{Name: "fg"}},
						},
					},
					ShowExpr: &ast_domain.Identifier{Name: "visible"},
				},
				{
					Name: "style",
					StyleDeclarations: &midend_dto.StyleDeclarations{
						Declarations: []midend_dto.StyleDeclaration{},
					},
					ShowExpr: &ast_domain.Identifier{Name: "visible"},
				},
				{
					Name: "style",
					StyleDeclarations: &midend_dto.StyleDeclarations{
						Declarations: []midend_dto.StyleDeclaration{
							{Property: "color", Value: &ast_domain.Identifier{Name: "fg"}},
						},
					},
				},
			},
		}

		sourceBytes, _, err := NewStreamEmitter().EmitStreamFile(
			t.Context(),
			program,
			withTestEmitters(&StreamEmitOptions{
				Prelude: []goast.Stmt{
					defineVar("bg", strLit("#fff")),
					defineVar("fg", strLit("#000")),
					defineVar("visible", ident("true")),
				},
				CaptureTypes: map[string]goast.Expr{
					"bg":      ident("string"),
					"fg":      ident("string"),
					"visible": ident("bool"),
				},
				Request: generator_dto.GenerateRequest{PackageName: "page_folded_styles"},
			}),
		)
		require.NoError(t, err)
		source := string(sourceBytes)
		assert.NotContains(t, source, "map[string]string{", "folded styles must not allocate a map literal")
		assert.NotContains(t, source, "StylesFromStringMap", "folded styles must stream directly into b")
		assert.Contains(t, source, "strings.TrimSpace(bg)")
		assert.Contains(t, source, `pikoruntime.AppendHTMLEscaped(_pikoBuf,`)
		assert.Contains(t, source, `color:red;`)
		assert.Contains(t, source, `padding:8px;`)
		assert.Contains(t, source, hiddenStyleRule)
	})
}

func TestEmitOps_LoopGrowCapAndDefaultExprAndPartialProps(t *testing.T) {
	t.Parallel()

	t.Run("skips guarded loop grow when staticBytes exceeds maxLoopPreGrowBytes", func(t *testing.T) {
		t.Parallel()

		program := &midend_dto.StreamProgram{
			Ops: []midend_dto.StreamOp{
				{Kind: midend_dto.OpForBegin, MetaIndex: 0},
				{Kind: midend_dto.OpForEnd},
			},
			ForMetas: []midend_dto.StreamForMeta{
				{
					Iterable:        &ast_domain.Identifier{Name: "items"},
					ItemVar:         "_",
					StaticBodyBytes: maxLoopPreGrowBytes + 1,
				},
			},
		}
		sourceBytes, _, err := NewStreamEmitter().EmitStreamFile(
			t.Context(),
			program,
			withTestEmitters(&StreamEmitOptions{
				Prelude:      []goast.Stmt{defineVar("items", ident("nil"))},
				CaptureTypes: map[string]goast.Expr{"items": &goast.ArrayType{Elt: ident("string")}},
				Request:      generator_dto.GenerateRequest{PackageName: "page_loop_cap"},
			}),
		)
		require.NoError(t, err)
		assert.NotContains(t, string(sourceBytes), "slices.Grow")

		state := newStreamEmitState(program, withTestEmitters(&StreamEmitOptions{}), defaultEmitContextVarName)
		assert.Nil(t, state.buildGuardedLoopGrow(ident("n"), 0))
		assert.Nil(t, state.buildGuardedLoopGrow(ident("n"), maxLoopPreGrowBytes+1))
	})

	t.Run("default expression emitter and partial props builder", func(t *testing.T) {
		t.Parallel()

		passedExpr := &ast_domain.BinaryExpression{
			Left: &ast_domain.UnaryExpression{
				Operator: "!",
				Right:    &ast_domain.BooleanLiteral{Value: false},
			},
			Operator: "&&",
			Right: &ast_domain.BinaryExpression{
				Left:     &ast_domain.IntegerLiteral{Value: 1},
				Operator: "<=",
				Right:    &ast_domain.FloatLiteral{Value: 2.5},
			},
		}
		memberExpr := &ast_domain.MemberExpression{
			Base:     &ast_domain.Identifier{Name: "cfg"},
			Property: &ast_domain.Identifier{Name: "Title"},
		}
		callExpr := &ast_domain.CallExpression{
			Callee: &ast_domain.Identifier{Name: "format"},
			Args:   []ast_domain.Expression{&ast_domain.StringLiteral{Value: "ok"}, &ast_domain.NilLiteral{}},
		}

		program := &midend_dto.StreamProgram{
			Ops: []midend_dto.StreamOp{
				{Kind: midend_dto.OpPartialCall, MetaIndex: 0},
			},
			PartialCalls: []midend_dto.StreamPartialCallMeta{
				{
					Component: &annotator_dto.VirtualComponent{
						HashedName: "partial_box",
						Source: &annotator_dto.ParsedComponent{
							Script: &annotator_dto.ParsedScript{PropsTypeExpression: ident("BoxProps")},
						},
					},
					Invocation: &annotator_dto.PartialInvocation{
						PartialHashedName: "partial_box",
						InvokerHashedName: "page_main",
						InvocationKey:     "p1",
						PassedProps: map[string]ast_domain.PropValue{
							"is-ready": {Expression: passedExpr},
							"heading":  {Expression: memberExpr, GoFieldName: "Heading"},
							"label":    {Expression: callExpr},
						},
					},
					InvocationKey:    "p1",
					RunsInBody:       true,
					ReturnsEmptyMeta: true,
					ReturnsNilError:  true,
				},
			},
		}

		output, err := NewStreamEmitter().EmitStreamBody(t.Context(), program, withTestEmitters(&StreamEmitOptions{
			Prelude: []goast.Stmt{
				defineVar("cfg", ident("nil")),
			},
			CaptureTypes: map[string]goast.Expr{
				"cfg": ident("any"),
			},
		}))
		require.NoError(t, err)
		require.NotNil(t, output)
		assert.Equal(t, "IsReady", annotator_dto.ExportedPropFieldName("is-ready"))
		assert.Equal(t, "UserName", annotator_dto.ExportedPropFieldName("user_name"))
		assert.Equal(t, "", annotator_dto.ExportedPropFieldName("---"))
	})

	t.Run("cold outline rejects non-struct qualified composite literal with free key", func(t *testing.T) {
		t.Parallel()

		program := &midend_dto.StreamProgram{
			Ops: []midend_dto.StreamOp{
				{Kind: midend_dto.OpTreeHole, Node: &ast_domain.TemplateNode{NodeType: ast_domain.NodeElement, TagName: "piko:widget"}},
			},
			HoleCount:    1,
			Capabilities: midend_dto.CapNeedsArena,
		}

		islandWithQualifiedMap := func(
			_ context.Context,
			_ *ast_domain.TemplateNode,
			arenaVar *goast.Ident,
		) (goast.Expr, []goast.Stmt, []*ast_domain.Diagnostic) {
			sliceVar := ident("_holeSlice")
			mapVar := ident("_m")
			prep := []goast.Stmt{
				defineVar(sliceVar.Name, &goast.CallExpr{
					Fun:  &goast.SelectorExpr{X: arenaVar, Sel: ident("GetRootNodesSlice")},
					Args: []goast.Expr{intLit(1)},
				}),
				defineVar(mapVar.Name, &goast.CompositeLit{
					Type: &goast.SelectorExpr{X: ident(runtimePackageQualifier), Sel: ident("CustomMapType")},
					Elts: []goast.Expr{
						&goast.KeyValueExpr{Key: ident("secretKey"), Value: strLit("v")},
					},
				}),
				assignBlank(mapVar),
			}
			return sliceVar, prep, nil
		}

		output, err := NewStreamEmitter().EmitStreamBody(
			t.Context(),
			program,
			withTestEmitters(&StreamEmitOptions{
				IslandEmitter: islandWithQualifiedMap,
				Prelude:       []goast.Stmt{defineVar("secretKey", strLit("k"))},
				CaptureTypes:  map[string]goast.Expr{"secretKey": ident("string")},
				Request:       generator_dto.GenerateRequest{PackageName: "page_qual_map"},
			}),
		)
		require.NoError(t, err)
		for _, decl := range output.Decls {
			if fn, ok := decl.(*goast.FuncDecl); ok {
				assert.NotContains(t, fn.Name.Name, coldHoleFuncPrefix, "unknown qualified composite type must not be outlined")
			}
		}

		islandWithKnownStruct := func(
			_ context.Context,
			_ *ast_domain.TemplateNode,
			arenaVar *goast.Ident,
		) (goast.Expr, []goast.Stmt, []*ast_domain.Diagnostic) {
			sliceVar := ident("_holeSlice")
			attrVar := ident("_a")
			prep := []goast.Stmt{
				defineVar(sliceVar.Name, &goast.CallExpr{
					Fun:  &goast.SelectorExpr{X: arenaVar, Sel: ident("GetRootNodesSlice")},
					Args: []goast.Expr{intLit(1)},
				}),
				defineVar(attrVar.Name, &goast.CompositeLit{
					Type: runtimeSelector("HTMLAttribute"),
					Elts: []goast.Expr{
						&goast.KeyValueExpr{Key: ident("Name"), Value: strLit("id")},
						&goast.KeyValueExpr{Key: ident("Value"), Value: strLit("x")},
					},
				}),
				assignBlank(attrVar),
			}
			return sliceVar, prep, nil
		}

		output2, err := NewStreamEmitter().EmitStreamBody(
			t.Context(),
			program,
			withTestEmitters(&StreamEmitOptions{
				IslandEmitter: islandWithKnownStruct,
				Request:       generator_dto.GenerateRequest{PackageName: "page_known_struct"},
			}),
		)
		require.NoError(t, err)
		foundColdHole := false
		for _, decl := range output2.Decls {
			if fn, ok := decl.(*goast.FuncDecl); ok && fn.Name.Name == coldHoleFuncPrefix+"1" {
				foundColdHole = true
			}
		}
		assert.True(t, foundColdHole, "known runtime struct literal should outline cleanly")
	})
}

func TestEmitStreamBody_RequiresTheExpressionAndIslandEmitters(t *testing.T) {
	t.Parallel()

	program := &midend_dto.StreamProgram{Ops: []midend_dto.StreamOp{{Kind: midend_dto.OpWriteExpr, Format: midend_dto.ExprFormatAny, Expr: &ast_domain.Identifier{Name: "x"}}}}

	_, nilOptionsErr := NewStreamEmitter().EmitStreamBody(t.Context(), program, nil)
	require.ErrorIs(t, nilOptionsErr, ErrMissingExprEmitter)

	_, missingExprErr := NewStreamEmitter().EmitStreamBody(t.Context(), program, &StreamEmitOptions{IslandEmitter: testIslandEmitter})
	require.ErrorIs(t, missingExprErr, ErrMissingExprEmitter)

	_, missingIslandErr := NewStreamEmitter().EmitStreamBody(t.Context(), program, &StreamEmitOptions{ExprEmitter: testExprEmitter})
	require.ErrorIs(t, missingIslandErr, ErrMissingIslandEmitter)
}

func TestEmitStreamBody_ReportsExpressionEmitterDiagnostics(t *testing.T) {
	t.Parallel()

	badExpr := &ast_domain.BinaryExpression{
		Left:     &ast_domain.Identifier{Name: "a"},
		Operator: ast_domain.OpCoalesce,
		Right:    &ast_domain.Identifier{Name: "b"},
	}
	program := &midend_dto.StreamProgram{
		Ops: []midend_dto.StreamOp{{Kind: midend_dto.OpWriteExpr, Format: midend_dto.ExprFormatAny, Expr: badExpr}},
	}

	output, err := NewStreamEmitter().EmitStreamBody(t.Context(), program, withTestEmitters(&StreamEmitOptions{
		Request: generator_dto.GenerateRequest{PackageName: "page_bad_op"},
	}))

	require.NoError(t, err)
	require.Len(t, output.Diagnostics, 1)
	assert.Contains(t, output.Diagnostics[0].Message, errTestUnsupportedOperator.Error())
}

func TestEmitAttrs_DynamicStringClassAndPShowStyleParity(t *testing.T) {
	t.Parallel()

	program := &midend_dto.StreamProgram{
		Ops: []midend_dto.StreamOp{
			{
				Kind:           midend_dto.OpClassDynamic,
				MetaIndex:      0,
				Expr:           &ast_domain.Identifier{Name: "dynClass"},
				ExprAnnotation: resolvedTypeAnnotation(ident("string")),
			},
			{
				Kind:           midend_dto.OpClassDynamic,
				MetaIndex:      1,
				Expr:           &ast_domain.Identifier{Name: "dynClass"},
				ExprAnnotation: resolvedTypeAnnotation(ident("string")),
			},
			{
				Kind:           midend_dto.OpStyleDynamic,
				MetaIndex:      2,
				Expr:           &ast_domain.Identifier{Name: "dynStyle"},
				ExprAnnotation: resolvedTypeAnnotation(ident("string")),
			},
		},
		AttrMetas: []midend_dto.StreamAttrMeta{
			{Name: "class"},
			{Name: "class", StaticValue: "btn"},
			{Name: "style", ShowExpr: &ast_domain.Identifier{Name: "visible"}},
		},
	}

	sourceBytes, _, err := NewStreamEmitter().EmitStreamFile(
		t.Context(),
		program,
		withTestEmitters(&StreamEmitOptions{
			Prelude: []goast.Stmt{
				defineVar("dynClass", strLit("  active btn  ")),
				defineVar("dynStyle", strLit("z-index:1;")),
				defineVar("visible", ident("false")),
			},
			CaptureTypes: map[string]goast.Expr{
				"dynClass": ident("string"),
				"dynStyle": ident("string"),
				"visible":  ident("bool"),
			},
			Request: generator_dto.GenerateRequest{PackageName: "page_attr_parity"},
		}),
	)
	require.NoError(t, err)
	source := string(sourceBytes)
	assert.Contains(t, source, "pikoruntime.AppendClassAttrFromString(_pikoBuf, dynClass)")
	assert.Contains(t, source, `pikoruntime.AppendMergedClassAttrStrings(_pikoBuf, "btn", dynClass)`)
	assert.NotContains(t, source, `MergeStyles`, "p-show with dynamic style must append display:none !important; without re-sorting via MergeStyles")
	assert.Contains(t, source, hiddenStyleRule)
}

func TestStreamEmitter_BareIdentifierEventPassesImplicitEventArg(t *testing.T) {
	t.Parallel()

	program := &midend_dto.StreamProgram{
		Ops: []midend_dto.StreamOp{
			{Kind: midend_dto.OpEventAttrDynamic, MetaIndex: 0},
		},
		AttrMetas: []midend_dto.StreamAttrMeta{
			{
				Name: "p-on:click",
				EventDirective: &ast_domain.Directive{
					Type:       ast_domain.DirectiveOn,
					Arg:        "click",
					Expression: &ast_domain.Identifier{Name: "handleBare"},
				},
			},
		},
	}

	sourceBytes, _, err := NewStreamEmitter().EmitStreamFile(
		t.Context(),
		program,
		withTestEmitters(&StreamEmitOptions{
			Request: generator_dto.GenerateRequest{PackageName: "page_bare_event"},
		}),
	)
	require.NoError(t, err)
	source := string(sourceBytes)
	assert.Contains(t, source, `pikoruntime.EncodeActionPayloadBytes1("handleBare", pikoruntime.ActionArgument{Type: "e"})`)
}

func TestEmitBoolAttr_WritesTheTreeTargetsEmptyValueMarkup(t *testing.T) {
	t.Parallel()

	program := &midend_dto.StreamProgram{
		Ops: []midend_dto.StreamOp{
			{
				Kind:           midend_dto.OpBoolAttr,
				Name:           "data-flag",
				Expr:           &ast_domain.Identifier{Name: "flag"},
				ExprAnnotation: resolvedTypeAnnotation(ident("bool")),
			},
		},
	}

	sourceBytes, _, err := NewStreamEmitter().EmitStreamFile(
		t.Context(),
		program,
		withTestEmitters(&StreamEmitOptions{
			Prelude:      []goast.Stmt{defineVar("flag", ident("true"))},
			CaptureTypes: map[string]goast.Expr{"flag": ident("bool")},
			Request:      generator_dto.GenerateRequest{PackageName: "page_bool_attr"},
		}),
	)
	require.NoError(t, err)

	treeMarkup := string(ast_domain.AppendElementAttributes(nil, []ast_domain.HTMLAttribute{{Name: "data-flag", Value: ""}}, nil, nil, false))
	assert.Contains(t, string(sourceBytes), strconv.Quote(treeMarkup), "a true boolean binding must render the bytes the tree target writes for it")
}
