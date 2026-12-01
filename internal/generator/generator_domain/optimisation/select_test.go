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
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/generator/generator_dto"
)

func TestSelect(t *testing.T) {
	t.Parallel()

	allSettings := generator_dto.EmissionSettings{StaticHoisting: true, Prerendering: true, FoldClassObjects: true, FoldStyleObjects: true}
	withoutPrerendering := generator_dto.EmissionSettings{StaticHoisting: true, FoldClassObjects: true, FoldStyleObjects: true}
	testCases := []struct {
		name      string
		policy    generator_dto.EmissionPolicy
		component ComponentKind
		want      []string
	}{
		{
			name:      "a production page runs every row its settings turn on",
			policy:    generator_dto.ProductionPolicy(allSettings),
			component: ComponentPage,
			want:      []string{"hoist-static-subtrees", "prerender-static-subtrees", "fold-class-objects", "fold-style-objects"},
		},
		{
			name:      "a partial runs the same rows as a page",
			policy:    generator_dto.InterpretedPolicy(allSettings),
			component: ComponentPartial,
			want:      []string{"hoist-static-subtrees", "prerender-static-subtrees", "fold-class-objects", "fold-style-objects"},
		},
		{
			name:      "an email is never prerendered",
			policy:    generator_dto.ProductionPolicy(allSettings),
			component: ComponentEmail,
			want:      []string{"hoist-static-subtrees", "fold-class-objects", "fold-style-objects"},
		},
		{
			name:      "a PDF is never prerendered",
			policy:    generator_dto.ProductionPolicy(allSettings),
			component: ComponentPDF,
			want:      []string{"hoist-static-subtrees", "fold-class-objects", "fold-style-objects"},
		},
		{
			name:      "settings without prerendering leave its row out",
			policy:    generator_dto.ProductionPolicy(withoutPrerendering),
			component: ComponentPage,
			want:      []string{"hoist-static-subtrees", "fold-class-objects", "fold-style-objects"},
		},
		{
			name:      "settings without the folds leave their rows out",
			policy:    generator_dto.ProductionPolicy(generator_dto.EmissionSettings{StaticHoisting: true}),
			component: ComponentPage,
			want:      []string{"hoist-static-subtrees"},
		},
		{
			name:      "settings with nothing on select no rows",
			policy:    generator_dto.ProductionPolicy(generator_dto.EmissionSettings{}),
			component: ComponentPage,
			want:      []string{},
		},
		{
			name:      "the playground hoists and folds",
			policy:    generator_dto.PlaygroundPolicy(),
			component: ComponentPage,
			want:      []string{"hoist-static-subtrees", "fold-class-objects", "fold-style-objects"},
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			selected, err := Select(testCase.policy, testCase.component)
			require.NoError(t, err)
			assert.Equal(t, testCase.want, selected.names())
		})
	}
}

func TestSelect_RejectsPrerenderingWithoutHoisting(t *testing.T) {
	t.Parallel()

	policy := generator_dto.ProductionPolicy(generator_dto.EmissionSettings{Prerendering: true})
	for _, component := range []ComponentKind{ComponentPage, ComponentPartial, ComponentEmail, ComponentPDF} {
		selected, err := Select(policy, component)
		require.ErrorIs(t, err, ErrPassRequirement)
		assert.ErrorContains(t, err, "prerender-static-subtrees requires hoist-static-subtrees")
		assert.Equal(t, NoPasses, selected)
	}
}

func TestSet_DifferencesFrom(t *testing.T) {
	t.Parallel()

	reference := Set(1<<HoistStaticSubtrees | 1<<PrerenderStaticSubtrees | 1<<FoldClassObjects)
	testCases := []struct {
		name string
		set  Set
		want []string
	}{
		{name: "an equal set differs in nothing", set: reference, want: []string{}},
		{name: "a missing row is named", set: Set(1<<HoistStaticSubtrees | 1<<FoldClassObjects), want: []string{"prerender-static-subtrees"}},
		{name: "an extra row is named", set: reference | 1<<FoldStyleObjects, want: []string{"fold-style-objects"}},
		{name: "no rows differ in every selected row, in table order", set: NoPasses, want: []string{"hoist-static-subtrees", "prerender-static-subtrees", "fold-class-objects"}},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, testCase.want, testCase.set.DifferencesFrom(reference))
		})
	}
}

func TestComponentKindOf(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name    string
		request generator_dto.GenerateRequest
		want    ComponentKind
	}{
		{name: "a page", request: generator_dto.GenerateRequest{IsPage: true}, want: ComponentPage},
		{name: "a partial", request: generator_dto.GenerateRequest{}, want: ComponentPartial},
		{name: "an email", request: generator_dto.GenerateRequest{IsEmail: true}, want: ComponentEmail},
		{name: "a PDF", request: generator_dto.GenerateRequest{IsPdf: true}, want: ComponentPDF},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, testCase.want, ComponentKindOf(testCase.request))
		})
	}
}
