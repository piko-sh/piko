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

package cli

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/gsclient"
)

func TestRunInspect_GoScriptCatalogue(t *testing.T) {
	store, err := gsclient.OpenStore(filepath.Join(t.TempDir(), "gs"))
	require.NoError(t, err)
	require.NoError(t, store.Record(gsclient.Entry{
		SourcePath: "components/gs-counter.pkc", Tag: "gs-counter", Kind: "component",
		Generation: strings.Repeat("a", 64), Target: "wasm-browser", UsesWasm: true,
		Diagnostics: []string{"12:3: warning flow.x: example"},
	}))

	var stdout, stderr bytes.Buffer
	code := RunInspectWithIO(t.Context(), []string{filepath.Join(store.Root(), gsclient.CatalogueFileName)}, &stdout, &stderr)

	require.Equal(t, 0, code, stderr.String())
	assert.Contains(t, stdout.String(), `"scripts": 1`)
	assert.Contains(t, stdout.String(), `"target": "wasm-browser"`)
	assert.Contains(t, stdout.String(), "flow.x")
}
