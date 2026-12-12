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

func TestWritesWithoutContextAndRuntimeFormBuilder(t *testing.T) {
	t.Parallel()

	svgNode := ast_domain.NewElementNode(ast_domain.TagPikoSVG, nil, nil)
	assert.False(t, WritesWithoutContext(svgNode, nil))
	staticParagraph := ast_domain.NewElementNode("p", nil, nil)
	assert.True(t, WritesWithoutContext(staticParagraph, nil))
	assert.False(t, WritesWithoutContext(staticParagraph, &ast_domain.TemplateNode{NodeType: ast_domain.NodeFragment}))

	mainComponent := &annotator_dto.VirtualComponent{HashedName: "page_host", IsPage: true}
	planner := NewPlanner(PlanContext{
		MainComponent: mainComponent,
		Mode:          PlanModeCompiled,
	})
	builder := NewRuntimeFormBuilder(planner)
	staticRoot := ast_domain.NewElementNode("section", []ast_domain.HTMLAttribute{{Name: "id", Value: "s"}}, []*ast_domain.TemplateNode{
		ast_domain.NewTextNode("hello"),
	})
	form, err := builder.Build(staticRoot, mainComponent.HashedName)
	require.NoError(t, err)
	require.NotNil(t, form)
	assert.Equal(t, "section", form.TagName)
	assert.Len(t, form.Children, 1)

	dynamicNode := ast_domain.NewElementNode("div", nil, nil)
	dynamicNode.Key = &ast_domain.Identifier{Name: "dynKey"}
	nilForm, err := builder.Build(dynamicNode, mainComponent.HashedName)
	require.NoError(t, err)
	assert.Nil(t, nilForm)

	assert.False(t, FragmentNeedsOwnNode(&ast_domain.TemplateNode{NodeType: ast_domain.NodeFragment}))
	assert.False(t, FragmentNeedsOwnNode(&ast_domain.TemplateNode{
		NodeType: ast_domain.NodeFragment,
		Attributes: []ast_domain.HTMLAttribute{
			{Name: PartialAttributeName, Value: "scope_a"},
			{Name: AttributeNameKey, Value: "r.0"},
		},
	}))
	assert.True(t, FragmentNeedsOwnNode(&ast_domain.TemplateNode{
		NodeType: ast_domain.NodeFragment,
		Attributes: []ast_domain.HTMLAttribute{
			{Name: "id", Value: "pk-literal"},
			{Name: "data-marker", Value: "pk"},
		},
	}))
	assert.True(t, FragmentNeedsOwnNode(&ast_domain.TemplateNode{
		NodeType:      ast_domain.NodeFragment,
		GoAnnotations: &ast_domain.GoGeneratorAnnotation{PartialInfo: &ast_domain.PartialInvocationInfo{}},
	}))
	assert.False(t, LowersAsOwnNode(&ast_domain.TemplateNode{NodeType: ast_domain.NodeFragment}))
}
