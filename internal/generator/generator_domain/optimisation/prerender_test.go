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

package optimisation

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/render/render_domain"
	"piko.sh/piko/internal/render/render_dto"
)

var (
	errRenderRefused = errors.New("render refused")
)

type recordingRenderer struct {
	err     error
	options []render_dto.StaticRenderOptions
	mu      sync.Mutex
}

func (renderer *recordingRenderer) RenderStaticNode(_ context.Context, node *ast_domain.TemplateNode, options render_dto.StaticRenderOptions) ([]byte, error) {
	renderer.mu.Lock()
	defer renderer.mu.Unlock()
	renderer.options = append(renderer.options, options)
	if renderer.err != nil {
		return nil, renderer.err
	}
	return []byte("<" + node.TagName + ">"), nil
}

func prerenderableText(content string) *ast_domain.TemplateNode {
	return &ast_domain.TemplateNode{
		NodeType:      ast_domain.NodeText,
		TextContent:   content,
		GoAnnotations: &ast_domain.GoGeneratorAnnotation{IsStatic: true, IsStructurallyStatic: true, IsFullyPrerenderable: true},
	}
}

func prerenderable(tagName string, children ...*ast_domain.TemplateNode) *ast_domain.TemplateNode {
	node := element(tagName)
	node.GoAnnotations = &ast_domain.GoGeneratorAnnotation{IsStatic: true, IsStructurallyStatic: true, IsFullyPrerenderable: true}
	node.Children = children
	return node
}

func dynamicElement(tagName string, children ...*ast_domain.TemplateNode) *ast_domain.TemplateNode {
	node := element(tagName)
	node.GoAnnotations = &ast_domain.GoGeneratorAnnotation{}
	node.Children = children
	return node
}

func prerenderingPasses() Set {
	return Set(1)<<HoistStaticSubtrees | Set(1)<<PrerenderStaticSubtrees
}

func prerenderRoots(t *testing.T, renderer StaticRenderer, roots ...*ast_domain.TemplateNode) *Result {
	t.Helper()
	result, err := Run(t.Context(), renderer, Input{
		Template:      &ast_domain.TemplateAST{RootNodes: roots},
		MainComponent: &annotator_dto.VirtualComponent{HashedName: testMainScope, IsPage: true},
		ComponentHash: testMainScope,
		Passes:        prerenderingPasses(),
	})
	require.NoError(t, err)
	return result
}

func firstMarked(node *ast_domain.TemplateNode) *ast_domain.TemplateNode {
	if node.IsHoisted {
		return node
	}
	for _, child := range node.Children {
		if marked := firstMarked(child); marked != nil {
			return marked
		}
	}
	return nil
}

func TestPrerenderStaticSubtrees_FoldsOnlySubtreesWhoseBytesDependOnNothingOutside(t *testing.T) {
	t.Parallel()

	ownNodeFragment := func(children ...*ast_domain.TemplateNode) *ast_domain.TemplateNode {
		node := fragment(children...)
		node.SetDynamicAttributes([]ast_domain.DynamicAttribute{{Name: "class", Expression: &ast_domain.Identifier{Name: "state"}}})
		return node
	}
	partialFragment := func(children ...*ast_domain.TemplateNode) *ast_domain.TemplateNode {
		node := fragment(children...)
		node.GoAnnotations = partialInvocation("partials_card_2222")
		return node
	}
	notPrerenderable := prerenderable("div", prerenderableText("x"))
	notPrerenderable.GoAnnotations.IsFullyPrerenderable = false
	withWriter := prerenderable("div", prerenderableText("x"))
	withWriter.SetDynamicAttributes([]ast_domain.DynamicAttribute{{Name: "title", Expression: &ast_domain.Identifier{Name: "state"}}})

	testCases := []struct {
		name        string
		root        *ast_domain.TemplateNode
		wantFolded  bool
		wantRefused int
	}{
		{name: "a top-level static element", root: prerenderable("p", prerenderableText("hello")), wantFolded: true},
		{name: "a static child of an element", root: dynamicElement("main", prerenderable("p", prerenderableText("hello"))), wantFolded: true},
		{name: "a static child of a fragment lowered in its parent's place, under an element", root: dynamicElement("main", fragment(prerenderable("p"))), wantFolded: true},
		{name: "a static child of a fragment lowered in its parent's place, at the top level", root: fragment(prerenderable("p")), wantFolded: true},
		{name: "a static child of a fragment with dynamic attributes", root: ownNodeFragment(prerenderable("p")), wantRefused: 1},
		{name: "a static child of a partial invocation fragment", root: partialFragment(prerenderable("p")), wantRefused: 1},
		{name: "a static child of a plain fragment inside a fragment node", root: ownNodeFragment(fragment(prerenderable("p"))), wantRefused: 1},
		{name: "a static piko:captcha", root: dynamicElement("form", prerenderable("piko:captcha")), wantRefused: 1},
		{name: "a static subtree holding a piko:captcha", root: prerenderable("div", prerenderable("piko:captcha")), wantRefused: 1},
		{name: "a static subtree whose plan needs a writer", root: withWriter, wantRefused: 1},
		{name: "a hoisted node the annotator found not prerenderable", root: notPrerenderable},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			original := &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{testCase.root}}
			before := ast_domain.DumpAST(t.Context(), original)
			result := prerenderRoots(t, &recordingRenderer{}, original.RootNodes...)

			marked := firstMarked(result.Template.RootNodes[0])
			require.NotNil(t, marked, "the hoist row marks the static node")
			assert.Equal(t, testCase.wantFolded, marked.PrerenderedHTML != nil)
			assert.Equal(t, boolCount(testCase.wantFolded), result.Report.Rewrites[PrerenderStaticSubtrees])
			assert.Equal(t, testCase.wantRefused, result.Report.Refused[PrerenderStaticSubtrees])
			assert.Equal(t, before, ast_domain.DumpAST(t.Context(), original), "the input is never written")
			assert.Nil(t, firstMarked(testCase.root), "no mark is reachable from the input")
		})
	}
}

func boolCount(value bool) int {
	if value {
		return 1
	}
	return 0
}

func TestPrerenderStaticSubtrees_BytesRenderLikeTheStaticSubtree(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name  string
		scope string
		root  func() *ast_domain.TemplateNode
	}{
		{
			name:  "escaped text and attributes",
			scope: testMainScope,
			root: func() *ast_domain.TemplateNode {
				node := prerenderable("p", prerenderableText(`<b>"bold"</b> & more`))
				node.Attributes = []ast_domain.HTMLAttribute{{Name: "title", Value: `say "hi" & <wave>`}}
				return node
			},
		},
		{
			name:  "a literal key, a ref and nested elements",
			scope: testMainScope,
			root: func() *ast_domain.TemplateNode {
				inner := prerenderable("span", prerenderableText("it's café 東京"))
				inner.Key = &ast_domain.StringLiteral{Value: "r.0:0"}
				node := prerenderable("section", inner, prerenderableText("tail"))
				node.Key = &ast_domain.StringLiteral{Value: "r.0"}
				node.SetDirective(ast_domain.DirectiveRef, &ast_domain.Directive{Type: ast_domain.DirectiveRef, RawExpression: "card"})
				return node
			},
		},
		{
			name:  "a comment",
			scope: "",
			root: func() *ast_domain.TemplateNode {
				comment := prerenderableText("note")
				comment.NodeType = ast_domain.NodeComment
				return prerenderable("div", comment)
			},
		},
	}
	renderer := render_domain.NewRenderOrchestrator(nil, nil, nil, nil)
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			main := &annotator_dto.VirtualComponent{HashedName: testCase.scope, IsPage: true}
			prerendered, err := Run(t.Context(), renderer, Input{
				Template:      &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{testCase.root()}},
				MainComponent: main,
				ComponentHash: testCase.scope,
				Passes:        prerenderingPasses(),
			})
			require.NoError(t, err)
			previewed, err := Run(t.Context(), nil, Input{
				Template:              &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{testCase.root()}},
				MainComponent:         main,
				ComponentHash:         testCase.scope,
				Passes:                NoPasses,
				RendersWithoutWriters: true,
			})
			require.NoError(t, err)

			folded := prerendered.Template.RootNodes[0]
			require.NotNil(t, folded.PrerenderedHTML)
			want, err := renderer.RenderStaticNode(t.Context(), previewed.Template.RootNodes[0], render_dto.StaticRenderOptions{})
			require.NoError(t, err)
			assert.Equal(t, string(want), string(folded.PrerenderedHTML))
			assert.Equal(t, testCase.root().TagName, folded.TagName, "the folded node keeps its tag")
			assert.Len(t, folded.Children, len(testCase.root().Children), "the folded node keeps its children")
		})
	}
}

func TestPrerenderStaticSubtrees_PassesTheCommentSettingToEveryRender(t *testing.T) {
	t.Parallel()

	for _, strip := range []bool{false, true} {
		renderer := &recordingRenderer{}
		_, err := Run(t.Context(), renderer, Input{
			Template:          &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{prerenderable("p"), prerenderable("div")}},
			MainComponent:     &annotator_dto.VirtualComponent{HashedName: testMainScope, IsPage: true},
			Passes:            prerenderingPasses(),
			StripHTMLComments: strip,
		})
		require.NoError(t, err)
		assert.Equal(t, []render_dto.StaticRenderOptions{{StripHTMLComments: strip}, {StripHTMLComments: strip}}, renderer.options)
	}
}

func TestPrerenderStaticSubtrees_FailsLoudly(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name     string
		renderer StaticRenderer
		wantErr  error
	}{
		{name: "the row without a renderer", renderer: nil, wantErr: ErrMissingStaticRenderer},
		{name: "a render failure fails the component", renderer: &recordingRenderer{err: errRenderRefused}, wantErr: errRenderRefused},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			_, err := Run(t.Context(), testCase.renderer, Input{
				Template:      &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{prerenderable("p")}},
				MainComponent: &annotator_dto.VirtualComponent{HashedName: testMainScope, IsPage: true},
				Passes:        prerenderingPasses(),
			})
			require.ErrorIs(t, err, testCase.wantErr)
		})
	}
}

func TestPrerenderStaticSubtrees_IsIdempotent(t *testing.T) {
	t.Parallel()

	renderer := &recordingRenderer{}
	first := prerenderRoots(t, renderer, dynamicElement("main", prerenderable("p")))
	second := prerenderRoots(t, renderer, first.Template.RootNodes...)

	assert.Equal(t, ast_domain.DumpAST(t.Context(), first.Template), ast_domain.DumpAST(t.Context(), second.Template))
	assert.Len(t, renderer.options, 1, "a node that already carries bytes is not rendered again")
	assert.Equal(t, 0, second.Report.Rewrites[PrerenderStaticSubtrees])
}
