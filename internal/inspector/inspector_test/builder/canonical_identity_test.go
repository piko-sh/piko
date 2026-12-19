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

package builder_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/inspector/inspector_domain"
	"piko.sh/piko/internal/inspector/inspector_dto"
	"piko.sh/piko/internal/typefacts"
)

func TestCanonicalIdentity_AliasedInterfaceImplementation(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping canonical identity fixture builds in short mode")
	}

	const module = "testcase_71_canonical_aliased_interface_implementation"
	typeData := buildFixtureTypeData(t, filepath.Join("testdata", "71_canonical_aliased_interface_implementation"))
	require.NotNil(t, typeData)

	implementors := inspector_domain.NewImplementationIndex(typeData).FindImplementations(module+"/store", "Store")
	assert.Equal(t, []string{module + "/impl.Memory"}, implementorNames(implementors))
}

func TestCanonicalIdentity_SameNamePackagesDoNotCollide(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping canonical identity fixture builds in short mode")
	}

	const module = "testcase_72_canonical_same_name_packages"
	typeData := buildFixtureTypeData(t, filepath.Join("testdata", "72_canonical_same_name_packages"))
	require.NotNil(t, typeData)

	implementors := inspector_domain.NewImplementationIndex(typeData).FindImplementations(module+"/store", "Store")
	assert.Empty(t, implementorNames(implementors))
}

func TestCanonicalIdentity_ReturnTypePathsAgreeWithAliasResolution(t *testing.T) {
	ctx := t.Context()
	if testing.Short() {
		t.Skip("skipping the canonical identity cross-check in short mode")
	}

	entries, err := os.ReadDir("./testdata")
	require.NoError(t, err)

	var compared, corrected, resolvedOnlyCanonically int
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		typeData := buildFixtureTypeData(t, filepath.Join("./testdata", entry.Name()))
		if typeData == nil {
			continue
		}
		querier := inspector_domain.NewTypeQuerier(nil, typeData, inspector_dto.Config{})
		for _, check := range returnTypeChecks(typeData) {
			legacy := querier.ResolvePackageAlias(ctx, check.alias, check.packagePath, check.filePath)
			paths, ok := typefacts.QualifierPaths(check.plain, check.canonical)
			require.True(t, ok, "%s: %s and %s do not align", entry.Name(), check.plain, check.canonical)
			canonical := paths[check.alias]
			if legacy == "" {
				if canonical != "" {
					resolvedOnlyCanonically++
				}
				continue
			}
			compared++
			if legacy == canonical {
				continue
			}
			corrected++
			assert.True(t, declares(typeData, canonical, check.name), "%s: canonical %s does not declare %s", entry.Name(), canonical, check.name)
			assert.NotContains(t, typeData.Packages[check.packagePath].FileImports[check.filePath], check.alias,
				"%s: %s is imported by %s, so alias resolution must agree", entry.Name(), check.alias, check.filePath)
			t.Logf("%s: %s in %s resolved to %q by alias, %q canonically", entry.Name(), check.plain, filepath.Base(check.filePath), legacy, canonical)
		}
	}
	t.Logf("compared %d return types, %d corrected; %d resolved only through canonical identity", compared, corrected, resolvedOnlyCanonically)
	require.Positive(t, compared)
}

func declares(typeData *inspector_dto.TypeData, packagePath, typeName string) bool {
	pkg, found := typeData.Packages[packagePath]
	if !found || pkg == nil {
		return false
	}
	_, declared := pkg.NamedTypes[typeName]
	return declared
}

type returnTypeCheck struct {
	alias       string
	name        string
	plain       string
	canonical   string
	packagePath string
	filePath    string
}

func returnTypeChecks(typeData *inspector_dto.TypeData) []returnTypeCheck {
	var checks []returnTypeCheck
	for packagePath, pkg := range typeData.Packages {
		if len(pkg.FileImports) == 0 {
			continue
		}
		for _, function := range pkg.Funcs {
			checks = appendReturnTypeCheck(checks, function.Signature, packagePath, function.DefinitionFilePath)
		}
		for _, namedType := range pkg.NamedTypes {
			for _, method := range namedType.Methods {
				checks = appendReturnTypeCheck(checks, method.Signature, method.DeclaringPackagePath, method.DefinitionFilePath)
			}
		}
	}
	return checks
}

func appendReturnTypeCheck(checks []returnTypeCheck, signature inspector_dto.FunctionSignature, packagePath, filePath string) []returnTypeCheck {
	if len(signature.Results) == 0 || len(signature.CanonicalResults) != len(signature.Results) || filePath == "" {
		return checks
	}
	plain := signature.Results[0]
	qualified := strings.TrimPrefix(plain, "*")
	alias, name, found := strings.Cut(qualified, ".")
	if !found || alias == "" || strings.ContainsAny(alias, "[]()*{} ") || strings.ContainsAny(name, "[]()*{} .") {
		return checks
	}
	return append(checks, returnTypeCheck{
		alias:       alias,
		name:        name,
		plain:       plain,
		canonical:   signature.CanonicalResults[0],
		packagePath: packagePath,
		filePath:    filePath,
	})
}

func implementorNames(implementors []inspector_domain.ImplementorInfo) []string {
	names := make([]string, 0, len(implementors))
	for _, implementor := range implementors {
		names = append(names, implementor.PackagePath+"."+implementor.TypeName)
	}
	return names
}
