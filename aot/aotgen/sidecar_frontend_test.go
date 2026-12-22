//go:build frontend

// SPDX-License-Identifier: Apache-2.0

package aotgen

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/generator/generator_domain"
)

// Both producers describe the same generated script. The JavaScript type checker
// can also infer which record a property access belongs to.
func TestGoAndFrameworkSidecars(t *testing.T) {
	source, err := os.ReadFile("testdata/point.ts")
	require.NoError(t, err)
	tmp := t.TempDir()
	result, err := generator_domain.NewJSTranspiler().Transpile(captureContext(t), string(source), generator_domain.TranspileOptions{Filename: "point.ts"})
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(tmp, "point.ts"), source, 0600))
	bundle := filepath.Join(tmp, "point.js")
	require.NoError(t, os.WriteFile(bundle, []byte(result.Code), 0600))
	require.NoError(t, os.WriteFile(bundle+".map", []byte(result.SourceMap), 0600))
	output, err := exec.CommandContext(t.Context(), "node", "../../frontend/scripts/aot-types.cjs", tmp, bundle).CombinedOutput()
	require.NoError(t, err, "%s", output)
	js, err := os.ReadFile(bundle + ".aot-types")
	require.NoError(t, err)
	for producer, got := range map[string]string{"go": result.AOTTypes, "js": string(js)} {
		want, err := os.ReadFile("testdata/point." + producer + ".aot-types")
		require.NoError(t, err)
		require.Equal(t, string(want), got, producer)
	}
}
