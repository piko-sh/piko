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
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/clientscript"
	"piko.sh/piko/internal/gsclient"
	"piko.sh/piko/internal/sfcparser"
)

// stubGoScript stands in for the goscript backend, which lives in the piko.sh/piko/gs
// module: it binds a page script the way the backend does, against a fixed product, so
// the page pipeline's handling of lang="gs" is pinned without linking the compiler. The
// backend's own output is covered in piko.sh/piko/gs/goscriptc.
func stubGoScript(_ context.Context, request *clientscript.Request) (*clientscript.Result, error) {
	descriptor, err := gsclient.Describe(request.Content, request.Kind == clientscript.KindComponent)
	if err != nil {
		return &clientscript.Result{Diagnostics: []clientscript.Diagnostic{{
			Severity: clientscript.SeverityError, Code: "gs.component", Message: err.Error(),
			Line: request.ContentLocation.Line, Column: request.ContentLocation.Column,
		}}}, nil
	}
	generation := strings.Repeat("0", 64)
	info := gsclient.ShimInfo{
		SourcePath: request.SourcePath, Generation: generation, Target: string(clientscript.TargetJS),
		Package: "piko.sh/app/pages/main", EntryURL: gsclient.EntryURL(generation, "products/main/packages/piko.sh/app/pages/main/index.mjs"),
	}
	return &clientscript.Result{Script: gsclient.PageShim(descriptor, info)}, nil
}

// TestGeneratorService_GoScriptPages runs the golden cases under goscript/testdata, whose
// pages hold <script lang="gs">, with a stand-in for the goscript backend registered for
// the run. A product URL's generation changes with the compiler, so goldens hold a
// placeholder.
func TestGeneratorService_GoScriptPages(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping generator integration tests in short mode")
	}
	clientscript.Default().Register(sfcparser.LangGS, clientscript.CompilerFunc(stubGoScript))
	t.Cleanup(func() { clientscript.Default().Unregister(sfcparser.LangGS) })
	resetGoldenCaches()

	directory := filepath.Join("goscript", "testdata")
	entries, err := os.ReadDir(directory)
	require.NoError(t, err)
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		tc := testCase{Name: entry.Name(), Path: filepath.Join(directory, entry.Name())}
		t.Run(tc.Name, func(t *testing.T) {
			runTestCase(t, tc)
			script, err := os.ReadFile(filepath.Join(tc.Path, "golden", "pk-js", "pages", "main.js"))
			require.NoError(t, err)
			require.Contains(t, string(script), "/_piko/gs/<generation>/")
			require.Contains(t, string(script), "export async function handleClick")
			require.Contains(t, string(script), "export async function rename")
		})
	}
}

// goscriptGeneration matches the generation in a GoScript product URL.
var goscriptGeneration = regexp.MustCompile(`/_piko/gs/[0-9a-f]{64}/`)

// normaliseGoScriptGeneration replaces product generations with a placeholder.
func normaliseGoScriptGeneration(content string) string {
	if !strings.Contains(content, "/_piko/gs/") {
		return content
	}
	return goscriptGeneration.ReplaceAllString(content, "/_piko/gs/<generation>/")
}
