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
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/goastutil"
	"piko.sh/piko/internal/inspector/inspector_dto"
	"piko.sh/piko/internal/typefacts"
)

func newCanonicalResolutionQuerier() *TypeQuerier {
	return NewTypeQuerier(nil, &inspector_dto.TypeData{Packages: map[string]*inspector_dto.Package{
		"example.org/models": {
			Name: "models",
			Path: "example.org/models",
			NamedTypes: map[string]*inspector_dto.Type{
				"User":   {Name: "User", PackagePath: "example.org/models", DefinedInFilePath: "/src/models/user.go"},
				"UserID": {Name: "UserID", PackagePath: "example.org/models", IsAlias: true, TypeString: "string"},
			},
		},
		"example.org/other/models": {
			Name:       "models",
			Path:       "example.org/other/models",
			NamedTypes: map[string]*inspector_dto.Type{"User": {Name: "User", PackagePath: "example.org/other/models"}},
		},
	}}, inspector_dto.Config{})
}

func TestResolveCanonicalNamedType(t *testing.T) {
	ctx := t.Context()
	querier := newCanonicalResolutionQuerier()
	user := querier.LookupNamed(ctx, "example.org/models", "User")
	otherUser := querier.LookupNamed(ctx, "example.org/other/models", "User")

	testCases := []struct {
		name              string
		expression        string
		canonical         string
		expectedType      *inspector_dto.Type
		expectedQualifier string
		expectedOK        bool
	}{
		{name: "qualified by the package name", expression: "models.User", canonical: "example.org/models.User", expectedType: user, expectedQualifier: "models", expectedOK: true},
		{name: "same-named package told apart", expression: "models.User", canonical: "example.org/other/models.User", expectedType: otherUser, expectedQualifier: "models", expectedOK: true},
		{name: "pointer and slice wrappers", expression: "[]*models.User", canonical: "[]*example.org/models.User", expectedType: user, expectedQualifier: "models", expectedOK: true},
		{name: "unqualified own-package name", expression: "User", canonical: "example.org/models.User", expectedType: user, expectedQualifier: "models", expectedOK: true},
		{name: "predeclared type", expression: "int", canonical: "int", expectedType: nil, expectedQualifier: "", expectedOK: true},
		{name: "import alias resolved at the boundary", expression: "mdl.User", canonical: "example.org/models.User", expectedType: user, expectedQualifier: "mdl", expectedOK: true},
		{name: "type alias is not vouched for", expression: "models.UserID", canonical: "example.org/models.UserID", expectedOK: false},
		{name: "different shape", expression: "models.User", canonical: "*example.org/models.User", expectedOK: false},
		{name: "unknown type", expression: "models.Missing", canonical: "example.org/models.Missing", expectedOK: false},
		{name: "no canonical string", expression: "models.User", canonical: "", expectedOK: false},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			named, qualifier, ok := querier.ResolveCanonicalNamedType(ctx, goastutil.TypeStringToAST(testCase.expression), testCase.canonical)
			require.Equal(t, testCase.expectedOK, ok)
			if !testCase.expectedOK {
				return
			}
			assert.Same(t, testCase.expectedType, named)
			assert.Equal(t, testCase.expectedQualifier, qualifier)
		})
	}
}

func TestResolveCanonicalUnderlyingAST(t *testing.T) {
	ctx := t.Context()
	querier := newCanonicalResolutionQuerier()

	testCases := []struct {
		name       string
		expression string
		canonical  string
		expected   string
		expectedOK bool
	}{
		{name: "named type without aliases", expression: "map[string][]*models.User", canonical: "map[string][]*example.org/models.User", expectedOK: true},
		{name: "predeclared type", expression: "[]int", canonical: "[]int", expectedOK: true},
		{name: "type alias needs resolving", expression: "[]models.UserID", canonical: "[]example.org/models.UserID", expectedOK: false},
		{name: "unqualified name is qualified", expression: "User", canonical: "example.org/models.User", expected: "models.User", expectedOK: true},
		{name: "unqualified names from two packages", expression: "map[User]User", canonical: "map[example.org/models.User]example.org/other/models.User", expectedOK: false},
		{name: "import alias needs rewriting", expression: "mdl.User", canonical: "example.org/models.User", expectedOK: false},
		{name: "rewritten expression keeps names", expression: "models.User", canonical: "example.org/elsewhere.User", expectedOK: false},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			expression := goastutil.TypeStringToAST(testCase.expression)
			resolved, ok := querier.ResolveCanonicalUnderlyingAST(ctx, expression, testCase.canonical)
			require.Equal(t, testCase.expectedOK, ok)
			if !ok {
				return
			}
			if testCase.expected == "" {
				assert.Same(t, expression, resolved)
				return
			}
			assert.Equal(t, testCase.expected, goastutil.ASTToTypeString(resolved))
		})
	}
}

func TestResolveCanonicalUnderlyingASTWithContext(t *testing.T) {
	ctx := t.Context()
	querier := newCanonicalResolutionQuerier()

	_, filePath, ok := querier.ResolveCanonicalUnderlyingASTWithContext(ctx, goastutil.TypeStringToAST("models.User"), "example.org/models.User", "/src/main.go")
	require.True(t, ok)
	assert.Equal(t, "/src/main.go", filePath)

	_, filePath, ok = querier.ResolveCanonicalUnderlyingASTWithContext(ctx, goastutil.TypeStringToAST("*models.User"), "*example.org/models.User", "/src/main.go")
	require.True(t, ok)
	assert.Equal(t, "/src/models/user.go", filePath)
}

func TestCanonicalHeadKey(t *testing.T) {
	testCases := []struct {
		canonical string
		expected  typefacts.TypeKey
		ok        bool
	}{
		{canonical: "example.org/a.X", expected: typefacts.TypeKey{PackagePath: "example.org/a", Name: "X"}, ok: true},
		{canonical: "*[]example.org/a.X", expected: typefacts.TypeKey{PackagePath: "example.org/a", Name: "X"}, ok: true},
		{canonical: "[4]chan example.org/a.X", expected: typefacts.TypeKey{PackagePath: "example.org/a", Name: "X"}, ok: true},
		{canonical: "example.org/a.Box[example.org/b.Y]", expected: typefacts.TypeKey{PackagePath: "example.org/a", Name: "Box"}, ok: true},
		{canonical: "string", expected: typefacts.TypeKey{PackagePath: "", Name: "string"}, ok: true},
		{canonical: "map[string]example.org/a.X", ok: false},
		{canonical: "func()", ok: false},
	}
	for _, testCase := range testCases {
		t.Run(testCase.canonical, func(t *testing.T) {
			key, ok := canonicalHeadKey(testCase.canonical)
			require.Equal(t, testCase.ok, ok)
			if ok {
				assert.Equal(t, testCase.expected, key)
			}
		})
	}
}

func TestFindFieldInfoCanonical_ImportAliasedDTOType(t *testing.T) {
	querier := NewTypeQuerier(nil, &inspector_dto.TypeData{Packages: map[string]*inspector_dto.Package{
		"example.org/dtos": {
			Name: "dtos",
			Path: "example.org/dtos",
			NamedTypes: map[string]*inspector_dto.Type{
				"Transaction": {
					Name:              "Transaction",
					PackagePath:       "example.org/dtos",
					DefinedInFilePath: "/src/dtos/transaction.go",
					Fields:            []*inspector_dto.Field{{Name: "Amount", TypeString: "int", CanonicalTypeString: "int"}},
				},
			},
		},
		"example.org/services": {Name: "services", Path: "example.org/services"},
	}}, inspector_dto.Config{})
	baseType := &goast.SelectorExpr{X: goast.NewIdent("dto_alias"), Sel: goast.NewIdent("Transaction")}

	assert.Nil(t, querier.FindFieldInfo(t.Context(), baseType, "Amount", "example.org/dtos", "/src/dtos/transaction.go"))

	fieldInfo := querier.FindFieldInfoCanonical(t.Context(), baseType, "example.org/dtos.Transaction", "Amount", "example.org/dtos", "/src/dtos/transaction.go")
	require.NotNil(t, fieldInfo)
	assert.Equal(t, "int", goastutil.ASTToTypeString(fieldInfo.Type))
	assert.Equal(t, "example.org/dtos", fieldInfo.DefiningPackagePath)
}

func TestCanonicalTypeStringOf(t *testing.T) {
	ctx := t.Context()
	querier := NewTypeQuerier(nil, &inspector_dto.TypeData{Packages: map[string]*inspector_dto.Package{
		"example.org/page": {
			Name:        "page",
			Path:        "example.org/page",
			NamedTypes:  map[string]*inspector_dto.Type{"Response": {Name: "Response", PackagePath: "example.org/page"}},
			FileImports: map[string]map[string]string{"/src/page.go": {"mdl": "example.org/models", "time": "time"}},
		},
		"example.org/models": {Name: "models", Path: "example.org/models", NamedTypes: map[string]*inspector_dto.Type{"User": {Name: "User"}}},
		"time":               {Name: "time", Path: "time"},
	}}, inspector_dto.Config{})

	testCases := []struct {
		expression string
		expected   string
	}{
		{expression: "Response", expected: "example.org/page.Response"},
		{expression: "*Response", expected: "*example.org/page.Response"},
		{expression: "map[string][]mdl.User", expected: "map[string][]example.org/models.User"},
		{expression: "time.Time", expected: "time.Time"},
		{expression: "int", expected: "int"},
		{expression: "T", expected: ""},
		{expression: "unknown.User", expected: ""},
		{expression: "func()", expected: ""},
	}
	for _, testCase := range testCases {
		t.Run(testCase.expression, func(t *testing.T) {
			assert.Equal(t, testCase.expected, querier.CanonicalTypeStringOf(ctx, goastutil.TypeStringToAST(testCase.expression), "example.org/page", "/src/page.go"))
		})
	}
}
