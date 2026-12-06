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

package annotator_domain

import (
	goast "go/ast"
	"testing"

	"github.com/stretchr/testify/assert"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/inspector/inspector_dto"
)

func TestReturnTypeCanonicalPath(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		signature    *inspector_dto.FunctionSignature
		name         string
		packageAlias string
		expectedPath string
		expectedOK   bool
	}{
		{
			name:         "aliased import in the defining file",
			signature:    &inspector_dto.FunctionSignature{Results: []string{"*m.User"}, CanonicalResults: []string{"*example.org/models.User"}},
			packageAlias: "m",
			expectedPath: "example.org/models",
			expectedOK:   true,
		},
		{
			name:         "second qualifier of a map",
			signature:    &inspector_dto.FunctionSignature{Results: []string{"map[a.K]b.V", "error"}, CanonicalResults: []string{"map[example.org/a.K]example.org/b.V", "error"}},
			packageAlias: "b",
			expectedPath: "example.org/b",
			expectedOK:   true,
		},
		{
			name:         "substituted signature without canonical results",
			signature:    &inspector_dto.FunctionSignature{Results: []string{"m.User"}},
			packageAlias: "m",
		},
		{
			name:         "fallback alias absent from the result",
			signature:    &inspector_dto.FunctionSignature{Results: []string{"string"}, CanonicalResults: []string{"string"}},
			packageAlias: "m",
		},
		{
			name:         "no alias",
			signature:    &inspector_dto.FunctionSignature{Results: []string{"int"}, CanonicalResults: []string{"int"}},
			packageAlias: "",
		},
		{
			name:         "empty canonical entry",
			signature:    &inspector_dto.FunctionSignature{Results: []string{"m.User"}, CanonicalResults: []string{""}},
			packageAlias: "m",
		},
		{
			name:         "nil signature",
			packageAlias: "m",
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			path, ok := returnTypeCanonicalPath(testCase.signature, testCase.packageAlias)
			assert.Equal(t, testCase.expectedOK, ok)
			assert.Equal(t, testCase.expectedPath, path)
		})
	}
}

func TestSignatureCanonicalTypes(t *testing.T) {
	t.Parallel()

	signature := &inspector_dto.FunctionSignature{
		Params:           []string{"m.User", "...n.Tag"},
		CanonicalParams:  []string{"example.org/m.User", "...example.org/n.Tag"},
		Results:          []string{"*m.User", "error"},
		CanonicalResults: []string{"*example.org/m.User", "error"},
	}
	substituted := &inspector_dto.FunctionSignature{Params: []string{"T"}, Results: []string{"T"}}

	assert.Equal(t, "*example.org/m.User", signatureResultCanonical(signature, 0))
	assert.Equal(t, "error", signatureResultCanonical(signature, 1))
	assert.Empty(t, signatureResultCanonical(signature, 2))
	assert.Empty(t, signatureResultCanonical(substituted, 0))
	assert.Empty(t, signatureResultCanonical(nil, 0))

	assert.Equal(t, "example.org/m.User", expectedParamCanonical(signature, 0, true))
	assert.Equal(t, "example.org/n.Tag", expectedParamCanonical(signature, 1, true))
	assert.Equal(t, "example.org/n.Tag", expectedParamCanonical(signature, 3, true))
	assert.Equal(t, "...example.org/n.Tag", expectedParamCanonical(signature, 1, false))
	assert.Empty(t, expectedParamCanonical(signature, 2, false))
	assert.Empty(t, expectedParamCanonical(substituted, 0, false))
}

func TestIsAssignable_ComparesCanonicalIdentity(t *testing.T) {
	t.Parallel()

	named := func(alias, name, canonical string) *ast_domain.ResolvedTypeInfo {
		return &ast_domain.ResolvedTypeInfo{
			TypeExpression:      &goast.SelectorExpr{X: goast.NewIdent(alias), Sel: goast.NewIdent(name)},
			PackageAlias:        alias,
			CanonicalTypeString: canonical,
		}
	}

	testCases := []struct {
		source      *ast_domain.ResolvedTypeInfo
		destination *ast_domain.ResolvedTypeInfo
		name        string
		expected    bool
	}{
		{name: "same package under different aliases", source: named("m", "User", "example.org/models.User"), destination: named("models", "User", "example.org/models.User"), expected: true},
		{name: "same alias for different packages", source: named("models", "User", "example.org/a/models.User"), destination: named("models", "User", "example.org/b/models.User"), expected: false},
		{name: "stale canonical string falls back to the alias string", source: named("models", "User", "*example.org/a/models.User"), destination: named("models", "User", "example.org/b/models.User"), expected: true},
		{name: "no canonical string falls back to the alias string", source: named("models", "User", ""), destination: named("m", "User", "example.org/models.User"), expected: false},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, testCase.expected, isAssignable(testCase.source, testCase.destination))
		})
	}
}
