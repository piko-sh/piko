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
	"testing"

	"github.com/stretchr/testify/require"
	"piko.sh/json"
	"piko.sh/piko/internal/inspector/inspector_adapters"
	"piko.sh/piko/internal/inspector/inspector_dto"
)

const (
	canonicalSizeGrowthLimit = 0.10
)

func TestCanonicalTypeStringSizeGate(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping the canonical type string size gate in short mode")
	}

	entries, err := os.ReadDir("./testdata")
	require.NoError(t, err)

	var withCanonical, withoutCanonical int
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		typeData := buildFixtureTypeData(t, filepath.Join("./testdata", entry.Name()))
		if typeData == nil {
			continue
		}

		withBytes := encodedTypeDataSize(t, copyTypeData(t, typeData))
		stripped := copyTypeData(t, typeData)
		stripCanonicalTypeStrings(stripped)
		withoutBytes := encodedTypeDataSize(t, stripped)

		t.Logf("%s: %d bytes with canonical strings, %d without", entry.Name(), withBytes, withoutBytes)
		withCanonical += withBytes
		withoutCanonical += withoutBytes
	}

	require.Positive(t, withoutCanonical)
	growth := float64(withCanonical-withoutCanonical) / float64(withoutCanonical)
	t.Logf("corpus: %d bytes with canonical strings, %d without, growth %.2f%%", withCanonical, withoutCanonical, growth*100)
	require.LessOrEqual(t, growth, canonicalSizeGrowthLimit)
}

func encodedTypeDataSize(t *testing.T, typeData *inspector_dto.TypeData) int {
	t.Helper()

	encoded, err := inspector_adapters.EncodeTypeData(typeData)
	require.NoError(t, err)
	return len(encoded)
}

func buildFixtureTypeData(t *testing.T, fixturePath string) *inspector_dto.TypeData {
	ctx := t.Context()
	t.Helper()

	specBytes, err := os.ReadFile(filepath.Join(fixturePath, "testspec.json"))
	require.NoError(t, err)
	var spec TestSpec
	require.NoError(t, json.Unmarshal(specBytes, &spec))
	if spec.ShouldError {
		return nil
	}

	absSrcDir, err := filepath.Abs(filepath.Join(fixturePath, "src"))
	require.NoError(t, err)

	manager := newProjectManager(inspector_dto.Config{BaseDir: absSrcDir, ModuleName: spec.ModuleName})
	require.NoError(t, manager.Build(t.Context(), getAllGoSource(t, absSrcDir), map[string]string{}))
	typeData, err := manager.GetTypeData(ctx)
	require.NoError(t, err)
	return typeData
}

func copyTypeData(t *testing.T, typeData *inspector_dto.TypeData) *inspector_dto.TypeData {
	t.Helper()

	encoded, err := json.Marshal(typeData)
	require.NoError(t, err)
	var copied inspector_dto.TypeData
	require.NoError(t, json.Unmarshal(encoded, &copied))
	return &copied
}

func stripCanonicalTypeStrings(typeData *inspector_dto.TypeData) {
	for _, pkg := range typeData.Packages {
		for _, namedType := range pkg.NamedTypes {
			namedType.CanonicalTypeString = namedType.TypeString
			namedType.CanonicalUnderlyingTypeString = namedType.UnderlyingTypeString
			for _, field := range namedType.Fields {
				field.CanonicalTypeString = field.TypeString
				stripCanonicalParts(field.CompositeParts)
			}
			for _, method := range namedType.Methods {
				stripCanonicalSignature(&method.Signature)
			}
		}
		for _, function := range pkg.Funcs {
			stripCanonicalSignature(&function.Signature)
		}
		for _, variable := range pkg.Variables {
			variable.CanonicalTypeString = variable.TypeString
			stripCanonicalParts(variable.CompositeParts)
		}
	}
}

func stripCanonicalSignature(signature *inspector_dto.FunctionSignature) {
	signature.CanonicalParams = signature.Params
	signature.CanonicalResults = signature.Results
}

func stripCanonicalParts(parts []*inspector_dto.CompositePart) {
	for _, part := range parts {
		part.CanonicalTypeString = part.TypeString
		stripCanonicalParts(part.CompositeParts)
	}
}
