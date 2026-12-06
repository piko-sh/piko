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
	"bytes"
	"go/format"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/daemon/daemon_frontend"
)

func TestGeneratorService_PlaygroundPolicyGoldens(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping the playground policy golden lane in short mode")
	}
	resetGoldenCaches()

	for _, tc := range goldenTestCases(t) {
		t.Run(tc.Name, func(t *testing.T) {
			runPlaygroundPolicyCase(t, tc)
		})
	}
}

func runPlaygroundPolicyCase(t *testing.T, tc testCase) {
	t.Helper()
	spec := loadTestSpec(t, tc)
	stack := newGoldenStack(t, filepath.Join(tc.Path, "src"), spec, playgroundGoldenPolicy())

	staged, err := stack.generatorService.GenerateProject(t.Context(), stack.entryPoints)
	artefacts, _ := stagedOutput(staged)
	if spec.ShouldError {
		require.Error(t, err, "the playground policy must reject what the production policy rejects")
		return
	}
	require.NoError(t, err)

	differs := false
	for _, artefact := range artefacts {
		component := artefact.Component
		if component == nil {
			continue
		}
		formatted, fmtErr := format.Source(artefact.Content)
		require.NoError(t, fmtErr, "gofmt of the playground output for %s", component.HashedName)
		formatted = []byte(daemon_frontend.StripRuntimeVersion(string(formatted)))

		productionPath := getGoldenGoPath(t, tc.Path, component.HashedName, component.IsPage)
		playgroundPath := playgroundGoldenPath(t, tc.Path, productionPath)
		if assertPlaygroundGolden(t, productionPath, playgroundPath, formatted) {
			differs = true
		}
	}
	if differs {
		verifyGeneratedCodeBuilds(t, tc, artefacts, stack.absSrcDir, stack.actionGenerator)
	}
}

func playgroundGoldenPath(t *testing.T, testCasePath, productionPath string) string {
	t.Helper()
	relative, err := filepath.Rel(filepath.Join(testCasePath, "golden"), productionPath)
	require.NoError(t, err)
	return filepath.Join(testCasePath, playgroundGoldenDir, relative)
}

func assertPlaygroundGolden(t *testing.T, productionPath, playgroundPath string, actual []byte) bool {
	t.Helper()
	production, err := os.ReadFile(productionPath)
	require.NoError(t, err, "the playground lane compares against the production golden %s", productionPath)
	differs := !bytes.Equal(production, actual)

	if *updateGoldenFiles {
		if differs {
			require.NoError(t, os.MkdirAll(filepath.Dir(playgroundPath), 0755))
			require.NoError(t, os.WriteFile(playgroundPath, actual, 0644))
		} else {
			require.NoError(t, removeIfExists(playgroundPath))
		}
	}

	expected, readErr := os.ReadFile(playgroundPath)
	if os.IsNotExist(readErr) {
		require.False(t, differs, "playground output differs from the production golden but %s is missing; run with -update", playgroundPath)
		return false
	}
	require.NoError(t, readErr)
	require.True(t, differs, "%s matches the production golden and is stale; run with -update", playgroundPath)
	if !bytes.Equal(expected, actual) {
		t.Logf("--- EXPECTED (%s) ---\n%s\n--- ACTUAL ---\n%s\n", playgroundPath, expected, actual)
		require.Fail(t, "playground golden mismatch: "+playgroundPath+". Run with -update if this change is intentional.")
	}
	return true
}

func removeIfExists(path string) error {
	err := os.Remove(path)
	if err == nil || os.IsNotExist(err) {
		return nil
	}
	return err
}
