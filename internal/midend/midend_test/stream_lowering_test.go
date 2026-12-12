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

package midend_test

import (
	goast "go/ast"
	"go/parser"
	"go/token"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/midend/midend_domain"
	"piko.sh/piko/internal/midend/midend_domain/analysis"
	"piko.sh/piko/internal/midend/midend_domain/passes"
	"piko.sh/piko/internal/midend/midend_dto"
)

func TestStreamLowering_StaticElementsVoidSVGShapesAndComments(t *testing.T) {
	t.Parallel()

	inputNode := ast_domain.NewElementNode("input", []ast_domain.HTMLAttribute{{Name: "type", Value: "email"}}, nil)
	breakNode := ast_domain.NewElementNode("br", nil, nil)
	pathNode := ast_domain.NewElementNode("path", []ast_domain.HTMLAttribute{{Name: "d", Value: "M0 0 L10 10"}}, nil)
	circleNode := ast_domain.NewElementNode("circle", []ast_domain.HTMLAttribute{{Name: "r", Value: "4"}}, nil)
	svgContainer := ast_domain.NewElementNode("svg", []ast_domain.HTMLAttribute{{Name: "viewBox", Value: "0 0 16 16"}}, []*ast_domain.TemplateNode{
		pathNode,
		circleNode,
	})
	commentNode := &ast_domain.TemplateNode{NodeType: ast_domain.NodeComment, TextContent: " keep or strip "}
	section := ast_domain.NewElementNode("section", []ast_domain.HTMLAttribute{{Name: "class", Value: "wrap"}}, []*ast_domain.TemplateNode{
		ast_domain.NewTextNode("Hello & welcome"),
		breakNode,
		inputNode,
		svgContainer,
		commentNode,
	})
	template := &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{section}}

	t.Run("keeps comments when StripHTMLComments is false", func(t *testing.T) {
		t.Parallel()
		result := compileTargetHTML(t, template, "page_static_comments", nil, func(policy *midend_dto.Policy) {
			policy.StripHTMLComments = false
		}, false)

		assert.True(t, result.Stream.IsPureStream())
		assert.True(t, result.Stream.HasCapability(midend_dto.CapHasComments))
		assert.Contains(
			t,
			result.Stream.StaticText,
			`Hello &amp; welcome<br partial="page_static_comments" /><input partial="page_static_comments" type="email" /><svg partial="page_static_comments" viewBox="0 0 16 16"><path partial="page_static_comments" d="M0 0 L10 10" /><circle partial="page_static_comments" r="4" /></svg>`,
		)
		assert.True(t, hasStreamOp(result.Stream, midend_dto.OpComment))
	})

	t.Run("strips comments when StripHTMLComments is true", func(t *testing.T) {
		t.Parallel()
		result := compileTargetHTML(t, template, "page_static_stripped", nil, func(policy *midend_dto.Policy) {
			policy.StripHTMLComments = true
		}, false)

		assert.True(t, result.Stream.IsPureStream())
		assert.False(t, result.Stream.HasCapability(midend_dto.CapHasComments))
		assert.False(t, hasStreamOp(result.Stream, midend_dto.OpComment))
		require.Len(t, result.Stream.Ops, 1, "entire static tree with stripped comments coalesces into one OpLiteral")
		assert.Equal(t, midend_dto.OpLiteral, result.Stream.Ops[0].Kind)
	})
}

func TestStreamLowering_DynamicTextPTextPHTMLAndPModel(t *testing.T) {
	t.Parallel()

	richText := &ast_domain.TemplateNode{NodeType: ast_domain.NodeText}
	richText.SetRichText([]ast_domain.TextPart{
		{IsLiteral: true, Literal: "Total: "},
		{IsLiteral: false, Expression: typedIdent("total", "int64")},
		{IsLiteral: true, Literal: " for "},
		{IsLiteral: false, Expression: typedIdent("userName", "string")},
	})

	pTextEl := ast_domain.NewElementNode("span", nil, []*ast_domain.TemplateNode{ast_domain.NewTextNode("placeholder")})
	pTextEl.SetDirective(ast_domain.DirectiveText, &ast_domain.Directive{
		Type:       ast_domain.DirectiveText,
		Expression: typedIdent("headline", "string"),
	})

	pHTMLEl := ast_domain.NewElementNode("div", nil, []*ast_domain.TemplateNode{ast_domain.NewTextNode("placeholder")})
	pHTMLEl.SetDirective(ast_domain.DirectiveHTML, &ast_domain.Directive{
		Type:       ast_domain.DirectiveHTML,
		Expression: typedIdent("trustedMarkup", "string"),
	})

	pModelEl := ast_domain.NewElementNode("input", []ast_domain.HTMLAttribute{{Name: "type", Value: "text"}}, nil)
	pModelEl.SetDirective(ast_domain.DirectiveModel, &ast_domain.Directive{
		Type:       ast_domain.DirectiveModel,
		Expression: typedIdent("emailInput", "string"),
	})

	template := &ast_domain.TemplateAST{
		RootNodes: []*ast_domain.TemplateNode{richText, pTextEl, pHTMLEl, pModelEl},
	}

	result := compileTargetHTML(t, template, "page_dynamic_text", nil, nil, false)
	assert.True(t, result.Stream.IsPureStream())
	assert.NotContains(t, result.Stream.StaticText, "placeholder")
	assert.True(t, hasStreamOp(result.Stream, midend_dto.OpLet), "p-model emits an OpLet binding")

	var formats []midend_dto.StreamExprFormat
	for _, op := range result.Stream.Ops {
		if op.Kind == midend_dto.OpWriteExpr {
			formats = append(formats, op.Format)
		}
	}
	assert.Equal(t, []midend_dto.StreamExprFormat{
		midend_dto.ExprFormatInt64,
		midend_dto.ExprFormatEscapedString,
		midend_dto.ExprFormatEscapedString,
		midend_dto.ExprFormatRawString,
	}, formats)
}

func TestStreamLowering_ClassStyleAndShowVariants(t *testing.T) {
	t.Parallel()

	boolMapAnn := &ast_domain.GoGeneratorAnnotation{
		ResolvedType: &ast_domain.ResolvedTypeInfo{
			TypeExpression: &goast.MapType{Key: goast.NewIdent("string"), Value: goast.NewIdent("bool")},
		},
	}
	stringMapAnn := &ast_domain.GoGeneratorAnnotation{
		ResolvedType: &ast_domain.ResolvedTypeInfo{
			TypeExpression: &goast.MapType{Key: goast.NewIdent("string"), Value: goast.NewIdent("string")},
		},
	}

	makeClassStyleNode := func() *ast_domain.TemplateNode {
		node := ast_domain.NewElementNode("div", []ast_domain.HTMLAttribute{
			{Name: "class", Value: "panel"},
			{Name: "style", Value: "margin: 0"},
		}, nil)
		node.SetDirective(ast_domain.DirectiveClass, &ast_domain.Directive{
			Type: ast_domain.DirectiveClass,
			Expression: &ast_domain.ObjectLiteral{
				GoAnnotations: boolMapAnn,
				Pairs:         map[string]ast_domain.Expression{"open": typedIdent("isOpen", "bool")},
			},
		})
		node.SetDirective(ast_domain.DirectiveStyle, &ast_domain.Directive{
			Type: ast_domain.DirectiveStyle,
			Expression: &ast_domain.ObjectLiteral{
				GoAnnotations: stringMapAnn,
				Pairs:         map[string]ast_domain.Expression{"color": typedIdent("colour", "string")},
			},
		})
		node.SetDirective(ast_domain.DirectiveShow, &ast_domain.Directive{
			Type:       ast_domain.DirectiveShow,
			Expression: typedIdent("visible", "bool"),
		})
		return node
	}

	t.Run("folded p-class and p-style with p-show", func(t *testing.T) {
		t.Parallel()
		template := &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{makeClassStyleNode()}}
		result := compileTargetHTML(t, template, "page_folded_attrs", nil, nil, false)

		require.Len(t, result.Stream.AttrMetas, 2)
		assert.NotNil(t, result.Stream.AttrMetas[0].ClassParts, "p-class object must fold into ClassParts")
		assert.Equal(t, "panel", result.Stream.AttrMetas[0].StaticValue)
		assert.NotNil(t, result.Stream.AttrMetas[1].StyleDeclarations, "p-style object must fold into StyleDeclarations")
		assert.NotNil(t, result.Stream.AttrMetas[1].ShowExpr, "p-show merges into OpStyleDynamic")
	})

	t.Run("unfolded p-class and p-style when folding passes are disabled", func(t *testing.T) {
		t.Parallel()
		template := &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{makeClassStyleNode()}}
		result := compileTargetHTML(t, template, "page_unfolded_attrs", nil, func(policy *midend_dto.Policy) {
			policy.DisabledPasses = midend_dto.NewDisabledPasses(
				midend_dto.PassFoldClassObjects,
				midend_dto.PassFoldStyleObjects,
			)
		}, false)

		require.Len(t, result.Stream.AttrMetas, 2)
		assert.Nil(t, result.Stream.AttrMetas[0].ClassParts, "unfolded p-class must leave ClassParts nil")
		assert.Equal(t, "panel", result.Stream.AttrMetas[0].StaticValue)
		assert.Nil(t, result.Stream.AttrMetas[1].StyleDeclarations, "unfolded p-style must leave StyleDeclarations nil")
		assert.Equal(t, "margin: 0", result.Stream.AttrMetas[1].StaticValue)
		assert.NotNil(t, result.Stream.AttrMetas[1].ShowExpr)
	})

	t.Run("p-show without style and p-show with static style only", func(t *testing.T) {
		t.Parallel()
		showOnly := ast_domain.NewElementNode("p", nil, []*ast_domain.TemplateNode{ast_domain.NewTextNode("a")})
		showOnly.SetDirective(ast_domain.DirectiveShow, &ast_domain.Directive{
			Type:       ast_domain.DirectiveShow,
			Expression: typedIdent("showA", "bool"),
		})

		showWithStatic := ast_domain.NewElementNode("p", []ast_domain.HTMLAttribute{{Name: "style", Value: "color: blue"}}, []*ast_domain.TemplateNode{ast_domain.NewTextNode("b")})
		showWithStatic.SetDirective(ast_domain.DirectiveShow, &ast_domain.Directive{
			Type:       ast_domain.DirectiveShow,
			Expression: typedIdent("showB", "bool"),
		})

		template := &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{showOnly, showWithStatic}}
		result := compileTargetHTML(t, template, "page_show_variants", nil, nil, false)

		require.Len(t, result.Stream.AttrMetas, 2)
		assert.Empty(t, result.Stream.AttrMetas[0].StaticValue)
		assert.NotNil(t, result.Stream.AttrMetas[0].ShowExpr)
		assert.Equal(t, "color: blue", result.Stream.AttrMetas[1].StaticValue)
		assert.NotNil(t, result.Stream.AttrMetas[1].ShowExpr)
	})
}

func TestStreamLowering_IfChainsIncludingAfterHydrationKeyElision(t *testing.T) {
	t.Parallel()

	buildChainTree := func() *ast_domain.TemplateAST {
		ifKey := &ast_domain.StringLiteral{Value: "cond-chain-1"}
		ifNode := ast_domain.NewElementNode("p", nil, []*ast_domain.TemplateNode{ast_domain.NewTextNode("first")})
		ifNode.Key = ifKey
		ifNode.SetDirective(ast_domain.DirectiveIf, &ast_domain.Directive{
			Type:       ast_domain.DirectiveIf,
			Expression: typedIdent("firstCond", "bool"),
		})
		elseIfNode := ast_domain.NewElementNode("p", nil, []*ast_domain.TemplateNode{ast_domain.NewTextNode("second")})
		elseIfNode.Key = &ast_domain.StringLiteral{Value: "cond-chain-2"}
		elseIfNode.SetDirective(ast_domain.DirectiveElseIf, &ast_domain.Directive{
			Type:       ast_domain.DirectiveElseIf,
			Expression: typedIdent("secondCond", "bool"),
			ChainKey:   ifKey,
		})
		elseNode := ast_domain.NewElementNode("p", nil, []*ast_domain.TemplateNode{ast_domain.NewTextNode("other")})
		elseNode.Key = &ast_domain.StringLiteral{Value: "cond-chain-3"}
		elseNode.SetDirective(ast_domain.DirectiveElse, &ast_domain.Directive{
			Type:     ast_domain.DirectiveElse,
			ChainKey: ifKey,
		})
		return &ast_domain.TemplateAST{
			RootNodes: []*ast_domain.TemplateNode{ifNode, ast_domain.NewTextNode("\n  "), elseIfNode, elseNode},
		}
	}

	t.Run("direct TargetHTML lowering of p-if p-else-if p-else chain", func(t *testing.T) {
		t.Parallel()
		result := compileTargetHTML(t, buildChainTree(), "page_if_chain", nil, nil, false)
		assertIfElseIfElseStructure(t, result.Stream)
	})

	t.Run("TargetHTML lowering preserves chain after elide-hydration-keys", func(t *testing.T) {
		t.Parallel()
		elidedTree, cloneErr := buildChainTree().Clone()
		require.NoError(t, cloneErr)
		slabs := midend_domain.NewSlabs(passes.SlabBounds{Nodes: 16, Children: 16, Attributes: 8, Annotations: 8})
		_, err := passes.LowerIfChains(elidedTree, slabs, nil)
		require.NoError(t, err)
		elideOutcome, err := passes.ElideHydrationKeys(elidedTree, slabs, nil)
		require.NoError(t, err)
		require.Equal(t, 3, elideOutcome.Rewrites)
		assert.Nil(t, elidedTree.RootNodes[0].Key)
		assert.Nil(t, elidedTree.RootNodes[2].Key)
		assert.Nil(t, elidedTree.RootNodes[3].Key)

		result := compileTargetHTML(t, elidedTree, "page_if_chain_elided", nil, nil, false)
		assertIfElseIfElseStructure(t, result.Stream)
		assert.NotContains(t, result.Stream.StaticText, "p-key=")
	})
}

func TestStreamLowering_ForLoopsSliceMapIntRangeAndCombinedIf(t *testing.T) {
	t.Parallel()

	sliceText := &ast_domain.TemplateNode{NodeType: ast_domain.NodeText}
	sliceText.SetRichText([]ast_domain.TextPart{{IsLiteral: false, Expression: typedIdent("entry", "string")}})
	sliceLoop := ast_domain.NewElementNode("li", nil, []*ast_domain.TemplateNode{sliceText})
	sliceLoop.SetDirective(ast_domain.DirectiveFor, &ast_domain.Directive{
		Type: ast_domain.DirectiveFor,
		Expression: &ast_domain.ForInExpression{
			IndexVariable: &ast_domain.Identifier{Name: "index"},
			ItemVariable:  &ast_domain.Identifier{Name: "entry"},
			Collection:    typedIdent("entries", "[]string"),
		},
	})

	mapText := &ast_domain.TemplateNode{NodeType: ast_domain.NodeText}
	mapText.SetRichText([]ast_domain.TextPart{
		{IsLiteral: false, Expression: typedIdent("key", "string")},
		{IsLiteral: true, Literal: "="},
		{IsLiteral: false, Expression: typedIdent("val", "int")},
	})
	mapLoop := ast_domain.NewElementNode("dd", nil, []*ast_domain.TemplateNode{mapText})
	mapLoop.SetDirective(ast_domain.DirectiveFor, &ast_domain.Directive{
		Type: ast_domain.DirectiveFor,
		Expression: &ast_domain.ForInExpression{
			IndexVariable: &ast_domain.Identifier{Name: "key"},
			ItemVariable:  &ast_domain.Identifier{Name: "val"},
			Collection:    typedIdent("counts", "map[string]int"),
		},
	})

	intLoop := ast_domain.NewElementNode("span", []ast_domain.HTMLAttribute{{Name: "class", Value: "dot"}}, nil)
	intLoop.SetDirective(ast_domain.DirectiveFor, &ast_domain.Directive{
		Type: ast_domain.DirectiveFor,
		Expression: &ast_domain.ForInExpression{
			ItemVariable: &ast_domain.Identifier{Name: "step"},
			Collection:   &ast_domain.IntegerLiteral{Value: 4},
		},
	})

	combinedLoop := ast_domain.NewElementNode("p", nil, []*ast_domain.TemplateNode{ast_domain.NewTextNode("matched")})
	combinedLoop.SetDirective(ast_domain.DirectiveFor, &ast_domain.Directive{
		Type: ast_domain.DirectiveFor,
		Expression: &ast_domain.ForInExpression{
			ItemVariable: &ast_domain.Identifier{Name: "row"},
			Collection:   typedIdent("rows", "[]string"),
		},
	})
	combinedLoop.SetDirective(ast_domain.DirectiveIf, &ast_domain.Directive{
		Type:       ast_domain.DirectiveIf,
		Expression: typedIdent("rowActive", "bool"),
	})

	template := &ast_domain.TemplateAST{
		RootNodes: []*ast_domain.TemplateNode{sliceLoop, mapLoop, intLoop, combinedLoop},
	}

	result := compileTargetHTML(t, template, "page_loops", nil, nil, false)
	assert.True(t, result.Stream.IsPureStream())
	require.Len(t, result.Stream.ForMetas, 4)

	assert.False(t, result.Stream.ForMetas[0].IsMap)
	assert.False(t, result.Stream.ForMetas[0].IsIntRange)
	assert.Positive(t, result.Stream.ForMetas[0].StaticBodyBytes, "slice loop has static <li>...</li> markup")

	assert.True(t, result.Stream.ForMetas[1].IsMap)
	assert.Equal(t, "key", result.Stream.ForMetas[1].IndexVar)
	assert.Equal(t, "val", result.Stream.ForMetas[1].ItemVar)
	assert.Positive(t, result.Stream.ForMetas[1].StaticBodyBytes, "map loop has static <dd>...</dd> markup")

	assert.True(t, result.Stream.ForMetas[2].IsIntRange)
	assert.Positive(t, result.Stream.ForMetas[2].StaticBodyBytes, "int range loop has static <span class=\"dot\"></span> markup")

	assert.Equal(t, 0, result.Stream.ForMetas[3].StaticBodyBytes, "combined p-for + p-if has 0 unconditional static body bytes")
	assert.True(t, hasStreamOp(result.Stream, midend_dto.OpIfBegin))
}

func TestStreamLowering_PikoSVGLinksImagesAndContentSlot(t *testing.T) {
	t.Parallel()

	catalogue := sampleSVGCatalogue()

	t.Run("static piko:svg hit miss and malformed", func(t *testing.T) {
		t.Parallel()
		hit := ast_domain.NewElementNode(ast_domain.TagPikoSVG, []ast_domain.HTMLAttribute{
			{Name: "src", Value: "@/lib/icons/star.svg"},
			{Name: "class", Value: "w-5"},
		}, nil)
		miss := ast_domain.NewElementNode(ast_domain.TagPikoSVG, []ast_domain.HTMLAttribute{
			{Name: "src", Value: "@/lib/icons/unknown.svg"},
		}, nil)
		malformed := ast_domain.NewElementNode(ast_domain.TagPikoSVG, []ast_domain.HTMLAttribute{
			{Name: "src", Value: "@/lib/icons/broken.svg"},
		}, nil)

		template := &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{hit, miss, malformed}}
		result := compileTargetHTML(t, template, "page_svg_static", catalogue, func(policy *midend_dto.Policy) {
			policy.CollectRemarks = true
		}, false)

		assert.True(t, result.Stream.HasCapability(midend_dto.CapUsesSVGSprite))
		assert.True(t, result.Stream.HasCapability(midend_dto.CapNeedsArena))
		require.Len(t, result.Stream.StaticSVGSymbols, 1)
		assert.Equal(t, 1, result.Stats.StaticSVGCount)
		assert.Equal(t, 2, result.Stream.HoleCount, "miss and malformed SVGs fall back to OpTreeHole")
		assert.True(t, hasStreamOp(result.Stream, midend_dto.OpRegisterSVGSymbols))
		assert.Contains(t, result.Stream.StaticText, `<use href="#example.com/app/lib/icons/star.svg"></use></svg>`)
	})

	t.Run("dynamic piko:svg matching prefix and fallback", func(t *testing.T) {
		t.Parallel()
		matched := ast_domain.NewElementNode(ast_domain.TagPikoSVG, []ast_domain.HTMLAttribute{{Name: "class", Value: "w-4"}}, nil)
		matched.SetDynamicAttributes([]ast_domain.DynamicAttribute{
			{
				Name: "src",
				Expression: &ast_domain.TemplateLiteral{
					Parts: []ast_domain.TemplateLiteralPart{
						{IsLiteral: true, Literal: "@/lib/icons/"},
						{IsLiteral: false, Expression: typedIdent("iconName", "string")},
						{IsLiteral: true, Literal: ".svg"},
					},
				},
			},
		})
		fallback := ast_domain.NewElementNode(ast_domain.TagPikoSVG, nil, nil)
		fallback.SetDynamicAttributes([]ast_domain.DynamicAttribute{
			{Name: "src", Expression: typedIdent("arbitrarySrc", "string")},
		})

		template := &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{matched, fallback}}
		result := compileTargetHTML(t, template, "page_svg_dynamic", catalogue, nil, false)

		require.Len(t, result.Stream.DynamicSVGRefs, 1)
		assert.Equal(t, "@/lib/icons/", result.Stream.DynamicSVGRefs[0].DirectoryPrefix)
		assert.Equal(t, "LookupSVG_lib_icons_deadbeef", result.Stream.DynamicSVGRefs[0].HelperName)
		assert.Equal(t, 1, result.Stats.DynamicSVGCount)
		assert.Equal(t, 1, result.Stream.HoleCount, "unmatched dynamic SVG falls back to OpTreeHole")
		assert.True(t, hasStreamOp(result.Stream, midend_dto.OpDynamicSVGCall))
	})

	t.Run("piko:a with i18n on and off across local and external links", func(t *testing.T) {
		t.Parallel()
		localLink := ast_domain.NewElementNode(ast_domain.TagPikoA, []ast_domain.HTMLAttribute{
			{Name: "href", Value: "/about"},
		}, []*ast_domain.TemplateNode{ast_domain.NewTextNode("About")})
		externalLink := ast_domain.NewElementNode(ast_domain.TagPikoA, []ast_domain.HTMLAttribute{
			{Name: "href", Value: "https://piko.sh"},
		}, []*ast_domain.TemplateNode{ast_domain.NewTextNode("Piko")})
		template := &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{localLink, externalLink}}

		withoutI18n := compileTargetHTML(t, template, "page_links_no_i18n", nil, nil, false)
		assert.True(t, withoutI18n.Stream.IsPureStream())
		assert.False(t, hasStreamOp(withoutI18n.Stream, midend_dto.OpLocaleHref))
		assert.Contains(t, withoutI18n.Stream.StaticText, `href="/about"`)
		assert.Contains(t, withoutI18n.Stream.StaticText, `href="https://piko.sh"`)

		withI18n := compileTargetHTML(t, template, "page_links_i18n", nil, nil, true)
		assert.True(t, withI18n.Stream.IsPureStream())
		localeCount := 0
		for _, op := range withI18n.Stream.Ops {
			if op.Kind == midend_dto.OpLocaleHref {
				localeCount++
				assert.Equal(t, "/about", withI18n.Stream.LiteralText(op))
			}
		}
		assert.Equal(t, 1, localeCount, "only local href emits OpLocaleHref; external link stays literal")
		assert.Contains(t, withI18n.Stream.StaticText, `href="https://piko.sh"`)
	})

	t.Run("plain piko:img and piko:content", func(t *testing.T) {
		t.Parallel()
		plainImg := ast_domain.NewElementNode(ast_domain.TagPikoImg, []ast_domain.HTMLAttribute{
			{Name: "src", Value: "images/banner.png"},
			{Name: "alt", Value: "Banner"},
		}, nil)
		contentSlot := ast_domain.NewElementNode("piko:content", nil, nil)

		template := &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{plainImg, contentSlot}}
		result := compileTargetHTML(t, template, "page_img_content", nil, nil, false)

		assert.Equal(t, `<img src="/_piko/assets/images/banner.png" partial="page_img_content" alt="Banner" />`, result.Stream.StaticText)
		assert.True(t, hasStreamOp(result.Stream, midend_dto.OpContentSlot))
		assert.True(t, result.Stream.HasCapability(midend_dto.CapNeedsArena))
		assert.Equal(t, 1, result.Stream.HoleCount)
	})
}

func TestStreamLowering_CachePolicyFallbackVerdictAndRemark(t *testing.T) {
	t.Parallel()

	template := &ast_domain.TemplateAST{
		RootNodes: []*ast_domain.TemplateNode{
			ast_domain.NewElementNode("div", nil, []*ast_domain.TemplateNode{ast_domain.NewTextNode("cached")}),
		},
	}
	cachedComponent := &annotator_dto.VirtualComponent{
		HashedName: "page_cached_policy",
		IsPage:     true,
		Source: &annotator_dto.ParsedComponent{
			Script: &annotator_dto.ParsedScript{HasCachePolicy: true},
		},
	}

	policy := midend_dto.DefaultPolicy()
	policy.Targets = policy.Targets.With(midend_dto.TargetHTML, midend_dto.KindsOf(midend_dto.ComponentPage))
	policy.CollectRemarks = true
	policy.VerifyAfterPasses = true

	result, err := midend_domain.Compile(t.Context(), midend_domain.DefaultCompilerDependencies(nil), midend_dto.CompileRequest{
		Template:      template,
		MainComponent: cachedComponent,
		Policy:        policy,
		Kind:          midend_dto.ComponentPage,
	})
	require.NoError(t, err)
	assert.Equal(t, midend_dto.VerdictTreeCachePolicy, result.Verdict)
	assert.Nil(t, result.Stream)
	require.NotNil(t, result.Tree)

	foundRemark := false
	for _, remark := range result.Remarks {
		if remark.Code == "cache-policy-tree-fallback" && remark.Pass == midend_dto.PassLowerStreamIR {
			foundRemark = true
			assert.Equal(t, midend_dto.RemarkSkipped, remark.Kind)
		}
	}
	assert.True(t, foundRemark, "cache-policy fallback must emit opt-in remark when CollectRemarks is true")

	policy.CollectRemarks = false
	silentResult, err := midend_domain.Compile(t.Context(), midend_domain.DefaultCompilerDependencies(nil), midend_dto.CompileRequest{
		Template:      template,
		MainComponent: cachedComponent,
		Policy:        policy,
		Kind:          midend_dto.ComponentPage,
	})
	require.NoError(t, err)
	assert.Equal(t, midend_dto.VerdictTreeCachePolicy, silentResult.Verdict)
	assert.Empty(t, silentResult.Remarks)
}

func TestStreamLowering_CoalescesAllAdjacentStaticLiterals(t *testing.T) {
	t.Parallel()

	catalogue := sampleSVGCatalogue()
	template := &ast_domain.TemplateAST{
		RootNodes: []*ast_domain.TemplateNode{
			ast_domain.NewElementNode("header", nil, []*ast_domain.TemplateNode{
				ast_domain.NewTextNode("One "),
				ast_domain.NewTextNode("Two "),
				ast_domain.NewElementNode("br", nil, nil),
				{NodeType: ast_domain.NodeRawHTML, TextContent: "<b>Three</b>"},
			}),
			ast_domain.NewElementNode(ast_domain.TagPikoA, []ast_domain.HTMLAttribute{{Name: "href", Value: "/home"}}, []*ast_domain.TemplateNode{ast_domain.NewTextNode("Home")}),
			ast_domain.NewElementNode(ast_domain.TagPikoImg, []ast_domain.HTMLAttribute{{Name: "src", Value: "logo.png"}, {Name: "alt", Value: "Logo"}}, nil),
			ast_domain.NewElementNode(ast_domain.TagPikoSVG, []ast_domain.HTMLAttribute{{Name: "src", Value: "@/lib/icons/star.svg"}}, nil),
		},
	}

	result := compileTargetHTML(t, template, "page_coalesce", catalogue, nil, false)
	assertNoAdjacentLiterals(t, result.Stream)
	require.Len(t, result.Stream.Ops, 2, "OpRegisterSVGSymbols + single coalesced OpLiteral")
	assert.Equal(t, midend_dto.OpRegisterSVGSymbols, result.Stream.Ops[0].Kind)
	assert.Equal(t, midend_dto.OpLiteral, result.Stream.Ops[1].Kind)
	assert.Contains(t, result.Stream.StaticText, "<b>Three</b>", "NodeRawHTML must not be HTML-escaped")
	assert.NotContains(t, result.Stream.StaticText, "&lt;b&gt;Three&lt;/b&gt;")
}

func TestStreamLowering_PreservesRawHTMLCommentsAndScriptStyleText(t *testing.T) {
	t.Parallel()

	template := &ast_domain.TemplateAST{
		RootNodes: []*ast_domain.TemplateNode{
			{NodeType: ast_domain.NodeComment, TextContent: " a < b & c "},
			{NodeType: ast_domain.NodeRawHTML, TextContent: "<em data-x=\"1\">a & b</em>"},
			ast_domain.NewElementNode("script", nil, []*ast_domain.TemplateNode{
				ast_domain.NewTextNode("if (a < b && c > d) {}"),
			}),
			ast_domain.NewElementNode("style", nil, []*ast_domain.TemplateNode{
				ast_domain.NewTextNode(".a > .b { content: \"x & y\"; }"),
			}),
			ast_domain.NewElementNode("p", nil, []*ast_domain.TemplateNode{
				ast_domain.NewTextNode("1 < 2 & 3"),
			}),
		},
	}

	result := compileTargetHTML(t, template, "page_raw_text", nil, nil, false)
	assert.Contains(t, result.Stream.StaticText, " a < b & c ")
	assert.Contains(t, result.Stream.StaticText, `<em data-x="1">a & b</em>`)
	assert.Contains(t, result.Stream.StaticText, "if (a < b && c > d) {}")
	assert.Contains(t, result.Stream.StaticText, `.a > .b { content: "x & y"; }`)
	assert.Contains(t, result.Stream.StaticText, `>1 &lt; 2 &amp; 3</p>`)
}

func TestStreamLowering_PublicPartialWithQueryPropsFallsBackAndSkipsPrerender(t *testing.T) {
	t.Parallel()

	scriptAST, err := parser.ParseFile(token.NewFileSet(), "partial.go", `package partial
type Props struct {
	Page int `+"`query:\"page\"`"+`
}
`, 0)
	require.NoError(t, err)

	publicPartial := &annotator_dto.VirtualComponent{
		HashedName:             "partials_search_a1b2",
		PartialName:            "search",
		PartialSrc:             "/_piko/partial/search",
		IsPublic:               true,
		HasPrimitiveQueryProps: true,
		RewrittenScriptAST:     scriptAST,
	}
	mainPage := &annotator_dto.VirtualComponent{
		HashedName: "pages_index_c3d4",
		IsPage:     true,
	}

	partialRoot := ast_domain.NewElementNode("section", nil, []*ast_domain.TemplateNode{
		ast_domain.NewTextNode("Results"),
	})
	partialRoot.GoAnnotations = &ast_domain.GoGeneratorAnnotation{
		PartialInfo: &ast_domain.PartialInvocationInfo{
			InvocationKey:      "search_1",
			PartialPackageName: publicPartial.HashedName,
		},
	}
	template := &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{partialRoot}}
	components := map[string]*annotator_dto.VirtualComponent{
		mainPage.HashedName:      mainPage,
		publicPartial.HashedName: publicPartial,
	}

	policy := midend_dto.DefaultPolicy()
	policy.Targets = policy.Targets.With(midend_dto.TargetHTML, midend_dto.KindsOf(midend_dto.ComponentPage))
	policy.Prerendering = midend_dto.KindsOf(midend_dto.ComponentPage)
	policy.VerifyAfterPasses = true

	passCtx := midend_domain.NewPassContext(mustTemplateClone(t, template), midend_dto.CompileRequest{
		Template:      template,
		MainComponent: mainPage,
		Components:    components,
		Policy:        policy,
		Kind:          midend_dto.ComponentPage,
	}, midend_dto.TargetHTML, nil, analysis.PlanModeCompiled)
	plan := passCtx.Planner().PlanMaterialised(partialRoot, mainPage.HashedName)
	hasPartialProps := false
	for index := range plan.Slots {
		if plan.Slots[index].Source == midend_dto.AttributeSourcePartialProps {
			hasPartialProps = true
		}
	}
	assert.True(t, hasPartialProps, "PassContext.PlanContext must emit AttributeSourcePartialProps for public query-prop partial")

	deps := midend_domain.DefaultCompilerDependencies(newStaticRendererMock(nil, nil))
	result, err := midend_domain.Compile(t.Context(), deps, midend_dto.CompileRequest{
		Template:      template,
		MainComponent: mainPage,
		Components:    components,
		Policy:        policy,
		Kind:          midend_dto.ComponentPage,
	})
	require.NoError(t, err)
	assert.Equal(t, midend_dto.VerdictHTML, result.Verdict)
	if result.Tree != nil && result.Tree.Template != nil {
		assert.Empty(t, result.Tree.Template.RootNodes[0].PrerenderedHTML, "public partial with query props must not be prerendered as static")
	}
	require.NotNil(t, result.Stream)
	assert.True(t, hasStreamOp(result.Stream, midend_dto.OpTreeHole), "public partial with query props must fall back to OpTreeHole on TargetHTML")
	assert.Equal(t, 1, result.Stream.HoleCount)
}

func compileTargetHTML(
	t *testing.T,
	template *ast_domain.TemplateAST,
	componentName string,
	catalogue *midend_dto.SVGCatalogueSnapshot,
	configurePolicy func(policy *midend_dto.Policy),
	i18nEnabled bool,
) *midend_dto.CompileResult {
	t.Helper()

	policy := midend_dto.DefaultPolicy()
	policy.Targets = policy.Targets.With(midend_dto.TargetHTML, midend_dto.KindsOf(midend_dto.ComponentPage))
	policy.VerifyAfterPasses = true
	if configurePolicy != nil {
		configurePolicy(&policy)
	}

	deps := midend_domain.DefaultCompilerDependencies(nil)
	if catalogue != nil {
		deps.SVGCatalogue = newSVGCatalogueMock(catalogue)
	}

	result, err := midend_domain.Compile(t.Context(), deps, midend_dto.CompileRequest{
		Template:            template,
		MainComponent:       &annotator_dto.VirtualComponent{HashedName: componentName, IsPage: true},
		SVGCatalogue:        catalogue,
		Policy:              policy,
		Kind:                midend_dto.ComponentPage,
		ClientRuntimeActive: true,
		I18nEnabled:         i18nEnabled,
	})
	require.NoError(t, err)
	require.NotNil(t, result)
	require.Equal(t, midend_dto.VerdictHTML, result.Verdict)
	require.NotNil(t, result.Stream)
	assertNoAdjacentLiterals(t, result.Stream)
	return result
}

func hasStreamOp(program *midend_dto.StreamProgram, kind midend_dto.StreamOpKind) bool {
	for index := range program.Ops {
		if program.Ops[index].Kind == kind {
			return true
		}
	}
	return false
}

func assertIfElseIfElseStructure(t *testing.T, program *midend_dto.StreamProgram) {
	t.Helper()

	var controlOps []midend_dto.StreamOpKind
	for index, op := range program.Ops {
		switch op.Kind {
		case midend_dto.OpIfBegin:
			controlOps = append(controlOps, op.Kind)
			assert.Equal(t, midend_dto.OpIfEnd, program.Ops[op.MatchIndex].Kind)
			assert.Equal(t, uint32(index), program.Ops[op.MatchIndex].MatchIndex)
		case midend_dto.OpElseIf, midend_dto.OpElse:
			controlOps = append(controlOps, op.Kind)
			assert.Equal(t, midend_dto.OpIfEnd, program.Ops[op.MatchIndex].Kind)
		case midend_dto.OpIfEnd:
			controlOps = append(controlOps, op.Kind)
		default:
		}
	}
	assert.Equal(t, []midend_dto.StreamOpKind{
		midend_dto.OpIfBegin,
		midend_dto.OpElseIf,
		midend_dto.OpElse,
		midend_dto.OpIfEnd,
	}, controlOps)
}
