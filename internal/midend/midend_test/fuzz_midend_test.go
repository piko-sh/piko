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
	"fmt"
	goast "go/ast"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/midend/midend_domain"
	"piko.sh/piko/internal/midend/midend_domain/verify"
	"piko.sh/piko/internal/midend/midend_dto"
)

const (
	fuzzMaxDepth = 4
	fuzzMaxNodes = 28
)

type fuzzReader struct {
	data      []byte
	offset    int
	nodeCount int
	keySeq    int
}

func (reader *fuzzReader) nextByte() byte {
	if reader.offset >= len(reader.data) {
		return 0
	}
	value := reader.data[reader.offset]
	reader.offset++
	return value
}

func (reader *fuzzReader) hasBudget(depth int) bool {
	return depth <= fuzzMaxDepth && reader.nodeCount < fuzzMaxNodes && reader.offset < len(reader.data)
}

func (reader *fuzzReader) nextKeyExpr(prefix string) *ast_domain.StringLiteral {
	reader.keySeq++
	return &ast_domain.StringLiteral{Value: fmt.Sprintf("%s-%d", prefix, reader.keySeq)}
}

func (reader *fuzzReader) buildSiblings(depth int, maxSiblings int) []*ast_domain.TemplateNode {
	if !reader.hasBudget(depth) || maxSiblings <= 0 {
		return nil
	}
	count := int(reader.nextByte())%maxSiblings + 1
	siblings := make([]*ast_domain.TemplateNode, 0, count)

	for range count {
		if !reader.hasBudget(depth) {
			break
		}
		choice := reader.nextByte() % 12
		switch choice {
		case 0:
			siblings = append(siblings, reader.buildTextNode())
		case 1:
			siblings = append(siblings, reader.buildCommentNode())
		case 2:
			siblings = append(siblings, reader.buildElementNode(depth))
		case 3:
			siblings = append(siblings, reader.buildIfChain(depth)...)
		case 4:
			siblings = append(siblings, reader.buildForNode(depth))
		case 5:
			siblings = append(siblings, reader.buildPikoANode(depth))
		case 6:
			siblings = append(siblings, reader.buildPikoSVGNode())
		case 7:
			siblings = append(siblings, reader.buildPikoImgNode())
		case 8:
			siblings = append(siblings, reader.buildFragmentNode(depth))
		case 9:
			siblings = append(siblings, reader.buildRichTextNode())
		case 10:
			siblings = append(siblings, reader.buildRawHTMLNode())
		default:
			siblings = append(siblings, reader.buildVoidOrSVGShapeNode())
		}
	}
	return siblings
}

func (reader *fuzzReader) buildTextNode() *ast_domain.TemplateNode {
	reader.nodeCount++
	samples := []string{
		"hello",
		"a & b < c > d",
		`"quoted" & 'single'`,
		"  spaced text  ",
		"café & naïve",
	}
	return ast_domain.NewTextNode(samples[int(reader.nextByte())%len(samples)])
}

func (reader *fuzzReader) buildRichTextNode() *ast_domain.TemplateNode {
	reader.nodeCount++
	node := &ast_domain.TemplateNode{NodeType: ast_domain.NodeText}
	types := []string{"string", "int64", "uint64", "float64", "bool", "any"}
	chosenType := types[int(reader.nextByte())%len(types)]
	node.SetRichText([]ast_domain.TextPart{
		{IsLiteral: true, Literal: "val=<"},
		{IsLiteral: false, Expression: typedIdent("v", chosenType)},
		{IsLiteral: true, Literal: ">"},
	})
	return node
}

func (reader *fuzzReader) buildCommentNode() *ast_domain.TemplateNode {
	reader.nodeCount++
	comments := []string{" note ", " a & b ", " empty"}
	return &ast_domain.TemplateNode{
		NodeType:    ast_domain.NodeComment,
		TextContent: comments[int(reader.nextByte())%len(comments)],
	}
}

func (reader *fuzzReader) buildRawHTMLNode() *ast_domain.TemplateNode {
	reader.nodeCount++
	samples := []string{
		`<b>raw</b>`,
		`<em data-x="1">a & b</em>`,
		`<span>1 < 2 > 0</span>`,
	}
	return &ast_domain.TemplateNode{
		NodeType:    ast_domain.NodeRawHTML,
		TextContent: samples[int(reader.nextByte())%len(samples)],
	}
}

func (reader *fuzzReader) buildVoidOrSVGShapeNode() *ast_domain.TemplateNode {
	reader.nodeCount++
	switch reader.nextByte() % 4 {
	case 0:
		return ast_domain.NewElementNode("br", nil, nil)
	case 1:
		return ast_domain.NewElementNode("hr", nil, nil)
	case 2:
		return ast_domain.NewElementNode("input", []ast_domain.HTMLAttribute{{Name: "type", Value: "text"}}, nil)
	default:
		return ast_domain.NewElementNode("path", []ast_domain.HTMLAttribute{{Name: "d", Value: "M0 0"}}, nil)
	}
}

func (reader *fuzzReader) buildElementNode(depth int) *ast_domain.TemplateNode {
	reader.nodeCount++
	tags := []string{"div", "span", "section", "p", "article", "my-widget"}
	tag := tags[int(reader.nextByte())%len(tags)]
	flags := reader.nextByte()

	var attrs []ast_domain.HTMLAttribute
	if flags&0x01 != 0 {
		attrs = append(attrs, ast_domain.HTMLAttribute{Name: "class", Value: "box"})
	}
	if flags&0x02 != 0 {
		attrs = append(attrs, ast_domain.HTMLAttribute{Name: "style", Value: "color: red; margin: 0"})
	}
	if flags&0x04 != 0 {
		attrs = append(attrs, ast_domain.HTMLAttribute{Name: "data-title", Value: `a "b" & c`})
	}

	var children []*ast_domain.TemplateNode
	if depth < fuzzMaxDepth && flags&0x08 != 0 {
		children = reader.buildSiblings(depth+1, 2)
	}

	node := ast_domain.NewElementNode(tag, attrs, children)
	reader.decorateElement(node, flags)
	return node
}

func (reader *fuzzReader) decorateElement(node *ast_domain.TemplateNode, flags byte) {
	if flags&0x10 != 0 {
		node.Key = reader.nextKeyExpr("k")
	}
	if flags&0x20 != 0 {
		node.SetDynamicAttributes([]ast_domain.DynamicAttribute{
			{Name: "title", Expression: typedIdent("titleText", "string")},
			{Name: "hidden", Expression: typedIdent("isHidden", "bool")},
		})
	}
	if flags&0x40 != 0 {
		if reader.nextByte()%2 == 0 {
			node.SetDirective(ast_domain.DirectiveClass, &ast_domain.Directive{
				Type: ast_domain.DirectiveClass,
				Expression: &ast_domain.ObjectLiteral{
					GoAnnotations: &ast_domain.GoGeneratorAnnotation{
						ResolvedType: &ast_domain.ResolvedTypeInfo{
							TypeExpression: &goast.MapType{Key: goast.NewIdent("string"), Value: goast.NewIdent("bool")},
						},
					},
					Pairs: map[string]ast_domain.Expression{"on": typedIdent("isOn", "bool")},
				},
			})
		} else {
			node.SetDirective(ast_domain.DirectiveClass, &ast_domain.Directive{
				Type:       ast_domain.DirectiveClass,
				Expression: typedIdent("dynClass", "string"),
			})
		}
	}
	if flags&0x80 != 0 {
		switch reader.nextByte() % 3 {
		case 0:
			node.SetDirective(ast_domain.DirectiveShow, &ast_domain.Directive{
				Type:       ast_domain.DirectiveShow,
				Expression: typedIdent("visible", "bool"),
			})
		case 1:
			node.SetDirective(ast_domain.DirectiveText, &ast_domain.Directive{
				Type:       ast_domain.DirectiveText,
				Expression: typedIdent("bodyText", "string"),
			})
		default:
			node.SetDirective(ast_domain.DirectiveStyle, &ast_domain.Directive{
				Type: ast_domain.DirectiveStyle,
				Expression: &ast_domain.ObjectLiteral{
					GoAnnotations: &ast_domain.GoGeneratorAnnotation{
						ResolvedType: &ast_domain.ResolvedTypeInfo{
							TypeExpression: &goast.MapType{Key: goast.NewIdent("string"), Value: goast.NewIdent("string")},
						},
					},
					Pairs: map[string]ast_domain.Expression{"color": typedIdent("colour", "string")},
				},
			})
		}
	}
}

func (reader *fuzzReader) buildIfChain(depth int) []*ast_domain.TemplateNode {
	reader.nodeCount++
	ifKey := reader.nextKeyExpr("if")
	ifNode := ast_domain.NewElementNode("div", nil, reader.buildSiblings(depth+1, 2))
	ifNode.Key = ifKey
	ifNode.SetDirective(ast_domain.DirectiveIf, &ast_domain.Directive{
		Type:       ast_domain.DirectiveIf,
		Expression: typedIdent("condA", "bool"),
	})

	nodes := []*ast_domain.TemplateNode{ifNode}
	chainFlags := reader.nextByte()

	if chainFlags&0x01 != 0 && reader.hasBudget(depth) {
		reader.nodeCount++
		nodes = append(nodes, ast_domain.NewTextNode(" "))
	}
	if chainFlags&0x02 != 0 && reader.hasBudget(depth) {
		reader.nodeCount++
		elseIfNode := ast_domain.NewElementNode("div", nil, reader.buildSiblings(depth+1, 1))
		elseIfNode.Key = reader.nextKeyExpr("elseif")
		elseIfNode.SetDirective(ast_domain.DirectiveElseIf, &ast_domain.Directive{
			Type:       ast_domain.DirectiveElseIf,
			Expression: typedIdent("condB", "bool"),
			ChainKey:   ifKey,
		})
		nodes = append(nodes, elseIfNode)
	}
	if chainFlags&0x04 != 0 && reader.hasBudget(depth) {
		reader.nodeCount++
		elseNode := ast_domain.NewElementNode("div", nil, reader.buildSiblings(depth+1, 1))
		elseNode.Key = reader.nextKeyExpr("else")
		elseNode.SetDirective(ast_domain.DirectiveElse, &ast_domain.Directive{
			Type:     ast_domain.DirectiveElse,
			ChainKey: ifKey,
		})
		nodes = append(nodes, elseNode)
	}
	return nodes
}

func (reader *fuzzReader) buildForNode(depth int) *ast_domain.TemplateNode {
	reader.nodeCount++
	node := ast_domain.NewElementNode("li", nil, reader.buildSiblings(depth+1, 2))
	mode := reader.nextByte()

	var forExpr *ast_domain.ForInExpression
	switch mode % 3 {
	case 0:
		forExpr = &ast_domain.ForInExpression{
			IndexVariable: &ast_domain.Identifier{Name: "index"},
			ItemVariable:  &ast_domain.Identifier{Name: "item"},
			Collection:    typedIdent("items", "[]string"),
		}
	case 1:
		forExpr = &ast_domain.ForInExpression{
			IndexVariable: &ast_domain.Identifier{Name: "key"},
			ItemVariable:  &ast_domain.Identifier{Name: "val"},
			Collection:    typedIdent("entries", "map[string]string"),
		}
	default:
		forExpr = &ast_domain.ForInExpression{
			ItemVariable: &ast_domain.Identifier{Name: "step"},
			Collection:   &ast_domain.IntegerLiteral{Value: 3},
		}
	}

	node.SetDirective(ast_domain.DirectiveFor, &ast_domain.Directive{
		Type:       ast_domain.DirectiveFor,
		Expression: forExpr,
	})
	if mode&0x08 != 0 {
		node.SetDirective(ast_domain.DirectiveIf, &ast_domain.Directive{
			Type:       ast_domain.DirectiveIf,
			Expression: typedIdent("keepItem", "bool"),
		})
	}
	return node
}

func (reader *fuzzReader) buildPikoANode(depth int) *ast_domain.TemplateNode {
	reader.nodeCount++
	hrefs := []string{"/about", "https://piko.sh", "#top", "mailto:hi@piko.sh"}
	choice := reader.nextByte()
	children := reader.buildSiblings(depth+1, 1)

	if choice&0x04 != 0 {
		node := ast_domain.NewElementNode(ast_domain.TagPikoA, nil, children)
		node.SetDynamicAttributes([]ast_domain.DynamicAttribute{
			{Name: "href", Expression: typedIdent("linkURL", "string")},
		})
		return node
	}
	return ast_domain.NewElementNode(ast_domain.TagPikoA, []ast_domain.HTMLAttribute{
		{Name: "href", Value: hrefs[int(choice)%len(hrefs)]},
	}, children)
}

func (reader *fuzzReader) buildPikoSVGNode() *ast_domain.TemplateNode {
	reader.nodeCount++
	switch reader.nextByte() % 4 {
	case 0:
		return ast_domain.NewElementNode(ast_domain.TagPikoSVG, []ast_domain.HTMLAttribute{
			{Name: "src", Value: "@/lib/icons/star.svg"},
			{Name: "class", Value: "icon"},
		}, nil)
	case 1:
		return ast_domain.NewElementNode(ast_domain.TagPikoSVG, []ast_domain.HTMLAttribute{
			{Name: "src", Value: "@/lib/icons/missing.svg"},
		}, nil)
	case 2:
		node := ast_domain.NewElementNode(ast_domain.TagPikoSVG, nil, nil)
		node.SetDynamicAttributes([]ast_domain.DynamicAttribute{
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
		return node
	default:
		return ast_domain.NewElementNode(ast_domain.TagPikoSVG, []ast_domain.HTMLAttribute{
			{Name: "src", Value: "@/lib/icons/broken.svg"},
		}, nil)
	}
}

func (reader *fuzzReader) buildPikoImgNode() *ast_domain.TemplateNode {
	reader.nodeCount++
	if reader.nextByte()%2 == 0 {
		return ast_domain.NewElementNode(ast_domain.TagPikoImg, []ast_domain.HTMLAttribute{
			{Name: "src", Value: "images/pic.png"},
			{Name: "alt", Value: "Pic"},
		}, nil)
	}
	return ast_domain.NewElementNode(ast_domain.TagPikoImg, []ast_domain.HTMLAttribute{
		{Name: "src", Value: "images/pic.png"},
		{Name: "widths", Value: "400,800"},
	}, nil)
}

func (reader *fuzzReader) buildFragmentNode(depth int) *ast_domain.TemplateNode {
	reader.nodeCount++
	return &ast_domain.TemplateNode{
		NodeType: ast_domain.NodeFragment,
		Children: reader.buildSiblings(depth+1, 2),
	}
}

func FuzzMidendStreamParity(f *testing.F) {
	f.Add([]byte{0x00, 0x02, 0x00, 0x01, 0x02, 0xff})
	f.Add([]byte{0x01, 0x03, 0x07, 0x04, 0x09, 0x05, 0x06, 0x08})
	f.Add([]byte{0x03, 0x04, 0x0a, 0x02, 0xf7, 0x03, 0x06, 0x02, 0x01})
	f.Add([]byte{0x07, 0x05, 0x06, 0x07, 0x08, 0x09, 0x0a, 0x00, 0x01})
	f.Add([]byte("\xff700X020A0000"))

	catalogue := sampleSVGCatalogue()
	component := &annotator_dto.VirtualComponent{HashedName: "page_fuzz_parity", IsPage: true}

	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) == 0 {
			return
		}
		optionFlags := data[0]
		reader := &fuzzReader{data: data[1:]}
		template := &ast_domain.TemplateAST{
			RootNodes: reader.buildSiblings(0, 4),
		}

		snapshot, err := verify.CaptureTreeSnapshot(template)
		require.NoError(t, err)
		beforeDump := ast_domain.DumpAST(t.Context(), template)

		stripComments := optionFlags&0x01 != 0
		i18nEnabled := optionFlags&0x02 != 0
		collectRemarks := optionFlags&0x04 != 0

		treePolicy := midend_dto.DefaultPolicy()
		treePolicy.StripHTMLComments = stripComments
		treePolicy.CollectRemarks = collectRemarks
		treePolicy.VerifyAfterPasses = true

		htmlPolicy := midend_dto.DefaultPolicy()
		htmlPolicy.Targets = htmlPolicy.Targets.With(midend_dto.TargetHTML, midend_dto.KindsOf(midend_dto.ComponentPage))
		htmlPolicy.StripHTMLComments = stripComments
		htmlPolicy.CollectRemarks = collectRemarks
		htmlPolicy.VerifyAfterPasses = true

		deps := midend_domain.CompilerDependencies{
			StaticRenderer: midend_domain.DisabledStaticRenderer(),
			SVGCatalogue:   newSVGCatalogueMock(catalogue),
		}

		treeResult, err := midend_domain.Compile(t.Context(), deps, midend_dto.CompileRequest{
			Template:            template,
			MainComponent:       component,
			SVGCatalogue:        catalogue,
			Policy:              treePolicy,
			Kind:                midend_dto.ComponentPage,
			ClientRuntimeActive: true,
			I18nEnabled:         i18nEnabled,
		})
		require.NoError(t, err)
		require.NotNil(t, treeResult)
		require.NoError(t, verify.VerifyTree(treeResult.Tree))

		htmlResultFirst, err := midend_domain.Compile(t.Context(), deps, midend_dto.CompileRequest{
			Template:            template,
			MainComponent:       component,
			SVGCatalogue:        catalogue,
			Policy:              htmlPolicy,
			Kind:                midend_dto.ComponentPage,
			ClientRuntimeActive: true,
			I18nEnabled:         i18nEnabled,
		})
		require.NoError(t, err)
		require.NotNil(t, htmlResultFirst)
		require.NotNil(t, htmlResultFirst.Stream)
		require.NoError(t, verify.VerifyTree(htmlResultFirst.Tree))
		require.NoError(t, verify.VerifyStream(htmlResultFirst.Stream))
		assertNoAdjacentLiterals(t, htmlResultFirst.Stream)

		htmlResultSecond, err := midend_domain.Compile(t.Context(), deps, midend_dto.CompileRequest{
			Template:            template,
			MainComponent:       component,
			SVGCatalogue:        catalogue,
			Policy:              htmlPolicy,
			Kind:                midend_dto.ComponentPage,
			ClientRuntimeActive: true,
			I18nEnabled:         i18nEnabled,
		})
		require.NoError(t, err)
		require.NotNil(t, htmlResultSecond)
		require.NotNil(t, htmlResultSecond.Stream)

		assert.Equal(t, htmlResultFirst.Stream.StaticText, htmlResultSecond.Stream.StaticText)
		assert.Equal(t, normaliseStreamOps(htmlResultFirst.Stream.Ops), normaliseStreamOps(htmlResultSecond.Stream.Ops))
		assert.Equal(t, htmlResultFirst.Stream.Capabilities, htmlResultSecond.Stream.Capabilities)
		assert.Equal(t, htmlResultFirst.Stream.BufferHint, htmlResultSecond.Stream.BufferHint)
		assert.Equal(t, htmlResultFirst.Stream.HoleCount, htmlResultSecond.Stream.HoleCount)

		evalEnv := defaultFuzzEvalEnv(optionFlags, stripComments, catalogue)
		firstEval, err := evalStreamProgram(t.Context(), htmlResultFirst.Stream, evalEnv)
		require.NoError(t, err)
		secondEval, err := evalStreamProgram(t.Context(), htmlResultSecond.Stream, evalEnv)
		require.NoError(t, err)
		assert.Equal(t, firstEval.HTML, secondEval.HTML)
		assert.Equal(t, firstEval.RegisteredSVGSymbols, secondEval.RegisteredSVGSymbols)

		if isStaticTreeRenderable(template) {
			orchestrator := newOracleRenderOrchestrator(stripComments, catalogue)
			treeHTML, treeErr := renderFragmentWithOrchestrator(
				t.Context(),
				orchestrator,
				mustTemplateClone(t, treeResult.Tree.Template),
				oracleDefaultLocale,
				i18nEnabled,
			)
			require.NoError(t, treeErr)

			streamHTML, streamErr := renderStreamWithOrchestrator(
				t.Context(),
				orchestrator,
				htmlResultFirst.Stream,
				evalEnv,
				oracleDefaultLocale,
				i18nEnabled,
			)
			require.NoError(t, streamErr)
			assert.Equal(t, treeHTML, streamHTML, "TargetHTML rendered HTML must match TargetTree for static trees")
		}

		require.NoError(t, snapshot.VerifyUnchanged(template))
		assert.Equal(t, beforeDump, ast_domain.DumpAST(t.Context(), template))
	})
}

func FuzzOptimiserPasses(f *testing.F) {
	f.Add([]byte{0x00, 0x00, 0x02, 0x00, 0x01, 0x02, 0xff})
	f.Add([]byte{0x3f, 0x03, 0x07, 0x04, 0x09, 0x05, 0x06, 0x08})
	f.Add([]byte{0x15, 0x04, 0x0a, 0x02, 0xf7, 0x03, 0x06, 0x02, 0x01})
	f.Add([]byte{0x2a, 0x05, 0x06, 0x07, 0x08, 0x09, 0x0a, 0x00, 0x01})
	f.Add([]byte("\x00\xff700X020A0000"))

	allOptPasses := []midend_dto.PassID{
		midend_dto.PassOptimiseSVGRegistration,
		midend_dto.PassDeduplicateStreamExpressions,
		midend_dto.PassHoistLoopInvariants,
		midend_dto.PassEliminateDeadStreamCode,
		midend_dto.PassElideStreamEscapes,
		midend_dto.PassSpecialisePartials,
	}
	catalogue := sampleSVGCatalogue()
	component := &annotator_dto.VirtualComponent{
		HashedName: "page_fuzz_opt",
		IsPage:     true,
		RenderPurity: annotator_dto.RenderPurityFacts{
			SafeStringFields: []string{"SafeLabel"},
			IsDefaultRender:  false,
			ReturnsEmptyMeta: true,
			ReturnsNilError:  true,
			IsSideEffectFree: true,
		},
	}

	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) < 2 {
			return
		}
		disableMask := data[0]
		optionFlags := data[1]
		reader := &fuzzReader{data: data[2:]}
		template := &ast_domain.TemplateAST{
			RootNodes: reader.buildSiblings(0, 4),
		}

		snapshot, err := verify.CaptureTreeSnapshot(template)
		require.NoError(t, err)

		deps := midend_domain.CompilerDependencies{
			StaticRenderer: midend_domain.DisabledStaticRenderer(),
			SVGCatalogue:   newSVGCatalogueMock(catalogue),
		}

		basePolicy := midend_dto.DefaultPolicy()
		basePolicy.Targets = basePolicy.Targets.With(midend_dto.TargetHTML, midend_dto.KindsOf(midend_dto.ComponentPage))
		basePolicy.StripHTMLComments = optionFlags&0x01 != 0
		basePolicy.CollectRemarks = optionFlags&0x02 != 0
		basePolicy.VerifyAfterPasses = true

		optResult, err := midend_domain.Compile(t.Context(), deps, midend_dto.CompileRequest{
			Template:            template,
			MainComponent:       component,
			SVGCatalogue:        catalogue,
			Policy:              basePolicy,
			Kind:                midend_dto.ComponentPage,
			ClientRuntimeActive: true,
			I18nEnabled:         optionFlags&0x04 != 0,
		})
		require.NoError(t, err)
		require.NotNil(t, optResult.Stream)
		require.NoError(t, verify.VerifyTree(optResult.Tree))
		require.NoError(t, verify.VerifyStream(optResult.Stream))
		assertNoAdjacentLiterals(t, optResult.Stream)

		unoptPolicy := basePolicy
		unoptPolicy.DisabledPasses = midend_dto.NewDisabledPasses(allOptPasses...)
		unoptResult, err := midend_domain.Compile(t.Context(), deps, midend_dto.CompileRequest{
			Template:            template,
			MainComponent:       component,
			SVGCatalogue:        catalogue,
			Policy:              unoptPolicy,
			Kind:                midend_dto.ComponentPage,
			ClientRuntimeActive: true,
			I18nEnabled:         optionFlags&0x04 != 0,
		})
		require.NoError(t, err)
		require.NotNil(t, unoptResult.Stream)
		require.NoError(t, verify.VerifyStream(unoptResult.Stream))
		assertNoAdjacentLiterals(t, unoptResult.Stream)

		var subset []midend_dto.PassID
		for index, pass := range allOptPasses {
			if disableMask&(1<<uint(index)) != 0 {
				subset = append(subset, pass)
			}
		}
		subsetPolicy := basePolicy
		subsetPolicy.DisabledPasses = midend_dto.NewDisabledPasses(subset...)
		subsetResult, err := midend_domain.Compile(t.Context(), deps, midend_dto.CompileRequest{
			Template:            template,
			MainComponent:       component,
			SVGCatalogue:        catalogue,
			Policy:              subsetPolicy,
			Kind:                midend_dto.ComponentPage,
			ClientRuntimeActive: true,
			I18nEnabled:         optionFlags&0x04 != 0,
		})
		require.NoError(t, err)
		require.NotNil(t, subsetResult.Stream)
		require.NoError(t, verify.VerifyStream(subsetResult.Stream))
		assertNoAdjacentLiterals(t, subsetResult.Stream)

		evalEnv := defaultFuzzEvalEnv(optionFlags, basePolicy.StripHTMLComments, catalogue)
		optEval, err := evalStreamProgram(t.Context(), optResult.Stream, evalEnv)
		require.NoError(t, err)
		unoptEval, err := evalStreamProgram(t.Context(), unoptResult.Stream, evalEnv)
		require.NoError(t, err)
		subsetEval, err := evalStreamProgram(t.Context(), subsetResult.Stream, evalEnv)
		require.NoError(t, err)

		assert.Equal(t, unoptEval.HTML, optEval.HTML, "optimised HTML must match unoptimised HTML")
		assert.Equal(t, unoptEval.HTML, subsetEval.HTML, "subset-optimised HTML must match unoptimised HTML")
		assert.ElementsMatch(t, unoptEval.RegisteredSVGSymbols, optEval.RegisteredSVGSymbols, "optimised SVG symbol set must match unoptimised")
		assert.ElementsMatch(t, unoptEval.RegisteredSVGSymbols, subsetEval.RegisteredSVGSymbols, "subset-optimised SVG symbol set must match unoptimised")

		require.NoError(t, snapshot.VerifyUnchanged(template))
	})
}

func mustTemplateClone(t testing.TB, template *ast_domain.TemplateAST) *ast_domain.TemplateAST {
	t.Helper()
	copied, err := template.Clone()
	require.NoError(t, err)
	return copied
}
