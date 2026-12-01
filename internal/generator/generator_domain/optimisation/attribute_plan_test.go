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

package optimisation

import (
	goast "go/ast"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
)

type plannedSlot struct {
	name   string
	value  string
	source AttributeSource
	kind   AttributeSlotKind
}

func summariseSlots(plan AttributePlan) []plannedSlot {
	summary := make([]plannedSlot, 0, len(plan.Slots))
	for _, slot := range plan.Slots {
		summary = append(summary, plannedSlot{name: slot.Name, value: slot.Value, source: slot.Source, kind: slot.Kind})
	}
	return summary
}

const (
	testMainScope = "pages_main_1111"
)

func newTestPlanner(components map[string]*annotator_dto.VirtualComponent, facts PlanContext) *Planner {
	facts.Components = components
	facts.MainComponent = &annotator_dto.VirtualComponent{HashedName: testMainScope}
	return NewPlanner(facts)
}

func typedAnnotation(typeName string) *ast_domain.GoGeneratorAnnotation {
	return &ast_domain.GoGeneratorAnnotation{ResolvedType: &ast_domain.ResolvedTypeInfo{TypeExpression: goast.NewIdent(typeName)}}
}

func mixedSlotPlan() AttributePlan {
	plan := AttributePlan{
		ScopeID: "scope",
		Slots: []AttributeSlot{
			staticSlot("partial", "scope"),
			{Kind: AttributeSlotWriter, Name: "p-key", Source: AttributeSourceKey},
			staticSlot("id", "main"),
			{Kind: AttributeSlotRuntime, Name: "disabled", Source: AttributeSourceBinding},
			{Kind: AttributeSlotWriter, Name: "title", Source: AttributeSourceBinding},
		},
	}
	plan.count()
	return plan
}

func TestAttributePlan_CountsEachKind(t *testing.T) {
	t.Parallel()

	plan := mixedSlotPlan()

	assert.Equal(t, 2, plan.StaticCount)
	assert.Equal(t, 1, plan.RuntimeCount)
	assert.Equal(t, 2, plan.WriterCount)
}

func TestAttributePlan_StaticEntriesKeepCanonicalOrder(t *testing.T) {
	t.Parallel()

	plan := mixedSlotPlan()

	assert.Equal(t, []AttributeEntry{{Name: "partial", Value: "scope"}, {Name: "id", Value: "main"}}, plan.StaticEntries())
	assert.Nil(t, new(AttributePlan).StaticEntries())
}

func TestAttributePlan_RenderTimeSlotsLeaveOutStaticSlots(t *testing.T) {
	t.Parallel()

	plan := mixedSlotPlan()

	names := make([]string, 0, 3)
	for _, slot := range plan.RenderTimeSlots() {
		names = append(names, slot.Name)
	}
	assert.Equal(t, []string{"p-key", "disabled", "title"}, names)
}

func TestAttributePlan_FirstRenderTimeSlot(t *testing.T) {
	t.Parallel()

	plan := mixedSlotPlan()
	slot, ok := plan.FirstRenderTimeSlot()

	require.True(t, ok)
	assert.Equal(t, "p-key", slot.Name)
	assert.False(t, plan.IsFullyStatic())

	staticPlan := AttributePlan{Slots: []AttributeSlot{staticSlot("id", "main")}}
	staticPlan.count()
	_, ok = staticPlan.FirstRenderTimeSlot()
	assert.False(t, ok)
	assert.True(t, staticPlan.IsFullyStatic())
}

func TestAttributePlanSources_TableIsInCanonicalOrder(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name     string
		rows     []attributePlanSource
		expected []AttributeSource
	}{
		{
			name: "every static row comes first",
			rows: staticAttributeSources[:],
			expected: []AttributeSource{
				attributeSourcePartialInfo,
				attributeSourcePartialScope,
				AttributeSourceKey,
				attributeSourceRef,
				attributeSourceAuthor,
				attributeSourceSrcset,
				AttributeSourceEvent,
			},
		},
		{
			name: "the render-time rows follow",
			rows: renderTimeAttributeSources[:],
			expected: []AttributeSource{
				AttributeSourceKey,
				AttributeSourceBinding,
				AttributeSourceClass,
				AttributeSourceStyle,
				AttributeSourceEvent,
				AttributeSourcePartialProps,
			},
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			actual := make([]AttributeSource, 0, len(testCase.rows))
			for _, row := range testCase.rows {
				require.NotNil(t, row.collect)
				actual = append(actual, row.source)
			}
			assert.Equal(t, testCase.expected, actual)
		})
	}
}
