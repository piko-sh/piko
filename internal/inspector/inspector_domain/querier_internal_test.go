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

package inspector_domain

import (
	goast "go/ast"
	"go/parser"
	"go/token"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/goastutil"
	"piko.sh/piko/internal/inspector/inspector_dto"
	"piko.sh/piko/internal/typefacts/typesubst"
)

func newQuerierWithAlias(t *testing.T) (*TypeQuerier, string) {
	t.Helper()

	filePath := "/test/main.go"
	source := `package main; type Alias = string`
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, filePath, source, 0)
	require.NoError(t, err)

	td := &inspector_dto.TypeData{
		Packages: map[string]*inspector_dto.Package{
			"main": {
				Name: "main",
				Path: "main",
				NamedTypes: map[string]*inspector_dto.Type{
					"Alias": {
						Name:       "Alias",
						IsAlias:    true,
						TypeString: "string",
					},
				},
				FileImports: map[string]map[string]string{
					filePath: {},
				},
			},
		},
		FileToPackage: map[string]string{
			filePath: "main",
		},
	}

	querier := &TypeQuerier{
		localFiles:         newEagerLocalFiles(map[string]*goast.File{filePath: file}),
		packages:           NewPackageSet(td),
		namedTypeCache:     sync.Map{},
		underlyingASTCache: sync.Map{},
	}
	return querier, filePath
}

func TestResolveCompositeInnerTypes(t *testing.T) {
	t.Parallel()

	t.Run("element and type argument positions resolve aliases", func(t *testing.T) {
		t.Parallel()
		testCases := []struct {
			expression goast.Expr
			expected   string
		}{
			{expression: &goast.StarExpr{X: goast.NewIdent("Alias")}, expected: "*string"},
			{expression: &goast.ArrayType{Elt: goast.NewIdent("Alias")}, expected: "[]string"},
			{expression: &goast.MapType{Key: goast.NewIdent("Alias"), Value: goast.NewIdent("int")}, expected: "map[string]int"},
			{expression: &goast.IndexExpr{X: goast.NewIdent("Box"), Index: goast.NewIdent("Alias")}, expected: "Box[string]"},
		}
		for _, testCase := range testCases {
			querier, filePath := newQuerierWithAlias(t)
			result, changed := querier.resolveCompositeInnerTypes(t.Context(), testCase.expression, filePath)
			assert.True(t, changed)
			assert.Equal(t, testCase.expected, goastutil.ASTToTypeString(result))
		}
	})

	t.Run("type literals and non-type expressions are left as written", func(t *testing.T) {
		t.Parallel()
		expressions := []goast.Expr{
			&goast.ChanType{Dir: goast.SEND | goast.RECV, Value: goast.NewIdent("Alias")},
			&goast.FuncType{Params: &goast.FieldList{List: []*goast.Field{{Type: goast.NewIdent("Alias")}}}},
			&goast.InterfaceType{Methods: &goast.FieldList{List: []*goast.Field{{Type: goast.NewIdent("Alias")}}}},
			&goast.StructType{Fields: &goast.FieldList{List: []*goast.Field{{Type: goast.NewIdent("Alias")}}}},
			&goast.ParenExpr{X: goast.NewIdent("Alias")},
			&goast.Ellipsis{Elt: goast.NewIdent("Alias")},
			&goast.Ident{Name: "Alias"},
		}
		for _, expression := range expressions {
			querier, filePath := newQuerierWithAlias(t)
			result, changed := querier.resolveCompositeInnerTypes(t.Context(), expression, filePath)
			assert.False(t, changed)
			assert.Same(t, expression, result)
		}
	})
}

func TestIsCompositeType(t *testing.T) {
	t.Parallel()
	querier := &TypeQuerier{}

	t.Run("nil returns false", func(t *testing.T) {
		t.Parallel()
		assert.False(t, querier.isCompositeType(nil))
	})

	trueCases := []struct {
		expression goast.Expr
		name       string
	}{
		{name: "MapType", expression: &goast.MapType{}},
		{name: "ArrayType", expression: &goast.ArrayType{}},
		{name: "ChanType", expression: &goast.ChanType{}},
		{name: "StarExpr", expression: &goast.StarExpr{}},
		{name: "FuncType", expression: &goast.FuncType{}},
		{name: "IndexExpr", expression: &goast.IndexExpr{}},
		{name: "InterfaceType", expression: &goast.InterfaceType{}},
		{name: "StructType", expression: &goast.StructType{}},
	}
	for _, tc := range trueCases {
		t.Run(tc.name+" returns true", func(t *testing.T) {
			t.Parallel()
			assert.True(t, querier.isCompositeType(tc.expression))
		})
	}

	falseCases := []struct {
		expression goast.Expr
		name       string
	}{
		{name: "Ident", expression: &goast.Ident{Name: "string"}},
		{name: "SelectorExpr", expression: &goast.SelectorExpr{X: goast.NewIdent("pkg"), Sel: goast.NewIdent("Type")}},
		{name: "BasicLit", expression: &goast.BasicLit{Value: "42"}},
	}
	for _, tc := range falseCases {
		t.Run(tc.name+" returns false", func(t *testing.T) {
			t.Parallel()
			assert.False(t, querier.isCompositeType(tc.expression))
		})
	}
}

func TestApplyGenericSubstitutions(t *testing.T) {
	t.Parallel()
	t.Run("nil typeAST returns nil", func(t *testing.T) {
		t.Parallel()
		result := typesubst.Type(nil, map[string]goast.Expr{"T": &goast.Ident{Name: "int"}})

		assert.Nil(t, result)
	})

	t.Run("empty substMap returns original", func(t *testing.T) {
		t.Parallel()
		original := &goast.Ident{Name: "T"}

		result := typesubst.Type(original, nil)

		assert.Same(t, original, result)
	})

	t.Run("Ident with matching key is substituted", func(t *testing.T) {
		t.Parallel()
		substMap := map[string]goast.Expr{
			"T": &goast.Ident{Name: "int"},
		}

		result := typesubst.Type(&goast.Ident{Name: "T"}, substMap)

		assert.Equal(t, "int", goastutil.ASTToTypeString(result))
	})

	t.Run("Ident with no matching key is unchanged", func(t *testing.T) {
		t.Parallel()
		original := &goast.Ident{Name: "U"}
		substMap := map[string]goast.Expr{
			"T": &goast.Ident{Name: "int"},
		}

		result := typesubst.Type(original, substMap)

		assert.Same(t, original, result)
	})

	t.Run("StarExpr substitutes inner type", func(t *testing.T) {
		t.Parallel()
		substMap := map[string]goast.Expr{
			"T": &goast.Ident{Name: "string"},
		}
		original := &goast.StarExpr{X: &goast.Ident{Name: "T"}}

		result := typesubst.Type(original, substMap)

		star, ok := result.(*goast.StarExpr)
		require.True(t, ok, "result should be a StarExpr")
		assert.Equal(t, "string", goastutil.ASTToTypeString(star.X))
	})

	t.Run("StarExpr with no matching inner is unchanged", func(t *testing.T) {
		t.Parallel()
		substMap := map[string]goast.Expr{
			"T": &goast.Ident{Name: "string"},
		}
		original := &goast.StarExpr{X: &goast.Ident{Name: "U"}}

		result := typesubst.Type(original, substMap)

		assert.Same(t, original, result)
	})

	t.Run("ArrayType substitutes element type", func(t *testing.T) {
		t.Parallel()
		substMap := map[string]goast.Expr{
			"T": &goast.Ident{Name: "float64"},
		}
		original := &goast.ArrayType{Elt: &goast.Ident{Name: "T"}}

		result := typesubst.Type(original, substMap)

		arr, ok := result.(*goast.ArrayType)
		require.True(t, ok, "result should be an ArrayType")
		assert.Equal(t, "float64", goastutil.ASTToTypeString(arr.Elt))
	})

	t.Run("ArrayType with no matching element is unchanged", func(t *testing.T) {
		t.Parallel()
		substMap := map[string]goast.Expr{
			"T": &goast.Ident{Name: "float64"},
		}
		original := &goast.ArrayType{Elt: &goast.Ident{Name: "U"}}

		result := typesubst.Type(original, substMap)

		assert.Same(t, original, result)
	})

	t.Run("MapType substitutes key and value types", func(t *testing.T) {
		t.Parallel()
		substMap := map[string]goast.Expr{
			"K": &goast.Ident{Name: "string"},
			"V": &goast.Ident{Name: "int"},
		}
		original := &goast.MapType{
			Key:   &goast.Ident{Name: "K"},
			Value: &goast.Ident{Name: "V"},
		}

		result := typesubst.Type(original, substMap)

		m, ok := result.(*goast.MapType)
		require.True(t, ok, "result should be a MapType")
		assert.Equal(t, "string", goastutil.ASTToTypeString(m.Key))
		assert.Equal(t, "int", goastutil.ASTToTypeString(m.Value))
	})

	t.Run("MapType with only key match substitutes key only", func(t *testing.T) {
		t.Parallel()
		substMap := map[string]goast.Expr{
			"K": &goast.Ident{Name: "string"},
		}
		original := &goast.MapType{
			Key:   &goast.Ident{Name: "K"},
			Value: &goast.Ident{Name: "int"},
		}

		result := typesubst.Type(original, substMap)

		m, ok := result.(*goast.MapType)
		require.True(t, ok, "result should be a MapType")
		assert.Equal(t, "string", goastutil.ASTToTypeString(m.Key))
		assert.Equal(t, "int", goastutil.ASTToTypeString(m.Value))
	})

	t.Run("MapType with no matching types is unchanged", func(t *testing.T) {
		t.Parallel()
		substMap := map[string]goast.Expr{
			"T": &goast.Ident{Name: "string"},
		}
		original := &goast.MapType{
			Key:   &goast.Ident{Name: "string"},
			Value: &goast.Ident{Name: "int"},
		}

		result := typesubst.Type(original, substMap)

		assert.Same(t, original, result)
	})

	t.Run("IndexListExpr substitutes base and indices", func(t *testing.T) {
		t.Parallel()
		substMap := map[string]goast.Expr{
			"T": &goast.Ident{Name: "int"},
			"U": &goast.Ident{Name: "string"},
		}
		original := &goast.IndexListExpr{
			X: &goast.Ident{Name: "Container"},
			Indices: []goast.Expr{
				&goast.Ident{Name: "T"},
				&goast.Ident{Name: "U"},
			},
		}

		result := typesubst.Type(original, substMap)

		ile, ok := result.(*goast.IndexListExpr)
		require.True(t, ok, "result should be an IndexListExpr")

		assert.Equal(t, "Container", goastutil.ASTToTypeString(ile.X))
		require.Len(t, ile.Indices, 2)
		assert.Equal(t, "int", goastutil.ASTToTypeString(ile.Indices[0]))
		assert.Equal(t, "string", goastutil.ASTToTypeString(ile.Indices[1]))
	})

	t.Run("IndexListExpr with no matching types is unchanged", func(t *testing.T) {
		t.Parallel()
		substMap := map[string]goast.Expr{
			"T": &goast.Ident{Name: "int"},
		}
		original := &goast.IndexListExpr{
			X:       &goast.Ident{Name: "Container"},
			Indices: []goast.Expr{&goast.Ident{Name: "string"}},
		}

		result := typesubst.Type(original, substMap)

		assert.Same(t, original, result)
	})

	t.Run("channel element types are substituted", func(t *testing.T) {
		t.Parallel()
		substMap := map[string]goast.Expr{
			"T": &goast.Ident{Name: "int"},
		}
		original := &goast.ChanType{Value: &goast.Ident{Name: "T"}}

		result := typesubst.Type(original, substMap)

		channel, ok := result.(*goast.ChanType)
		require.True(t, ok)
		assert.Equal(t, "int", channel.Value.(*goast.Ident).Name, "the querier substitutes inside chan types (audit D14)")
		assert.Equal(t, "T", original.Value.(*goast.Ident).Name, "the input tree is not modified")
	})
}
