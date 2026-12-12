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

func TestHoistStaticSubtrees_SplitClearsPartialInfoOnWrapperFragment(t *testing.T) {
	t.Parallel()

	textChild := ast_domain.NewTextNode("static body")
	textChild.GoAnnotations = &ast_domain.GoGeneratorAnnotation{IsStatic: true}
	item := ast_domain.NewElementNode("div", nil, []*ast_domain.TemplateNode{textChild})
	item.SetDirective(ast_domain.DirectiveIf, &ast_domain.Directive{
		Type:       ast_domain.DirectiveIf,
		Expression: &ast_domain.Identifier{Name: "show"},
	})
	item.GoAnnotations = &ast_domain.GoGeneratorAnnotation{
		IsStructurallyStatic: true,
		OriginalPackageAlias: new("card"),
		PartialInfo: &ast_domain.PartialInvocationInfo{
			InvocationKey:      "card_1",
			PartialPackageName: "partials_card_1234",
		},
	}

	tree := &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{item}}
	var bounds passes.SlabBounds
	require.NoError(t, passes.CountHoistStaticSubtrees(&bounds, item))

	outcome, err := passes.HoistStaticSubtrees(tree, midend_domain.NewSlabs(bounds), nil)
	require.NoError(t, err)
	assert.True(t, outcome.Changed)

	wrapper := tree.RootNodes[0]
	require.Equal(t, ast_domain.NodeFragment, wrapper.NodeType)
	require.NotNil(t, wrapper.GoAnnotations)
	assert.Nil(t, wrapper.GoAnnotations.OriginalPackageAlias)
	assert.Nil(t, wrapper.GoAnnotations.PartialInfo, "synthetic wrapper fragment must not carry PartialInfo")
	require.Len(t, wrapper.Children, 1)
	require.NotNil(t, wrapper.Children[0].GoAnnotations)
	assert.NotNil(t, wrapper.Children[0].GoAnnotations.PartialInfo, "hoisted body keeps PartialInfo")
}

func TestHoistStaticSubtrees_CloneDepthGuard(t *testing.T) {
	t.Parallel()

	deepRoot := ast_domain.NewElementNode("div", nil, nil)
	cursor := deepRoot
	for range ast_domain.MaxCloneDepth + 2 {
		child := ast_domain.NewElementNode("div", nil, nil)
		cursor.Children = []*ast_domain.TemplateNode{child}
		cursor = child
	}
	deepTree := &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{deepRoot}}
	slabs := midend_domain.NewSlabs(passes.SlabBounds{Nodes: 8})
	remarks := midend_dto.NewRemarkSink(true, 16)

	_, err := passes.HoistStaticSubtrees(deepTree, slabs, remarks)
	require.ErrorIs(t, err, ast_domain.ErrCloneDepthExceeded)
}
