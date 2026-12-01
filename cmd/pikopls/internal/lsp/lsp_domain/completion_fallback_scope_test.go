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

package lsp_domain

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
)

func newTiedScopeDocument(nodeCount int) (*document, []*ast_domain.TemplateNode) {
	nodes := make([]*ast_domain.TemplateNode, 0, nodeCount)
	for range nodeCount {
		nodes = append(nodes, newTestNode("div", 1, 1))
	}
	component := &annotator_dto.EditorComponent{Annotation: &annotator_dto.AnnotationResult{
		AnnotatedAST: &ast_domain.TemplateAST{RootNodes: nodes},
		EditorScopes: testScopeFrames(&annotator_dto.EditorScope{CurrentGoFullPackagePath: "mod/pages"}),
	}}
	return &document{URI: "file:///project/pages/index.pk", component: component}, nodes
}

func TestFallbackScopesBreakTiesByTreeOrder(t *testing.T) {
	for range 20 {
		document, nodes := newTiedScopeDocument(12)

		scopes := document.fallbackScopes()

		require.Len(t, scopes, len(nodes))
		for index, scope := range scopes {
			assert.Same(t, nodes[index], scope.node, "scopes that tie on position and package keep tree order")
			assert.Equal(t, "mod/pages", scope.analysis.CurrentGoFullPackagePath)
		}
		assert.Same(t, scopes[0].analysis, document.ownPackageScope())
	}
}

func TestOwnPackageScopeDoesNotAllocateOnceComputed(t *testing.T) {
	document, _ := newTiedScopeDocument(12)
	require.NotNil(t, document.ownPackageScope())

	allocations := testing.AllocsPerRun(100, func() {
		_ = document.ownPackageScope()
		_ = document.fallbackScopes()
	})

	assert.Zero(t, allocations, "a document's ordered scopes are computed once")
}

func TestFallbackScopesOfADocumentWithoutScopes(t *testing.T) {
	document := &document{URI: "file:///project/pages/index.pk"}

	assert.Nil(t, document.fallbackScopes())
	assert.Nil(t, document.ownPackageScope())
}
