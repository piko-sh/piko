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
	"context"
	goast "go/ast"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/inspector/inspector_dto"
)

func canonicalIndexTypeData() *inspector_dto.TypeData {
	return &inspector_dto.TypeData{
		FileToPackage: map[string]string{},
		Packages: map[string]*inspector_dto.Package{
			"example.org/a/models": {
				Path: "example.org/a/models",
				Name: "models",
				NamedTypes: map[string]*inspector_dto.Type{
					"User": {Name: "User", PackagePath: "example.org/a/models", CanonicalTypeString: "example.org/a/models.User"},
				},
			},
			"example.org/b/models": {
				Path: "example.org/b/models",
				Name: "models",
				NamedTypes: map[string]*inspector_dto.Type{
					"User": {Name: "User", PackagePath: "example.org/b/models", CanonicalTypeString: "example.org/b/models.User"},
					"Box":  {Name: "Box", PackagePath: "example.org/b/models", TypeParams: []string{"T"}},
				},
			},
		},
	}
}

func TestTypeQuerier_LookupNamed(t *testing.T) {
	ctx := t.Context()
	t.Parallel()

	querier := NewTypeQuerier(nil, canonicalIndexTypeData(), inspector_dto.Config{})

	first := querier.LookupNamed(ctx, "example.org/a/models", "User")
	second := querier.LookupNamed(ctx, "example.org/b/models", "User")
	require.NotNil(t, first)
	require.NotNil(t, second)
	assert.Equal(t, "example.org/a/models", first.PackagePath)
	assert.Equal(t, "example.org/b/models", second.PackagePath)

	assert.Nil(t, querier.LookupNamed(ctx, "example.org/c/models", "User"))
	assert.Nil(t, querier.LookupNamed(ctx, "example.org/a/models", "Missing"))
	assert.Nil(t, querier.LookupNamed(ctx, "", "User"))
}

func TestTypeQuerier_LookupCanonical(t *testing.T) {
	ctx := t.Context()
	t.Parallel()

	querier := NewTypeQuerier(nil, canonicalIndexTypeData(), inspector_dto.Config{})

	user := querier.LookupCanonical(ctx, "example.org/b/models.User")
	require.NotNil(t, user)
	assert.Equal(t, "example.org/b/models", user.PackagePath)

	box := querier.LookupCanonical(ctx, "example.org/b/models.Box[example.org/a/models.User]")
	require.NotNil(t, box)
	assert.Equal(t, "Box", box.Name)

	assert.Nil(t, querier.LookupCanonical(ctx, "*example.org/b/models.User"))
	assert.Nil(t, querier.LookupCanonical(ctx, "int"))
	assert.Nil(t, querier.LookupCanonical(ctx, "T"))
}

func TestMockTypeQuerier_CanonicalLookups(t *testing.T) {
	ctx := t.Context()
	t.Parallel()

	empty := &MockTypeQuerier{}
	assert.Nil(t, empty.LookupNamed(ctx, "example.org/a", "X"))
	assert.Nil(t, empty.LookupCanonical(ctx, "example.org/a.X"))

	expected := &inspector_dto.Type{Name: "X"}
	mock := &MockTypeQuerier{
		LookupNamedFunc: func(_ context.Context, packagePath, typeName string) *inspector_dto.Type {
			if packagePath == "example.org/a" && typeName == "X" {
				return expected
			}
			return nil
		},
		LookupCanonicalFunc: func(_ context.Context, canonical string) *inspector_dto.Type {
			if canonical == "example.org/a.X" {
				return expected
			}
			return nil
		},
	}
	assert.Same(t, expected, mock.LookupNamed(ctx, "example.org/a", "X"))
	assert.Same(t, expected, mock.LookupCanonical(ctx, "example.org/a.X"))
}

func exportDataFieldTypeData() *inspector_dto.TypeData {
	return &inspector_dto.TypeData{
		FileToPackage: map[string]string{"/app/main.go": "example.org/app"},
		Packages: map[string]*inspector_dto.Package{
			"example.org/app": {
				Path:        "example.org/app",
				Name:        "app",
				FileImports: map[string]map[string]string{"/app/main.go": {"exported": "example.org/exported"}},
				NamedTypes:  map[string]*inspector_dto.Type{},
			},
			"example.org/exported": {
				Path: "example.org/exported",
				Name: "exported",
				NamedTypes: map[string]*inspector_dto.Type{
					"Holder": {
						Name:                 "Holder",
						PackagePath:          "example.org/exported",
						DefinedInFilePath:    "/modcache/example.org/exported/holder.go",
						TypeString:           "exported.Holder",
						UnderlyingTypeString: "struct{Items []dep.Item}",
						Fields: []*inspector_dto.Field{{
							Name:                "Items",
							TypeString:          "[]dep.Item",
							CanonicalTypeString: "[]example.org/dep.Item",
							CompositeType:       inspector_dto.CompositeTypeSlice,
						}},
					},
				},
			},
			"example.org/dep": {
				Path: "example.org/dep",
				Name: "dep",
				NamedTypes: map[string]*inspector_dto.Type{
					"Item": {Name: "Item", PackagePath: "example.org/dep", TypeString: "dep.Item", UnderlyingTypeString: "struct{}"},
				},
			},
		},
	}
}

func TestTypeQuerier_FindFieldInfo_ExportDataQualifierFromCanonicalIdentity(t *testing.T) {
	t.Parallel()

	querier := NewTypeQuerier(nil, exportDataFieldTypeData(), inspector_dto.Config{})
	baseType := &goast.SelectorExpr{X: goast.NewIdent("exported"), Sel: goast.NewIdent("Holder")}

	info := querier.FindFieldInfo(t.Context(), baseType, "Items", "example.org/app", "/app/main.go")
	require.NotNil(t, info)
	assert.Equal(t, "example.org/dep", info.CanonicalPackagePath)
	assert.Equal(t, "dep", info.PackageAlias)
}

func TestFieldQualifierPath(t *testing.T) {
	t.Parallel()

	field := &inspector_dto.Field{TypeString: "map[a.K]*b.V", CanonicalTypeString: "map[example.org/a.K]*example.org/b.V"}
	path, found := fieldQualifierPath(field, "b")
	assert.True(t, found)
	assert.Equal(t, "example.org/b", path)

	_, found = fieldQualifierPath(field, "models")
	assert.False(t, found)

	_, found = fieldQualifierPath(&inspector_dto.Field{TypeString: "a.K"}, "a")
	assert.False(t, found)

	_, found = fieldQualifierPath(nil, "a")
	assert.False(t, found)
}
