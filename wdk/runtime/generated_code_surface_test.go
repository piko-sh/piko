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

package runtime_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/apitest"
)

const (
	generatorGoldenCorpus = "../../internal/generator/generator_test/generator/testdata"
)

var (
	generatedRuntimeReference = regexp.MustCompile(`\bpikoruntime\.([A-Z][A-Za-z0-9_]*)`)
)

func TestGeneratedCodeRuntimeSurface(t *testing.T) {
	used := runtimeNamesUsedByGeneratedCode(t)
	require.NotEmpty(t, used, "the generator golden corpus must reference wdk/runtime")

	apitest.CheckPackageSurface(t, "piko.sh/piko/wdk/runtime", func(name string) bool {
		_, ok := used[name]
		return ok
	}, filepath.Join("testdata", "generated_code_surface.golden"))
}

func runtimeNamesUsedByGeneratedCode(t *testing.T) map[string]struct{} {
	t.Helper()
	used := make(map[string]struct{})
	err := filepath.WalkDir(generatorGoldenCorpus, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() || entry.Name() != "golden.go" {
			return nil
		}
		content, readErr := os.ReadFile(path)
		if readErr != nil {
			return readErr
		}
		for _, match := range generatedRuntimeReference.FindAllSubmatch(content, -1) {
			used[string(match[1])] = struct{}{}
		}
		return nil
	})
	require.NoError(t, err)
	return used
}
