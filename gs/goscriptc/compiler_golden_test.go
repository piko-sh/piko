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

package goscriptc_test

import (
	"flag"
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/gs/goscriptc"
	"piko.sh/piko/internal/clientscript"
	"piko.sh/piko/internal/compiler/compiler_domain"
	"piko.sh/piko/internal/daemon/daemon_frontend"
	"piko.sh/piko/internal/gsclient"
	"piko.sh/piko/internal/sfcparser"
)

// update rewrites the golden files.
var update = flag.Bool("update", false, "update golden files")

// generationPattern matches a goscript generation, which changes with the compiler.
var generationPattern = regexp.MustCompile(`[0-9a-f]{64}`)

// newGoScriptRegistry returns a registry with the goscript backend over a temporary
// store.
func newGoScriptRegistry(t *testing.T) (*clientscript.Registry, *gsclient.Store) {
	t.Helper()
	store, err := gsclient.OpenStore(filepath.Join(t.TempDir(), "gs"))
	require.NoError(t, err)
	backend, err := goscriptc.New(goscriptc.Options{Store: store})
	require.NoError(t, err)
	t.Cleanup(func() { _ = backend.Close() })
	registry := clientscript.NewRegistry()
	registry.Register(sfcparser.LangGS, backend)
	return registry, store
}

func TestCompileSFC_GoScriptGoldenFiles(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping GoScript compiler golden file tests in short mode")
	}
	registry, store := newGoScriptRegistry(t)
	entries, err := os.ReadDir("testdata")
	require.NoError(t, err)
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		t.Run(entry.Name(), func(t *testing.T) {
			directory := filepath.Join("testdata", entry.Name())
			source, err := os.ReadFile(filepath.Join(directory, "component.pkc"))
			require.NoError(t, err)
			compiler := compiler_domain.NewSFCCompiler("", nil, compiler_domain.WithSFCClientScripts(registry))
			artefact, err := compiler.CompileSFC(t.Context(), filepath.Join(directory, "component.pkc"), source)
			require.NoError(t, err)
			for _, diagnostic := range artefact.Diagnostics {
				assert.NotEqual(t, "error", diagnostic.Severity, "%+v", diagnostic)
			}
			require.NotNil(t, artefact.ClientScriptProduct)
			product := artefact.ClientScriptProduct
			assert.True(t, store.Has(product.Generation))
			entryFile := generationPattern.ReplaceAllString(product.EntryURL, "")
			assert.Contains(t, entryFile, "/packages/")
			actual := daemon_frontend.StripRuntimeVersion(artefact.Files[artefact.BaseJSPath])
			actual = generationPattern.ReplaceAllString(actual, "<generation>")
			goldenPath := filepath.Join(directory, "golden.js")
			if *update {
				require.NoError(t, os.WriteFile(goldenPath, []byte(actual), 0o644))
				return
			}
			expected, err := os.ReadFile(goldenPath)
			require.NoError(t, err)
			assert.Equal(t, string(expected), actual)
		})
	}
}

func TestCompileSFC_GoScriptDiagnosticsUseComponentLines(t *testing.T) {
	registry, _ := newGoScriptRegistry(t)
	source := "<template name=\"gs-broken\"><p p-text=\"state.count\"></p></template>\n\n<script lang=\"gs\">\npackage broken\n\nimport \"piko.sh/pkc\"\n\ntype State struct{ Count int32 }\n\ntype B struct{ ctx pkc.Context }\n\nfunc Create(ctx pkc.Context) *B { return &B{ctx: ctx} }\n\nfunc (b *B) State() State { return State{Count: \"x\"} }\n</script>\n"
	compiler := compiler_domain.NewSFCCompiler("", nil, compiler_domain.WithSFCClientScripts(registry))
	artefact, err := compiler.CompileSFC(t.Context(), "components/gs-broken.pkc", []byte(source))
	require.NoError(t, err)
	var found bool
	for _, diagnostic := range artefact.Diagnostics {
		if diagnostic.Severity == "error" {
			found = true
			assert.Equal(t, 14, diagnostic.Line, "%+v", diagnostic)
			assert.Positive(t, diagnostic.Column)
		}
	}
	assert.True(t, found, "%+v", artefact.Diagnostics)
	assert.Nil(t, artefact.ClientScriptProduct)
}

func TestCompileSFC_GoScriptWithoutBackendIsAnError(t *testing.T) {
	source := "<template name=\"gs-off\"><p></p></template>\n<script lang=\"gs\">\npackage off\n</script>\n"
	compiler := compiler_domain.NewSFCCompiler("", nil, compiler_domain.WithSFCClientScripts(clientscript.NewRegistry()))
	artefact, err := compiler.CompileSFC(t.Context(), "gs-off.pkc", []byte(source))
	require.NoError(t, err)
	require.NotEmpty(t, artefact.Diagnostics)
	assert.Equal(t, "error", artefact.Diagnostics[0].Severity)
	assert.Contains(t, artefact.Diagnostics[0].Message, "clientscript.unavailable")
}
