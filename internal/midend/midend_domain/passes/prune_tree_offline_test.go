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
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/midend/midend_domain"
	"piko.sh/piko/internal/midend/midend_domain/passes"
	"piko.sh/piko/internal/midend/midend_dto"
)

func TestPruneTreeOffline_StripsClientMetadataAndPreservesPartialScope(t *testing.T) {
	t.Parallel()

	outcome, err := passes.PruneTreeOffline(nil, midend_domain.NewSlabs(passes.SlabBounds{}), nil)
	require.NoError(t, err)
	assert.False(t, outcome.Changed)

	button := ast_domain.NewElementNode("button", []ast_domain.HTMLAttribute{
		{Name: "partial", Value: "email_scope"},
		{Name: "class", Value: "cta"},
		{Name: "partial_name", Value: "header"},
		{Name: "partial_src", Value: "/_piko/partial/header"},
		{Name: "partial_mode", Value: "sync"},
		{Name: "p-ref", Value: "submitBtn"},
		{Name: "p-on:click", Value: "submit()"},
		{Name: "p-event:saved", Value: "done()"},
		{Name: "p-modal:open", Value: "confirm"},
		{Name: "pk-no-refresh", Value: ""},
	}, nil)
	button.SetOnEvents(map[string][]ast_domain.Directive{"click": {{Type: ast_domain.DirectiveOn}}})
	button.SetCustomEvents(map[string][]ast_domain.Directive{"saved": {{Type: ast_domain.DirectiveEvent}}})
	button.SetTimelineDirectives(map[string]*ast_domain.Directive{"enter": {Type: ast_domain.DirectiveTimeline}})
	button.SetDirective(ast_domain.DirectiveRef, &ast_domain.Directive{Type: ast_domain.DirectiveRef})
	button.SetDirective(ast_domain.DirectiveModel, &ast_domain.Directive{Type: ast_domain.DirectiveModel})
	button.SetDirective(ast_domain.DirectiveIf, &ast_domain.Directive{Type: ast_domain.DirectiveIf})

	allPruned := ast_domain.NewElementNode("span", []ast_domain.HTMLAttribute{
		{Name: "p-ref", Value: "onlyClient"},
	}, nil)
	clean := ast_domain.NewElementNode("p", []ast_domain.HTMLAttribute{
		{Name: "partial", Value: "email_scope"},
	}, nil)

	root := ast_domain.NewElementNode("div", nil, []*ast_domain.TemplateNode{button, allPruned, clean})
	template := &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{root}}

	var bounds passes.SlabBounds
	require.NoError(t, passes.CountPruneTreeOffline(&bounds, root))
	slabs := midend_domain.NewSlabs(bounds)
	remarks := midend_dto.NewRemarkSink(true, 16)

	outcome, err = passes.PruneTreeOffline(template, slabs, remarks)
	require.NoError(t, err)
	assert.True(t, outcome.Changed)
	assert.Equal(t, 2, outcome.Rewrites)
	assert.Positive(t, remarks.Count())

	prunedBtn := template.RootNodes[0].Children[0]
	assert.Equal(t, []ast_domain.HTMLAttribute{
		{Name: "partial", Value: "email_scope"},
		{Name: "class", Value: "cta"},
	}, prunedBtn.Attributes)
	assert.Empty(t, prunedBtn.OnEvents())
	assert.Empty(t, prunedBtn.CustomEvents())
	assert.Empty(t, prunedBtn.TimelineDirectives())
	assert.Nil(t, prunedBtn.GetDirective(ast_domain.DirectiveRef))
	assert.Nil(t, prunedBtn.GetDirective(ast_domain.DirectiveModel))
	assert.NotNil(t, prunedBtn.GetDirective(ast_domain.DirectiveIf), "control-flow directives must be preserved")

	assert.Nil(t, template.RootNodes[0].Children[1].Attributes)
	assert.Same(t, clean, template.RootNodes[0].Children[2], "clean nodes stay shared copy-on-write")
}

func TestPruneTreeOffline_StripsNonSlotRawDirectives(t *testing.T) {
	t.Parallel()

	node := ast_domain.NewElementNode("div", []ast_domain.HTMLAttribute{
		{Name: "partial", Value: "email_scope"},
	}, nil)
	node.SetDirectives([]ast_domain.Directive{
		{Type: ast_domain.DirectiveOn, Arg: "click"},
		{Type: ast_domain.DirectiveEvent, Arg: "saved"},
		{Type: ast_domain.DirectiveTimeline, Arg: "enter"},
		{Type: ast_domain.DirectiveRef, RawExpression: "box"},
		{Type: ast_domain.DirectiveClass, Expression: &ast_domain.Identifier{Name: "cls"}},
	})

	template := &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{node}}
	var bounds passes.SlabBounds
	require.NoError(t, passes.CountPruneTreeOffline(&bounds, node))

	outcome, err := passes.PruneTreeOffline(template, midend_domain.NewSlabs(bounds), nil)
	require.NoError(t, err)
	assert.True(t, outcome.Changed)
	assert.Equal(t, 1, outcome.Rewrites)

	remaining := template.RootNodes[0].Directives()
	require.Len(t, remaining, 1)
	assert.Equal(t, ast_domain.DirectiveClass, remaining[0].Type)
}
