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

package builder_lite_test

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/json"
	"piko.sh/piko/internal/inspector/inspector_domain"
	"piko.sh/piko/internal/inspector/inspector_dto"
)

func TestLiteBuilder_QualifiesTypeStringsLikeTheFullEncoder(t *testing.T) {
	ctx := t.Context()
	if testing.Short() {
		t.Skip("skipping full encoder parity builds in short mode")
	}

	for _, fixtureDirectory := range liteFixtureDirectories(t) {
		t.Run(filepath.Base(fixtureDirectory), func(t *testing.T) {
			spec := readLiteSpec(t, fixtureDirectory)
			if spec.ShouldError {
				t.Skip("fixture expects the lite build to fail")
			}

			moduleDirectory, sources := writeParityModule(t, fixtureDirectory, spec.ModuleName)
			config := inspector_dto.Config{BaseDir: moduleDirectory, ModuleName: spec.ModuleName}

			liteBuilder, err := inspector_domain.NewLiteBuilder(testStdlibData, config)
			require.NoError(t, err)
			liteBuild, err := liteBuilder.Build(t.Context(), sources)
			require.NoError(t, err)

			prepared, err := inspector_domain.NewTypeBuilder(config).PrepareForBuild(
				t.Context(),
				&inspector_dto.TypeBuildRequest{Config: config, Overlay: sources},
			)
			require.NoError(t, err)

			liteData, err := liteBuild.TypeData(ctx)
			require.NoError(t, err)
			fullData, err := prepared.TypeData(ctx)
			require.NoError(t, err)
			comparisons := compareQualification(t, liteData, fullData, spec.ModuleName)
			assert.Positive(t, comparisons)
		})
	}
}

func liteFixtureDirectories(t *testing.T) []string {
	t.Helper()

	_, thisFile, _, ok := runtime.Caller(0)
	require.True(t, ok)
	testdataRoot := filepath.Join(filepath.Dir(thisFile), "testdata")

	entries, err := os.ReadDir(testdataRoot)
	require.NoError(t, err)

	directories := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			directories = append(directories, filepath.Join(testdataRoot, entry.Name()))
		}
	}
	return directories
}

func readLiteSpec(t *testing.T, fixtureDirectory string) TestSpec {
	t.Helper()

	specBytes, err := os.ReadFile(filepath.Join(fixtureDirectory, "testspec.json"))
	require.NoError(t, err)
	var spec TestSpec
	require.NoError(t, json.Unmarshal(specBytes, &spec))
	return spec
}

func writeParityModule(t *testing.T, fixtureDirectory, moduleName string) (string, map[string][]byte) {
	t.Helper()

	moduleDirectory := t.TempDir()
	goVersion := strings.TrimPrefix(runtime.Version(), "go")
	require.NoError(t, os.WriteFile(filepath.Join(moduleDirectory, "go.mod"), []byte("module "+moduleName+"\n\ngo "+goVersion+"\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(moduleDirectory, "go.work"), []byte("go "+goVersion+"\n\nuse .\n"), 0o600))

	sources := make(map[string][]byte)
	for path, content := range getAllGoSource(t, filepath.Join(fixtureDirectory, "src")) {
		target := filepath.Join(moduleDirectory, filepath.Base(path))
		require.NoError(t, os.WriteFile(target, content, 0o600))
		sources[target] = content
	}
	return moduleDirectory, sources
}

func compareQualification(t *testing.T, lite, full *inspector_dto.TypeData, moduleName string) int {
	t.Helper()

	comparisons := 0
	for packagePath, litePackage := range lite.Packages {
		if !strings.HasPrefix(packagePath, moduleName) {
			continue
		}
		fullPackage := full.Packages[packagePath]
		require.NotNil(t, fullPackage, "package %s", packagePath)

		for typeName, liteType := range litePackage.NamedTypes {
			fullType := fullPackage.NamedTypes[typeName]
			require.NotNil(t, fullType, "type %s", typeName)
			comparisons += compareTypeQualification(t, liteType, fullType)
		}
		for functionName, liteFunction := range litePackage.Funcs {
			fullFunction := fullPackage.Funcs[functionName]
			require.NotNil(t, fullFunction, "function %s", functionName)
			comparisons += compareSignatureQualification(t, functionName, &liteFunction.Signature, &fullFunction.Signature)
		}
	}
	return comparisons
}

func compareTypeQualification(t *testing.T, liteType, fullType *inspector_dto.Type) int {
	t.Helper()

	comparisons := 0
	if !liteType.IsAlias {
		assert.Equal(t, fullType.TypeString, liteType.TypeString, "type %s", liteType.Name)
		assert.Equal(t, fullType.CanonicalTypeString, liteType.CanonicalTypeString, "type %s", liteType.Name)
		comparisons++
	}

	fullFields := make(map[string]*inspector_dto.Field, len(fullType.Fields))
	for _, field := range fullType.Fields {
		fullFields[field.Name] = field
	}
	for _, liteField := range liteType.Fields {
		fullField := fullFields[liteField.Name]
		require.NotNil(t, fullField, "field %s.%s", liteType.Name, liteField.Name)
		if rendersAnonymousComposite(fullField.TypeString) {
			continue
		}
		assert.Equal(t, fullField.TypeString, liteField.TypeString, "field %s.%s", liteType.Name, liteField.Name)
		assert.Equal(t, fullField.CanonicalTypeString, liteField.CanonicalTypeString, "field %s.%s", liteType.Name, liteField.Name)
		comparisons++
	}

	fullMethods := make(map[string]*inspector_dto.Method, len(fullType.Methods))
	for _, method := range fullType.Methods {
		fullMethods[method.Name] = method
	}
	for _, liteMethod := range liteType.Methods {
		fullMethod := fullMethods[liteMethod.Name]
		if fullMethod == nil {
			continue
		}
		comparisons += compareSignatureQualification(t, liteType.Name+"."+liteMethod.Name, &liteMethod.Signature, &fullMethod.Signature)
	}
	return comparisons
}

func compareSignatureQualification(t *testing.T, name string, lite, full *inspector_dto.FunctionSignature) int {
	t.Helper()

	assert.Equal(t, full.Params, lite.Params, "params of %s", name)
	assert.Equal(t, full.Results, lite.Results, "results of %s", name)
	assert.Equal(t, canonicalOrPlain(full.CanonicalParams, full.Params), canonicalOrPlain(lite.CanonicalParams, lite.Params), "canonical params of %s", name)
	assert.Equal(t, canonicalOrPlain(full.CanonicalResults, full.Results), canonicalOrPlain(lite.CanonicalResults, lite.Results), "canonical results of %s", name)
	return 1
}

func canonicalOrPlain(canonical, plain []string) []string {
	if len(canonical) == 0 {
		return plain
	}
	return canonical
}

func rendersAnonymousComposite(typeString string) bool {
	return strings.Contains(typeString, "struct{") || strings.Contains(typeString, "interface{")
}
