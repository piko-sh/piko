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

package passes_test

import (
	"math"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/midend/midend_domain"
	"piko.sh/piko/internal/midend/midend_domain/passes"
	"piko.sh/piko/internal/midend/midend_domain/verify"
	"piko.sh/piko/internal/midend/midend_dto"
)

func typedAnnotation(canonicalType string) *ast_domain.GoGeneratorAnnotation {
	return &ast_domain.GoGeneratorAnnotation{
		ResolvedType: &ast_domain.ResolvedTypeInfo{
			CanonicalTypeString: canonicalType,
		},
	}
}

func partialStateMember(dataVar, propName, goField, canonicalType string) *ast_domain.MemberExpression {
	memberAnn := typedAnnotation(canonicalType)
	memberAnn.Symbol = &ast_domain.ResolvedSymbol{Name: goField}
	return &ast_domain.MemberExpression{
		Base: &ast_domain.Identifier{
			Name: "state",
			GoAnnotations: &ast_domain.GoGeneratorAnnotation{
				BaseCodeGenVarName: new(dataVar),
			},
		},
		Property:      &ast_domain.Identifier{Name: propName},
		GoAnnotations: memberAnn,
	}
}

func navClassSummaryExpr(targetName string) *annotator_dto.PureValueExpr {
	return &annotator_dto.PureValueExpr{
		Kind: annotator_dto.PureExprIf,
		Cond: &annotator_dto.PureValueExpr{
			Kind:  annotator_dto.PureExprBinary,
			Op:    "==",
			Left:  &annotator_dto.PureValueExpr{Kind: annotator_dto.PureExprPropField, PropField: "Current"},
			Right: &annotator_dto.PureValueExpr{Kind: annotator_dto.PureExprStringLit, StringVal: targetName},
		},
		Then: &annotator_dto.PureValueExpr{Kind: annotator_dto.PureExprStringLit, StringVal: "nav-link current"},
		Else: &annotator_dto.PureValueExpr{Kind: annotator_dto.PureExprStringLit, StringVal: "nav-link"},
	}
}

func layoutNavFixture(currentProp ast_domain.Expression, pure bool) (
	*ast_domain.TemplateAST,
	*annotator_dto.VirtualComponent,
	[]*annotator_dto.PartialInvocation,
	map[string]*annotator_dto.VirtualComponent,
) {
	const (
		layoutHash = "partials_layout_ee037d9a"
		invKey     = "layout_1"
		dataVar    = layoutHash + "Data_" + invKey
	)

	homeLink := ast_domain.NewElementNode("a", []ast_domain.HTMLAttribute{{Name: "href", Value: "/"}}, []*ast_domain.TemplateNode{
		ast_domain.NewTextNode("Home"),
	})
	homeLink.SetDynamicAttributes([]ast_domain.DynamicAttribute{
		{
			Name:          "class",
			Expression:    partialStateMember(dataVar, "HomeClass", "HomeClass", "string"),
			GoAnnotations: typedAnnotation("string"),
		},
	})

	journalLink := ast_domain.NewElementNode("a", []ast_domain.HTMLAttribute{{Name: "href", Value: "/articles"}}, []*ast_domain.TemplateNode{
		ast_domain.NewTextNode("The Journal"),
	})
	journalLink.SetDynamicAttributes([]ast_domain.DynamicAttribute{
		{
			Name:          "class",
			Expression:    partialStateMember(dataVar, "JournalClass", "JournalClass", "string"),
			GoAnnotations: typedAnnotation("string"),
		},
	})

	cheeseLink := ast_domain.NewElementNode("a", []ast_domain.HTMLAttribute{{Name: "href", Value: "/cheeses"}}, []*ast_domain.TemplateNode{
		ast_domain.NewTextNode("Cheeses"),
	})
	cheeseLink.SetDynamicAttributes([]ast_domain.DynamicAttribute{
		{
			Name:          "class",
			Expression:    partialStateMember(dataVar, "CheeseClass", "CheeseClass", "string"),
			GoAnnotations: typedAnnotation("string"),
		},
	})

	navRoot := ast_domain.NewElementNode("nav", nil, []*ast_domain.TemplateNode{homeLink, journalLink, cheeseLink})
	navRoot.GoAnnotations = &ast_domain.GoGeneratorAnnotation{
		PartialInfo: &ast_domain.PartialInvocationInfo{
			InvocationKey:      invKey,
			PartialPackageName: layoutHash,
		},
	}

	template := &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{navRoot}}
	pageComp := &annotator_dto.VirtualComponent{HashedName: "pages_articles_33ae038a", IsPage: true}
	layoutComp := &annotator_dto.VirtualComponent{
		HashedName: layoutHash,
		RenderPurity: annotator_dto.RenderPurityFacts{
			IsSideEffectFree: pure,
			ReturnsNilError:  pure,
			ReturnsEmptyMeta: pure,
			SafeStringFields: []string{"CheeseClass", "HomeClass", "JournalClass"},
		},
		PureRenderSummary: &annotator_dto.PureRenderSummary{
			Fields: []annotator_dto.PureRenderField{
				{Name: "CheeseClass", Expr: navClassSummaryExpr("Cheeses")},
				{Name: "HomeClass", Expr: navClassSummaryExpr("Home")},
				{Name: "JournalClass", Expr: navClassSummaryExpr("The Journal")},
			},
		},
	}

	invocation := &annotator_dto.PartialInvocation{
		InvocationKey:     invKey,
		PartialHashedName: layoutHash,
		PassedProps: map[string]ast_domain.PropValue{
			"current": {
				Expression:  currentProp,
				GoFieldName: "Current",
			},
		},
	}

	components := map[string]*annotator_dto.VirtualComponent{
		pageComp.HashedName:   pageComp,
		layoutComp.HashedName: layoutComp,
	}
	return template, pageComp, []*annotator_dto.PartialInvocation{invocation}, components
}

func TestSpecialisePartials_ConstantPropElidesPartialCall(t *testing.T) {
	t.Parallel()

	template, pageComp, invocations, components := layoutNavFixture(&ast_domain.StringLiteral{Value: "The Journal"}, true)
	snapshot, err := verify.CaptureTreeSnapshot(template)
	require.NoError(t, err)

	policy := midend_dto.DefaultPolicy()
	policy.Targets = policy.Targets.With(midend_dto.TargetHTML, midend_dto.KindsOf(midend_dto.ComponentPage))
	policy.CollectRemarks = true
	policy.VerifyAfterPasses = true

	result, err := midend_domain.Compile(t.Context(), midend_domain.DefaultCompilerDependencies(nil), midend_dto.CompileRequest{
		Template:            template,
		MainComponent:       pageComp,
		Components:          components,
		Invocations:         invocations,
		Policy:              policy,
		Kind:                midend_dto.ComponentPage,
		ClientRuntimeActive: false,
	})
	require.NoError(t, err)
	require.NotNil(t, result.Stream)

	assert.Contains(t, result.Stream.StaticText, `href="/" class="nav-link"`)
	assert.Contains(t, result.Stream.StaticText, `href="/articles" class="nav-link current"`)
	assert.Contains(t, result.Stream.StaticText, `href="/cheeses" class="nav-link"`)

	for _, op := range result.Stream.Ops {
		assert.NotEqual(t, midend_dto.OpClassDynamic, op.Kind, "specialised classes must fold into static OpLiteral")
		assert.NotEqual(t, midend_dto.OpPartialCall, op.Kind, "unused pure layout Render call must be elided by DCE")
	}

	foundRemark := false
	for _, remark := range result.Remarks {
		if remark.Pass == midend_dto.PassSpecialisePartials && remark.Code == "partial-field-specialised" {
			foundRemark = true
		}
	}
	assert.True(t, foundRemark, "expected partial-field-specialised remark")
	require.NoError(t, snapshot.VerifyUnchanged(template))

	disabledPolicy := policy
	disabledPolicy.DisabledPasses = midend_dto.NewDisabledPasses(midend_dto.PassSpecialisePartials)
	disabledResult, err := midend_domain.Compile(t.Context(), midend_domain.DefaultCompilerDependencies(nil), midend_dto.CompileRequest{
		Template:            template,
		MainComponent:       pageComp,
		Components:          components,
		Invocations:         invocations,
		Policy:              disabledPolicy,
		Kind:                midend_dto.ComponentPage,
		ClientRuntimeActive: false,
	})
	require.NoError(t, err)
	require.NotNil(t, disabledResult.Stream)

	classOps := 0
	partialOps := 0
	for _, op := range disabledResult.Stream.Ops {
		if op.Kind == midend_dto.OpClassDynamic {
			classOps++
		}
		if op.Kind == midend_dto.OpPartialCall {
			partialOps++
		}
	}
	assert.Equal(t, 3, classOps)
	assert.Equal(t, 1, partialOps)
	require.NoError(t, snapshot.VerifyUnchanged(template))
}

func TestSpecialisePartials_DynamicPropAndImpurePartialStayUntouched(t *testing.T) {
	t.Parallel()

	t.Run("dynamic prop expression", func(t *testing.T) {
		t.Parallel()

		dynamicProp := &ast_domain.MemberExpression{
			Base:     &ast_domain.Identifier{Name: "state", GoAnnotations: &ast_domain.GoGeneratorAnnotation{BaseCodeGenVarName: new("pageData")}},
			Property: &ast_domain.Identifier{Name: "CurrentNav"},
		}
		template, pageComp, invocations, components := layoutNavFixture(dynamicProp, true)

		policy := midend_dto.DefaultPolicy()
		policy.Targets = policy.Targets.With(midend_dto.TargetHTML, midend_dto.KindsOf(midend_dto.ComponentPage))
		policy.VerifyAfterPasses = true

		result, err := midend_domain.Compile(t.Context(), midend_domain.DefaultCompilerDependencies(nil), midend_dto.CompileRequest{
			Template:      template,
			MainComponent: pageComp,
			Components:    components,
			Invocations:   invocations,
			Policy:        policy,
			Kind:          midend_dto.ComponentPage,
		})
		require.NoError(t, err)

		classOps := 0
		for _, op := range result.Stream.Ops {
			if op.Kind == midend_dto.OpClassDynamic {
				classOps++
			}
		}
		assert.Equal(t, 3, classOps, "dynamic current prop must not fold")
	})

	t.Run("impure partial is never specialised", func(t *testing.T) {
		t.Parallel()

		template, pageComp, invocations, components := layoutNavFixture(&ast_domain.StringLiteral{Value: "The Journal"}, false)

		policy := midend_dto.DefaultPolicy()
		policy.Targets = policy.Targets.With(midend_dto.TargetHTML, midend_dto.KindsOf(midend_dto.ComponentPage))
		policy.VerifyAfterPasses = true

		result, err := midend_domain.Compile(t.Context(), midend_domain.DefaultCompilerDependencies(nil), midend_dto.CompileRequest{
			Template:      template,
			MainComponent: pageComp,
			Components:    components,
			Invocations:   invocations,
			Policy:        policy,
			Kind:          midend_dto.ComponentPage,
		})
		require.NoError(t, err)

		classOps := 0
		for _, op := range result.Stream.Ops {
			if op.Kind == midend_dto.OpClassDynamic {
				classOps++
			}
		}
		assert.Equal(t, 3, classOps, "impure partial must stay untouched")
	})
}

func TestSpecialisePartials_TargetTreeNeverRunsPass(t *testing.T) {
	t.Parallel()

	template, pageComp, invocations, components := layoutNavFixture(&ast_domain.StringLiteral{Value: "The Journal"}, true)

	policy := midend_dto.DefaultPolicy()
	policy.VerifyAfterPasses = true

	result, err := midend_domain.Compile(t.Context(), midend_domain.DefaultCompilerDependencies(nil), midend_dto.CompileRequest{
		Template:      template,
		MainComponent: pageComp,
		Components:    components,
		Invocations:   invocations,
		Policy:        policy,
		Kind:          midend_dto.ComponentPage,
	})
	require.NoError(t, err)

	for _, report := range result.PassReports {
		if report.Pass == midend_dto.PassSpecialisePartials {
			assert.True(t, report.Skipped, "TargetTree must skip specialise-partials")
			assert.False(t, report.Ran)
		}
	}
}

func TestSpecialisePartials_DirectivesRichTextAndOperators(t *testing.T) {
	t.Parallel()

	const (
		badgeHash = "partials_badge_1234"
		invKey    = "badge_1"
		dataVar   = badgeHash + "Data_" + invKey
	)

	textNode := &ast_domain.TemplateNode{NodeType: ast_domain.NodeText}
	textNode.SetRichText([]ast_domain.TextPart{
		{IsLiteral: false, Expression: partialStateMember(dataVar, "Label", "Label", "string"), GoAnnotations: typedAnnotation("string")},
	})

	deadBanner := ast_domain.NewElementNode("div", nil, []*ast_domain.TemplateNode{ast_domain.NewTextNode("hidden")})
	deadBanner.SetDirective(ast_domain.DirectiveIf, &ast_domain.Directive{
		Type:          ast_domain.DirectiveIf,
		Expression:    partialStateMember(dataVar, "ShowBanner", "ShowBanner", "bool"),
		GoAnnotations: typedAnnotation("bool"),
	})

	classObj := &ast_domain.ObjectLiteral{
		Pairs: map[string]ast_domain.Expression{
			"active": partialStateMember(dataVar, "IsPositive", "IsPositive", "bool"),
		},
		GoAnnotations: &ast_domain.GoGeneratorAnnotation{
			ResolvedType: &ast_domain.ResolvedTypeInfo{
				CanonicalTypeString: "map[string]bool",
			},
		},
	}
	pill := ast_domain.NewElementNode("span", nil, []*ast_domain.TemplateNode{textNode})
	pill.SetDirective(ast_domain.DirectiveClass, &ast_domain.Directive{
		Type:       ast_domain.DirectiveClass,
		Expression: classObj,
	})
	pill.Key = partialStateMember(dataVar, "Label", "Label", "string")

	root := ast_domain.NewElementNode("section", nil, []*ast_domain.TemplateNode{deadBanner, pill})
	template := &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{root}}

	pageComp := &annotator_dto.VirtualComponent{HashedName: "pages_ops", IsPage: true}
	badgeComp := &annotator_dto.VirtualComponent{
		HashedName: badgeHash,
		RenderPurity: annotator_dto.RenderPurityFacts{
			IsSideEffectFree: true,
			ReturnsNilError:  true,
			ReturnsEmptyMeta: true,
		},
		PureRenderSummary: &annotator_dto.PureRenderSummary{
			Fields: []annotator_dto.PureRenderField{
				{
					Name: "IsPositive",
					Expr: &annotator_dto.PureValueExpr{
						Kind: annotator_dto.PureExprBinary,
						Op:   "&&",
						Left: &annotator_dto.PureValueExpr{
							Kind:  annotator_dto.PureExprBinary,
							Op:    ">",
							Left:  &annotator_dto.PureValueExpr{Kind: annotator_dto.PureExprPropField, PropField: "Count"},
							Right: &annotator_dto.PureValueExpr{Kind: annotator_dto.PureExprIntLit, IntVal: 0},
						},
						Right: &annotator_dto.PureValueExpr{
							Kind: annotator_dto.PureExprUnary,
							Op:   "!",
							Left: &annotator_dto.PureValueExpr{Kind: annotator_dto.PureExprPropField, PropField: "Disabled"},
						},
					},
				},
				{
					Name: "Label",
					Expr: &annotator_dto.PureValueExpr{
						Kind:  annotator_dto.PureExprBinary,
						Op:    "+",
						Left:  &annotator_dto.PureValueExpr{Kind: annotator_dto.PureExprStringLit, StringVal: "Badge: "},
						Right: &annotator_dto.PureValueExpr{Kind: annotator_dto.PureExprPropField, PropField: "Name"},
					},
				},
				{
					Name: "ShowBanner",
					Expr: &annotator_dto.PureValueExpr{
						Kind:  annotator_dto.PureExprBinary,
						Op:    "||",
						Left:  &annotator_dto.PureValueExpr{Kind: annotator_dto.PureExprPropField, PropField: "Disabled"},
						Right: &annotator_dto.PureValueExpr{Kind: annotator_dto.PureExprBoolLit, BoolVal: false},
					},
				},
			},
		},
	}
	invocations := []*annotator_dto.PartialInvocation{
		{
			InvocationKey:     invKey,
			PartialHashedName: badgeHash,
			PassedProps: map[string]ast_domain.PropValue{
				"count":    {Expression: &ast_domain.IntegerLiteral{Value: 5}, GoFieldName: "Count"},
				"disabled": {Expression: &ast_domain.BooleanLiteral{Value: false}, GoFieldName: "Disabled"},
				"name":     {Expression: &ast_domain.StringLiteral{Value: "Pro & Fast"}, GoFieldName: "Name"},
			},
		},
	}
	components := map[string]*annotator_dto.VirtualComponent{
		pageComp.HashedName:  pageComp,
		badgeComp.HashedName: badgeComp,
	}

	policy := midend_dto.DefaultPolicy()
	policy.Targets = policy.Targets.With(midend_dto.TargetHTML, midend_dto.KindsOf(midend_dto.ComponentPage))
	policy.VerifyAfterPasses = true

	result, err := midend_domain.Compile(t.Context(), midend_domain.DefaultCompilerDependencies(nil), midend_dto.CompileRequest{
		Template:      template,
		MainComponent: pageComp,
		Components:    components,
		Invocations:   invocations,
		Policy:        policy,
		Kind:          midend_dto.ComponentPage,
	})
	require.NoError(t, err)
	require.NotNil(t, result.Stream)

	assert.NotContains(t, result.Stream.StaticText, "hidden", "p-if=false branch must fold away via DCE")
	assert.Contains(t, result.Stream.StaticText, `class="active"`, "p-class with folded true must become static class")
	assert.Contains(t, result.Stream.StaticText, "Badge: Pro &amp; Fast", "RichText folded literal must be HTML-escaped in StaticText")

	foundKeyFNV := false
	for _, op := range result.Stream.Ops {
		if op.Kind == midend_dto.OpWriteExpr && op.Format == midend_dto.ExprFormatFNVString {
			foundKeyFNV = true
		}
	}
	assert.True(t, foundKeyFNV, "p-key string expression must retain FNV hashing")
}

func TestSpecialisePartials_PassThroughPropsAndLoopShadowing(t *testing.T) {
	t.Parallel()

	const (
		cardHash = "partials_card_5678"
		invKey   = "card_1"
		dataVar  = cardHash + "Data_" + invKey
	)

	titleExpr := &ast_domain.MemberExpression{
		Base:          partialStateMember(dataVar, "Article", "Article", "Article"),
		Property:      &ast_domain.Identifier{Name: "Title"},
		GoAnnotations: typedAnnotation("string"),
	}
	heading := ast_domain.NewElementNode("h2", nil, nil)
	heading.SetDirective(ast_domain.DirectiveText, &ast_domain.Directive{
		Type:          ast_domain.DirectiveText,
		Expression:    titleExpr,
		GoAnnotations: typedAnnotation("string"),
	})

	shadowedTitleExpr := &ast_domain.MemberExpression{
		Base:          partialStateMember(dataVar, "Article", "Article", "Article"),
		Property:      &ast_domain.Identifier{Name: "Title"},
		GoAnnotations: typedAnnotation("string"),
	}
	innerLoopItem := ast_domain.NewElementNode("li", nil, nil)
	innerLoopItem.SetDirective(ast_domain.DirectiveFor, &ast_domain.Directive{
		Type: ast_domain.DirectiveFor,
		Expression: &ast_domain.ForInExpression{
			ItemVariable: &ast_domain.Identifier{Name: "a"},
			Collection:   &ast_domain.Identifier{Name: "tags", GoAnnotations: &ast_domain.GoGeneratorAnnotation{BaseCodeGenVarName: new("tags")}},
		},
	})
	innerLoopItem.SetDirective(ast_domain.DirectiveText, &ast_domain.Directive{
		Type:          ast_domain.DirectiveText,
		Expression:    shadowedTitleExpr,
		GoAnnotations: typedAnnotation("string"),
	})

	cardRoot := ast_domain.NewElementNode("article", nil, []*ast_domain.TemplateNode{heading, innerLoopItem})
	cardRoot.GoAnnotations = &ast_domain.GoGeneratorAnnotation{
		PartialInfo: &ast_domain.PartialInvocationInfo{
			InvocationKey:      invKey,
			PartialPackageName: cardHash,
		},
	}

	outerFor := ast_domain.NewElementNode("div", nil, []*ast_domain.TemplateNode{cardRoot})
	outerFor.SetDirective(ast_domain.DirectiveFor, &ast_domain.Directive{
		Type: ast_domain.DirectiveFor,
		Expression: &ast_domain.ForInExpression{
			ItemVariable: &ast_domain.Identifier{Name: "a"},
			Collection:   &ast_domain.Identifier{Name: "articles", GoAnnotations: &ast_domain.GoGeneratorAnnotation{BaseCodeGenVarName: new("articles")}},
		},
	})

	template := &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{outerFor}}
	snapshot, err := verify.CaptureTreeSnapshot(template)
	require.NoError(t, err)

	cardComp := &annotator_dto.VirtualComponent{
		HashedName: cardHash,
		RenderPurity: annotator_dto.RenderPurityFacts{
			IsSideEffectFree: true,
			ReturnsNilError:  true,
			ReturnsEmptyMeta: true,
		},
		PureRenderSummary: &annotator_dto.PureRenderSummary{
			Fields: []annotator_dto.PureRenderField{
				{Name: "Article", Expr: &annotator_dto.PureValueExpr{Kind: annotator_dto.PureExprPropField, PropField: "Article"}},
			},
		},
	}

	passedArticle := &ast_domain.Identifier{
		Name: "a",
		GoAnnotations: &ast_domain.GoGeneratorAnnotation{
			BaseCodeGenVarName: new("a"),
			ResolvedType:       &ast_domain.ResolvedTypeInfo{CanonicalTypeString: "Article"},
		},
	}
	invocations := []*annotator_dto.PartialInvocation{
		{
			InvocationKey:     invKey,
			PartialHashedName: cardHash,
			PassedProps: map[string]ast_domain.PropValue{
				"article": {Expression: passedArticle, GoFieldName: "Article"},
			},
		},
	}
	components := map[string]*annotator_dto.VirtualComponent{cardHash: cardComp}

	cloned, cloneErr := template.Clone()
	require.NoError(t, cloneErr)
	var bounds passes.SlabBounds
	require.NoError(t, passes.CountSpecialisePartials(&bounds, cloned.RootNodes[0]))
	slabs := midend_domain.NewSlabs(bounds)

	outcome, err := passes.SpecialisePartials(cloned, slabs, invocations, components, nil)
	require.NoError(t, err)
	assert.True(t, outcome.Changed)
	assert.Equal(t, 1, outcome.Rewrites, "only unshadowed read should rewrite to pass-through prop")

	rewrittenCard := cloned.RootNodes[0].Children[0]
	headingMember, ok := rewrittenCard.Children[0].GetDirective(ast_domain.DirectiveText).Expression.(*ast_domain.MemberExpression)
	require.True(t, ok)
	headingBase, ok := headingMember.Base.(*ast_domain.Identifier)
	require.True(t, ok)
	assert.Equal(t, "a", headingBase.Name)

	shadowedMember, ok := rewrittenCard.Children[1].GetDirective(ast_domain.DirectiveText).Expression.(*ast_domain.MemberExpression)
	require.True(t, ok)
	_, stillNestedMember := shadowedMember.Base.(*ast_domain.MemberExpression)
	assert.True(t, stillNestedMember, "shadowed inner loop read must keep partial state access")
	require.NoError(t, snapshot.VerifyUnchanged(template))
}

func TestSpecialisePartials_BoundsAndOverflowGuards(t *testing.T) {
	t.Parallel()

	const (
		compHash = "partials_bounds_9999"
		invKey   = "b1"
		dataVar  = compHash + "Data_" + invKey
	)

	hugeStr := strings.Repeat("x", 40_000)
	node := ast_domain.NewElementNode("div", nil, nil)
	node.SetDynamicAttributes([]ast_domain.DynamicAttribute{
		{Name: "data-overflow", Expression: partialStateMember(dataVar, "Overflow", "Overflow", "int")},
		{Name: "data-huge", Expression: partialStateMember(dataVar, "Huge", "Huge", "string")},
		{Name: "data-custom", Expression: partialStateMember(dataVar, "Custom", "Custom", "myPkg.CustomClass")},
	})

	template := &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{node}}
	comp := &annotator_dto.VirtualComponent{
		HashedName: compHash,
		RenderPurity: annotator_dto.RenderPurityFacts{
			IsSideEffectFree: true,
			ReturnsNilError:  true,
			ReturnsEmptyMeta: true,
		},
		PureRenderSummary: &annotator_dto.PureRenderSummary{
			Fields: []annotator_dto.PureRenderField{
				{
					Name: "Custom",
					Expr: &annotator_dto.PureValueExpr{Kind: annotator_dto.PureExprStringLit, StringVal: "safe"},
				},
				{
					Name: "Huge",
					Expr: &annotator_dto.PureValueExpr{
						Kind:  annotator_dto.PureExprBinary,
						Op:    "+",
						Left:  &annotator_dto.PureValueExpr{Kind: annotator_dto.PureExprStringLit, StringVal: hugeStr},
						Right: &annotator_dto.PureValueExpr{Kind: annotator_dto.PureExprStringLit, StringVal: hugeStr},
					},
				},
				{
					Name: "Overflow",
					Expr: &annotator_dto.PureValueExpr{
						Kind:  annotator_dto.PureExprBinary,
						Op:    "+",
						Left:  &annotator_dto.PureValueExpr{Kind: annotator_dto.PureExprIntLit, IntVal: math.MaxInt64},
						Right: &annotator_dto.PureValueExpr{Kind: annotator_dto.PureExprIntLit, IntVal: 1},
					},
				},
			},
		},
	}

	invocations := []*annotator_dto.PartialInvocation{{InvocationKey: invKey, PartialHashedName: compHash}}
	components := map[string]*annotator_dto.VirtualComponent{compHash: comp}

	var bounds passes.SlabBounds
	require.NoError(t, passes.CountSpecialisePartials(&bounds, template.RootNodes[0]))
	outcome, err := passes.SpecialisePartials(mustTemplateClone(t, template), midend_domain.NewSlabs(bounds), invocations, components, nil)
	require.NoError(t, err)
	assert.False(t, outcome.Changed)
	assert.Zero(t, outcome.Rewrites)
}

func TestSpecialisePartials_NestedExpressionShapesAndOperators(t *testing.T) {
	t.Parallel()

	const (
		compHash = "partials_nested_4321"
		invKey   = "n1"
		dataVar  = compHash + "Data_" + invKey
	)

	node := ast_domain.NewElementNode("div", nil, nil)
	node.SetDynamicAttributes([]ast_domain.DynamicAttribute{
		{
			Name: "data-ternary",
			Expression: &ast_domain.TernaryExpression{
				Condition:  partialStateMember(dataVar, "NotEq", "NotEq", "bool"),
				Consequent: partialStateMember(dataVar, "NegInt", "NegInt", "int"),
				Alternate:  &ast_domain.IntegerLiteral{Value: 0},
			},
		},
		{
			Name: "data-binary",
			Expression: &ast_domain.BinaryExpression{
				Left:     partialStateMember(dataVar, "IntSum", "IntSum", "int"),
				Operator: "+",
				Right:    &ast_domain.IntegerLiteral{Value: 1},
			},
		},
		{
			Name: "data-unary",
			Expression: &ast_domain.UnaryExpression{
				Operator: "!",
				Right:    partialStateMember(dataVar, "StrLt", "StrLt", "bool"),
			},
		},
		{
			Name: "data-tpl",
			Expression: &ast_domain.TemplateLiteral{
				Parts: []ast_domain.TemplateLiteralPart{
					{IsLiteral: true, Literal: "v="},
					{IsLiteral: false, Expression: partialStateMember(dataVar, "StrLe", "StrLe", "bool")},
				},
			},
		},
		{
			Name: "data-arr",
			Expression: &ast_domain.ArrayLiteral{
				Elements: []ast_domain.Expression{partialStateMember(dataVar, "IntGe", "IntGe", "bool")},
			},
		},
		{
			Name: "data-idx",
			Expression: &ast_domain.IndexExpression{
				Base:  &ast_domain.Identifier{Name: "arr"},
				Index: partialStateMember(dataVar, "IntSum", "IntSum", "int"),
			},
		},
		{
			Name: "data-call",
			Expression: &ast_domain.CallExpression{
				Callee: &ast_domain.Identifier{Name: "fmt"},
				Args:   []ast_domain.Expression{partialStateMember(dataVar, "StrGt", "StrGt", "bool")},
			},
		},
		{
			Name: "data-merge",
			Expression: midend_dto.NewStaticMerge(
				"base",
				partialStateMember(dataVar, "StrGe", "StrGe", "bool"),
			),
		},
	})
	node.SetBinds(map[string]*ast_domain.Directive{
		"data-bound": {
			Type:       ast_domain.DirectiveBind,
			Expression: partialStateMember(dataVar, "IntLt", "IntLt", "bool"),
		},
	})

	comp := &annotator_dto.VirtualComponent{
		HashedName: compHash,
		RenderPurity: annotator_dto.RenderPurityFacts{
			IsSideEffectFree: true,
			ReturnsNilError:  true,
			ReturnsEmptyMeta: true,
		},
		PureRenderSummary: &annotator_dto.PureRenderSummary{
			Fields: []annotator_dto.PureRenderField{
				{
					Name: "IntGe",
					Expr: &annotator_dto.PureValueExpr{
						Kind:  annotator_dto.PureExprBinary,
						Op:    ">=",
						Left:  &annotator_dto.PureValueExpr{Kind: annotator_dto.PureExprPropField, PropField: "Num"},
						Right: &annotator_dto.PureValueExpr{Kind: annotator_dto.PureExprIntLit, IntVal: -5},
					},
				},
				{
					Name: "IntLt",
					Expr: &annotator_dto.PureValueExpr{
						Kind:  annotator_dto.PureExprBinary,
						Op:    "<",
						Left:  &annotator_dto.PureValueExpr{Kind: annotator_dto.PureExprPropField, PropField: "Num"},
						Right: &annotator_dto.PureValueExpr{Kind: annotator_dto.PureExprIntLit, IntVal: 0},
					},
				},
				{
					Name: "IntSum",
					Expr: &annotator_dto.PureValueExpr{
						Kind:  annotator_dto.PureExprBinary,
						Op:    "+",
						Left:  &annotator_dto.PureValueExpr{Kind: annotator_dto.PureExprPropField, PropField: "Num"},
						Right: &annotator_dto.PureValueExpr{Kind: annotator_dto.PureExprIntLit, IntVal: 10},
					},
				},
				{
					Name: "NegInt",
					Expr: &annotator_dto.PureValueExpr{
						Kind: annotator_dto.PureExprUnary,
						Op:   "-",
						Left: &annotator_dto.PureValueExpr{Kind: annotator_dto.PureExprIntLit, IntVal: 7},
					},
				},
				{
					Name: "NotEq",
					Expr: &annotator_dto.PureValueExpr{
						Kind:  annotator_dto.PureExprBinary,
						Op:    "!=",
						Left:  &annotator_dto.PureValueExpr{Kind: annotator_dto.PureExprPropField, PropField: "Flag"},
						Right: &annotator_dto.PureValueExpr{Kind: annotator_dto.PureExprBoolLit, BoolVal: false},
					},
				},
				{
					Name: "StrGe",
					Expr: &annotator_dto.PureValueExpr{
						Kind:  annotator_dto.PureExprBinary,
						Op:    ">=",
						Left:  &annotator_dto.PureValueExpr{Kind: annotator_dto.PureExprStringLit, StringVal: "b"},
						Right: &annotator_dto.PureValueExpr{Kind: annotator_dto.PureExprStringLit, StringVal: "b"},
					},
				},
				{
					Name: "StrGt",
					Expr: &annotator_dto.PureValueExpr{
						Kind:  annotator_dto.PureExprBinary,
						Op:    ">",
						Left:  &annotator_dto.PureValueExpr{Kind: annotator_dto.PureExprStringLit, StringVal: "b"},
						Right: &annotator_dto.PureValueExpr{Kind: annotator_dto.PureExprStringLit, StringVal: "a"},
					},
				},
				{
					Name: "StrLe",
					Expr: &annotator_dto.PureValueExpr{
						Kind:  annotator_dto.PureExprBinary,
						Op:    "<=",
						Left:  &annotator_dto.PureValueExpr{Kind: annotator_dto.PureExprStringLit, StringVal: "a"},
						Right: &annotator_dto.PureValueExpr{Kind: annotator_dto.PureExprStringLit, StringVal: "a"},
					},
				},
				{
					Name: "StrLt",
					Expr: &annotator_dto.PureValueExpr{
						Kind:  annotator_dto.PureExprBinary,
						Op:    "<",
						Left:  &annotator_dto.PureValueExpr{Kind: annotator_dto.PureExprStringLit, StringVal: "a"},
						Right: &annotator_dto.PureValueExpr{Kind: annotator_dto.PureExprStringLit, StringVal: "b"},
					},
				},
			},
		},
	}

	invocations := []*annotator_dto.PartialInvocation{
		{
			InvocationKey:     invKey,
			PartialHashedName: compHash,
			PassedProps: map[string]ast_domain.PropValue{
				"num":  {Expression: &ast_domain.UnaryExpression{Operator: "-", Right: &ast_domain.IntegerLiteral{Value: 3}}, GoFieldName: "Num"},
				"flag": {Expression: &ast_domain.UnaryExpression{Operator: "!", Right: &ast_domain.BooleanLiteral{Value: false}}, GoFieldName: "Flag"},
			},
		},
	}
	components := map[string]*annotator_dto.VirtualComponent{compHash: comp}
	template := &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{node}}

	cloned, cloneErr := template.Clone()
	require.NoError(t, cloneErr)
	var bounds passes.SlabBounds
	require.NoError(t, passes.CountSpecialisePartials(&bounds, cloned.RootNodes[0]))
	outcome, err := passes.SpecialisePartials(cloned, midend_domain.NewSlabs(bounds), invocations, components, nil)
	require.NoError(t, err)
	assert.True(t, outcome.Changed)
	assert.Equal(t, 10, outcome.Rewrites)

	rewrittenNode := cloned.RootNodes[0]
	boundBool, ok := rewrittenNode.Binds()["data-bound"].Expression.(*ast_domain.BooleanLiteral)
	require.True(t, ok)
	assert.True(t, boundBool.Value)

	ternary, ok := rewrittenNode.DynamicAttributes()[0].Expression.(*ast_domain.TernaryExpression)
	require.True(t, ok)
	negUnary, ok := ternary.Consequent.(*ast_domain.UnaryExpression)
	require.True(t, ok)
	assert.Equal(t, ast_domain.UnaryOp("-"), negUnary.Operator)
}

func TestSpecialisePartials_IndicesNegativeLiteralAndFailClosedType(t *testing.T) {
	t.Parallel()

	const (
		compHash = "partials_edge_7777"
		invKey   = "e1"
		dataVar  = compHash + "Data_" + invKey
	)

	indexMember := partialStateMember(dataVar, "Idx", "Idx", "int")
	negMember := partialStateMember(dataVar, "Neg", "Neg", "int")
	untypedMember := &ast_domain.MemberExpression{
		Base: &ast_domain.Identifier{
			Name:          "data",
			GoAnnotations: &ast_domain.GoGeneratorAnnotation{BaseCodeGenVarName: new(dataVar)},
		},
		Property:      &ast_domain.Identifier{Name: "Label"},
		GoAnnotations: &ast_domain.GoGeneratorAnnotation{ResolvedType: &ast_domain.ResolvedTypeInfo{CanonicalTypeString: ""}},
	}

	idxExpr := &ast_domain.IndexExpression{
		Base:    &ast_domain.Identifier{Name: "matrix"},
		Index:   indexMember,
		Indices: []ast_domain.Expression{indexMember, partialStateMember(dataVar, "Col", "Col", "int")},
	}

	textNode := &ast_domain.TemplateNode{NodeType: ast_domain.NodeText}
	textNode.SetRichText([]ast_domain.TextPart{
		{
			IsLiteral:     false,
			Expression:    negMember,
			GoAnnotations: &ast_domain.GoGeneratorAnnotation{BaseCodeGenVarName: new(dataVar)},
		},
	})

	node := ast_domain.NewElementNode("div", nil, []*ast_domain.TemplateNode{textNode})
	node.SetDynamicAttributes([]ast_domain.DynamicAttribute{
		{Name: "data-cell", Expression: idxExpr},
		{Name: "data-untyped", Expression: untypedMember},
	})

	comp := &annotator_dto.VirtualComponent{
		HashedName: compHash,
		RenderPurity: annotator_dto.RenderPurityFacts{
			IsSideEffectFree: true,
			ReturnsNilError:  true,
			ReturnsEmptyMeta: true,
		},
		PureRenderSummary: &annotator_dto.PureRenderSummary{
			Fields: []annotator_dto.PureRenderField{
				{Name: "Idx", Expr: &annotator_dto.PureValueExpr{Kind: annotator_dto.PureExprIntLit, IntVal: 1}},
				{Name: "Col", Expr: &annotator_dto.PureValueExpr{Kind: annotator_dto.PureExprIntLit, IntVal: 2}},
				{Name: "Neg", Expr: &annotator_dto.PureValueExpr{Kind: annotator_dto.PureExprIntLit, IntVal: -5}},
				{Name: "Label", Expr: &annotator_dto.PureValueExpr{Kind: annotator_dto.PureExprStringLit, StringVal: "hello"}},
			},
		},
	}

	invocations := []*annotator_dto.PartialInvocation{{InvocationKey: invKey, PartialHashedName: compHash}}
	components := map[string]*annotator_dto.VirtualComponent{compHash: comp}
	template := &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{node}}

	cloned, cloneErr := template.Clone()
	require.NoError(t, cloneErr)
	var bounds passes.SlabBounds
	require.NoError(t, passes.CountSpecialisePartials(&bounds, cloned.RootNodes[0]))
	outcome, err := passes.SpecialisePartials(cloned, midend_domain.NewSlabs(bounds), invocations, components, nil)
	require.NoError(t, err)
	assert.True(t, outcome.Changed)

	rewrittenNode := cloned.RootNodes[0]
	rewrittenIdx, ok := rewrittenNode.DynamicAttributes()[0].Expression.(*ast_domain.IndexExpression)
	require.True(t, ok)
	require.Len(t, rewrittenIdx.Indices, 2)
	firstLit, ok := rewrittenIdx.Indices[0].(*ast_domain.IntegerLiteral)
	require.True(t, ok)
	assert.Equal(t, int64(1), firstLit.Value)
	secondLit, ok := rewrittenIdx.Indices[1].(*ast_domain.IntegerLiteral)
	require.True(t, ok)
	assert.Equal(t, int64(2), secondLit.Value)

	_, stillMember := rewrittenNode.DynamicAttributes()[1].Expression.(*ast_domain.MemberExpression)
	assert.True(t, stillMember, "empty CanonicalTypeString must fail closed in isCompatibleConstType")

	rewrittenPart := rewrittenNode.Children[0].RichText()[0]
	_, isNegUnary := rewrittenPart.Expression.(*ast_domain.UnaryExpression)
	assert.True(t, isNegUnary)
	assert.Nil(t, rewrittenPart.GoAnnotations.BaseCodeGenVarName)
}

func TestSpecialisePartials_EdgeCases(t *testing.T) {
	t.Parallel()

	t.Run("rejects MinInt64 and out-of-range or folded sub-64-bit integers", func(t *testing.T) {
		t.Parallel()

		const (
			compHash = "partials_intedge_1111"
			invKey   = "i1"
			dataVar  = compHash + "Data_" + invKey
		)

		node := ast_domain.NewElementNode("div", nil, nil)
		node.SetDynamicAttributes([]ast_domain.DynamicAttribute{
			{Name: "data-min64", Expression: partialStateMember(dataVar, "Min64", "Min64", "int64")},
			{Name: "data-int8-add", Expression: partialStateMember(dataVar, "Sum8", "Sum8", "int8")},
			{Name: "data-int8-oor", Expression: partialStateMember(dataVar, "Big8", "Big8", "int8")},
			{Name: "data-int16-oor", Expression: partialStateMember(dataVar, "Big16", "Big16", "int16")},
			{Name: "data-int32-oor", Expression: partialStateMember(dataVar, "Big32", "Big32", "int32")},
			{Name: "data-int8-ok", Expression: partialStateMember(dataVar, "Ok8", "Ok8", "int8")},
		})

		comp := &annotator_dto.VirtualComponent{
			HashedName: compHash,
			RenderPurity: annotator_dto.RenderPurityFacts{
				IsSideEffectFree: true,
				ReturnsNilError:  true,
				ReturnsEmptyMeta: true,
			},
			PureRenderSummary: &annotator_dto.PureRenderSummary{
				Fields: []annotator_dto.PureRenderField{
					{Name: "Min64", Expr: &annotator_dto.PureValueExpr{Kind: annotator_dto.PureExprIntLit, IntVal: math.MinInt64}},
					{
						Name: "Sum8",
						Expr: &annotator_dto.PureValueExpr{
							Kind:  annotator_dto.PureExprBinary,
							Op:    "+",
							Left:  &annotator_dto.PureValueExpr{Kind: annotator_dto.PureExprIntLit, IntVal: 100},
							Right: &annotator_dto.PureValueExpr{Kind: annotator_dto.PureExprIntLit, IntVal: 100},
						},
					},
					{Name: "Big8", Expr: &annotator_dto.PureValueExpr{Kind: annotator_dto.PureExprIntLit, IntVal: 200}},
					{Name: "Big16", Expr: &annotator_dto.PureValueExpr{Kind: annotator_dto.PureExprIntLit, IntVal: 40000}},
					{Name: "Big32", Expr: &annotator_dto.PureValueExpr{Kind: annotator_dto.PureExprIntLit, IntVal: math.MaxInt32 + 1}},
					{Name: "Ok8", Expr: &annotator_dto.PureValueExpr{Kind: annotator_dto.PureExprIntLit, IntVal: 42}},
				},
			},
		}

		invocations := []*annotator_dto.PartialInvocation{{InvocationKey: invKey, PartialHashedName: compHash}}
		components := map[string]*annotator_dto.VirtualComponent{compHash: comp}
		template := &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{node}}

		var bounds passes.SlabBounds
		require.NoError(t, passes.CountSpecialisePartials(&bounds, template.RootNodes[0]))
		outcome, err := passes.SpecialisePartials(template, midend_domain.NewSlabs(bounds), invocations, components, nil)
		require.NoError(t, err)
		assert.True(t, outcome.Changed)
		assert.Equal(t, 1, outcome.Rewrites, "only in-range non-added int8 literal should specialise")

		attrs := template.RootNodes[0].DynamicAttributes()
		for index := range 5 {
			_, stillMember := attrs[index].Expression.(*ast_domain.MemberExpression)
			assert.True(t, stillMember, "attr %s must stay unrewritten", attrs[index].Name)
		}
		okLit, ok := attrs[5].Expression.(*ast_domain.IntegerLiteral)
		require.True(t, ok)
		assert.Equal(t, int64(42), okLit.Value)
	})

	t.Run("dotted BaseCodeGenVarName pass-through respects inner loop shadowing", func(t *testing.T) {
		t.Parallel()

		const (
			compHash = "partials_shadow_2222"
			invKey   = "s1"
			dataVar  = compHash + "Data_" + invKey
		)

		innerSpan := ast_domain.NewElementNode("span", nil, nil)
		innerSpan.SetDynamicAttributes([]ast_domain.DynamicAttribute{
			{Name: "title", Expression: partialStateMember(dataVar, "Title", "Title", "string")},
		})
		innerLoop := ast_domain.NewElementNode("li", nil, []*ast_domain.TemplateNode{innerSpan})
		innerLoop.SetDirective(ast_domain.DirectiveFor, &ast_domain.Directive{
			Type: ast_domain.DirectiveFor,
			Expression: &ast_domain.ForInExpression{
				ItemVariable: &ast_domain.Identifier{Name: "row"},
				Collection:   &ast_domain.Identifier{Name: "rows"},
			},
		})
		partialRoot := ast_domain.NewElementNode("ul", nil, []*ast_domain.TemplateNode{innerLoop})
		partialRoot.GoAnnotations = &ast_domain.GoGeneratorAnnotation{
			PartialInfo: &ast_domain.PartialInvocationInfo{
				InvocationKey:      invKey,
				PartialPackageName: compHash,
			},
		}

		passedTitle := &ast_domain.Identifier{
			Name: "title",
			GoAnnotations: &ast_domain.GoGeneratorAnnotation{
				BaseCodeGenVarName: new("row.Title"),
				ResolvedType:       &ast_domain.ResolvedTypeInfo{CanonicalTypeString: "string"},
			},
		}
		comp := &annotator_dto.VirtualComponent{
			HashedName: compHash,
			RenderPurity: annotator_dto.RenderPurityFacts{
				IsSideEffectFree: true,
				ReturnsNilError:  true,
				ReturnsEmptyMeta: true,
			},
			PureRenderSummary: &annotator_dto.PureRenderSummary{
				Fields: []annotator_dto.PureRenderField{
					{Name: "Title", Expr: &annotator_dto.PureValueExpr{Kind: annotator_dto.PureExprPropField, PropField: "Title"}},
				},
			},
		}
		invocations := []*annotator_dto.PartialInvocation{{
			InvocationKey:     invKey,
			PartialHashedName: compHash,
			PassedProps: map[string]ast_domain.PropValue{
				"title": {Expression: passedTitle, GoFieldName: "Title"},
			},
		}}
		components := map[string]*annotator_dto.VirtualComponent{compHash: comp}
		template := &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{partialRoot}}

		var bounds passes.SlabBounds
		require.NoError(t, passes.CountSpecialisePartials(&bounds, template.RootNodes[0]))
		outcome, err := passes.SpecialisePartials(template, midend_domain.NewSlabs(bounds), invocations, components, nil)
		require.NoError(t, err)
		assert.False(t, outcome.Changed, "pass-through rooted at shadowed 'row' from 'row.Title' must not substitute")
	})

	t.Run("sanitises GoAnnotations on DynamicAttribute, p-bind, and single-instance directives", func(t *testing.T) {
		t.Parallel()

		const (
			compHash = "partials_sanitise_3333"
			invKey   = "san1"
			dataVar  = compHash + "Data_" + invKey
		)

		staleAnn := func(canonicalType string) *ast_domain.GoGeneratorAnnotation {
			return &ast_domain.GoGeneratorAnnotation{
				ResolvedType:        &ast_domain.ResolvedTypeInfo{CanonicalTypeString: canonicalType},
				Symbol:              &ast_domain.ResolvedSymbol{Name: "Label"},
				BaseCodeGenVarName:  new(dataVar),
				SourceInvocationKey: new(invKey),
			}
		}

		node := ast_domain.NewElementNode("div", nil, nil)
		node.SetDynamicAttributes([]ast_domain.DynamicAttribute{
			{
				Name:          "title",
				Expression:    partialStateMember(dataVar, "Label", "Label", "string"),
				GoAnnotations: staleAnn("string"),
			},
		})
		node.SetBinds(map[string]*ast_domain.Directive{
			"aria-label": {
				Type:          ast_domain.DirectiveBind,
				Arg:           "aria-label",
				Expression:    partialStateMember(dataVar, "Label", "Label", "string"),
				GoAnnotations: staleAnn("string"),
			},
		})
		node.SetDirective(ast_domain.DirectiveText, &ast_domain.Directive{
			Type:          ast_domain.DirectiveText,
			Expression:    partialStateMember(dataVar, "Label", "Label", "string"),
			GoAnnotations: staleAnn("string"),
		})

		comp := &annotator_dto.VirtualComponent{
			HashedName: compHash,
			RenderPurity: annotator_dto.RenderPurityFacts{
				IsSideEffectFree: true,
				ReturnsNilError:  true,
				ReturnsEmptyMeta: true,
			},
			PureRenderSummary: &annotator_dto.PureRenderSummary{
				Fields: []annotator_dto.PureRenderField{
					{Name: "Label", Expr: &annotator_dto.PureValueExpr{Kind: annotator_dto.PureExprStringLit, StringVal: "hello"}},
				},
			},
		}
		invocations := []*annotator_dto.PartialInvocation{{InvocationKey: invKey, PartialHashedName: compHash}}
		components := map[string]*annotator_dto.VirtualComponent{compHash: comp}
		template := &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{node}}

		var bounds passes.SlabBounds
		require.NoError(t, passes.CountSpecialisePartials(&bounds, template.RootNodes[0]))
		outcome, err := passes.SpecialisePartials(template, midend_domain.NewSlabs(bounds), invocations, components, nil)
		require.NoError(t, err)
		assert.True(t, outcome.Changed)
		assert.Equal(t, 3, outcome.Rewrites)

		rewritten := template.RootNodes[0]
		dynAnn := rewritten.DynamicAttributes()[0].GoAnnotations
		require.NotNil(t, dynAnn)
		assert.Nil(t, dynAnn.Symbol)
		assert.Nil(t, dynAnn.BaseCodeGenVarName)
		assert.Nil(t, dynAnn.SourceInvocationKey)

		bindAnn := rewritten.Binds()["aria-label"].GoAnnotations
		require.NotNil(t, bindAnn)
		assert.Nil(t, bindAnn.Symbol)
		assert.Nil(t, bindAnn.BaseCodeGenVarName)
		assert.Nil(t, bindAnn.SourceInvocationKey)

		dirAnn := rewritten.GetDirective(ast_domain.DirectiveText).GoAnnotations
		require.NotNil(t, dirAnn)
		assert.Nil(t, dirAnn.Symbol)
		assert.Nil(t, dirAnn.BaseCodeGenVarName)
		assert.Nil(t, dirAnn.SourceInvocationKey)
	})
}

func mustTemplateClone(t testing.TB, template *ast_domain.TemplateAST) *ast_domain.TemplateAST {
	t.Helper()
	copied, err := template.Clone()
	require.NoError(t, err)
	return copied
}
