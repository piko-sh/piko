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

package piko

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/pikotest/pikotest_dto"
	"piko.sh/piko/internal/templater/templater_dto"
)

func TestWithPageID_SetsThePageIdentifier(t *testing.T) {
	t.Parallel()

	componentConfig := pikotest_dto.DefaultComponentConfig()

	WithPageID("pages/checkout")(&componentConfig)

	assert.Equal(t, "pages/checkout", componentConfig.PageID)
}

func TestNewTestRequest_BuildsRequestData(t *testing.T) {
	t.Parallel()

	request := NewTestRequest("GET", "/products").
		WithQueryParam("page", "2").
		WithLocale("fr").
		Build(t.Context())
	t.Cleanup(request.Release)

	assert.Equal(t, "GET", request.Method())
	assert.Equal(t, "/products", request.URL().Path)
	assert.Equal(t, "2", request.QueryParam("page"))
	assert.Equal(t, "fr", request.Locale())
}

func TestNewActionTester_InvokesTheAction(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name     string
		invoke   func(ctx context.Context, action any, arguments map[string]any) (any, error)
		wantData any
		wantErr  string
	}{
		{
			name: "a successful action",
			invoke: func(_ context.Context, _ any, arguments map[string]any) (any, error) {
				return map[string]any{"echo": arguments["name"]}, nil
			},
			wantData: map[string]any{"echo": "piko"},
		},
		{
			name: "a failing action",
			invoke: func(context.Context, any, map[string]any) (any, error) {
				return nil, errors.New("invalid email")
			},
			wantErr: "invalid email",
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			tester := NewActionTester(t, ActionHandlerEntry{
				Create: func() any { return &actionWithMetadata{} },
				Invoke: testCase.invoke,
			})

			result := tester.Invoke(t.Context(), map[string]any{"name": "piko"})

			if testCase.wantErr != "" {
				result.AssertErrorContains(testCase.wantErr)
				return
			}
			result.AssertSuccess()
			assert.Equal(t, testCase.wantData, result.Data())
		})
	}
}

func TestNewComponentTester_RendersTheBuiltTree(t *testing.T) {
	t.Parallel()

	buildAST := func(r *templater_dto.RequestData, _ any) (*ast_domain.TemplateAST, templater_dto.InternalMetadata, []*pikotest_dto.RuntimeDiagnostic) {
		tree, err := ast_domain.ParseWithOptions(r.Context(), `<h1 class="title">Hello</h1>`, "component", nil, &ast_domain.ParseOptions{})
		if err != nil {
			return nil, templater_dto.InternalMetadata{}, nil
		}
		return tree, templater_dto.InternalMetadata{}, nil
	}
	tester := NewComponentTester(t, buildAST, WithPageID("components/heading"))
	request := NewTestRequest("GET", "/").Build(t.Context())
	t.Cleanup(request.Release)

	view := tester.Render(request, nil)

	require.NotNil(t, view.AST())
	assert.Equal(t, 1, view.QueryAST("h1").Len())
	assert.Contains(t, view.HTMLString(), "Hello")
}

func TestNewTestRequestBuildsARequest(t *testing.T) {
	t.Parallel()

	request := NewTestRequest("GET", "/blog?page=2").Build(t.Context())
	t.Cleanup(request.Release)

	assert.Equal(t, "GET", request.Method())
	assert.Equal(t, "/blog", request.URL().Path)
}

func TestNewComponentTesterAppliesOptions(t *testing.T) {
	t.Parallel()

	tester := NewComponentTester(t, nil, WithPageID("pages/about"))
	require.NotNil(t, tester)

	componentConfig := pikotest_dto.DefaultComponentConfig()
	WithPageID("pages/home")(&componentConfig)
	assert.Equal(t, "pages/home", componentConfig.PageID)
}
