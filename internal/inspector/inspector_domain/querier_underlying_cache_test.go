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
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/goastutil"
	"piko.sh/piko/internal/inspector/inspector_dto"
)

const (
	underlyingModelsFile = "/src/models/models.go"
	underlyingOtherFile  = "/src/other/other.go"
	underlyingAOne       = "/src/a/one.go"
	underlyingATwo       = "/src/a/two.go"
	underlyingAThree     = "/src/a/three.go"
	underlyingADot       = "/src/a/dot.go"
	underlyingAOverlay   = "/src/a/overlay.go"
	underlyingBOne       = "/src/b/one.go"
)

func newUnderlyingCacheQuerier(t *testing.T) *TypeQuerier {
	t.Helper()
	typeData := &inspector_dto.TypeData{
		Packages: map[string]*inspector_dto.Package{
			"example.org/models": {
				Name: "models",
				Path: "example.org/models",
				NamedTypes: map[string]*inspector_dto.Type{
					"ID":   {Name: "ID", PackagePath: "example.org/models", IsAlias: true, TypeString: "string", DefinedInFilePath: underlyingModelsFile},
					"User": {Name: "User", PackagePath: "example.org/models", TypeString: "struct{Name string}", DefinedInFilePath: underlyingModelsFile},
				},
				FileImports: map[string]map[string]string{underlyingModelsFile: {}},
			},
			"example.org/other": {
				Name: "models",
				Path: "example.org/other",
				NamedTypes: map[string]*inspector_dto.Type{
					"ID": {Name: "ID", PackagePath: "example.org/other", IsAlias: true, TypeString: "int", DefinedInFilePath: underlyingOtherFile},
				},
				FileImports: map[string]map[string]string{underlyingOtherFile: {}},
			},
			"example.org/a": {
				Name: "a",
				Path: "example.org/a",
				NamedTypes: map[string]*inspector_dto.Type{
					"Local": {Name: "Local", PackagePath: "example.org/a", IsAlias: true, TypeString: "int", DefinedInFilePath: underlyingAOne},
				},
				FileImports: map[string]map[string]string{
					underlyingAOne:     {"models": "example.org/models"},
					underlyingATwo:     {"models": "example.org/other"},
					underlyingAThree:   {"m": "example.org/models"},
					underlyingADot:     {".": "example.org/models"},
					underlyingAOverlay: {},
				},
			},
			"example.org/b": {
				Name: "b",
				Path: "example.org/b",
				NamedTypes: map[string]*inspector_dto.Type{
					"Local": {Name: "Local", PackagePath: "example.org/b", IsAlias: true, TypeString: "bool", DefinedInFilePath: underlyingBOne},
				},
				FileImports: map[string]map[string]string{underlyingBOne: {"models": "example.org/models"}},
			},
		},
		FileToPackage: map[string]string{
			underlyingModelsFile: "example.org/models",
			underlyingOtherFile:  "example.org/other",
			underlyingAOne:       "example.org/a",
			underlyingATwo:       "example.org/a",
			underlyingAThree:     "example.org/a",
			underlyingADot:       "example.org/a",
			underlyingAOverlay:   "example.org/a",
			underlyingBOne:       "example.org/b",
		},
	}
	overlay, err := parser.ParseFile(token.NewFileSet(), underlyingAOverlay, "package a; type ID = bool", 0)
	require.NoError(t, err)
	querier := NewTypeQuerier(map[string]*goast.File{underlyingAOverlay: overlay}, typeData, inspector_dto.Config{})
	return querier
}

func resolveUnderlying(t *testing.T, querier *TypeQuerier, typeString, filePath string) (string, string) {
	t.Helper()
	resolved, resolvedFilePath := querier.ResolveToUnderlyingASTWithContext(t.Context(), goastutil.TypeStringToAST(typeString), filePath)
	return goastutil.ASTToTypeString(resolved), resolvedFilePath
}

func underlyingCacheEntries(querier *TypeQuerier) int {
	count := 0
	querier.underlyingASTCache.Range(func(_, _ any) bool {
		count++
		return true
	})
	return count
}

func TestUnderlyingASTCache_SharesAnAliasQualifiedEntryAcrossPackages(t *testing.T) {
	querier := newUnderlyingCacheQuerier(t)

	fromA, fromAFile := resolveUnderlying(t, querier, "models.ID", underlyingAOne)
	fromB, fromBFile := resolveUnderlying(t, querier, "models.ID", underlyingBOne)

	assert.Equal(t, "string", fromA)
	assert.Equal(t, underlyingModelsFile, fromAFile)
	assert.Equal(t, "string", fromB)
	assert.Equal(t, underlyingModelsFile, fromBFile)
	assert.Equal(t, 1, underlyingCacheEntries(querier))
}

func TestUnderlyingASTCache_SharedEntryReturnsEachImporterFile(t *testing.T) {
	querier := newUnderlyingCacheQuerier(t)

	fromA, fromAFile := resolveUnderlying(t, querier, "models.User", underlyingAOne)
	fromB, fromBFile := resolveUnderlying(t, querier, "models.User", underlyingBOne)

	assert.Equal(t, "models.User", fromA)
	assert.Equal(t, underlyingAOne, fromAFile)
	assert.Equal(t, "models.User", fromB)
	assert.Equal(t, underlyingBOne, fromBFile)
	assert.Equal(t, 1, underlyingCacheEntries(querier))
}

func TestUnderlyingASTCache_AliasBoundToDifferentPackagesNeverShares(t *testing.T) {
	for _, order := range [][]string{{underlyingAOne, underlyingATwo}, {underlyingATwo, underlyingAOne}} {
		querier := newUnderlyingCacheQuerier(t)
		results := map[string]string{}
		for _, filePath := range order {
			resolved, resolvedFile := resolveUnderlying(t, querier, "models.ID", filePath)
			results[filePath] = resolved + "@" + resolvedFile
		}

		assert.Equal(t, "string@"+underlyingModelsFile, results[underlyingAOne])
		assert.Equal(t, "int@"+underlyingOtherFile, results[underlyingATwo])
		assert.Equal(t, 2, underlyingCacheEntries(querier))
	}
}

func TestUnderlyingASTCache_DifferentAliasesForOneImportResolveAlike(t *testing.T) {
	querier := newUnderlyingCacheQuerier(t)

	byName, byNameFile := resolveUnderlying(t, querier, "models.ID", underlyingAOne)
	byAlias, byAliasFile := resolveUnderlying(t, querier, "m.ID", underlyingAThree)

	assert.Equal(t, "string", byName)
	assert.Equal(t, "string", byAlias)
	assert.Equal(t, underlyingModelsFile, byNameFile)
	assert.Equal(t, underlyingModelsFile, byAliasFile)
	assert.Equal(t, 2, underlyingCacheEntries(querier))
}

func TestUnderlyingASTCache_UnqualifiedNamesShareWithinAPackageOnly(t *testing.T) {
	querier := newUnderlyingCacheQuerier(t)

	fromOne, _ := resolveUnderlying(t, querier, "Local", underlyingAOne)
	fromThree, _ := resolveUnderlying(t, querier, "Local", underlyingAThree)
	require.Equal(t, 1, underlyingCacheEntries(querier))
	fromB, fromBFile := resolveUnderlying(t, querier, "Local", underlyingBOne)

	assert.Equal(t, "int", fromOne)
	assert.Equal(t, "int", fromThree)
	assert.Equal(t, "bool", fromB)
	assert.Equal(t, underlyingBOne, fromBFile)
	assert.Equal(t, 2, underlyingCacheEntries(querier))
}

func TestUnderlyingASTCache_DotImportsAndOverlayAliasesKeepTheirFile(t *testing.T) {
	orders := [][]string{
		{underlyingAOne, underlyingADot, underlyingAOverlay},
		{underlyingAOverlay, underlyingADot, underlyingAOne},
	}
	for _, order := range orders {
		querier := newUnderlyingCacheQuerier(t)
		results := map[string]string{}
		for _, filePath := range order {
			resolved, _ := resolveUnderlying(t, querier, "ID", filePath)
			results[filePath] = resolved
		}

		assert.Equal(t, "ID", results[underlyingAOne])
		assert.Equal(t, "string", results[underlyingADot])
		assert.Equal(t, "bool", results[underlyingAOverlay])
		assert.Equal(t, 3, underlyingCacheEntries(querier))
	}
}

func TestUnderlyingASTCache_HitReturnsAnUnchangedExpressionItself(t *testing.T) {
	querier := newUnderlyingCacheQuerier(t)
	_, _ = resolveUnderlying(t, querier, "models.User", underlyingAOne)
	expression := goastutil.TypeStringToAST("models.User")

	resolved, resolvedFile := querier.ResolveToUnderlyingASTWithContext(t.Context(), expression, underlyingBOne)

	assert.Same(t, expression, resolved)
	assert.Equal(t, underlyingBOne, resolvedFile)
}

func TestUnderlyingASTCache_CompositeResultDoesNotDependOnCacheOrder(t *testing.T) {
	cold := newUnderlyingCacheQuerier(t)
	coldResult, coldFile := resolveUnderlying(t, cold, "[]models.User", underlyingAOne)

	warm := newUnderlyingCacheQuerier(t)
	_, _ = resolveUnderlying(t, warm, "models.User", underlyingBOne)
	warmResult, warmFile := resolveUnderlying(t, warm, "[]models.User", underlyingAOne)

	assert.Equal(t, coldResult, warmResult)
	assert.Equal(t, coldFile, warmFile)
}
