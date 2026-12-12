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

package streamir_test

import (
	"context"
	"errors"
	goast "go/ast"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/midend/midend_domain/streamir"
	"piko.sh/piko/internal/midend/midend_domain/verify"
	"piko.sh/piko/internal/midend/midend_dto"
)

func mustLowerVerified(t *testing.T, input streamir.LowerInput) *midend_dto.StreamProgram {
	t.Helper()

	program, err := streamir.Lower(t.Context(), streamir.PlannedLowerInput(t, input))
	require.NoError(t, err)
	require.NotNil(t, program)
	require.NoError(t, verify.VerifyStream(program))
	return program
}

func typedIdent(name, canonicalType string) *ast_domain.Identifier {
	return &ast_domain.Identifier{
		Name: name,
		GoAnnotations: &ast_domain.GoGeneratorAnnotation{
			ResolvedType: &ast_domain.ResolvedTypeInfo{
				CanonicalTypeString: canonicalType,
			},
		},
	}
}

func TestLower_ElementsVoidSelfClosingAndCoalescing(t *testing.T) {
	t.Parallel()

	inputNode := ast_domain.NewElementNode("input", []ast_domain.HTMLAttribute{{Name: "type", Value: "text"}}, nil)
	pathNode := ast_domain.NewElementNode("path", []ast_domain.HTMLAttribute{{Name: "d", Value: "M0 0"}}, nil)
	rawNode := &ast_domain.TemplateNode{NodeType: ast_domain.NodeRawHTML, TextContent: "<b>raw</b>"}
	prerendered := ast_domain.NewElementNode("footer", nil, nil)
	prerendered.PrerenderedHTML = []byte("<footer>pre</footer>")

	wrapper := ast_domain.NewElementNode(
		"div",
		[]ast_domain.HTMLAttribute{{Name: "class", Value: "card"}},
		[]*ast_domain.TemplateNode{
			ast_domain.NewTextNode("hello &amp; "),
			inputNode,
			pathNode,
			rawNode,
			prerendered,
		},
	)

	program := mustLowerVerified(t, streamir.LowerInput{
		Template: &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{wrapper}},
	})

	assert.True(t, program.IsPureStream())
	assert.Len(t, program.Ops, 1, "all adjacent static markup must coalesce into one OpLiteral")
	assert.Equal(t, midend_dto.OpLiteral, program.Ops[0].Kind)
	want := `<div class="card">hello &amp; <input type="text" /><path d="M0 0" /><b>raw</b><footer>pre</footer></div>`
	assert.Equal(t, want, program.LiteralText(program.Ops[0]))
	assert.Equal(t, len(want), program.BufferHint.StaticRootBytes)
	assert.Equal(t, len(want), program.BufferHint.MaxEstimatedBytes)
}

func TestLower_DynamicAttributesKeyClassStyleEventCSRFAndModel(t *testing.T) {
	t.Parallel()

	element := ast_domain.NewElementNode("input", []ast_domain.HTMLAttribute{{Name: "id", Value: "field"}}, nil)
	element.Key = &ast_domain.TemplateLiteral{
		Parts: []ast_domain.TemplateLiteralPart{
			{IsLiteral: true, Literal: "row-"},
			{IsLiteral: false, Expression: typedIdent("id", "int64")},
			{IsLiteral: true, Literal: "-"},
			{IsLiteral: false, Expression: typedIdent("slug", "string")},
			{IsLiteral: true, Literal: "-"},
			{IsLiteral: false, Expression: typedIdent("ratio", "float64")},
			{IsLiteral: true, Literal: "-"},
			{IsLiteral: false, Expression: typedIdent("flag", "bool")},
			{IsLiteral: true, Literal: "-"},
			{IsLiteral: false, Expression: typedIdent("uval", "uint")},
			{IsLiteral: true, Literal: "-"},
			{IsLiteral: false, Expression: typedIdent("unknown", "")},
		},
	}
	element.SetDynamicAttributes([]ast_domain.DynamicAttribute{
		{Name: "disabled", Expression: typedIdent("isDisabled", "bool")},
		{Name: "title", Expression: typedIdent("label", "string")},
	})
	element.SetDirective(ast_domain.DirectiveClass, &ast_domain.Directive{
		Type: ast_domain.DirectiveClass,
		Expression: &midend_dto.ClassParts{
			Static: "base",
			Parts:  []midend_dto.ClassPart{{Class: "active", Condition: typedIdent("active", "bool")}},
		},
	})
	element.SetDirective(ast_domain.DirectiveStyle, &ast_domain.Directive{
		Type: ast_domain.DirectiveStyle,
		Expression: &midend_dto.StyleDeclarations{
			Declarations: []midend_dto.StyleDeclaration{{Property: "color", Value: typedIdent("colour", "string")}},
		},
	})
	element.SetDirective(ast_domain.DirectiveShow, &ast_domain.Directive{
		Type:       ast_domain.DirectiveShow,
		Expression: typedIdent("visible", "bool"),
	})
	element.SetDirective(ast_domain.DirectiveModel, &ast_domain.Directive{
		Type:       ast_domain.DirectiveModel,
		Expression: typedIdent("formVal", "string"),
	})
	element.SetOnEvents(map[string][]ast_domain.Directive{
		"click": {{
			Type:       ast_domain.DirectiveOn,
			Modifier:   "action",
			Expression: typedIdent("saveAction", "string"),
		}},
	})
	element.GoAnnotations = &ast_domain.GoGeneratorAnnotation{NeedsCSRF: true}

	program := mustLowerVerified(t, streamir.LowerInput{
		Template: &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{element}},
	})

	assert.True(t, program.IsPureStream())
	assert.True(t, program.HasCapability(midend_dto.CapNeedsCSRF))

	kinds := make([]midend_dto.StreamOpKind, 0, len(program.Ops))
	var keyFormats []midend_dto.StreamExprFormat
	for _, op := range program.Ops {
		kinds = append(kinds, op.Kind)
		if op.Kind == midend_dto.OpWriteExpr {
			keyFormats = append(keyFormats, op.Format)
		}
	}

	assert.Contains(t, kinds, midend_dto.OpLet)
	assert.Contains(t, kinds, midend_dto.OpBoolAttr)
	assert.Contains(t, kinds, midend_dto.OpCSRFAttrs)
	assert.Contains(t, kinds, midend_dto.OpClassDynamic)
	assert.Contains(t, kinds, midend_dto.OpStyleDynamic)
	assert.Contains(t, kinds, midend_dto.OpEventAttrDynamic)

	assert.Equal(t, []midend_dto.StreamExprFormat{
		midend_dto.ExprFormatInt64,
		midend_dto.ExprFormatFNVString,
		midend_dto.ExprFormatFNVFloat64,
		midend_dto.ExprFormatBool,
		midend_dto.ExprFormatUint64,
		midend_dto.ExprFormatFNVAny,
		midend_dto.ExprFormatEscapedString,
	}, keyFormats)

	require.Len(t, program.AttrMetas, 3)
	assert.NotNil(t, program.AttrMetas[0].ClassParts)
	assert.Equal(t, "base", program.AttrMetas[0].StaticValue)
	assert.NotNil(t, program.AttrMetas[1].StyleDeclarations)
	assert.NotNil(t, program.AttrMetas[1].ShowExpr)
	assert.Equal(t, "p-on:click", program.AttrMetas[2].Name)
	assert.NotNil(t, program.AttrMetas[2].EventDirective)
}

func TestLower_RichTextPTextPHTMLAndComments(t *testing.T) {
	t.Parallel()

	richText := &ast_domain.TemplateNode{NodeType: ast_domain.NodeText}
	richText.SetRichText([]ast_domain.TextPart{
		{IsLiteral: true, Literal: "Count: "},
		{IsLiteral: false, Expression: typedIdent("count", "int")},
		{IsLiteral: true, Literal: ", U: "},
		{IsLiteral: false, Expression: typedIdent("u", "uint64")},
		{IsLiteral: true, Literal: ", F: "},
		{IsLiteral: false, Expression: typedIdent("f", "float64")},
		{IsLiteral: true, Literal: ", B: "},
		{IsLiteral: false, Expression: typedIdent("b", "bool")},
		{IsLiteral: true, Literal: ", S: "},
		{IsLiteral: false, Expression: typedIdent("s", "string")},
		{IsLiteral: true, Literal: ", A: "},
		{IsLiteral: false, Expression: typedIdent("a", "any")},
	})

	pTextEl := ast_domain.NewElementNode("span", nil, []*ast_domain.TemplateNode{ast_domain.NewTextNode("ignored")})
	pTextEl.SetDirective(ast_domain.DirectiveText, &ast_domain.Directive{
		Type:       ast_domain.DirectiveText,
		Expression: typedIdent("msg", "string"),
	})

	pHTMLEl := ast_domain.NewElementNode("div", nil, []*ast_domain.TemplateNode{ast_domain.NewTextNode("ignored")})
	pHTMLEl.SetDirective(ast_domain.DirectiveHTML, &ast_domain.Directive{
		Type:       ast_domain.DirectiveHTML,
		Expression: typedIdent("trusted", "string"),
	})

	comment := &ast_domain.TemplateNode{NodeType: ast_domain.NodeComment, TextContent: " note "}

	template := &ast_domain.TemplateAST{
		RootNodes: []*ast_domain.TemplateNode{richText, pTextEl, pHTMLEl, comment},
	}

	program := mustLowerVerified(t, streamir.LowerInput{Template: template})
	assert.True(t, program.HasCapability(midend_dto.CapHasComments))
	assert.True(t, program.IsPureStream())

	var formats []midend_dto.StreamExprFormat
	var commentText string
	for _, op := range program.Ops {
		if op.Kind == midend_dto.OpWriteExpr {
			formats = append(formats, op.Format)
		}
		if op.Kind == midend_dto.OpComment {
			commentText = program.LiteralText(op)
		}
	}
	assert.Equal(t, []midend_dto.StreamExprFormat{
		midend_dto.ExprFormatInt64,
		midend_dto.ExprFormatUint64,
		midend_dto.ExprFormatFloat64,
		midend_dto.ExprFormatBool,
		midend_dto.ExprFormatEscapedString,
		midend_dto.ExprFormatAny,
		midend_dto.ExprFormatEscapedString,
		midend_dto.ExprFormatRawString,
	}, formats)
	assert.Equal(t, " note ", commentText)
	assert.NotContains(t, program.StaticText, "ignored")

	stripped := mustLowerVerified(t, streamir.LowerInput{
		Template: template,
		Policy:   midend_dto.Policy{StripHTMLComments: true},
	})
	assert.False(t, stripped.HasCapability(midend_dto.CapHasComments))
}

func TestLower_IfChainsWithTriviaAndForLoops(t *testing.T) {
	t.Parallel()

	ifNode := ast_domain.NewElementNode("p", nil, []*ast_domain.TemplateNode{ast_domain.NewTextNode("one")})
	ifNode.SetDirective(ast_domain.DirectiveIf, &ast_domain.Directive{
		Type:       ast_domain.DirectiveIf,
		Expression: typedIdent("a", "bool"),
		ChainID:    1,
	})
	trivia := ast_domain.NewTextNode("\n  ")
	elseIfNode := ast_domain.NewElementNode("p", nil, []*ast_domain.TemplateNode{ast_domain.NewTextNode("two")})
	elseIfNode.SetDirective(ast_domain.DirectiveElseIf, &ast_domain.Directive{
		Type:       ast_domain.DirectiveElseIf,
		Expression: typedIdent("b", "bool"),
		ChainID:    1,
	})
	elseNode := ast_domain.NewElementNode("p", nil, []*ast_domain.TemplateNode{ast_domain.NewTextNode("three")})
	elseNode.SetDirective(ast_domain.DirectiveElse, &ast_domain.Directive{
		Type:    ast_domain.DirectiveElse,
		ChainID: 1,
	})
	trailing := ast_domain.NewTextNode("\n")

	loopItem := ast_domain.NewElementNode("li", nil, []*ast_domain.TemplateNode{
		func() *ast_domain.TemplateNode {
			text := &ast_domain.TemplateNode{NodeType: ast_domain.NodeText}
			text.SetRichText([]ast_domain.TextPart{{IsLiteral: false, Expression: typedIdent("item", "string")}})
			return text
		}(),
	})
	loopItem.SetDirective(ast_domain.DirectiveFor, &ast_domain.Directive{
		Type: ast_domain.DirectiveFor,
		Expression: &ast_domain.ForInExpression{
			IndexVariable: &ast_domain.Identifier{Name: "idx"},
			ItemVariable:  &ast_domain.Identifier{Name: "item"},
			Collection:    typedIdent("items", "map[string]string"),
		},
	})
	loopItem.SetDirective(ast_domain.DirectiveIf, &ast_domain.Directive{
		Type:       ast_domain.DirectiveIf,
		Expression: typedIdent("showItem", "bool"),
	})

	intLoop := ast_domain.NewElementNode("hr", nil, nil)
	intLoop.SetDirective(ast_domain.DirectiveFor, &ast_domain.Directive{
		Type: ast_domain.DirectiveFor,
		Expression: &ast_domain.ForInExpression{
			ItemVariable: &ast_domain.Identifier{Name: "n"},
			Collection:   &ast_domain.IntegerLiteral{Value: 5},
		},
	})

	program := mustLowerVerified(t, streamir.LowerInput{
		Template: &ast_domain.TemplateAST{
			RootNodes: []*ast_domain.TemplateNode{ifNode, trivia, elseIfNode, elseNode, trailing, loopItem, intLoop},
		},
	})

	assert.True(t, program.IsPureStream())
	require.Len(t, program.ForMetas, 2)

	assert.True(t, program.ForMetas[0].IsMap)
	assert.False(t, program.ForMetas[0].IsIntRange)
	assert.True(t, program.ForMetas[0].HasIndex)
	assert.Equal(t, "item", program.ForMetas[0].ItemVar)
	assert.Empty(t, program.ForMetas[0].IndexVar)
	assert.Equal(t, 0, program.ForMetas[0].StaticBodyBytes, "guarded body inside p-if has 0 unconditional static bytes")

	assert.True(t, program.ForMetas[1].IsIntRange)
	assert.False(t, program.ForMetas[1].IsMap)
	assert.False(t, program.ForMetas[1].HasIndex)
	assert.Equal(t, 6, program.ForMetas[1].StaticBodyBytes)

	for index, op := range program.Ops {
		switch op.Kind {
		case midend_dto.OpIfBegin:
			assert.Equal(t, midend_dto.OpIfEnd, program.Ops[op.MatchIndex].Kind)
			assert.Equal(t, uint32(index), program.Ops[op.MatchIndex].MatchIndex)
		case midend_dto.OpForBegin:
			assert.Equal(t, midend_dto.OpForEnd, program.Ops[op.MatchIndex].Kind)
			assert.Equal(t, uint32(index), program.Ops[op.MatchIndex].MatchIndex)
		default:
		}
	}
}

func TestLower_FragmentsInheritedAttributesAndPartials(t *testing.T) {
	t.Parallel()

	childEl := ast_domain.NewElementNode("div", []ast_domain.HTMLAttribute{{Name: "class", Value: "inner"}}, nil)
	fragment := &ast_domain.TemplateNode{
		NodeType:   ast_domain.NodeFragment,
		Attributes: []ast_domain.HTMLAttribute{{Name: "partial", Value: "card_hash"}, {Name: "class", Value: "ignored"}},
		Children:   []*ast_domain.TemplateNode{childEl},
		GoAnnotations: &ast_domain.GoGeneratorAnnotation{
			PartialInfo: &ast_domain.PartialInvocationInfo{
				InvocationKey:      "card_1",
				PartialPackageName: "card_hash",
			},
		},
	}

	guardedChild := ast_domain.NewElementNode("section", nil, nil)
	guardedChild.GoAnnotations = &ast_domain.GoGeneratorAnnotation{
		PartialInfo: &ast_domain.PartialInvocationInfo{
			InvocationKey:      "guarded_1",
			PartialPackageName: "badge_hash",
		},
	}
	guardedChild.SetDirective(ast_domain.DirectiveIf, &ast_domain.Directive{
		Type:       ast_domain.DirectiveIf,
		Expression: typedIdent("showBadge", "bool"),
		ChainID:    1,
	})

	inv1 := &annotator_dto.PartialInvocation{InvocationKey: "card_1", PartialHashedName: "card_hash"}
	inv2 := &annotator_dto.PartialInvocation{InvocationKey: "guarded_1", PartialHashedName: "badge_hash"}

	program := mustLowerVerified(t, streamir.LowerInput{
		Template: &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{fragment, guardedChild}},
		Components: map[string]*annotator_dto.VirtualComponent{
			"card_hash":  {HashedName: "card_hash", PartialName: "card"},
			"badge_hash": {HashedName: "badge_hash", PartialName: "badge"},
		},
		Invocations: []*annotator_dto.PartialInvocation{inv1, inv2},
	})

	assert.True(t, program.IsPureStream())
	assert.True(t, program.HasCapability(midend_dto.CapBodyCanFail), "guarded partial runs in body")
	require.Len(t, program.PartialCalls, 2)
	assert.False(t, program.PartialCalls[0].RunsInBody)
	assert.Equal(t, "card_1", program.PartialCalls[0].InvocationKey)
	assert.True(t, program.PartialCalls[1].RunsInBody)
	assert.Equal(t, "guarded_1", program.PartialCalls[1].InvocationKey)
	assert.Contains(t, program.StaticText, `<div class="inner" partial="card_hash"></div>`)
}

func TestLower_HolesContentSlotCustomTagsAndLimits(t *testing.T) {
	t.Parallel()

	contentSlot := ast_domain.NewElementNode("piko:content", nil, nil)
	captcha := ast_domain.NewElementNode("piko:captcha", nil, nil)
	dynElement := ast_domain.NewElementNode("piko:element", nil, nil)
	customWidget := ast_domain.NewElementNode("my-card", nil, []*ast_domain.TemplateNode{ast_domain.NewTextNode("hi")})
	scaffoldEl := ast_domain.NewElementNode("div", nil, nil)
	scaffoldEl.SetDirective(ast_domain.DirectiveScaffold, &ast_domain.Directive{
		Type:       ast_domain.DirectiveScaffold,
		Expression: typedIdent("s", "string"),
	})

	remarks := midend_dto.NewRemarkSink(true, 64)
	program := mustLowerVerified(t, streamir.LowerInput{
		Template: &ast_domain.TemplateAST{
			RootNodes: []*ast_domain.TemplateNode{contentSlot, captcha, dynElement, customWidget, scaffoldEl},
		},
		Remarks: remarks,
	})

	assert.False(t, program.IsPureStream())
	assert.True(t, program.HasCapability(midend_dto.CapNeedsArena))
	assert.True(t, program.HasCapability(midend_dto.CapHasCustomTags))
	assert.Equal(t, 4, program.HoleCount, "content slot + captcha + piko:element + scaffold")
	assert.Contains(t, program.StaticText, "<my-card>hi</my-card>")
	assert.GreaterOrEqual(t, remarks.Count(), 3)

	t.Run("enforces MaxOps cap", func(t *testing.T) {
		t.Parallel()
		_, err := streamir.Lower(t.Context(), streamir.PlannedLowerInput(t, streamir.LowerInput{
			Template: &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{contentSlot, captcha}},
			MaxOps:   1,
		}))
		require.ErrorIs(t, err, midend_dto.ErrStreamOpLimitExceeded)
	})

	t.Run("honours context cancellation", func(t *testing.T) {
		t.Parallel()
		cause := errors.New("cancelled by caller")
		ctx, cancel := context.WithCancelCause(t.Context())
		cancel(cause)
		_, err := streamir.Lower(ctx, streamir.PlannedLowerInput(t, streamir.LowerInput{
			Template: &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{customWidget}},
		}))
		require.ErrorIs(t, err, cause)
	})
}

func TestLower_WritesConcatenatedAttributesAndStaticMarkup(t *testing.T) {
	t.Parallel()

	elWithConcat := ast_domain.NewElementNode("div", nil, nil)
	elWithConcat.InnerHTML = "<em>inner</em>"
	elWithConcat.SetDynamicAttributes([]ast_domain.DynamicAttribute{
		{
			Name: "data-label",
			Expression: &ast_domain.BinaryExpression{
				Operator: "+",
				Left:     &ast_domain.StringLiteral{Value: "item-"},
				Right:    &ast_domain.IntegerLiteral{Value: 42},
			},
		},
		{
			Name:       "data-float",
			Expression: &ast_domain.FloatLiteral{Value: 3.5},
		},
		{
			Name:       "data-bool",
			Expression: &ast_domain.BooleanLiteral{Value: true},
		},
		{
			Name:       "data-str",
			Expression: &ast_domain.StringLiteral{Value: "plain"},
		},
	})
	elWithConcat.SetDirective(ast_domain.DirectiveClass, &ast_domain.Directive{
		Type:       ast_domain.DirectiveClass,
		Expression: typedIdent("dynClass", "string"),
	})
	elWithConcat.SetDirective(ast_domain.DirectiveStyle, &ast_domain.Directive{
		Type:       ast_domain.DirectiveStyle,
		Expression: typedIdent("dynStyle", "string"),
	})

	richEl := ast_domain.NewElementNode("p", nil, nil)
	richEl.SetRichText([]ast_domain.TextPart{
		{IsLiteral: true, Literal: "Hi "},
		{IsLiteral: false, Expression: &ast_domain.Identifier{
			Name: "legacy",
			GoAnnotations: &ast_domain.GoGeneratorAnnotation{
				ResolvedType: &ast_domain.ResolvedTypeInfo{TypeExpression: &goast.Ident{Name: "string"}},
			},
		}},
	})
	textEl := ast_domain.NewElementNode("small", nil, nil)
	textEl.TextContent = "direct text"

	transparentFrag := &ast_domain.TemplateNode{
		NodeType: ast_domain.NodeFragment,
		Children: []*ast_domain.TemplateNode{ast_domain.NewElementNode("b", nil, nil)},
	}

	orphanElse := ast_domain.NewElementNode("span", nil, nil)
	orphanElse.SetDirective(ast_domain.DirectiveElse, &ast_domain.Directive{Type: ast_domain.DirectiveElse})

	program := mustLowerVerified(t, streamir.LowerInput{
		Template: &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{elWithConcat, richEl, textEl, transparentFrag, orphanElse}},
	})

	assert.Zero(t, program.HoleCount)
	assert.Contains(t, program.StaticText, `<em>inner</em>`)
	assert.Contains(t, program.StaticText, `<small>direct text</small>`)
	assert.Contains(t, program.StaticText, `<b></b>`)
}

func TestLower_LeavesUnsupportedNodesToTreeHoles(t *testing.T) {
	t.Parallel()

	dynamicFrag := &ast_domain.TemplateNode{
		NodeType: ast_domain.NodeFragment,
		Children: []*ast_domain.TemplateNode{ast_domain.NewElementNode("i", nil, nil)},
	}
	dynamicFrag.SetDynamicAttributes([]ast_domain.DynamicAttribute{
		{Name: "data-x", Expression: typedIdent("x", "string")},
	})

	badFor := ast_domain.NewElementNode("div", nil, nil)
	badFor.SetDirective(ast_domain.DirectiveFor, &ast_domain.Directive{
		Type:       ast_domain.DirectiveFor,
		Expression: typedIdent("notAForExpr", "string"),
	})

	nonEmptyPath := ast_domain.NewElementNode("path", nil, []*ast_domain.TemplateNode{
		{NodeType: ast_domain.NodeComment, TextContent: "inside hole"},
		ast_domain.NewElementNode("x-badge", nil, nil),
	})
	nonEmptyPath.GoAnnotations = &ast_domain.GoGeneratorAnnotation{NeedsCSRF: true}

	program := mustLowerVerified(t, streamir.LowerInput{
		Template: &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{dynamicFrag, badFor, nonEmptyPath}},
	})

	assert.Equal(t, 3, program.HoleCount)
	assert.True(t, program.HasCapability(midend_dto.CapNeedsCSRF))
	assert.True(t, program.HasCapability(midend_dto.CapHasComments))
	assert.True(t, program.HasCapability(midend_dto.CapHasCustomTags))
}

func TestLower_ResolvesLoopKindFromTypeExpression(t *testing.T) {
	t.Parallel()

	mapLoop := ast_domain.NewElementNode("li", nil, nil)
	mapLoop.SetDirective(ast_domain.DirectiveFor, &ast_domain.Directive{
		Type: ast_domain.DirectiveFor,
		Expression: &ast_domain.ForInExpression{
			ItemVariable: &ast_domain.Identifier{Name: "v"},
			Collection: &ast_domain.Identifier{
				Name: "m",
				GoAnnotations: &ast_domain.GoGeneratorAnnotation{
					ResolvedType: &ast_domain.ResolvedTypeInfo{
						TypeExpression: &goast.MapType{Key: &goast.Ident{Name: "string"}, Value: &goast.Ident{Name: "int"}},
					},
				},
			},
		},
	})
	intLoop := ast_domain.NewElementNode("br", nil, nil)
	intLoop.SetDirective(ast_domain.DirectiveFor, &ast_domain.Directive{
		Type: ast_domain.DirectiveFor,
		Expression: &ast_domain.ForInExpression{
			ItemVariable: &ast_domain.Identifier{Name: "k"},
			Collection: &ast_domain.Identifier{
				Name: "n",
				GoAnnotations: &ast_domain.GoGeneratorAnnotation{
					ResolvedType: &ast_domain.ResolvedTypeInfo{TypeExpression: &goast.Ident{Name: "int"}},
				},
			},
		},
	})

	program := mustLowerVerified(t, streamir.LowerInput{
		Template: &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{mapLoop, intLoop}},
	})

	require.Len(t, program.ForMetas, 2)
	assert.True(t, program.ForMetas[0].IsMap)
	assert.True(t, program.ForMetas[1].IsIntRange)
}

func TestLower_RunsPartialDependenciesFirst(t *testing.T) {
	t.Parallel()

	invA := &annotator_dto.PartialInvocation{InvocationKey: "a", PartialHashedName: "comp_a"}
	invB := &annotator_dto.PartialInvocation{InvocationKey: "b", PartialHashedName: "comp_b", DependsOn: []string{"a"}}

	program := mustLowerVerified(t, streamir.LowerInput{
		Template:    &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{ast_domain.NewElementNode("div", nil, nil)}},
		Invocations: []*annotator_dto.PartialInvocation{invB, invA},
	})

	require.Len(t, program.PartialCalls, 2)
	assert.Equal(t, "a", program.PartialCalls[0].InvocationKey, "dependency must run before dependent")
	assert.Equal(t, "b", program.PartialCalls[1].InvocationKey)
}

func TestLower_ConditionalIsPartialOwnRootEmitsPartialCallBeforeIf(t *testing.T) {
	t.Parallel()

	partialSource := "partials/badge.pk"
	partialComp := &annotator_dto.VirtualComponent{HashedName: "partials_badge_1234"}

	makeOwnRootPartial := func(invKey string) (*ast_domain.TemplateNode, *annotator_dto.PartialInvocation) {
		span := ast_domain.NewElementNode("span", nil, []*ast_domain.TemplateNode{
			ast_domain.NewTextNode("visible"),
		})
		span.GoAnnotations = &ast_domain.GoGeneratorAnnotation{
			OriginalSourcePath: new(partialSource),
			PartialInfo: &ast_domain.PartialInvocationInfo{
				InvocationKey:      invKey,
				PartialPackageName: partialComp.HashedName,
			},
		}
		span.SetDirective(ast_domain.DirectiveIf, &ast_domain.Directive{
			Type:       ast_domain.DirectiveIf,
			Expression: typedIdent("badgeData.Visible", "bool"),
			GoAnnotations: &ast_domain.GoGeneratorAnnotation{
				OriginalSourcePath: new(partialSource),
			},
		})
		inv := &annotator_dto.PartialInvocation{
			InvocationKey:     invKey,
			PartialHashedName: partialComp.HashedName,
		}
		return span, inv
	}

	assertSingleCallBeforeInnerIf := func(t *testing.T, program *midend_dto.StreamProgram, targetNode *ast_domain.TemplateNode) {
		t.Helper()
		callIndex := -1
		callCount := 0
		ifIndex := -1
		for index, op := range program.Ops {
			if op.Kind == midend_dto.OpPartialCall {
				callCount++
				if callIndex < 0 {
					callIndex = index
				}
			}
			if op.Kind == midend_dto.OpIfBegin && op.Node == targetNode && ifIndex < 0 {
				ifIndex = index
			}
		}
		require.Equal(t, 1, callCount, "partial own-root call must be emitted exactly once")
		require.GreaterOrEqual(t, callIndex, 0)
		require.Greater(t, ifIndex, callIndex, "OpPartialCall must precede OpIfBegin for ConditionalIsPartialOwnRoot")
		require.True(t, program.PartialCalls[program.Ops[callIndex].MetaIndex].RunsInBody)
	}

	t.Run("inside outer p-for loop", func(t *testing.T) {
		t.Parallel()
		badgeRoot, inv := makeOwnRootPartial("badge_in_for")
		inv.PassedProps = map[string]ast_domain.PropValue{
			"item": {Expression: typedIdent("item", "Item"), IsLoopDependent: true},
		}
		loopLi := makeForNode(typedIdent("items", "[]Item"), "item", badgeRoot)

		program := mustLowerVerified(t, streamir.LowerInput{
			Template: &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{loopLi}},
			Components: map[string]*annotator_dto.VirtualComponent{
				partialComp.HashedName: partialComp,
			},
			Invocations: []*annotator_dto.PartialInvocation{inv},
		})
		assertSingleCallBeforeInnerIf(t, program, badgeRoot)
	})

	t.Run("combined p-for and own-root p-if on same node", func(t *testing.T) {
		t.Parallel()
		badgeRoot, inv := makeOwnRootPartial("badge_on_for")
		inv.PassedProps = map[string]ast_domain.PropValue{
			"item": {Expression: typedIdent("item", "Item"), IsLoopDependent: true},
		}
		badgeRoot.SetDirective(ast_domain.DirectiveFor, &ast_domain.Directive{
			Type: ast_domain.DirectiveFor,
			Expression: &ast_domain.ForInExpression{
				ItemVariable: &ast_domain.Identifier{Name: "item"},
				Collection:   typedIdent("items", "[]Item"),
			},
		})

		program := mustLowerVerified(t, streamir.LowerInput{
			Template: &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{badgeRoot}},
			Components: map[string]*annotator_dto.VirtualComponent{
				partialComp.HashedName: partialComp,
			},
			Invocations: []*annotator_dto.PartialInvocation{inv},
		})
		assertSingleCallBeforeInnerIf(t, program, badgeRoot)
	})

	t.Run("inside outer p-if with sibling p-else", func(t *testing.T) {
		t.Parallel()
		badgeRoot, inv := makeOwnRootPartial("badge_in_if")
		badgeElse := ast_domain.NewElementNode("em", nil, []*ast_domain.TemplateNode{
			ast_domain.NewTextNode("fallback"),
		})
		badgeElse.GoAnnotations = &ast_domain.GoGeneratorAnnotation{
			OriginalSourcePath: new(partialSource),
			PartialInfo: &ast_domain.PartialInvocationInfo{
				InvocationKey:      inv.InvocationKey,
				PartialPackageName: partialComp.HashedName,
			},
		}
		badgeElse.SetDirective(ast_domain.DirectiveElse, &ast_domain.Directive{
			Type: ast_domain.DirectiveElse,
			GoAnnotations: &ast_domain.GoGeneratorAnnotation{
				OriginalSourcePath: new(partialSource),
			},
		})
		outerIf := makeIfNode(typedIdent("showSection", "bool"), badgeRoot, badgeElse)

		program := mustLowerVerified(t, streamir.LowerInput{
			Template: &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{outerIf}},
			Components: map[string]*annotator_dto.VirtualComponent{
				partialComp.HashedName: partialComp,
			},
			Invocations: []*annotator_dto.PartialInvocation{inv},
		})
		assertSingleCallBeforeInnerIf(t, program, badgeRoot)
	})
}

func TestLower_FragmentFallsBackWhenChildNeedsTreeHole(t *testing.T) {
	t.Parallel()

	pikoElementChild := ast_domain.NewElementNode("piko:element", []ast_domain.HTMLAttribute{
		{Name: "is", Value: "section"},
	}, []*ast_domain.TemplateNode{ast_domain.NewTextNode("hello")})

	fragment := &ast_domain.TemplateNode{
		NodeType: ast_domain.NodeFragment,
		GoAnnotations: &ast_domain.GoGeneratorAnnotation{
			PartialInfo: &ast_domain.PartialInvocationInfo{
				InvocationKey:      "card_1",
				PartialPackageName: "partials_card_1234",
			},
		},
		Attributes: []ast_domain.HTMLAttribute{
			{Name: "partial", Value: "scope_card"},
			{Name: "partial_name", Value: "card"},
			{Name: "p-key", Value: "k-card"},
		},
		Children: []*ast_domain.TemplateNode{pikoElementChild},
	}

	remarks := midend_dto.NewRemarkSink(true, 16)
	program := mustLowerVerified(t, streamir.LowerInput{
		Template: &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{fragment}},
		Remarks:  remarks,
	})

	require.Equal(t, 1, program.HoleCount)
	require.Len(t, program.Ops, 1)
	assert.Equal(t, midend_dto.OpTreeHole, program.Ops[0].Kind)
	assert.Same(t, fragment, program.Ops[0].Node,
		"tree hole must be emitted at the enclosing fragment so inherited static attributes are preserved")
}

func TestLower_RequiresMaterialisedPlansAndPlacement(t *testing.T) {
	t.Parallel()

	template := &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{
		ast_domain.NewElementNode("p", []ast_domain.HTMLAttribute{{Name: "title", Value: `"><script>`}}, nil),
	}}

	_, err := streamir.Lower(t.Context(), streamir.LowerInput{Template: template})
	require.ErrorIs(t, err, streamir.ErrMissingAttributePlans, "a raw tree must never be lowered with unescaped attributes")

	planned := streamir.PlannedLowerInput(t, streamir.LowerInput{Template: template})
	planned.Invocations = []*annotator_dto.PartialInvocation{{InvocationKey: "card"}}
	_, err = streamir.Lower(t.Context(), planned)
	require.ErrorIs(t, err, streamir.ErrMissingPartialPlacement)
}
