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

package runtimeservices

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/collection/collection_domain"
)

type stubSearchService struct{}

func (*stubSearchService) Search(
	context.Context, string, map[string]any, collection_domain.SearchConfig, string,
) ([]collection_domain.SearchResult, error) {
	return nil, nil
}

func TestSearchService(t *testing.T) {
	service := &stubSearchService{}
	sourceFailure := errors.New("search service could not be created")

	testCases := []struct {
		source      func() (collection_domain.SearchServicePort, error)
		wantService collection_domain.SearchServicePort
		wantErr     error
		name        string
	}{
		{
			name:    "nothing published is reported as not initialised",
			wantErr: errNotInitialised,
		},
		{
			name:        "a published source supplies the service",
			source:      func() (collection_domain.SearchServicePort, error) { return service, nil },
			wantService: service,
		},
		{
			name:    "a failing source returns its error",
			source:  func() (collection_domain.SearchServicePort, error) { return nil, sourceFailure },
			wantErr: sourceFailure,
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			SetSearchServiceSource(testCase.source)
			t.Cleanup(func() { SetSearchServiceSource(nil) })

			got, err := SearchService()

			if testCase.wantErr != nil {
				require.ErrorIs(t, err, testCase.wantErr)
				assert.Nil(t, got)
				return
			}
			require.NoError(t, err)
			assert.Same(t, testCase.wantService, got)
		})
	}
}

type stubBodyRenderer struct{}

func (stubBodyRenderer) RenderDirectBodyToString(context.Context, *ast_domain.TemplateAST, string) (string, error) {
	return "", nil
}

func TestAppBodyRenderer(t *testing.T) {
	t.Cleanup(func() { SetBodyRendererSource(nil) })

	SetBodyRendererSource(nil)
	_, published := AppBodyRenderer()
	assert.False(t, published)

	SetBodyRendererSource(func() BodyRenderer { return nil })
	_, published = AppBodyRenderer()
	assert.False(t, published, "a source without a renderer publishes nothing")

	SetBodyRendererSource(func() BodyRenderer { return stubBodyRenderer{} })
	renderer, published := AppBodyRenderer()
	require.True(t, published)
	assert.Equal(t, stubBodyRenderer{}, renderer)
}
