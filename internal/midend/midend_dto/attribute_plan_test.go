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

package midend_dto

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/ast/ast_domain"
)

func TestAttributePlan_CountsAndFiltering(t *testing.T) {
	t.Parallel()

	var nilPlan *AttributePlan
	assert.True(t, nilPlan.IsFullyStatic())
	_, hasRenderSlot := nilPlan.FirstRenderTimeSlot()
	assert.False(t, hasRenderSlot)
	assert.Nil(t, nilPlan.StaticEntries())
	assert.Empty(t, nilPlan.RenderTimeSlots())
	nilPlan.Recount()

	staticSlot := NewAttributeSlot(AttributeSlotStatic, "id")
	staticSlot.Value = "card-1"
	staticSlot.Source = AttributeSourceAuthor

	runtimeSlot := NewAttributeSlot(AttributeSlotRuntime, "disabled")
	runtimeSlot.Source = AttributeSourceBinding

	writerSlot := NewAttributeSlot(AttributeSlotWriter, "class")
	writerSlot.Source = AttributeSourceClass

	plan := &AttributePlan{
		ScopeID: "s1234",
		Slots:   []AttributeSlot{staticSlot, runtimeSlot, writerSlot},
	}
	plan.Recount()

	assert.Equal(t, 1, plan.StaticCount)
	assert.Equal(t, 1, plan.RuntimeCount)
	assert.Equal(t, 1, plan.WriterCount)
	assert.False(t, plan.IsFullyStatic())

	first, ok := plan.FirstRenderTimeSlot()
	require.True(t, ok)
	assert.Equal(t, "disabled", first.Name)

	assert.Equal(t, []AttributeEntry{{Name: "id", Value: "card-1"}}, plan.StaticEntries())
	renderSlots := plan.RenderTimeSlots()
	require.Len(t, renderSlots, 2)
	assert.Equal(t, "disabled", renderSlots[0].Name)
	assert.Equal(t, "class", renderSlots[1].Name)

	staticOnly := &AttributePlan{Slots: []AttributeSlot{staticSlot}}
	staticOnly.Recount()
	assert.True(t, staticOnly.IsFullyStatic())
	_, ok = staticOnly.FirstRenderTimeSlot()
	assert.False(t, ok)
}

func TestStaticMerge_ExpressionContract(t *testing.T) {
	t.Parallel()

	var nilMerge *StaticMerge
	assert.Nil(t, nilMerge.Clone())

	ident := &ast_domain.Identifier{Name: "active"}
	ident.SetLocation(ast_domain.Location{Line: 3, Column: 5}, 6)
	ident.SetGoAnnotation(&ast_domain.GoGeneratorAnnotation{BaseCodeGenVarName: new("active")})

	merge := NewStaticMerge("btn", ident)
	assert.Equal(t, `staticMerge("btn", active)`, merge.String())
	assert.Equal(t, ast_domain.Location{Line: 3, Column: 5}, merge.GetRelativeLocation())
	assert.Equal(t, 6, merge.GetSourceLength())
	require.NotNil(t, merge.GetGoAnnotation())

	merge.SetLocation(ast_domain.Location{Line: 7, Column: 2}, 9)
	assert.Equal(t, ast_domain.Location{Line: 7, Column: 2}, merge.GetRelativeLocation())
	assert.Equal(t, 9, merge.GetSourceLength())

	updatedAnnotation := &ast_domain.GoGeneratorAnnotation{BaseCodeGenVarName: new("updated")}
	merge.SetGoAnnotation(updatedAnnotation)
	assert.Equal(t, updatedAnnotation, merge.GetGoAnnotation())

	transformed := merge.TransformIdentifiers(func(name string) string { return "p_" + name })
	assert.Equal(t, `staticMerge("btn", p_active)`, transformed.String())

	cloned := merge.Clone()
	assert.Equal(t, merge.String(), cloned.String())

	var visited []ast_domain.Expression
	merge.ChildExpressions(func(child ast_domain.Expression) {
		visited = append(visited, child)
	})
	require.Len(t, visited, 1)
	assert.Equal(t, ident, visited[0])

	staticOnly := NewStaticMerge("display:none", nil)
	assert.Equal(t, `staticMerge("display:none")`, staticOnly.String())
}

func TestClassParts_ExpressionContract(t *testing.T) {
	t.Parallel()

	var nilParts *ClassParts
	assert.Nil(t, nilParts.Clone())

	parts := &ClassParts{
		Static: "btn",
		Parts: []ClassPart{
			{Condition: &ast_domain.Identifier{Name: "isPrimary"}, Class: "btn-primary"},
		},
	}
	parts.SetLocation(ast_domain.Location{Line: 4, Column: 1}, 12)
	parts.SetGoAnnotation(&ast_domain.GoGeneratorAnnotation{BaseCodeGenVarName: new("cls")})

	assert.Equal(t, `classParts("btn", isPrimary ? "btn-primary")`, parts.String())
	assert.Equal(t, ast_domain.Location{Line: 4, Column: 1}, parts.GetRelativeLocation())
	assert.Equal(t, 12, parts.GetSourceLength())
	require.NotNil(t, parts.GetGoAnnotation())

	transformed := parts.TransformIdentifiers(func(name string) string { return "ctx_" + name })
	assert.Equal(t, `classParts("btn", ctx_isPrimary ? "btn-primary")`, transformed.String())

	cloned := parts.Clone()
	assert.Equal(t, parts.String(), cloned.String())

	var count int
	parts.ChildExpressions(func(_ ast_domain.Expression) { count++ })
	assert.Equal(t, 1, count)
}

func TestStyleDeclarations_ExpressionContract(t *testing.T) {
	t.Parallel()

	var nilDecls *StyleDeclarations
	assert.Nil(t, nilDecls.Clone())

	decls := &StyleDeclarations{
		Declarations: []StyleDeclaration{
			{Property: "background", Value: &ast_domain.StringLiteral{Value: "red"}},
			{Property: "opacity", Value: &ast_domain.Identifier{Name: "alpha"}},
		},
	}
	decls.SetLocation(ast_domain.Location{Line: 8, Column: 3}, 18)
	decls.SetGoAnnotation(&ast_domain.GoGeneratorAnnotation{BaseCodeGenVarName: new("st")})

	assert.Equal(t, `styleDeclarations("background": "red", "opacity": alpha)`, decls.String())
	assert.Equal(t, ast_domain.Location{Line: 8, Column: 3}, decls.GetRelativeLocation())
	assert.Equal(t, 18, decls.GetSourceLength())
	require.NotNil(t, decls.GetGoAnnotation())

	transformed := decls.TransformIdentifiers(func(name string) string { return "v_" + name })
	assert.Equal(t, `styleDeclarations("background": "red", "opacity": v_alpha)`, transformed.String())

	cloned := decls.Clone()
	assert.Equal(t, decls.String(), cloned.String())

	var count int
	decls.ChildExpressions(func(_ ast_domain.Expression) { count++ })
	assert.Equal(t, 2, count)
}
