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
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/aot"
)

// writeTestManifest writes content as the native AOT manifest under dist and sets
// its modification time.
//
// Takes dist (string) which is the dist directory.
// Takes content (string) which is the manifest text.
// Takes modified (time.Time) which is the modification time to set.
func writeTestManifest(t *testing.T, dist, content string, modified time.Time) {
	t.Helper()
	path := filepath.Join(dist, aot.Dir, aot.ManifestName)
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	require.NoError(t, os.Chtimes(path, modified, modified))
}

func TestVerifyAOTManifest_AcceptsAFreshManifest(t *testing.T) {
	dist := t.TempDir()
	buildStart := time.Now().Add(-time.Minute)
	writeTestManifest(t, dist, `{"schema":"`+aot.SchemaV1+`","entries":[]}`, time.Now())

	assert.NoError(t, verifyAOTManifest(dist, buildStart))
}

func TestVerifyAOTManifest_RejectsUnusableManifests(t *testing.T) {
	buildStart := time.Now()
	testCases := []struct {
		write func(t *testing.T, dist string)
		want  error
		name  string
	}{
		{
			name:  "missing",
			write: func(*testing.T, string) {},
			want:  errAOTManifestMissing,
		},
		{
			name: "older than the build",
			write: func(t *testing.T, dist string) {
				t.Helper()
				writeTestManifest(t, dist, `{"schema":"`+aot.SchemaV1+`"}`, buildStart.Add(-time.Hour))
			},
			want: errAOTManifestStale,
		},
		{
			name: "not JSON",
			write: func(t *testing.T, dist string) {
				t.Helper()
				writeTestManifest(t, dist, "manifest", buildStart.Add(time.Minute))
			},
			want: errAOTManifestInvalid,
		},
		{
			name: "another schema",
			write: func(t *testing.T, dist string) {
				t.Helper()
				writeTestManifest(t, dist, `{"schema":"other/1"}`, buildStart.Add(time.Minute))
			},
			want: errAOTManifestInvalid,
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			dist := t.TempDir()
			testCase.write(t, dist)

			assert.ErrorIs(t, verifyAOTManifest(dist, buildStart), testCase.want)
		})
	}
}

func TestVerifyAOTManifest_ReportsAManifestThatCannotBeOpened(t *testing.T) {
	dist := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(dist, aot.Dir, aot.ManifestName), 0o700))

	err := verifyAOTManifest(dist, time.Now().Add(-time.Hour))

	require.Error(t, err)
	assert.NotErrorIs(t, err, errAOTManifestMissing)
}

// writeWasmManifest writes a /3 manifest listing module under dist as one WebAssembly
// entry with an imports list. alter, when set, changes the entry before it is written.
func writeWasmManifest(t *testing.T, dist string, module, imports []byte, alter func(*aot.Entry)) {
	t.Helper()
	require.NoError(t, os.WriteFile(filepath.Join(dist, "lines.wasm"), module, 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dist, "lines.wasm.imports.json"), imports, 0o600))
	entry := aot.Entry{
		Path: "lines.wasm", Kind: aot.KindWasm, MediaType: aot.MediaTypeWasm, Origin: aot.OriginApp,
		SHA256: digestHex(module), Size: len(module),
		Imports: "lines.wasm.imports.json", ImportsSHA256: digestHex(imports),
	}
	if alter != nil {
		alter(&entry)
	}
	data, err := json.Marshal(aot.Manifest{Schema: aot.Schema, Build: aot.Build{Release: "r", PikoVersion: "v"}, Entries: []aot.Entry{entry}})
	require.NoError(t, err)
	writeTestManifest(t, dist, string(data), time.Now())
}

func TestVerifyAOTManifest_AcceptsAMatchingWasmEntry(t *testing.T) {
	dist := t.TempDir()
	writeWasmManifest(t, dist, wasmHeader, []byte("[]"), nil)

	assert.NoError(t, verifyAOTManifest(dist, time.Now().Add(-time.Minute)))
}

func TestVerifyAOTManifest_AcceptsGoScriptsImportsDocument(t *testing.T) {
	dist := t.TempDir()
	writeWasmManifest(t, dist, wasmHeader, []byte(`{"version":"goscript-wasm-imports/1","imports":[]}`), nil)

	assert.NoError(t, verifyAOTManifest(dist, time.Now().Add(-time.Minute)))
}

func TestVerifyAOTManifest_RejectsUnusableWasmEntries(t *testing.T) {
	testCases := map[string]struct {
		alter   func(*aot.Entry)
		module  []byte
		imports []byte
	}{
		"altered module":    {module: wasmHeader, imports: []byte("[]"), alter: func(e *aot.Entry) { e.SHA256 = digestHex([]byte("other")) }},
		"not wasm":          {module: []byte("not a module"), imports: []byte("[]")},
		"missing module":    {module: wasmHeader, imports: []byte("[]"), alter: func(e *aot.Entry) { e.Path = "gone.wasm" }},
		"altered imports":   {module: wasmHeader, imports: []byte("[]"), alter: func(e *aot.Entry) { e.ImportsSHA256 = digestHex([]byte("{}")) }},
		"imports not array": {module: wasmHeader, imports: []byte(`{"kind":"panic"}`)},
		"imports not json":  {module: wasmHeader, imports: []byte(`not json`)},
		"missing symbols": {module: wasmHeader, imports: []byte("[]"), alter: func(e *aot.Entry) {
			e.Symbols, e.SymbolsSHA256 = "lines.wasm.symbols.json", digestHex(nil)
		}},
		"missing abi": {module: wasmHeader, imports: []byte("[]"), alter: func(e *aot.Entry) { e.ABI, e.ABISHA256 = "lines.wasm.h", digestHex(nil) }},
	}
	for name, testCase := range testCases {
		t.Run(name, func(t *testing.T) {
			dist := t.TempDir()
			writeWasmManifest(t, dist, testCase.module, testCase.imports, testCase.alter)

			assert.ErrorIs(t, verifyAOTManifest(dist, time.Now().Add(-time.Minute)), errAOTWasmInvalid)
		})
	}
}
