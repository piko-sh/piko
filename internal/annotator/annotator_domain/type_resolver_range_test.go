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
	"context"
	goast "go/ast"
	goparser "go/parser"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/goastutil"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/inspector/inspector_dto"
)

func newNamedTypeHarness(t *testing.T, namedTypes map[string]*inspector_dto.Type) *typeResolverTestHarness {
	t.Helper()
	h := newTypeResolverTestHarness()
	h.Inspector.ResolveExprToNamedTypeWithMemoizationFunc = func(_ context.Context, typeExpr goast.Expr, _, _ string) (*inspector_dto.Type, string) {
		identifier, ok := typeExpr.(*goast.Ident)
		if !ok {
			return nil, ""
		}
		named, found := namedTypes[identifier.Name]
		if !found {
			return nil, ""
		}
		return named, "testpkg"
	}
	return h
}

func testNamedType(name, underlying string) *inspector_dto.Type {
	return &inspector_dto.Type{
		Name:                          name,
		PackagePath:                   "test/pkg",
		DefinedInFilePath:             "/test.go",
		UnderlyingTypeString:          underlying,
		CanonicalUnderlyingTypeString: underlying,
	}
}

func namedTypeInfo(name string) *ast_domain.ResolvedTypeInfo {
	return &ast_domain.ResolvedTypeInfo{TypeExpression: goast.NewIdent(name)}
}

func TestRangeTypeInfo(t *testing.T) {
	t.Parallel()

	namedTypes := map[string]*inspector_dto.Type{
		"Tags":    testNamedType("Tags", "map[string]int"),
		"Names":   testNamedType("Names", "[]string"),
		"Grid":    testNamedType("Grid", "[3]int"),
		"Label":   testNamedType("Label", "string"),
		"Updates": testNamedType("Updates", "chan int"),
		"User":    testNamedType("User", "struct{...}"),
		"Alias":   {Name: "Alias", PackagePath: "test/pkg", IsAlias: true, UnderlyingTypeString: "map[string]int"},
		"List":    {Name: "List", PackagePath: "test/pkg", TypeParams: []string{"T"}, UnderlyingTypeString: "[]T"},
	}

	testCases := []struct {
		name     string
		typeName string
		expected string
	}{
		{name: "named map is looked through", typeName: "Tags", expected: "map[string]int"},
		{name: "named slice is looked through", typeName: "Names", expected: "[]string"},
		{name: "named array is looked through", typeName: "Grid", expected: "[3]int"},
		{name: "named string is looked through", typeName: "Label", expected: "string"},
		{name: "named channel is looked through", typeName: "Updates", expected: "chan int"},
		{name: "named struct is kept", typeName: "User", expected: "User"},
		{name: "alias is kept", typeName: "Alias", expected: "Alias"},
		{name: "generic type is kept", typeName: "List", expected: "List"},
		{name: "unknown type is kept", typeName: "Missing", expected: "Missing"},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			h := newNamedTypeHarness(t, namedTypes)

			result := h.Resolver.rangeTypeInfo(t.Context(), h.Context, namedTypeInfo(testCase.typeName))

			require.NotNil(t, result)
			assert.Equal(t, testCase.expected, goastutil.ASTToTypeString(result.TypeExpression))
		})
	}

	t.Run("looked through type records the declaring package", func(t *testing.T) {
		t.Parallel()
		h := newNamedTypeHarness(t, namedTypes)

		result := h.Resolver.rangeTypeInfo(t.Context(), h.Context, namedTypeInfo("Tags"))

		assert.Equal(t, "test/pkg", result.CanonicalPackagePath)
		assert.Equal(t, "map[string]int", result.CanonicalTypeString)
		assert.Equal(t, "testpkg", result.PackageAlias)
		assert.Equal(t, "/test.go", result.InitialFilePath)
	})

	t.Run("canonical qualification is used when it vouches for the type", func(t *testing.T) {
		t.Parallel()
		h := newNamedTypeHarness(t, map[string]*inspector_dto.Type{"Items": testNamedType("Items", "[]Item")})
		h.Inspector.ResolveCanonicalUnderlyingASTFunc = func(_ context.Context, _ goast.Expr, canonical string) (goast.Expr, bool) {
			assert.Equal(t, "[]Item", canonical)
			return &goast.ArrayType{Elt: &goast.SelectorExpr{X: goast.NewIdent("testpkg"), Sel: goast.NewIdent("Item")}}, true
		}

		result := h.Resolver.rangeTypeInfo(t.Context(), h.Context, namedTypeInfo("Items"))

		assert.Equal(t, "[]testpkg.Item", goastutil.ASTToTypeString(result.TypeExpression))
	})

	t.Run("type literal is returned unchanged", func(t *testing.T) {
		t.Parallel()
		h := newNamedTypeHarness(t, namedTypes)
		typeInfo := &ast_domain.ResolvedTypeInfo{TypeExpression: &goast.MapType{Key: goast.NewIdent("string"), Value: goast.NewIdent("int")}}

		assert.Same(t, typeInfo, h.Resolver.rangeTypeInfo(t.Context(), h.Context, typeInfo))
	})

	t.Run("nil resolver returns the type unchanged", func(t *testing.T) {
		t.Parallel()
		var resolver *TypeResolver
		typeInfo := namedTypeInfo("Tags")

		assert.Same(t, typeInfo, resolver.rangeTypeInfo(t.Context(), nil, typeInfo))
	})

	t.Run("missing analysis context returns the type unchanged", func(t *testing.T) {
		t.Parallel()
		h := newNamedTypeHarness(t, namedTypes)
		typeInfo := namedTypeInfo("Tags")

		assert.Same(t, typeInfo, h.Resolver.rangeTypeInfo(t.Context(), nil, typeInfo))
	})

	t.Run("nil type info is returned unchanged", func(t *testing.T) {
		t.Parallel()
		h := newNamedTypeHarness(t, namedTypes)

		assert.Nil(t, h.Resolver.rangeTypeInfo(t.Context(), h.Context, nil))
	})
}

func TestCollectionPartContext(t *testing.T) {
	ctx := t.Context()
	t.Parallel()

	t.Run("same package keeps the current context", func(t *testing.T) {
		t.Parallel()
		h := newTypeResolverTestHarness()
		typeInfo := &ast_domain.ResolvedTypeInfo{CanonicalPackagePath: "test/pkg"}

		assert.Same(t, h.Context, h.Resolver.collectionPartContext(ctx, h.Context, typeInfo))
	})

	t.Run("nil type info keeps the current context", func(t *testing.T) {
		t.Parallel()
		h := newTypeResolverTestHarness()

		assert.Same(t, h.Context, h.Resolver.collectionPartContext(ctx, h.Context, nil))
	})

	t.Run("other package without files keeps the current context", func(t *testing.T) {
		t.Parallel()
		h := newTypeResolverTestHarness()
		typeInfo := &ast_domain.ResolvedTypeInfo{CanonicalPackagePath: "other/models"}

		assert.Same(t, h.Context, h.Resolver.collectionPartContext(ctx, h.Context, typeInfo))
	})

	t.Run("other package switches to its first file", func(t *testing.T) {
		t.Parallel()
		h := newTypeResolverTestHarness()
		h.Inspector.GetFilesForPackageFunc = func(_ context.Context, packagePath string) []string {
			assert.Equal(t, "other/models", packagePath)
			return []string{"/models/models.go", "/models/more.go"}
		}
		typeInfo := &ast_domain.ResolvedTypeInfo{CanonicalPackagePath: "other/models"}

		result := h.Resolver.collectionPartContext(ctx, h.Context, typeInfo)

		assert.Equal(t, "other/models", result.CurrentGoFullPackagePath)
		assert.Equal(t, "/models/models.go", result.CurrentGoSourcePath)
	})
}

func TestIsDeclaredTypeName(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name       string
		expression string
		expected   bool
	}{
		{name: "local named type", expression: "Tags", expected: true},
		{name: "qualified named type", expression: "models.Tags", expected: true},
		{name: "predeclared type", expression: "string", expected: false},
		{name: "map literal type", expression: "map[string]int", expected: false},
		{name: "slice literal type", expression: "[]Tags", expected: false},
		{name: "pointer type", expression: "*Tags", expected: false},
		{name: "generic instantiation", expression: "List[int]", expected: false},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			parsed, err := goparser.ParseExpr(testCase.expression)
			require.NoError(t, err)
			assert.Equal(t, testCase.expected, isDeclaredTypeName(parsed))
		})
	}

	t.Run("nil expression", func(t *testing.T) {
		t.Parallel()
		assert.False(t, isDeclaredTypeName(nil))
	})
}

func TestIsRangeShape(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name       string
		expression string
		expected   bool
	}{
		{name: "map", expression: "map[string]int", expected: true},
		{name: "slice", expression: "[]string", expected: true},
		{name: "array", expression: "[3]int", expected: true},
		{name: "channel", expression: "chan int", expected: true},
		{name: "function", expression: "func(func(int) bool)", expected: true},
		{name: "predeclared string", expression: "string", expected: true},
		{name: "predeclared int", expression: "int", expected: true},
		{name: "named type", expression: "Tags", expected: false},
		{name: "qualified named type", expression: "models.Tags", expected: false},
		{name: "pointer", expression: "*[3]int", expected: false},
		{name: "struct", expression: "struct{}", expected: false},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			parsed, err := goparser.ParseExpr(testCase.expression)
			require.NoError(t, err)
			assert.Equal(t, testCase.expected, isRangeShape(parsed))
		})
	}
}
