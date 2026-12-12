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

func TestPlanner_Plan(t *testing.T) {
	t.Parallel()

	mainComponent := &annotator_dto.VirtualComponent{HashedName: "page_main", IsPage: true}
	planner := NewPlanner(PlanContext{
		MainComponent: mainComponent,
		ClientScripts: annotator_dto.ClientScriptFacts{HasClientScript: true},
		Mode:          PlanModeCompiled,
	})

	button := ast_domain.NewElementNode("button", []ast_domain.HTMLAttribute{
		{Name: "class", Value: "btn"},
		{Name: "title", Value: `a"b`},
	}, nil)
	button.Key = &ast_domain.StringLiteral{Value: "k0"}
	button.SetDirective(ast_domain.DirectiveRef, &ast_domain.Directive{Type: ast_domain.DirectiveRef, RawExpression: "submitBtn"})
	button.SetDirective(ast_domain.DirectiveClass, &ast_domain.Directive{
		Type:       ast_domain.DirectiveClass,
		Expression: &ast_domain.Identifier{Name: "cls"},
	})
	button.SetDynamicAttributes([]ast_domain.DynamicAttribute{
		{
			Name:       "disabled",
			Expression: &ast_domain.Identifier{Name: "isBusy"},
			GoAnnotations: &ast_domain.GoGeneratorAnnotation{
				ResolvedType: &ast_domain.ResolvedTypeInfo{CanonicalTypeString: "bool"},
			},
		},
	})

	plan := planner.Plan(button, mainComponent.HashedName)
	assert.Equal(t, 4, plan.StaticCount, "partial, p-key, p-ref, title (class owned by writer)")
	assert.Equal(t, 1, plan.RuntimeCount)
	assert.Equal(t, 1, plan.WriterCount)
	assert.False(t, plan.IsFullyStatic())
}

func TestPlanner_PartialInfoSrcsetEventsAndBinds(t *testing.T) {
	t.Parallel()

	publicPartial := &annotator_dto.VirtualComponent{
		HashedName:  "partial_widget",
		PartialName: "widget",
		PartialSrc:  "/_piko/partial/widget",
		IsPublic:    true,
	}
	mainComponent := &annotator_dto.VirtualComponent{HashedName: "page_host", IsPage: true}
	sourcePath := "pages/host.pk"
	planner := NewPlanner(PlanContext{
		MainComponent:          mainComponent,
		Components:             map[string]*annotator_dto.VirtualComponent{publicPartial.HashedName: publicPartial},
		PartialsWithQueryProps: map[string]bool{publicPartial.HashedName: true},
		ClientScripts: annotator_dto.ClientScriptFacts{
			HasClientScript:           false,
			SourcePathHasClientScript: map[string]bool{sourcePath: true},
		},
		Mode: PlanModeCompiled,
	})

	partialNode := ast_domain.NewElementNode("div", nil, nil)
	partialNode.GoAnnotations = &ast_domain.GoGeneratorAnnotation{
		OriginalSourcePath: &sourcePath,
		PartialInfo: &ast_domain.PartialInvocationInfo{
			PartialPackageName: publicPartial.HashedName,
			InvocationKey:      "inv_1",
		},
	}
	partialNode.Key = &ast_domain.Identifier{Name: "dynKey"}
	partialNode.SetBinds(map[string]*ast_domain.Directive{
		"aria-label": {Type: ast_domain.DirectiveBind, Expression: &ast_domain.Identifier{Name: "label"}},
	})
	partialNode.SetOnEvents(map[string][]ast_domain.Directive{
		"click": {
			{
				Type:          ast_domain.DirectiveOn,
				IsStaticEvent: true,
				Expression:    &ast_domain.Identifier{Name: "onClick"},
			},
			{
				Type:          ast_domain.DirectiveOn,
				Modifier:      HelperModifierName,
				IsStaticEvent: false,
				Expression:    &ast_domain.CallExpression{Callee: &ast_domain.Identifier{Name: "run"}, Args: []ast_domain.Expression{&ast_domain.Identifier{Name: "id"}}},
			},
		},
	})
	partialNode.SetCustomEvents(map[string][]ast_domain.Directive{
		"saved": {
			{
				Type:          ast_domain.DirectiveEvent,
				Modifier:      ActionModifierName,
				IsStaticEvent: true,
				Expression: &ast_domain.CallExpression{
					Callee: &ast_domain.Identifier{Name: "handleSaved"},
					Args:   []ast_domain.Expression{&ast_domain.Identifier{Name: "$form"}, &ast_domain.FloatLiteral{Value: 1.5}},
				},
			},
		},
	})

	imgNode := ast_domain.NewElementNode(ast_domain.TagPikoImg, nil, nil)
	imgNode.GoAnnotations = &ast_domain.GoGeneratorAnnotation{
		Srcset: []ast_domain.ResponsiveVariantMetadata{
			{URL: "/a.webp", Width: 320, Density: "1x"},
			{URL: "/b.webp", Width: 640, Density: "2x"},
		},
	}

	fullPlan := planner.Plan(partialNode, mainComponent.HashedName)
	assert.Equal(t, 5, fullPlan.StaticCount, "partial, partial_name, partial_src, p-on:click, p-event:saved")
	assert.Equal(t, 1, fullPlan.RuntimeCount, "partial_props")
	assert.Equal(t, 3, fullPlan.WriterCount, "p-key, aria-label, dynamic p-on:click")

	imgPlan := planner.Plan(imgNode, mainComponent.HashedName)
	assert.Equal(t, 2, imgPlan.StaticCount, "partial, srcset")

	plans, err := planner.BuildMaterialisedPlans(&ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{imgNode}})
	require.NoError(t, err)
	assert.Contains(t, plans, imgNode)
}

func TestPlanner_MaterialisedAndEventIsStaticAttribute(t *testing.T) {
	t.Parallel()

	planner := NewPlanner(PlanContext{
		MainComponent: &annotator_dto.VirtualComponent{HashedName: "page_a", IsPage: true},
		ClientScripts: annotator_dto.ClientScriptFacts{HasClientScript: true},
		Mode:          PlanModeCompiled,
	})
	nilPlans, err := planner.BuildMaterialisedPlans(nil)
	require.NoError(t, err)
	assert.Nil(t, nilPlans)

	button := ast_domain.NewElementNode("button", []ast_domain.HTMLAttribute{{Name: "class", Value: "primary"}}, nil)
	staticAction := &ast_domain.Directive{
		Type:          ast_domain.DirectiveOn,
		Modifier:      ActionModifierName,
		IsStaticEvent: true,
		Expression: &ast_domain.CallExpression{
			Callee: &ast_domain.Identifier{Name: "save"},
			Args:   []ast_domain.Expression{&ast_domain.StringLiteral{Value: "ok"}},
		},
	}
	dynamicAction := &ast_domain.Directive{
		Type:     ast_domain.DirectiveOn,
		Modifier: ActionModifierName,
		Expression: &ast_domain.CallExpression{
			Callee: &ast_domain.Identifier{Name: "save"},
			Args:   []ast_domain.Expression{&ast_domain.Identifier{Name: "userInput"}},
		},
	}
	assert.True(t, planner.EventIsStaticAttribute(staticAction, button))
	assert.False(t, planner.EventIsStaticAttribute(dynamicAction, button))
	assert.False(t, planner.EventIsStaticAttribute(nil, button))

	materialisedPlan := planner.PlanMaterialised(button, "page_a")
	assert.Len(t, materialisedPlan.Slots, 1)
	assert.Equal(t, "class", materialisedPlan.Slots[0].Name)
	assert.Empty(t, planner.PlanMaterialised(ast_domain.NewTextNode("hi"), "page_a").Slots)

	builtPlans, err := planner.BuildMaterialisedPlans(&ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{button}})
	require.NoError(t, err)
	require.Contains(t, builtPlans, button)
}
