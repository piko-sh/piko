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

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/midend/midend_domain/analysis"
	"piko.sh/piko/internal/midend/midend_domain/passes"
	"piko.sh/piko/internal/midend/midend_dto"
)

func TestNormalisePartialMetadata(t *testing.T) {
	t.Parallel()

	root := ast_domain.NewElementNode("section", []ast_domain.HTMLAttribute{{Name: "id", Value: "card"}}, nil)
	tree := &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{root}}
	mainComponent := &annotator_dto.VirtualComponent{
		HashedName:  "partial_card",
		PartialName: "card",
		PartialSrc:  "/_piko/partial/card",
		IsPublic:    true,
	}
	remarks := midend_dto.NewRemarkSink(true, 16)

	outcome, err := passes.NormalisePartialMetadata(tree, mainComponent, nil, remarks)
	require.NoError(t, err)
	assert.True(t, outcome.Changed)
	assert.Equal(t, 1, outcome.Rewrites)
	assert.Equal(t, 1, remarks.Count())
	assert.NotSame(t, root, tree.RootNodes[0])
	assert.Len(t, root.Attributes, 1, "original frozen node must remain unchanged")
	assert.Len(t, tree.RootNodes[0].Attributes, 4)
}

func TestNormalisePartialMetadata_TransparentFragmentAndNestedPartial(t *testing.T) {
	t.Parallel()

	nestedComponent := &annotator_dto.VirtualComponent{
		HashedName:  "partial_inner",
		PartialName: "inner",
		PartialSrc:  "/_piko/partial/inner",
		IsPublic:    true,
	}
	innerRoot := ast_domain.NewElementNode("article", nil, nil)
	innerRoot.GoAnnotations = &ast_domain.GoGeneratorAnnotation{
		PartialInfo: &ast_domain.PartialInvocationInfo{PartialPackageName: nestedComponent.HashedName},
	}
	fragment := &ast_domain.TemplateNode{
		NodeType: ast_domain.NodeFragment,
		Children: []*ast_domain.TemplateNode{innerRoot},
	}
	tree := &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{fragment}}
	mainComponent := &annotator_dto.VirtualComponent{
		HashedName:  "partial_outer",
		PartialName: "outer",
		PartialSrc:  "/_piko/partial/outer",
		IsPublic:    true,
	}
	outcome, err := passes.NormalisePartialMetadata(tree, mainComponent, map[string]*annotator_dto.VirtualComponent{nestedComponent.HashedName: nestedComponent}, nil)
	require.NoError(t, err)
	assert.Equal(t, 1, outcome.Rewrites)
	partialValue, ok := tree.RootNodes[0].Children[0].GetAttribute(analysis.PartialAttributeName)
	require.True(t, ok)
	assert.Equal(t, "partial_outer partial_inner", partialValue)
}
