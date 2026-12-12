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

package streamir

import (
	goast "go/ast"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/midend/midend_dto"
)

func stringTypeAnnotation() *ast_domain.GoGeneratorAnnotation {
	return &ast_domain.GoGeneratorAnnotation{
		ResolvedType: &ast_domain.ResolvedTypeInfo{
			CanonicalTypeString: "string",
		},
	}
}

func makeStateFieldExpr(baseVar, propName, symbolName string) *ast_domain.MemberExpression {
	memberAnn := stringTypeAnnotation()
	if symbolName != "" {
		memberAnn.Symbol = &ast_domain.ResolvedSymbol{Name: symbolName}
	}
	return &ast_domain.MemberExpression{
		Base: &ast_domain.Identifier{
			Name: "state",
			GoAnnotations: &ast_domain.GoGeneratorAnnotation{
				BaseCodeGenVarName: new(baseVar),
			},
		},
		Property:      &ast_domain.Identifier{Name: propName},
		GoAnnotations: memberAnn,
	}
}

func TestOptEscapeElision_FoldsStaticStringLiteralsIntoCoalescedOpLiteral(t *testing.T) {
	t.Parallel()

	textNode := &ast_domain.TemplateNode{NodeType: ast_domain.NodeText}
	textNode.SetRichText([]ast_domain.TextPart{
		{IsLiteral: true, Literal: "Hello "},
		{IsLiteral: false, Expression: &ast_domain.StringLiteral{Value: "A & B <tag> \"q\" 's'", GoAnnotations: stringTypeAnnotation()}, GoAnnotations: stringTypeAnnotation()},
		{IsLiteral: true, Literal: "!"},
		{IsLiteral: false, Expression: &ast_domain.StringLiteral{Value: "", GoAnnotations: stringTypeAnnotation()}, GoAnnotations: stringTypeAnnotation()},
	})
	root := ast_domain.NewElementNode("p", nil, []*ast_domain.TemplateNode{textNode})
	template := &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{root}}

	remarks := midend_dto.NewRemarkSink(true, 64)
	program, err := Lower(t.Context(), PlannedLowerInput(t, LowerInput{
		Template:      template,
		MainComponent: &annotator_dto.VirtualComponent{HashedName: "page_escape_lit", IsPage: true},
		Policy:        midend_dto.DefaultPolicy(),
		Remarks:       remarks,
	}))
	require.NoError(t, err)
	require.Len(t, program.Ops, 1, "all static and folded literals must coalesce into one OpLiteral")
	assert.Equal(t, midend_dto.OpLiteral, program.Ops[0].Kind)
	assert.Equal(t, "<p>Hello A &amp; B &lt;tag&gt; &quot;q&quot; &#39;s&#39;!</p>", program.StaticText)

	foundRemark := false
	for _, remark := range remarks.Remarks() {
		if remark.Pass == midend_dto.PassElideStreamEscapes && remark.Code == remarkCodeEscapeElided {
			foundRemark = true
		}
	}
	assert.True(t, foundRemark, "expected escape-elided remark when folding literals")
}

func TestOptEscapeElision_ElidesSafePageAndPartialFieldsAndExpressions(t *testing.T) {
	t.Parallel()

	mainComp := &annotator_dto.VirtualComponent{
		HashedName: "page_safe",
		IsPage:     true,
		RenderPurity: annotator_dto.RenderPurityFacts{
			SafeStringFields: []string{"BadgeClass"},
		},
	}
	partialComp := &annotator_dto.VirtualComponent{
		HashedName: "partials_layout_abc",
		RenderPurity: annotator_dto.RenderPurityFacts{
			SafeStringFields: []string{"HomeClass", "JournalClass"},
		},
	}
	invocation := &annotator_dto.PartialInvocation{
		InvocationKey:     "inv1",
		PartialHashedName: "partials_layout_abc",
	}

	safePageField := makeStateFieldExpr("pageData", "BadgeClass", "BadgeClass")
	safePartialField := makeStateFieldExpr("partials_layout_abcData_inv1", "home_class", "HomeClass")
	safeTernary := &ast_domain.TernaryExpression{
		Condition:     &ast_domain.Identifier{Name: "active"},
		Consequent:    &ast_domain.StringLiteral{Value: "pill active"},
		Alternate:     &ast_domain.StringLiteral{Value: "pill"},
		GoAnnotations: stringTypeAnnotation(),
	}
	safeBinary := &ast_domain.BinaryExpression{
		Left:          &ast_domain.StringLiteral{Value: "prefix-"},
		Operator:      "+",
		Right:         safePageField,
		GoAnnotations: stringTypeAnnotation(),
	}

	program := &midend_dto.StreamProgram{
		PartialCalls: []midend_dto.StreamPartialCallMeta{
			{
				Invocation:    invocation,
				Component:     partialComp,
				InvocationKey: "inv1",
			},
		},
		Ops: []midend_dto.StreamOp{
			{Kind: midend_dto.OpWriteExpr, Format: midend_dto.ExprFormatEscapedString, Expr: safePageField},
			{Kind: midend_dto.OpWriteExpr, Format: midend_dto.ExprFormatEscapedString, Expr: safePartialField},
			{Kind: midend_dto.OpWriteExpr, Format: midend_dto.ExprFormatEscapedString, Expr: safeTernary},
			{Kind: midend_dto.OpWriteExpr, Format: midend_dto.ExprFormatEscapedString, Expr: safeBinary},
		},
	}

	var rawText strings.Builder
	remarks := midend_dto.NewRemarkSink(true, 64)
	err := optEscapeElision(t.Context(), program, &rawText, mainComp, []*annotator_dto.PartialInvocation{invocation}, map[string]*annotator_dto.VirtualComponent{
		partialComp.HashedName: partialComp,
	}, remarks)
	require.NoError(t, err)

	for index, op := range program.Ops {
		assert.Equal(t, midend_dto.ExprFormatRawString, op.Format, "op %d should have escape elided", index)
	}
	assert.Equal(t, 4, remarks.Count())
}

func TestOptEscapeElision_SecurityNegativeCasesAlwaysStayEscaped(t *testing.T) {
	t.Parallel()

	mainComp := &annotator_dto.VirtualComponent{
		HashedName: "page_security",
		IsPage:     true,
		RenderPurity: annotator_dto.RenderPurityFacts{
			SafeStringFields: []string{"SafeField"},
		},
	}
	partialComp := &annotator_dto.VirtualComponent{
		HashedName: "partials_card_abc",
		RenderPurity: annotator_dto.RenderPurityFacts{
			SafeStringFields: []string{"SafeToken"},
		},
	}
	invocation := &annotator_dto.PartialInvocation{
		InvocationKey:     "card1",
		PartialHashedName: "partials_card_abc",
	}

	unsafeMapAccess := makeStateFieldExpr("pageData", "SafeField", "SafeField")
	unsafeMapAccess.GoAnnotations.IsMapAccess = true

	unsafeNilChecked := makeStateFieldExpr("pageData", "SafeField", "SafeField")
	unsafeNilChecked.GoAnnotations.NeedsRuntimeSafetyCheck = true

	unsafeOptional := makeStateFieldExpr("pageData", "SafeField", "SafeField")
	unsafeOptional.Optional = true

	unsafeComputed := makeStateFieldExpr("pageData", "SafeField", "SafeField")
	unsafeComputed.Computed = true

	deepChain := &ast_domain.MemberExpression{
		Base:          makeStateFieldExpr("pageData", "SafeField", "SafeField"),
		Property:      &ast_domain.Identifier{Name: "SubField"},
		GoAnnotations: stringTypeAnnotation(),
	}

	var deepBinary ast_domain.Expression = &ast_domain.StringLiteral{Value: "ok"}
	for range maxEscapeCheckDepth + 5 {
		deepBinary = &ast_domain.BinaryExpression{
			Left:     &ast_domain.StringLiteral{Value: "a"},
			Operator: "+",
			Right:    deepBinary,
		}
	}

	testCases := []struct {
		expr ast_domain.Expression
		name string
	}{
		{
			name: "unsafe user field on pageData",
			expr: makeStateFieldExpr("pageData", "UserBio", "UserBio"),
		},
		{
			name: "unsafe field on partial data",
			expr: makeStateFieldExpr("partials_card_abcData_card1", "Title", "Title"),
		},
		{
			name: "unknown base variable with safe field name",
			expr: makeStateFieldExpr("otherData", "SafeField", "SafeField"),
		},
		{
			name: "ternary with unsafe consequent containing less-than",
			expr: &ast_domain.TernaryExpression{
				Condition:  &ast_domain.Identifier{Name: "cond"},
				Consequent: &ast_domain.StringLiteral{Value: "<script>"},
				Alternate:  &ast_domain.StringLiteral{Value: "safe"},
			},
		},
		{
			name: "ternary with unsafe alternate containing ampersand",
			expr: &ast_domain.TernaryExpression{
				Condition:  &ast_domain.Identifier{Name: "cond"},
				Consequent: &ast_domain.StringLiteral{Value: "safe"},
				Alternate:  &ast_domain.StringLiteral{Value: "a&b"},
			},
		},
		{
			name: "ternary with unsafe alternate containing greater-than",
			expr: &ast_domain.TernaryExpression{
				Condition:  &ast_domain.Identifier{Name: "cond"},
				Consequent: &ast_domain.StringLiteral{Value: "safe"},
				Alternate:  &ast_domain.StringLiteral{Value: "a>b"},
			},
		},
		{
			name: "ternary with unsafe alternate containing double quote",
			expr: &ast_domain.TernaryExpression{
				Condition:  &ast_domain.Identifier{Name: "cond"},
				Consequent: &ast_domain.StringLiteral{Value: "safe"},
				Alternate:  &ast_domain.StringLiteral{Value: `a"b`},
			},
		},
		{
			name: "ternary with unsafe alternate containing single quote",
			expr: &ast_domain.TernaryExpression{
				Condition:  &ast_domain.Identifier{Name: "cond"},
				Consequent: &ast_domain.StringLiteral{Value: "safe"},
				Alternate:  &ast_domain.StringLiteral{Value: "a'b"},
			},
		},
		{
			name: "ternary mixing safe literal and unsafe user field",
			expr: &ast_domain.TernaryExpression{
				Condition:  &ast_domain.Identifier{Name: "cond"},
				Consequent: &ast_domain.StringLiteral{Value: "safe"},
				Alternate:  makeStateFieldExpr("pageData", "UserBio", "UserBio"),
			},
		},
		{
			name: "binary concat with unsafe right operand",
			expr: &ast_domain.BinaryExpression{
				Left:     &ast_domain.StringLiteral{Value: "prefix-"},
				Operator: "+",
				Right:    makeStateFieldExpr("pageData", "UserBio", "UserBio"),
			},
		},
		{
			name: "binary non-plus operator",
			expr: &ast_domain.BinaryExpression{
				Left:     &ast_domain.StringLiteral{Value: "a"},
				Operator: "==",
				Right:    &ast_domain.StringLiteral{Value: "b"},
			},
		},
		{
			name: "unverified function call",
			expr: &ast_domain.CallExpression{
				Callee: &ast_domain.Identifier{Name: "renderBadge"},
			},
		},
		{
			name: "plain identifier",
			expr: &ast_domain.Identifier{Name: "userInput"},
		},
		{
			name: "index expression",
			expr: &ast_domain.IndexExpression{
				Base:  &ast_domain.Identifier{Name: "items"},
				Index: &ast_domain.IntegerLiteral{Value: 0},
			},
		},
		{
			name: "deep member chain",
			expr: deepChain,
		},
		{
			name: "map access member expression",
			expr: unsafeMapAccess,
		},
		{
			name: "nil-checked member expression",
			expr: unsafeNilChecked,
		},
		{
			name: "optional chaining member expression",
			expr: unsafeOptional,
		},
		{
			name: "computed member expression",
			expr: unsafeComputed,
		},
		{
			name: "excessively nested expression exceeds depth cap",
			expr: deepBinary,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			program := &midend_dto.StreamProgram{
				PartialCalls: []midend_dto.StreamPartialCallMeta{
					{Invocation: invocation, Component: partialComp, InvocationKey: "card1"},
				},
				Ops: []midend_dto.StreamOp{
					{
						Kind:   midend_dto.OpWriteExpr,
						Format: midend_dto.ExprFormatEscapedString,
						Expr:   tc.expr,
					},
				},
			}

			var rawText strings.Builder
			err := optEscapeElision(t.Context(), program, &rawText, mainComp, []*annotator_dto.PartialInvocation{invocation}, map[string]*annotator_dto.VirtualComponent{
				partialComp.HashedName: partialComp,
			}, nil)
			require.NoError(t, err)
			require.Len(t, program.Ops, 1)
			assert.Equal(t, midend_dto.OpWriteExpr, program.Ops[0].Kind)
			assert.Equal(t, midend_dto.ExprFormatEscapedString, program.Ops[0].Format, "unsafe expression must keep runtime HTML escaping")
		})
	}
}

func TestOptEscapeElision_RespectsDisabledPassToggle(t *testing.T) {
	t.Parallel()

	mainComp := &annotator_dto.VirtualComponent{
		HashedName: "page_disable_escape",
		IsPage:     true,
		RenderPurity: annotator_dto.RenderPurityFacts{
			SafeStringFields: []string{"BadgeClass"},
		},
	}

	badgeExpr := makeStateFieldExpr("pageData", "BadgeClass", "BadgeClass")
	root := ast_domain.NewElementNode("span", nil, nil)
	root.SetDirective(ast_domain.DirectiveText, &ast_domain.Directive{
		Type:          ast_domain.DirectiveText,
		Expression:    badgeExpr,
		GoAnnotations: stringTypeAnnotation(),
	})
	template := &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{root}}

	enabledProgram, err := Lower(t.Context(), PlannedLowerInput(t, LowerInput{
		Template:      template,
		MainComponent: mainComp,
		Policy:        midend_dto.DefaultPolicy(),
	}))
	require.NoError(t, err)

	disabledPolicy := midend_dto.DefaultPolicy()
	disabledPolicy.DisabledPasses = midend_dto.NewDisabledPasses(midend_dto.PassElideStreamEscapes)
	disabledProgram, err := Lower(t.Context(), PlannedLowerInput(t, LowerInput{
		Template:      template,
		MainComponent: mainComp,
		Policy:        disabledPolicy,
	}))
	require.NoError(t, err)

	assert.Equal(t, midend_dto.ExprFormatRawString, findFirstWriteExprFormat(t, enabledProgram))
	assert.Equal(t, midend_dto.ExprFormatEscapedString, findFirstWriteExprFormat(t, disabledProgram))
}

func findFirstWriteExprFormat(t *testing.T, program *midend_dto.StreamProgram) midend_dto.StreamExprFormat {
	t.Helper()
	for _, op := range program.Ops {
		if op.Kind == midend_dto.OpWriteExpr {
			return op.Format
		}
	}
	require.FailNow(t, "no OpWriteExpr found in program")
	return 0
}

func TestOptEscapeElision_LoopShadowingExplicitBaseVarAndRemarkLocation(t *testing.T) {
	t.Parallel()

	mainComp := &annotator_dto.VirtualComponent{
		HashedName: "page_shadow",
		IsPage:     true,
		RenderPurity: annotator_dto.RenderPurityFacts{
			SafeStringFields: []string{"BadgeClass"},
		},
	}

	t.Run("refuses escape elision when baseIdent is shadowed by loop item or index variable", func(t *testing.T) {
		t.Parallel()

		shadowedItem := makeStateFieldExpr("pageData", "BadgeClass", "BadgeClass")
		shadowedItem.Base.(*ast_domain.Identifier).Name = "pageData"

		shadowedIdx := makeStateFieldExpr("pageData", "BadgeClass", "BadgeClass")
		shadowedIdx.Base.(*ast_domain.Identifier).Name = "idx"

		program := &midend_dto.StreamProgram{
			ForMetas: []midend_dto.StreamForMeta{
				{ItemVar: "pageData", IndexVar: "idx"},
			},
			Ops: []midend_dto.StreamOp{
				{Kind: midend_dto.OpForBegin, MetaIndex: 0},
				{Kind: midend_dto.OpWriteExpr, Format: midend_dto.ExprFormatEscapedString, Expr: shadowedItem},
				{Kind: midend_dto.OpWriteExpr, Format: midend_dto.ExprFormatEscapedString, Expr: shadowedIdx},
				{Kind: midend_dto.OpForEnd},
			},
		}

		var rawText strings.Builder
		err := optEscapeElision(t.Context(), program, &rawText, mainComp, nil, nil, nil)
		require.NoError(t, err)
		assert.Equal(t, midend_dto.ExprFormatEscapedString, program.Ops[1].Format, "loop-shadowed ItemVar must stay escaped")
		assert.Equal(t, midend_dto.ExprFormatEscapedString, program.Ops[2].Format, "loop-shadowed IndexVar must stay escaped")
	})

	t.Run("refuses escape elision without explicit BaseCodeGenVarName", func(t *testing.T) {
		t.Parallel()

		unannotatedBase := &ast_domain.MemberExpression{
			Base:          &ast_domain.Identifier{Name: "pageData"},
			Property:      &ast_domain.Identifier{Name: "BadgeClass"},
			GoAnnotations: stringTypeAnnotation(),
		}
		program := &midend_dto.StreamProgram{
			Ops: []midend_dto.StreamOp{
				{Kind: midend_dto.OpWriteExpr, Format: midend_dto.ExprFormatEscapedString, Expr: unannotatedBase},
			},
		}

		var rawText strings.Builder
		err := optEscapeElision(t.Context(), program, &rawText, mainComp, nil, nil, nil)
		require.NoError(t, err)
		assert.Equal(t, midend_dto.ExprFormatEscapedString, program.Ops[0].Format)
	})

	t.Run("retains SourcePath line and column on folded static literal remarks", func(t *testing.T) {
		t.Parallel()

		node := &ast_domain.TemplateNode{
			NodeType: ast_domain.NodeText,
			Location: ast_domain.Location{Line: 14, Column: 7},
			GoAnnotations: &ast_domain.GoGeneratorAnnotation{
				OriginalSourcePath: new("pages/home.pk"),
			},
		}
		program := &midend_dto.StreamProgram{
			Ops: []midend_dto.StreamOp{
				{
					Kind:   midend_dto.OpWriteExpr,
					Format: midend_dto.ExprFormatEscapedString,
					Expr:   &ast_domain.StringLiteral{Value: "hello"},
					Node:   node,
				},
			},
		}

		var rawText strings.Builder
		remarks := midend_dto.NewRemarkSink(true, 16)
		err := optEscapeElision(t.Context(), program, &rawText, mainComp, nil, nil, remarks)
		require.NoError(t, err)
		require.Equal(t, 1, remarks.Count())

		remark := remarks.Remarks()[0]
		assert.Equal(t, "pages/home.pk", remark.SourcePath)
		assert.Equal(t, 14, remark.Line)
		assert.Equal(t, 7, remark.Column)
	})
}

func TestExprAnnotationMayBePointer_FailsClosedAndHandlesInterfaces(t *testing.T) {
	t.Parallel()

	assert.True(t, exprAnnotationMayBePointer(nil), "nil annotation must fail closed")
	assert.True(t, exprAnnotationMayBePointer(&ast_domain.GoGeneratorAnnotation{}), "nil ResolvedType must fail closed")
	assert.True(t, exprAnnotationMayBePointer(&ast_domain.GoGeneratorAnnotation{
		ResolvedType: &ast_domain.ResolvedTypeInfo{},
	}), "empty ResolvedTypeInfo must fail closed")
	assert.True(t, exprAnnotationMayBePointer(&ast_domain.GoGeneratorAnnotation{
		ResolvedType: &ast_domain.ResolvedTypeInfo{CanonicalTypeString: "*User"},
	}))
	assert.True(t, exprAnnotationMayBePointer(&ast_domain.GoGeneratorAnnotation{
		ResolvedType: &ast_domain.ResolvedTypeInfo{CanonicalTypeString: "any"},
	}))
	assert.True(t, exprAnnotationMayBePointer(&ast_domain.GoGeneratorAnnotation{
		ResolvedType: &ast_domain.ResolvedTypeInfo{CanonicalTypeString: "interface{}"},
	}))
	assert.True(t, exprAnnotationMayBePointer(&ast_domain.GoGeneratorAnnotation{
		ResolvedType: &ast_domain.ResolvedTypeInfo{UnderlyingTypeString: "interface{ Read([]byte) (int, error) }"},
	}))
	assert.True(t, exprAnnotationMayBePointer(&ast_domain.GoGeneratorAnnotation{
		ResolvedType: &ast_domain.ResolvedTypeInfo{TypeExpression: &goast.InterfaceType{}},
	}))
	assert.False(t, exprAnnotationMayBePointer(&ast_domain.GoGeneratorAnnotation{
		ResolvedType: &ast_domain.ResolvedTypeInfo{CanonicalTypeString: "User"},
	}))
}

func TestEvalConstBinary_PreservesOperandValuesForAndOr(t *testing.T) {
	t.Parallel()

	orExpr := &ast_domain.BinaryExpression{
		Operator: ast_domain.OpOr,
		Left:     &ast_domain.StringLiteral{Value: "a"},
		Right:    &ast_domain.StringLiteral{Value: "b"},
	}
	val, ok := evalConstBinary(orExpr, 0)
	require.True(t, ok)
	assert.Equal(t, constKindString, val.kind)
	assert.Equal(t, "a", val.strVal)

	orFallback := &ast_domain.BinaryExpression{
		Operator: ast_domain.OpOr,
		Left:     &ast_domain.StringLiteral{Value: ""},
		Right:    &ast_domain.StringLiteral{Value: "b"},
	}
	val, ok = evalConstBinary(orFallback, 0)
	require.True(t, ok)
	assert.Equal(t, constKindString, val.kind)
	assert.Equal(t, "b", val.strVal)

	andTruthy := &ast_domain.BinaryExpression{
		Operator: ast_domain.OpAnd,
		Left:     &ast_domain.StringLiteral{Value: "a"},
		Right:    &ast_domain.StringLiteral{Value: "b"},
	}
	val, ok = evalConstBinary(andTruthy, 0)
	require.True(t, ok)
	assert.Equal(t, constKindString, val.kind)
	assert.Equal(t, "b", val.strVal)

	andFalsy := &ast_domain.BinaryExpression{
		Operator: ast_domain.OpAnd,
		Left:     &ast_domain.StringLiteral{Value: ""},
		Right:    &ast_domain.StringLiteral{Value: "b"},
	}
	val, ok = evalConstBinary(andFalsy, 0)
	require.True(t, ok)
	assert.Equal(t, constKindString, val.kind)
	assert.Equal(t, "", val.strVal)
}

func TestEmitTemplateLiteralParts_EscapesHTMLInDynamicAttributes(t *testing.T) {
	t.Parallel()

	el := ast_domain.NewElementNode("a", nil, nil)
	el.SetDynamicAttributes([]ast_domain.DynamicAttribute{
		{
			Name: "title",
			Expression: &ast_domain.TemplateLiteral{
				Parts: []ast_domain.TemplateLiteralPart{
					{IsLiteral: true, Literal: `say "hi" & <tag>`},
					{IsLiteral: false, Expression: &ast_domain.Identifier{
						Name:          "name",
						GoAnnotations: stringTypeAnnotation(),
					}},
					{IsLiteral: true, Literal: ` > end`},
				},
			},
		},
	})

	program, err := Lower(t.Context(), PlannedLowerInput(t, LowerInput{
		Template:      &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{el}},
		MainComponent: &annotator_dto.VirtualComponent{HashedName: "page_tpl_lit_attr", IsPage: true},
		Policy:        midend_dto.DefaultPolicy(),
	}))
	require.NoError(t, err)
	assert.Contains(t, program.StaticText, `title="say &quot;hi&quot; &amp; &lt;tag&gt;`)
	assert.Contains(t, program.StaticText, ` &gt; end"`)
	assert.NotContains(t, program.StaticText, `say "hi"`)
}

func TestRewriteHoistedLoopBody_RespectsIfAndLetShadowingScopes(t *testing.T) {
	t.Parallel()

	labelExpr := &ast_domain.Identifier{
		Name:          "label",
		GoAnnotations: stringTypeAnnotation(),
	}
	canonKey, ok := canonicalExprKey(labelExpr)
	require.True(t, ok)

	temps := map[formatExprKey]hoistedExprInfo{
		{format: midend_dto.ExprFormatEscapedString, exprKey: canonKey}: {
			freeVars: map[string]struct{}{"label": {}},
			tempName: "_pkl1",
		},
	}

	body := []midend_dto.StreamOp{
		{Kind: midend_dto.OpIfBegin, Expr: &ast_domain.Identifier{Name: "flag"}},
		{Kind: midend_dto.OpLet, Name: "label", Expr: &ast_domain.StringLiteral{Value: "inner"}},
		{Kind: midend_dto.OpWriteExpr, Format: midend_dto.ExprFormatEscapedString, Expr: labelExpr},
		{Kind: midend_dto.OpElse},
		{Kind: midend_dto.OpWriteExpr, Format: midend_dto.ExprFormatEscapedString, Expr: labelExpr},
		{Kind: midend_dto.OpIfEnd},
	}

	rewritten, err := rewriteHoistedLoopBody(t.Context(), &midend_dto.StreamProgram{}, body, temps, nil)
	require.NoError(t, err)
	require.Len(t, rewritten, len(body))
	assert.Equal(t, midend_dto.ExprFormatEscapedString, rewritten[2].Format, "OpLet inside OpIfBegin must shadow hoisted temp")
	assert.Equal(t, midend_dto.ExprFormatRawBytes, rewritten[4].Format, "OpElse resets branch shadow frame so outer hoisted temp applies")
}
