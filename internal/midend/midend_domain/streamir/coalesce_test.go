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
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/midend/midend_domain/streamir"
)

func makeForElement(
	tag string,
	attrs []ast_domain.HTMLAttribute,
	itemVar string,
	collectionName string,
	children []*ast_domain.TemplateNode,
) *ast_domain.TemplateNode {
	element := ast_domain.NewElementNode(tag, attrs, children)
	element.SetDirective(ast_domain.DirectiveFor, &ast_domain.Directive{
		Type: ast_domain.DirectiveFor,
		Expression: &ast_domain.ForInExpression{
			ItemVariable: &ast_domain.Identifier{Name: itemVar},
			Collection:   typedIdent(collectionName, "[]string"),
		},
	})
	return element
}

func TestCoalesce_NestedLoopStaticBodyBytesAggregation(t *testing.T) {
	t.Parallel()

	tagNode := makeForElement(
		"span",
		[]ast_domain.HTMLAttribute{{Name: "class", Value: "tag"}},
		"tag",
		"card.Tags",
		nil,
	)

	cardNode := makeForElement(
		"article",
		[]ast_domain.HTMLAttribute{{Name: "class", Value: "card"}},
		"card",
		"cards",
		[]*ast_domain.TemplateNode{tagNode},
	)

	root := ast_domain.NewElementNode("section", nil, []*ast_domain.TemplateNode{cardNode})

	program := mustLowerVerified(t, streamir.LowerInput{
		Template: &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{root}},
	})

	require.Len(t, program.ForMetas, 2)
	const (
		wantInnerBytes = len(`<span class="tag"></span>`)
		wantOuterBytes = len(`<article class="card"></article>`) + wantInnerBytes*2
		wantRootBytes  = len(`<section></section>`)
	)
	assert.Equal(t, wantInnerBytes, program.ForMetas[1].StaticBodyBytes)
	assert.Equal(t, wantOuterBytes, program.ForMetas[0].StaticBodyBytes)
	assert.Equal(t, wantRootBytes, program.BufferHint.StaticRootBytes)
	assert.Equal(t, wantRootBytes+wantOuterBytes*4, program.BufferHint.MaxEstimatedBytes)
}

func TestCoalesce_MultiLevelNestedLoopsAndConditionalInnerLoop(t *testing.T) {
	t.Parallel()

	innermost := makeForElement("em", nil, "c", "b.Items", nil)

	middle := makeForElement("li", nil, "b", "a.Groups", []*ast_domain.TemplateNode{innermost})

	conditionalInner := makeForElement(
		"aside",
		nil,
		"extra",
		"a.Extras",
		[]*ast_domain.TemplateNode{ast_domain.NewTextNode("conditional payload")},
	)
	conditionalWrapper := ast_domain.NewElementNode("div", nil, []*ast_domain.TemplateNode{conditionalInner})
	conditionalWrapper.SetDirective(ast_domain.DirectiveIf, &ast_domain.Directive{
		Type:       ast_domain.DirectiveIf,
		Expression: typedIdent("showExtras", "bool"),
	})

	outer := makeForElement("ul", nil, "a", "sections", []*ast_domain.TemplateNode{middle, conditionalWrapper})

	program := mustLowerVerified(t, streamir.LowerInput{
		Template: &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{outer}},
	})

	require.Len(t, program.ForMetas, 4)
	assert.Equal(t, len(`<em></em>`), program.ForMetas[2].StaticBodyBytes)
	assert.Equal(t, len(`<li></li>`)+2*len(`<em></em>`), program.ForMetas[1].StaticBodyBytes)
	assert.Equal(t, len(`<aside>conditional payload</aside>`), program.ForMetas[3].StaticBodyBytes)
	assert.Equal(t, len(`<ul></ul>`)+2*program.ForMetas[1].StaticBodyBytes, program.ForMetas[0].StaticBodyBytes)
	assert.Equal(t, 0, program.BufferHint.StaticRootBytes)
}

func TestCoalesce_NestedLoopContributionAndBufferHintClamping(t *testing.T) {
	t.Parallel()

	const (
		maxNestedCap   = 64 << 10
		maxBufferHint  = 1 << 20
		largeInnerText = 50 << 10
	)

	largeInner := makeForElement(
		"p",
		nil,
		"x",
		"xs",
		[]*ast_domain.TemplateNode{ast_domain.NewTextNode(strings.Repeat("a", largeInnerText))},
	)
	outerSingle := makeForElement("div", nil, "row", "rows", []*ast_domain.TemplateNode{largeInner})

	singleProgram := mustLowerVerified(t, streamir.LowerInput{
		Template: &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{outerSingle}},
	})
	require.Len(t, singleProgram.ForMetas, 2)
	assert.Equal(t, largeInnerText+len(`<p></p>`), singleProgram.ForMetas[1].StaticBodyBytes)
	assert.Equal(t, len(`<div></div>`)+maxNestedCap, singleProgram.ForMetas[0].StaticBodyBytes)
	assert.LessOrEqual(t, singleProgram.BufferHint.MaxEstimatedBytes, maxBufferHint)

	manyInners := make([]*ast_domain.TemplateNode, 0, 20)
	for range 20 {
		manyInners = append(manyInners, makeForElement(
			"p",
			nil,
			"x",
			"xs",
			[]*ast_domain.TemplateNode{ast_domain.NewTextNode(strings.Repeat("b", largeInnerText))},
		))
	}
	outerMany := makeForElement("div", nil, "row", "rows", manyInners)
	manyProgram := mustLowerVerified(t, streamir.LowerInput{
		Template: &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{outerMany}},
	})
	require.Len(t, manyProgram.ForMetas, 21)
	assert.Equal(t, maxBufferHint, manyProgram.ForMetas[0].StaticBodyBytes)
	assert.Equal(t, maxBufferHint, manyProgram.BufferHint.MaxEstimatedBytes)
	assert.Equal(t, 0, manyProgram.BufferHint.StaticRootBytes)
}

func TestCoalesce_ExactStaticRootBytesPreservedAboveBufferHintCap(t *testing.T) {
	t.Parallel()

	const (
		maxBufferHint = 1 << 20
		extraBytes    = 256
	)

	hugeRoot := ast_domain.NewElementNode(
		"main",
		nil,
		[]*ast_domain.TemplateNode{ast_domain.NewTextNode(strings.Repeat("z", maxBufferHint+extraBytes))},
	)

	program := mustLowerVerified(t, streamir.LowerInput{
		Template: &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{hugeRoot}},
	})

	wantExactRoot := maxBufferHint + extraBytes + len(`<main></main>`)
	assert.Equal(t, wantExactRoot, program.BufferHint.StaticRootBytes)
	assert.Equal(t, maxBufferHint, program.BufferHint.MaxEstimatedBytes)
}
