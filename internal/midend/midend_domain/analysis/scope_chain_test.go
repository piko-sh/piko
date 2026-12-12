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

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
)

func TestScopeChainAndBuildScopeChains(t *testing.T) {
	t.Parallel()

	nestedScope := "partial_card"
	mainScope := "page_home"
	components := map[string]*annotator_dto.VirtualComponent{
		nestedScope: {HashedName: nestedScope, PartialName: "card"},
	}

	child := ast_domain.NewElementNode("span", nil, nil)
	child.GoAnnotations = &ast_domain.GoGeneratorAnnotation{OriginalPackageAlias: &nestedScope}
	root := ast_domain.NewElementNode("div", nil, []*ast_domain.TemplateNode{child})
	root.GoAnnotations = &ast_domain.GoGeneratorAnnotation{
		PartialInfo: &ast_domain.PartialInvocationInfo{PartialPackageName: nestedScope},
	}

	chains, err := BuildScopeChains(&ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{root}}, mainScope, components)
	require.NoError(t, err)
	assert.Equal(t, mainScope, chains[root])
	assert.Equal(t, nestedScope, chains[child])
	assert.Equal(t, nestedScope+" "+mainScope, ChildContextScopeID(root, mainScope, components))
	assert.Equal(t, nestedScope, firstScope(nestedScope+" "+mainScope))
	assert.True(t, containsScope(nestedScope+" "+mainScope, mainScope))
	assert.False(t, containsScope(nestedScope+" "+mainScope, "other"))
}

func TestEffectivePartialScopeID(t *testing.T) {
	t.Parallel()

	mainNode := ast_domain.NewElementNode("div", nil, nil)
	mainNode.GoAnnotations = &ast_domain.GoGeneratorAnnotation{OriginalPackageAlias: new("page_a")}
	assert.Equal(t, "page_a", EffectivePartialScopeID(mainNode, "partial_b page_a", "page_a"))
	assert.Equal(t, "partial_b page_a", EffectivePartialScopeID(mainNode, "partial_b", "page_a"))
	assert.Equal(t, "page_a", EffectivePartialScopeID(mainNode, "", "page_a"))

	partialNode := ast_domain.NewElementNode("span", nil, nil)
	partialNode.GoAnnotations = &ast_domain.GoGeneratorAnnotation{OriginalPackageAlias: new("partial_b")}
	assert.Equal(t, "partial_b", EffectivePartialScopeID(partialNode, "partial_b page_a", "page_a"))
	assert.Equal(t, "partial_c partial_b", EffectivePartialScopeID(partialNode, "partial_c partial_b", "page_a"))
	assert.Equal(t, "partial_b page_a", EffectivePartialScopeID(partialNode, "page_a", "page_a"))
	assert.Equal(t, "partial_b", EffectivePartialScopeID(partialNode, "", "page_a"))
}
