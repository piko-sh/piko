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
	"go/parser"
	"go/token"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/inspector/inspector_dto"
)

func TestExtractHTTPMethodOverrides(t *testing.T) {
	t.Parallel()

	const packagePath = "example.com/app/actions/resource"
	info := filePathInfo{
		filePath:    "/project/actions/resource/fetch.go",
		relPath:     "actions/resource/fetch.go",
		packagePath: packagePath,
	}

	testCases := []struct {
		name     string
		source   string
		expected string
	}{
		{
			name: "piko constant on a pointer receiver",
			source: `package resource
import "piko.sh/piko"
func (a *FetchAction) Method() piko.HTTPMethod { return piko.MethodGet }`,
			expected: "GET",
		},
		{
			name: "piko constant on a value receiver",
			source: `package resource
import "piko.sh/piko"
func (FetchAction) Method() piko.HTTPMethod { return piko.MethodDelete }`,
			expected: "DELETE",
		},
		{
			name: "aliased piko import",
			source: `package resource
import p "piko.sh/piko"
func (a *FetchAction) Method() p.HTTPMethod { return p.MethodPatch }`,
			expected: "PATCH",
		},
		{
			name: "dot-imported piko constant",
			source: `package resource
import . "piko.sh/piko"
func (a *FetchAction) Method() HTTPMethod { return MethodPut }`,
			expected: "PUT",
		},
		{
			name: "string literal",
			source: `package resource
import "piko.sh/piko"
func (a *FetchAction) Method() piko.HTTPMethod { return "HEAD" }`,
			expected: "HEAD",
		},
		{
			name: "conversion of a string literal",
			source: `package resource
import "piko.sh/piko"
func (a *FetchAction) Method() piko.HTTPMethod { return piko.HTTPMethod("OPTIONS") }`,
			expected: "OPTIONS",
		},
		{
			name: "generic receiver with one type parameter",
			source: `package resource
import "piko.sh/piko"
func (a *FetchAction[T]) Method() piko.HTTPMethod { return piko.MethodGet }`,
			expected: "GET",
		},
		{
			name: "generic value receiver with several type parameters",
			source: `package resource
import "piko.sh/piko"
func (FetchAction[K, V]) Method() piko.HTTPMethod { return piko.MethodPut }`,
			expected: "PUT",
		},
		{
			name: "constant from another package is unresolved",
			source: `package resource
import other "example.com/other"
func (a *FetchAction) Method() other.HTTPMethod { return other.MethodGet }`,
			expected: "",
		},
		{
			name: "lower-case literal is unresolved",
			source: `package resource
import "piko.sh/piko"
func (a *FetchAction) Method() piko.HTTPMethod { return "get" }`,
			expected: "",
		},
		{
			name: "computed value is unresolved",
			source: `package resource
import "piko.sh/piko"
func (a *FetchAction) Method() piko.HTTPMethod {
	if a.readOnly {
		return piko.MethodGet
	}
	return piko.MethodPost
}`,
			expected: "",
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			fset := token.NewFileSet()
			file, err := parser.ParseFile(fset, info.filePath, testCase.source, 0)
			require.NoError(t, err)

			overrides := extractHTTPMethodOverrides(fset, file, info)

			override, found := overrides[httpMethodOverrideKey(packagePath, "FetchAction")]
			require.True(t, found)
			assert.Equal(t, testCase.expected, override.Method)
			assert.Equal(t, "actions/resource/fetch.go", override.FilePath)
			assert.Equal(t, 3, override.Line)
		})
	}

	t.Run("ignores functions and other methods", func(t *testing.T) {
		t.Parallel()

		source := `package resource
import "piko.sh/piko"
func Method() piko.HTTPMethod { return piko.MethodGet }
func (a *FetchAction) Call() error { return nil }`

		fset := token.NewFileSet()
		file, err := parser.ParseFile(fset, info.filePath, source, 0)
		require.NoError(t, err)

		assert.Empty(t, extractHTTPMethodOverrides(fset, file, info))
	})
}

func TestApplyHTTPMethodOverride(t *testing.T) {
	t.Parallel()

	const packagePath = "example.com/app/actions/resource"

	newAction := func() annotator_dto.ActionDefinition {
		return annotator_dto.ActionDefinition{
			Name:        "resource.Fetch",
			PackagePath: packagePath,
			StructName:  "FetchAction",
			HTTPMethod:  "POST",
		}
	}

	t.Run("sets the resolved method", func(t *testing.T) {
		t.Parallel()

		action := newAction()
		overrides := map[string]annotator_dto.HTTPMethodOverride{
			httpMethodOverrideKey(packagePath, "FetchAction"): {Method: "GET", FilePath: "actions/resource/fetch.go", Line: 4},
		}

		diagnostic := applyHTTPMethodOverride(&action, overrides)

		assert.Nil(t, diagnostic)
		assert.Equal(t, "GET", action.HTTPMethod)
	})

	t.Run("keeps POST without a Method receiver", func(t *testing.T) {
		t.Parallel()

		action := newAction()
		overrides := map[string]annotator_dto.HTTPMethodOverride{
			httpMethodOverrideKey(packagePath, "OtherAction"): {Method: "GET"},
		}

		assert.Nil(t, applyHTTPMethodOverride(&action, overrides))
		assert.Equal(t, "POST", action.HTTPMethod)
	})

	t.Run("reports an unresolved Method receiver", func(t *testing.T) {
		t.Parallel()

		action := newAction()
		overrides := map[string]annotator_dto.HTTPMethodOverride{
			httpMethodOverrideKey(packagePath, "FetchAction"): {Method: "", FilePath: "actions/resource/fetch.go", Line: 7},
		}

		diagnostic := applyHTTPMethodOverride(&action, overrides)

		require.NotNil(t, diagnostic)
		assert.Equal(t, ast_domain.Error, diagnostic.Severity)
		assert.Equal(t, annotator_dto.CodeActionError, diagnostic.Code)
		assert.Equal(t, int32(7), diagnostic.Location.Line)
		assert.Equal(t, "actions/resource/fetch.go", diagnostic.SourcePath)
		assert.Equal(t, "POST", action.HTTPMethod)
	})
}

func TestApplyPromotedHTTPMethodOverride(t *testing.T) {
	t.Parallel()

	const (
		packagePath = "example.com/app/actions/resource"
		sharedPath  = "example.com/app/actions/shared"
	)

	newAction := func() annotator_dto.ActionDefinition {
		return annotator_dto.ActionDefinition{
			Name:        "resource.Fetch",
			PackagePath: packagePath,
			StructName:  "FetchAction",
			FilePath:    "actions/resource/fetch.go",
			StructLine:  9,
			HTTPMethod:  "POST",
		}
	}

	typeWithMethod := func(declaringPackagePath, declaringTypeName string) *inspector_dto.Type {
		return &inspector_dto.Type{
			Name: "FetchAction",
			Methods: []*inspector_dto.Method{
				{Name: "Call"},
				{Name: "Method", DeclaringPackagePath: declaringPackagePath, DeclaringTypeName: declaringTypeName},
			},
		}
	}

	t.Run("sets the method promoted from an embedded struct in the actions directory", func(t *testing.T) {
		t.Parallel()

		action := newAction()
		overrides := map[string]annotator_dto.HTTPMethodOverride{
			httpMethodOverrideKey(sharedPath, "ReadOnly"): {Method: "GET", FilePath: "actions/shared/read_only.go", Line: 5},
		}

		diagnostic := applyPromotedHTTPMethodOverride(&action, typeWithMethod(sharedPath, "ReadOnly"), overrides)

		assert.Nil(t, diagnostic)
		assert.Equal(t, "GET", action.HTTPMethod)
	})

	t.Run("sets the method promoted from an embedded generic struct", func(t *testing.T) {
		t.Parallel()

		source := `package shared
import "piko.sh/piko"
func (r *ReadOnly[T]) Method() piko.HTTPMethod { return piko.MethodGet }`
		fset := token.NewFileSet()
		file, err := parser.ParseFile(fset, "/project/actions/shared/read_only.go", source, 0)
		require.NoError(t, err)
		overrides := extractHTTPMethodOverrides(fset, file, filePathInfo{
			filePath:    "/project/actions/shared/read_only.go",
			relPath:     "actions/shared/read_only.go",
			packagePath: sharedPath,
		})

		action := newAction()
		diagnostic := applyPromotedHTTPMethodOverride(&action, typeWithMethod(sharedPath, "ReadOnly"), overrides)

		assert.Nil(t, diagnostic)
		assert.Equal(t, "GET", action.HTTPMethod)
	})

	t.Run("leaves a Method declared on the action struct itself to discovery", func(t *testing.T) {
		t.Parallel()

		action := newAction()
		action.HTTPMethod = "DELETE"
		overrides := map[string]annotator_dto.HTTPMethodOverride{
			httpMethodOverrideKey(packagePath, "FetchAction"): {Method: "DELETE"},
		}

		assert.Nil(t, applyPromotedHTTPMethodOverride(&action, typeWithMethod(packagePath, "FetchAction"), overrides))
		assert.Equal(t, "DELETE", action.HTTPMethod)
	})

	t.Run("does nothing without a Method in the method set", func(t *testing.T) {
		t.Parallel()

		action := newAction()
		actionType := &inspector_dto.Type{Name: "FetchAction", Methods: []*inspector_dto.Method{{Name: "Call"}}}

		assert.Nil(t, applyPromotedHTTPMethodOverride(&action, actionType, nil))
		assert.Equal(t, "POST", action.HTTPMethod)
	})

	t.Run("warns about a Method promoted from outside the actions directory", func(t *testing.T) {
		t.Parallel()

		action := newAction()

		diagnostic := applyPromotedHTTPMethodOverride(&action, typeWithMethod("example.com/lib", "Base"), nil)

		require.NotNil(t, diagnostic)
		assert.Equal(t, ast_domain.Warning, diagnostic.Severity)
		assert.Equal(t, annotator_dto.CodeActionError, diagnostic.Code)
		assert.Contains(t, diagnostic.Message, "example.com/lib.Base")
		assert.Equal(t, int32(9), diagnostic.Location.Line)
		assert.Equal(t, "actions/resource/fetch.go", diagnostic.SourcePath)
		assert.Equal(t, "POST", action.HTTPMethod)
	})

	t.Run("reports a promoted Method whose value cannot be read", func(t *testing.T) {
		t.Parallel()

		action := newAction()
		overrides := map[string]annotator_dto.HTTPMethodOverride{
			httpMethodOverrideKey(sharedPath, "ReadOnly"): {Method: "", FilePath: "actions/shared/read_only.go", Line: 5},
		}

		diagnostic := applyPromotedHTTPMethodOverride(&action, typeWithMethod(sharedPath, "ReadOnly"), overrides)

		require.NotNil(t, diagnostic)
		assert.Equal(t, ast_domain.Error, diagnostic.Severity)
		assert.Equal(t, int32(5), diagnostic.Location.Line)
		assert.Equal(t, "actions/shared/read_only.go", diagnostic.SourcePath)
		assert.Equal(t, "POST", action.HTTPMethod)
	})
}
