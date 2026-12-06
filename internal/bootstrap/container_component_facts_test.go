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
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_domain"
	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/coordinator/coordinator_domain"
	"piko.sh/piko/internal/resolver/resolver_domain"
)

type servedFacts struct{}

func (servedFacts) ComponentFacts(context.Context, resolver_domain.ResolverPort, string, []byte) (annotator_dto.ComponentFacts, error) {
	return annotator_dto.ComponentFacts{InterfaceDigest: "served"}, nil
}

type stubAnnotator struct {
	annotator_domain.AnnotatorPort
}

type stubFSReader struct {
	annotator_domain.FSReaderPort
}

type stubBuildCache struct {
	coordinator_domain.BuildResultCachePort
}

type stubIntrospectionCache struct {
	coordinator_domain.IntrospectionCachePort
}

func TestGetComponentFacts(t *testing.T) {
	testCases := []struct {
		annotatorFacts coordinator_domain.ComponentFactsPort
		coordinator    coordinator_domain.CoordinatorService
		wantErr        error
		name           string
		wantDigest     string
	}{
		{
			name:           "the default coordinator keys its builds with the facts of the annotator the container built",
			annotatorFacts: servedFacts{},
			wantDigest:     "served",
		},
		{
			name: "the default coordinator over an annotator override has a facts source of its own",
		},
		{
			name:        "an override coordinator serves no facts the container holds",
			coordinator: &coordinator_domain.MockCoordinatorService{},
			wantErr:     errCoordinatorServesNoFacts,
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			container := NewContainer()
			container.annotatorServiceOverride = stubAnnotator{}
			container.annotatorComponentFacts = testCase.annotatorFacts
			container.resolverOverride = &resolver_domain.MockResolver{}
			container.coordinatorFSReaderOverride = stubFSReader{}
			container.coordinatorBuildCache = stubBuildCache{}
			container.coordinatorIntrospectionCache = stubIntrospectionCache{}
			container.coordinatorServiceOverride = testCase.coordinator
			t.Cleanup(func() {
				if service := container.takeCoordinatorService(); service != nil && testCase.coordinator == nil {
					service.Shutdown(context.Background())
				}
			})

			facts, err := container.GetComponentFacts()

			if testCase.wantErr != nil {
				require.ErrorIs(t, err, testCase.wantErr)
				assert.Nil(t, facts)
				return
			}
			require.NoError(t, err)
			if testCase.annotatorFacts == nil {
				assert.IsType(t, &annotator_domain.ComponentFactsSource{}, facts)
				return
			}
			served, err := facts.ComponentFacts(t.Context(), nil, "page.pk", nil)
			require.NoError(t, err)
			assert.Equal(t, testCase.wantDigest, served.InterfaceDigest)
		})
	}
}
