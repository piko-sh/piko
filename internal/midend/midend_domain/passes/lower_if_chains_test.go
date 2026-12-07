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

func TestLowerIfChainsAndElideHydrationKeys(t *testing.T) {
	t.Parallel()

	keyExpression := &ast_domain.StringLiteral{Value: "if-key"}
	ifNode := ast_domain.NewElementNode("div", nil, nil)
	ifNode.Key = keyExpression
	ifNode.SetDirective(ast_domain.DirectiveIf, &ast_domain.Directive{
		Type:       ast_domain.DirectiveIf,
		Expression: &ast_domain.Identifier{Name: "show"},
	})
	elseNode := ast_domain.NewElementNode("span", nil, nil)
	elseNode.Key = &ast_domain.StringLiteral{Value: "else-key"}
	elseNode.SetDirective(ast_domain.DirectiveElse, &ast_domain.Directive{
		Type:     ast_domain.DirectiveElse,
		ChainKey: keyExpression,
	})

	tree := &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{ifNode, elseNode}}
	slabs := midend_domain.NewSlabs(passes.SlabBounds{Nodes: 8, Children: 8})
	remarks := midend_dto.NewRemarkSink(true, 32)

	lowerOutcome, err := passes.LowerIfChains(tree, slabs, remarks)
	require.NoError(t, err)
	assert.True(t, lowerOutcome.Changed)
	assert.Equal(t, 2, lowerOutcome.Rewrites)
	assert.Equal(t, uint32(1), tree.RootNodes[0].GetDirective(ast_domain.DirectiveIf).ChainID)
	assert.Equal(t, uint32(1), tree.RootNodes[1].GetDirective(ast_domain.DirectiveElse).ChainID)

	secondOutcome, err := passes.LowerIfChains(tree, slabs, remarks)
	require.NoError(t, err)
	assert.False(t, secondOutcome.Changed)
	assert.Zero(t, secondOutcome.Rewrites)

	elideOutcome, err := passes.ElideHydrationKeys(tree, slabs, remarks)
	require.NoError(t, err)
	assert.True(t, elideOutcome.Changed)
	assert.Equal(t, 2, elideOutcome.Rewrites)
	assert.Nil(t, tree.RootNodes[0].Key)
	assert.Nil(t, tree.RootNodes[1].Key)
	assert.Equal(t, uint32(1), tree.RootNodes[0].GetDirective(ast_domain.DirectiveIf).ChainID)
	assert.Equal(t, uint32(1), tree.RootNodes[1].GetDirective(ast_domain.DirectiveElse).ChainID)
	assert.NotNil(t, ifNode.Key, "frozen input must not be mutated")
}

func TestLowerIfChains_CloneDepthGuard(t *testing.T) {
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

	_, err := passes.LowerIfChains(deepTree, slabs, nil)
	require.ErrorIs(t, err, ast_domain.ErrCloneDepthExceeded)
}
