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

package generator_test

import (
	"os"
	"path/filepath"
	"testing"

	"piko.sh/goastutil"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/collection/collection_domain"
	"piko.sh/piko/internal/compiler/compiler_domain"
	"piko.sh/piko/internal/generator/generator_helpers"
	"piko.sh/piko/internal/render/render_domain"
)

func TestGeneratorService_Integration(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping generator integration tests in short mode")
	}
	resetGoldenCaches()

	for _, tc := range goldenTestCases(t) {
		t.Run(tc.Name, func(t *testing.T) {
			runTestCase(t, tc)
		})
	}
}

func resetGoldenCaches() {
	goastutil.ResetDynamicCaches()
	ast_domain.ClearExpressionCache()
	ast_domain.ClearSelectorCache()
	ast_domain.ResetAllPools()
	compiler_domain.ClearIdentifierRegistry()
	compiler_domain.ClearBindingRegistry()
	compiler_domain.ClearLocRefRegistry()
	collection_domain.ResetStaticCollectionRegistry()
	collection_domain.ResetRuntimeProviderRegistry()
	collection_domain.ResetHybridRegistry()
	generator_helpers.ClearModulePathCaches()
	render_domain.ClearHTMLLinksCache()
}

func goldenTestCases(t *testing.T) []testCase {
	t.Helper()
	testdataRoot := "./testdata"
	entries, err := os.ReadDir(testdataRoot)
	if err != nil {
		t.Fatalf("Critical test setup error: Failed to read testdata directory: %v", err)
	}

	cases := make([]testCase, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		casePath := filepath.Join(testdataRoot, entry.Name())
		if _, statErr := os.Stat(filepath.Join(casePath, "src")); os.IsNotExist(statErr) {
			continue
		}
		cases = append(cases, testCase{Name: entry.Name(), Path: casePath})
	}
	return cases
}
