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
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/tools/go/packages"
	"piko.sh/piko/internal/inspector/inspector_dto"
	"piko.sh/piko/internal/quickpackages"
)

const (
	scopeModuleName = "example.com/scope"
)

func scopeModuleFiles() map[string]string {
	return map[string]string{
		"go.mod": "module " + scopeModuleName + "\n\ngo 1.22\n",
		"api/api.go": "package api\n\nimport (\n\t\"context\"\n\t\"encoding/json\"\n\t\"net/http\"\n)\n\n" +
			"type Handler struct {\n\thttp.Server\n\tClient  *http.Client\n\tDecoder *json.Decoder\n}\n\n" +
			"type Store[K comparable, V any] struct {\n\tItems map[K]V\n}\n\n" +
			"func (h *Handler) Serve(ctx context.Context, request *http.Request) (*http.Response, error) {\n\treturn nil, ctx.Err()\n}\n",
		"pages/home.go": "package pages\n\nimport \"example.com/scope/api\"\n\ntype Props struct {\n\tHandler *api.Handler\n\tStore   api.Store[string, int]\n}\n",
	}
}

func scopeConfig(root string) inspector_dto.Config {
	return inspector_dto.Config{BaseDir: root, ModuleName: scopeModuleName, TolerateTypeErrors: true}
}

func TestDirectImportsEncodeLikeTheFullClosure(t *testing.T) {
	if testing.Short() {
		t.Skip("loads packages with the go command")
	}
	root := writeLayeredModule(t, scopeModuleFiles())
	config := scopeConfig(root)
	direct, err := loadPackagesScoped(t.Context(), config, nil, nil, quickpackages.LoadScopeDirectImports)
	require.NoError(t, err)
	full, err := loadPackagesScoped(t.Context(), config, nil, nil, quickpackages.LoadScopeFullClosure)
	require.NoError(t, err)

	allPackages := discoverAllPackages(direct.packages, scopeModuleName)
	var partial []*packages.Package
	for _, pkg := range allPackages {
		if quickpackages.IsPartial(pkg) {
			partial = append(partial, pkg)
		}
	}
	assert.Greater(t, len(partial), completionBatchPackages, "the fixture must complete more than one batch")
	uncompleted, err := runEncodingPipeline(t.Context(), nil, allPackages, partial)
	require.NoError(t, err)
	completed, err := encodeCompleting(t.Context(), nil, allPackages, partial)
	require.NoError(t, err)
	lost := 0
	for path, encoded := range completed {
		before := uncompleted[path]
		if before == nil || len(encoded.NamedTypes)+len(encoded.Funcs)+len(encoded.Variables) > len(before.NamedTypes)+len(before.Funcs)+len(before.Variables) {
			lost++
		}
	}
	assert.Positive(t, lost, "encoding a partial package without completing it loses declarations")
	assert.Less(t, direct.stats.ExportDecodes, full.stats.ExportDecodes)

	directData, err := extractAndEncode(t.Context(), nil, direct.packages, scopeModuleName)
	require.NoError(t, err)
	fullData, err := extractAndEncode(t.Context(), nil, full.packages, scopeModuleName)
	require.NoError(t, err)
	assert.Equal(t, fullData.Packages, directData.Packages)
	assert.Equal(t, fullData.FileToPackage, directData.FileToPackage)
	assert.Len(t, directData.Packages, len(fullData.Packages))
}

func TestLayeredBuildFromDirectImportsEncodesTheFullClosure(t *testing.T) {
	if testing.Short() {
		t.Skip("loads packages with the go command")
	}
	root := writeLayeredModule(t, scopeModuleFiles())
	config := scopeConfig(root)
	request := &inspector_dto.TypeBuildRequest{Overlay: nil, Universe: inspector_dto.UniverseKey{}, Config: config}
	prepared, err := NewTypeBuilder(config).PrepareForBuild(t.Context(), request)
	require.NoError(t, err)
	require.NotNil(t, prepared.layers.view)

	full, err := loadPackagesScoped(t.Context(), config, nil, nil, quickpackages.LoadScopeFullClosure)
	require.NoError(t, err)
	fullData, err := extractAndEncode(t.Context(), nil, full.packages, scopeModuleName)
	require.NoError(t, err)
	typeData := prepared.mustTypeData(t)
	assert.Equal(t, fullData.Packages, typeData.Packages)
	assert.Equal(t, fullData.FileToPackage, typeData.FileToPackage)
}
