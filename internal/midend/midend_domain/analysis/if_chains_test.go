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

package analysis

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/ast/ast_domain"
)

func TestBuildIfChains_PrefersChainIDAndFallsBackToChainKey(t *testing.T) {
	t.Parallel()

	keyExpression := &ast_domain.StringLiteral{Value: "k1"}
	ifNode := ast_domain.NewElementNode("p", nil, nil)
	ifNode.Key = keyExpression
	ifNode.SetDirective(ast_domain.DirectiveIf, &ast_domain.Directive{
		Type:       ast_domain.DirectiveIf,
		Expression: &ast_domain.Identifier{Name: "a"},
	})
	elseIfNode := ast_domain.NewElementNode("p", nil, nil)
	elseIfNode.SetDirective(ast_domain.DirectiveElseIf, &ast_domain.Directive{
		Type:       ast_domain.DirectiveElseIf,
		Expression: &ast_domain.Identifier{Name: "b"},
		ChainKey:   keyExpression,
	})
	elseNode := ast_domain.NewElementNode("p", nil, nil)
	elseNode.SetDirective(ast_domain.DirectiveElse, &ast_domain.Directive{
		Type:     ast_domain.DirectiveElse,
		ChainKey: keyExpression,
	})

	chains, err := BuildIfChains(&ast_domain.TemplateAST{
		RootNodes: []*ast_domain.TemplateNode{ifNode, ast_domain.NewTextNode("  "), elseIfNode, elseNode},
	})
	require.NoError(t, err)
	require.Len(t, chains, 1)
	chain := chains[1]
	require.NotNil(t, chain)
	assert.True(t, chain.HasElse)
	require.Len(t, chain.Branches, 3)
	assert.Same(t, ifNode, chain.Branches[0].Node)
	assert.Same(t, elseIfNode, chain.Branches[1].Node)
	assert.Same(t, elseNode, chain.Branches[2].Node)
}
