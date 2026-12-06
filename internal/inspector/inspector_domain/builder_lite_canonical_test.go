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
	"go/ast"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/inspector/inspector_dto"
)

func newCanonicalTestResolver() *liteTypeResolver {
	registry := registryWithPackage(&inspector_dto.Package{
		Path: "example.org/app",
		Name: "app",
		NamedTypes: map[string]*inspector_dto.Type{
			"Local": {Name: "Local", PackagePath: "example.org/app"},
		},
	})
	resolver := newLiteTypeResolver(registry)
	resolver.SetContext("example.org/app", "/app/main.go", map[string]string{
		"m":    "example.org/models",
		"time": "time",
	})
	return resolver
}

func TestLiteCanonicalTypeExprToString(t *testing.T) {
	t.Parallel()

	selector := func(alias, name string) ast.Expr {
		return &ast.SelectorExpr{X: ast.NewIdent(alias), Sel: ast.NewIdent(name)}
	}

	testCases := []struct {
		expression ast.Expr
		name       string
		plain      string
		canonical  string
	}{
		{name: "aliased import", expression: selector("m", "User"), plain: "m.User", canonical: "example.org/models.User"},
		{name: "local type", expression: ast.NewIdent("Local"), plain: "Local", canonical: "example.org/app.Local"},
		{name: "type parameter", expression: ast.NewIdent("T"), plain: "T", canonical: "T"},
		{name: "predeclared", expression: ast.NewIdent("string"), plain: "string", canonical: "string"},
		{
			name:       "map of two packages",
			expression: &ast.MapType{Key: selector("m", "Key"), Value: &ast.StarExpr{X: selector("time", "Time")}},
			plain:      "map[m.Key]*time.Time",
			canonical:  "map[example.org/models.Key]*time.Time",
		},
		{
			name: "function",
			expression: &ast.FuncType{
				Params:  &ast.FieldList{List: []*ast.Field{{Type: selector("m", "Key")}}},
				Results: &ast.FieldList{List: []*ast.Field{{Type: ast.NewIdent("Local")}}},
			},
			plain:     "func(m.Key) Local",
			canonical: "func(example.org/models.Key) example.org/app.Local",
		},
	}

	resolver := newCanonicalTestResolver()
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			plain, err := resolver.TypeExprToString(testCase.expression)
			require.NoError(t, err)
			assert.Equal(t, testCase.plain, plain)

			canonical, err := resolver.canonicalTypeExprToString(testCase.expression)
			require.NoError(t, err)
			assert.Equal(t, testCase.canonical, canonical)
		})
	}
}

func TestLiteCanonicalTypeExprToString_UnknownAlias(t *testing.T) {
	t.Parallel()

	_, err := newCanonicalTestResolver().canonicalTypeExprToString(&ast.SelectorExpr{X: ast.NewIdent("missing"), Sel: ast.NewIdent("X")})
	require.Error(t, err)
}

func TestLiteResolveTypeExpr_CanonicalTypeString(t *testing.T) {
	t.Parallel()

	resolved, err := newCanonicalTestResolver().ResolveTypeExpr(&ast.ArrayType{Elt: &ast.StarExpr{X: &ast.SelectorExpr{X: ast.NewIdent("m"), Sel: ast.NewIdent("User")}}})
	require.NoError(t, err)
	assert.Equal(t, "[]*m.User", resolved.TypeString)
	assert.Equal(t, "[]*example.org/models.User", resolved.CanonicalTypeString)
	require.Len(t, resolved.CompositeParts, 1)
	assert.Equal(t, "*example.org/models.User", resolved.CompositeParts[0].CanonicalTypeString)
}
