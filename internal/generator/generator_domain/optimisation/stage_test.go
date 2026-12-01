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
)

func TestRun_NormalisesAPrivateCopy(t *testing.T) {
	t.Parallel()

	original := &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{element("div")}}
	before := ast_domain.DumpAST(t.Context(), original)
	input := Input{
		Template:      original,
		MainComponent: &annotator_dto.VirtualComponent{HashedName: "partials_card_1111", PartialName: "card"},
		Components:    nil,
		Passes:        NoPasses,
	}

	result, err := Run(t.Context(), nil, input)

	require.NoError(t, err)
	assert.NotSame(t, original, result.Template)
	assert.Equal(t, []string{"div: partial=partials_card_1111 partial_name=card"}, describeElements(result.Template.RootNodes))
	assert.Equal(t, before, ast_domain.DumpAST(t.Context(), original), "the input template is never written")
	assert.Equal(t, NoPasses, result.Passes)
	assert.Equal(t, Report{}, result.Report)
}

func TestRun_NeverWritesTheSharedTemplateUnderConcurrentRuns(t *testing.T) {
	t.Parallel()

	branch := bodyRoot([]*ast_domain.TemplateNode{staticChild("p")})
	branch.SetDirective(ast_domain.DirectiveIf, &ast_domain.Directive{Type: ast_domain.DirectiveIf, Expression: &ast_domain.Identifier{Name: "state"}})
	classed := withAttributes(element("a"), ast_domain.HTMLAttribute{Name: "class", Value: "link"}).
		SetDirective(ast_domain.DirectiveClass, &ast_domain.Directive{Type: ast_domain.DirectiveClass, Expression: objectOf("bool", map[string]ast_domain.Expression{"on": &ast_domain.Identifier{Name: "on"}})})
	styled := withAttributes(element("b"), ast_domain.HTMLAttribute{Name: "style", Value: "margin: 0"}).
		SetDirective(ast_domain.DirectiveStyle, styleDirective(objectOf("string", map[string]ast_domain.Expression{"color": &ast_domain.Identifier{Name: "colour"}})))
	original := &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{
		fragment(element("h1"), element("p"), staticChild("span"), branch),
		dynamicElement("main", prerenderable("p", prerenderableText("folded")), classed, styled),
	}}
	before := ast_domain.DumpAST(t.Context(), original)
	input := Input{
		Template:      original,
		MainComponent: &annotator_dto.VirtualComponent{HashedName: "partials_card_1111", PartialName: "card"},
		Components:    nil,
		Passes:        prerenderingPasses() | foldingPasses(t, true, true),
	}
	renderer := render_domain.NewRenderOrchestrator(nil, nil, nil, nil)

	var group sync.WaitGroup
	for range 8 {
		group.Go(func() {
			result, err := Run(t.Context(), renderer, input)
			assert.NoError(t, err)
			assert.Equal(t, 1, result.Report.Rewrites[PrerenderStaticSubtrees])
			assert.Equal(t, 1, result.Report.Rewrites[FoldClassObjects])
			assert.Equal(t, 1, result.Report.Rewrites[FoldStyleObjects])
		})
	}
	group.Wait()

	assert.Equal(t, before, ast_domain.DumpAST(t.Context(), original))
	assert.NotContains(t, before, "[HOISTED]", "no mark is reachable from the input")
	assert.Nil(t, original.RootNodes[1].Children[0].PrerenderedHTML, "no bytes are reachable from the input")
	assert.NotContains(t, before, "classParts(", "no folded class is reachable from the input")
	assert.NotContains(t, before, "styleDeclarations(", "no folded style is reachable from the input")
	assert.NotContains(t, before, "staticMerge(", "no merge form is reachable from the input")
}

func TestRun_EveryRowIsIdempotentOnItsOwnResult(t *testing.T) {
	t.Parallel()

	branch := bodyRoot([]*ast_domain.TemplateNode{staticChild("p")})
	branch.SetDirective(ast_domain.DirectiveIf, &ast_domain.Directive{Type: ast_domain.DirectiveIf, Expression: &ast_domain.Identifier{Name: "state"}})
	classed := withAttributes(element("a"), ast_domain.HTMLAttribute{Name: "class", Value: "link"}).
		SetDirective(ast_domain.DirectiveClass, &ast_domain.Directive{Type: ast_domain.DirectiveClass, Expression: objectOf("bool", map[string]ast_domain.Expression{"on": &ast_domain.Identifier{Name: "on"}})})
	styled := withAttributes(element("b"), ast_domain.HTMLAttribute{Name: "style", Value: "margin: 0"}).
		SetDirective(ast_domain.DirectiveStyle, styleDirective(objectOf("string", map[string]ast_domain.Expression{"color": &ast_domain.Identifier{Name: "colour"}})))
	component := &annotator_dto.VirtualComponent{HashedName: "partials_card_1111", PartialName: "card"}
	renderer := render_domain.NewRenderOrchestrator(nil, nil, nil, nil)
	result, err := Run(t.Context(), renderer, Input{
		Template: &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{
			fragment(staticChild("span"), branch),
			dynamicElement("main", prerenderable("p", prerenderableText("folded")), classed, styled),
		}},
		MainComponent: component,
		Passes:        prerenderingPasses() | foldingPasses(t, true, true),
	})
	require.NoError(t, err)
	for name := range PassName(passCount) {
		require.Positive(t, result.Report.Rewrites[name], "row %s has nothing to rewrite in this template", passes[name].name)
	}
	once := ast_domain.DumpAST(t.Context(), result.Template)

	for name := range PassName(passCount) {
		assert.Zero(t, rerunRowOf(t, result, name, renderer, component), "row %s rewrites its own result", passes[name].name)
		assert.Equal(t, once, ast_domain.DumpAST(t.Context(), result.Template), "row %s changes its own result", passes[name].name)
	}
}

func TestRun_Failures(t *testing.T) {
	t.Parallel()

	cause := errors.New("superseded build")
	cancelled, cancel := context.WithCancelCause(context.Background())
	cancel(cause)
	component := &annotator_dto.VirtualComponent{HashedName: "pages_main_3333", IsPage: true}
	template := &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{element("div")}}

	testCases := []struct {
		ctx     context.Context
		wantErr error
		input   Input
		name    string
	}{
		{name: "a cancelled build is cut short with its cause", ctx: cancelled, input: Input{Template: template, MainComponent: component}, wantErr: cause},
		{name: "a missing component is an error", ctx: context.Background(), input: Input{Template: template}, wantErr: ErrNoMainComponent},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			result, err := Run(testCase.ctx, nil, testCase.input)

			require.ErrorIs(t, err, testCase.wantErr)
			assert.Nil(t, result)
		})
	}
}

func TestRun_WithoutATemplateReturnsNone(t *testing.T) {
	t.Parallel()

	result, err := Run(t.Context(), nil, Input{MainComponent: &annotator_dto.VirtualComponent{HashedName: "pages_main_3333", IsPage: true}, Passes: NoPasses})

	require.NoError(t, err)
	assert.Nil(t, result.Template)
}
