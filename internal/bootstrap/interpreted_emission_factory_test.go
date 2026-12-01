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

package bootstrap

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/generator/generator_domain/optimisation"
	"piko.sh/piko/internal/generator/generator_dto"
)

func TestContainer_EmissionSettings(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name    string
		options []Option
		want    generator_dto.EmissionSettings
	}{
		{
			name: "hoisting and the folds are on by default",
			want: generator_dto.EmissionSettings{StaticHoisting: true, FoldClassObjects: true, FoldStyleObjects: true},
		},
		{
			name:    "static hoisting can be turned off",
			options: []Option{WithStaticHoisting(false)},
			want:    generator_dto.EmissionSettings{FoldClassObjects: true, FoldStyleObjects: true},
		},
		{
			name:    "the class fold can be turned off",
			options: []Option{WithClassObjectFolding(false)},
			want:    generator_dto.EmissionSettings{StaticHoisting: true, FoldStyleObjects: true},
		},
		{
			name:    "the style fold can be turned off",
			options: []Option{WithStyleObjectFolding(false)},
			want:    generator_dto.EmissionSettings{StaticHoisting: true, FoldClassObjects: true},
		},
		{
			name:    "prerendering follows its experimental option",
			options: []Option{WithExperimentalPrerendering(true)},
			want:    generator_dto.EmissionSettings{StaticHoisting: true, Prerendering: true, FoldClassObjects: true, FoldStyleObjects: true},
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, testCase.want, NewContainer(testCase.options...).emissionSettings())
		})
	}
}

func TestContainer_NewInterpretedEmissionRejectsPrerenderingWithoutHoisting(t *testing.T) {
	t.Parallel()

	container := NewContainer(WithStaticHoisting(false), WithExperimentalPrerendering(true))

	_, err := container.newInterpretedEmission(t.TempDir(), "example.org/project")

	require.ErrorIs(t, err, optimisation.ErrPassRequirement)
}
