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

package aotmanifest

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/aot"
	"piko.sh/piko/aot/aotgen/internal/aottypes"
	"piko.sh/piko/aot/aotgen/internal/sourcedebug"
	"piko.sh/piko/internal/buildcapture"
	"piko.sh/piko/internal/registry/registry_domain"
	"piko.sh/piko/internal/registry/registry_dto"
	"piko.sh/safedisk"
)

func testBuild() aot.Build { return aot.Build{Release: "test-release", PikoVersion: "test-version"} }

// openSandbox opens a read-write sandbox at directory, closed when the test ends.
//
// Takes directory (string) which is the sandbox root.
//
// Returns safedisk.Sandbox which is the sandbox.
func openSandbox(t *testing.T, directory string) safedisk.Sandbox {
	t.Helper()
	sandbox, err := safedisk.NewSandbox(directory, safedisk.ModeReadWrite)
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, sandbox.Close()) })
	return sandbox
}

// readManifest reads dist/aot/manifest.json.
//
// Takes dist (string) which is the dist directory.
//
// Returns Manifest which is the decoded manifest.
func readManifest(t *testing.T, dist string) Manifest {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dist, Dir, ManifestName))
	require.NoError(t, err)
	manifest, err := aot.Decode(bytes.NewReader(raw), aot.Limits{})
	require.NoError(t, err)
	return manifest
}

// appEntries returns the manifest's app entries.
//
// Takes manifest (Manifest) which is the manifest.
//
// Returns []Entry which holds the app entries.
func appEntries(manifest Manifest) []Entry {
	var apps []Entry
	for _, entry := range manifest.Entries {
		if entry.Origin == OriginApp {
			apps = append(apps, entry)
		}
	}
	return apps
}

func TestWrite_ListsScriptsWithTheirHashesAndRefreshesOnEachRun(t *testing.T) {
	dist := t.TempDir()
	script := filepath.Join(dist, "page.js")
	require.NoError(t, os.WriteFile(script, []byte("export const answer = 1;"), 0o600))
	require.NoError(t, Write(t.Context(), Options{Build: testBuild(), Dist: openSandbox(t, dist)}))
	require.NoError(t, os.Remove(script))
	require.NoError(t, os.WriteFile(filepath.Join(dist, "new.js"), []byte("export const answer = 2;"), 0o600))

	require.NoError(t, Write(t.Context(), Options{Build: testBuild(), Dist: openSandbox(t, dist)}))

	manifest := readManifest(t, dist)
	assert.Equal(t, Schema, manifest.Schema)
	assert.Equal(t, testBuild(), manifest.Build)

	for _, entry := range manifest.Entries {
		data, err := os.ReadFile(filepath.Join(dist, filepath.FromSlash(entry.Path)))
		require.NoError(t, err)
		assert.Equal(t, digest(data), entry.SHA256)
		assert.Equal(t, len(data), entry.Size)
	}
	apps := appEntries(manifest)
	require.Len(t, apps, 1)
	assert.Equal(t, "new.js", apps[0].Path)
}

func TestWrite_CopiesTheFrameworkWithItsSidecars(t *testing.T) {
	dist := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(dist, "pk"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dist, "pk", "page.mjs"), []byte("export const a = 1;\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dist, "style.css"), []byte("a{}"), 0o600))
	stale := filepath.Join(dist, Dir, frameworkDirectory, "stale.js")
	require.NoError(t, os.MkdirAll(filepath.Dir(stale), 0o700))
	require.NoError(t, os.WriteFile(stale, []byte("old"), 0o600))

	require.NoError(t, Write(t.Context(), Options{Build: testBuild(), Dist: openSandbox(t, dist)}))

	manifest := readManifest(t, dist)
	frameworks := 0
	for _, entry := range manifest.Entries {
		if entry.Origin == OriginFramework {
			frameworks++
			assert.NotEmpty(t, entry.ServedURL)
			assert.NotEmpty(t, entry.ImmutableURL)
			assert.NotEmpty(t, entry.Variant)
			assert.NotEmpty(t, entry.Integrity)
			if entry.Types != "" {
				data, err := os.ReadFile(filepath.Join(dist, entry.Types))
				require.NoError(t, err)
				assert.Equal(t, digest(data), entry.TypesSHA256)
			}
			assert.FileExists(t, filepath.Join(dist, filepath.FromSlash(entry.Path)))
		}
	}
	assert.Positive(t, frameworks)
	assert.NoFileExists(t, stale, "earlier framework copies are removed")
	apps := appEntries(manifest)
	require.Len(t, apps, 1)
	assert.Equal(t, "pk/page.mjs", apps[0].Path)
	core, err := os.ReadFile(filepath.Join(dist, Dir, frameworkDirectory, "ppframework.core.es.js"+aottypes.Suffix))
	require.NoError(t, err)
	assert.Contains(t, string(core), "fn ")
	info, err := os.Stat(filepath.Join(dist, Dir, ManifestName))
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(outputFilePermission), info.Mode().Perm())
}

func TestWrite_PairsSiblingMapsWithTheirScripts(t *testing.T) {
	dist := t.TempDir()
	sourceMap := []byte(`{"version":3,"sources":["source.ts"],"mappings":"AAAA"}`)
	require.NoError(t, os.WriteFile(filepath.Join(dist, "page.js"), []byte("export const a=1;"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dist, "page.js.map"), sourceMap, 0o600))

	require.NoError(t, Write(t.Context(), Options{Build: testBuild(), Dist: openSandbox(t, dist)}))

	apps := appEntries(readManifest(t, dist))
	require.Len(t, apps, 1)
	assert.Equal(t, "page.js.map", apps[0].SourceMap)
	assert.Equal(t, digest(sourceMap), apps[0].SourceMapSHA256)
}

func TestWrite_IncludesMapsFromTheSourceMapStore(t *testing.T) {
	dist, store := t.TempDir(), t.TempDir()
	code := "export const x = 1;"
	require.NoError(t, sourcedebug.Write(sourcedebug.WithDirectory(t.Context(), store), code, `{"version":3,"sources":["widget.pkc"],"mappings":"AAAA"}`))
	require.NoError(t, os.WriteFile(filepath.Join(dist, "app.js"), []byte(code), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dist, "other.js"), []byte("let other;"), 0o600))

	require.NoError(t, Write(t.Context(), Options{Build: testBuild(), Dist: openSandbox(t, dist), SourceMaps: openSandbox(t, store)}))

	apps := appEntries(readManifest(t, dist))
	require.Len(t, apps, 2)
	assert.Equal(t, "app.js", apps[0].Path)
	assert.NotEmpty(t, apps[0].SourceMap)
	assert.Empty(t, apps[0].SourceMapReason)
	data, err := os.ReadFile(filepath.Join(dist, apps[0].SourceMap))
	require.NoError(t, err)
	assert.Equal(t, digest(data), apps[0].SourceMapSHA256)
	assert.Equal(t, sourcedebug.ReasonNotGenerated, apps[1].SourceMapReason)
}

func TestWrite_CopiesStoredTypeSidecarsByScriptHash(t *testing.T) {
	dist, store := t.TempDir(), t.TempDir()
	code := "export function add(a, b) { return a + b; }"
	sidecar := "fn 1 1 1 40 nn\n"
	require.NoError(t, sourcedebug.WriteTypes(sourcedebug.WithDirectory(t.Context(), store), code, sidecar))
	require.NoError(t, os.WriteFile(filepath.Join(dist, "app.js"), []byte(code), 0o600))
	stale := filepath.Join(dist, Dir, TypesDirectory, "stale"+aottypes.Suffix)
	require.NoError(t, os.MkdirAll(filepath.Dir(stale), 0o700))
	require.NoError(t, os.WriteFile(stale, []byte("old"), 0o600))

	require.NoError(t, Write(t.Context(), Options{Build: testBuild(), Dist: openSandbox(t, dist), SourceMaps: openSandbox(t, store)}))

	data, err := os.ReadFile(filepath.Join(dist, Dir, TypesDirectory, digest([]byte(code))+aottypes.Suffix))
	require.NoError(t, err)
	assert.Equal(t, sidecar, string(data))
	assert.NoFileExists(t, stale)
}

func TestWrite_AnUnreadableTypeSidecarIsLeftOut(t *testing.T) {
	dist, store := t.TempDir(), t.TempDir()
	code := "let a;"
	hash := digest([]byte(code))
	require.NoError(t, os.MkdirAll(filepath.Join(store, hash, "types-v1"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dist, "app.js"), []byte(code), 0o600))

	require.NoError(t, Write(t.Context(), Options{Build: testBuild(), Dist: openSandbox(t, dist), SourceMaps: openSandbox(t, store)}))

	assert.NoFileExists(t, filepath.Join(dist, Dir, TypesDirectory, hash+aottypes.Suffix))
	require.Len(t, appEntries(readManifest(t, dist)), 1)
}

func TestWrite_ACorruptStoreBecomesAReasonNotAFailure(t *testing.T) {
	dist := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dist, "app.js"), []byte("let a;"), 0o600))
	store := safedisk.NewMockSandbox("/store", safedisk.ModeReadOnly)
	store.ReadDirErr = errors.New("store failure")

	require.NoError(t, Write(t.Context(), Options{Build: testBuild(), Dist: openSandbox(t, dist), SourceMaps: store}))

	apps := appEntries(readManifest(t, dist))
	require.Len(t, apps, 1)
	assert.Contains(t, apps[0].SourceMapReason, "store failure")
	assert.Empty(t, apps[0].SourceMap)
}

func TestWrite_SkipsSymbolicLinks(t *testing.T) {
	dist, outside := t.TempDir(), t.TempDir()
	secret := filepath.Join(outside, "secret.js")
	require.NoError(t, os.WriteFile(secret, []byte("secret"), 0o600))
	require.NoError(t, os.Symlink(secret, filepath.Join(dist, "linked.js")))

	require.NoError(t, Write(t.Context(), Options{Build: testBuild(), Dist: openSandbox(t, dist)}))

	assert.Empty(t, appEntries(readManifest(t, dist)))
}

func TestWrite_RefusesAScriptOverTheSizeLimit(t *testing.T) {
	dist := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dist, "big.js"), []byte(strings.Repeat("x", 64)), 0o600))

	err := Write(t.Context(), Options{Build: testBuild(), Dist: openSandbox(t, dist), MaximumScriptBytes: 16})

	assert.ErrorIs(t, err, safedisk.ErrFileExceedsLimit)
}

func TestWrite_ReportsFailures(t *testing.T) {
	testCases := []struct {
		configure func(store *safedisk.MockSandbox)
		name      string
		want      string
	}{
		{name: "clearing fails", configure: func(store *safedisk.MockSandbox) { store.RemoveAllErr = errors.New("remove failure") }, want: "remove failure"},
		{name: "walking fails", configure: func(store *safedisk.MockSandbox) { store.WalkDirErr = errors.New("walk failure") }, want: "walk failure"},
		{name: "creating directories fails", configure: func(store *safedisk.MockSandbox) { store.MkdirAllErr = errors.New("mkdir failure") }, want: "mkdir failure"},
		{name: "writing fails", configure: func(store *safedisk.MockSandbox) { store.WriteFileAtomicErr = errors.New("write failure") }, want: "write failure"},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			dist := safedisk.NewMockSandbox("/dist", safedisk.ModeReadWrite)
			testCase.configure(dist)

			err := Write(t.Context(), Options{Build: testBuild(), Dist: dist})

			assert.ErrorContains(t, err, testCase.want)
		})
	}
}

func TestWrite_RequiresADistDirectory(t *testing.T) {
	assert.Error(t, Write(t.Context(), Options{}))
}

func TestWrite_StopsWhenTheContextEnds(t *testing.T) {
	dist := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dist, "app.js"), []byte("let a;"), 0o600))
	ctx, cancel := context.WithCancelCause(t.Context())
	cancel(errors.New("stopped"))

	err := Write(ctx, Options{Build: testBuild(), Dist: openSandbox(t, dist)})

	assert.ErrorContains(t, err, "stopped")
}

func TestWriter_AddAppReportsAnUnreadableSiblingMap(t *testing.T) {
	dist := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dist, "page.js"), []byte("let a;"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dist, "page.js.map"), []byte(strings.Repeat("x", 64)), 0o600))
	state := &writer{dist: openSandbox(t, dist), maximumBytes: 16}

	assert.ErrorIs(t, state.addApp(t.Context(), "page.js"), safedisk.ErrFileExceedsLimit)
}

func TestWriteRecordsActiveAndRetainedAssetURLs(t *testing.T) {
	dist := t.TempDir()
	files := openSandbox(t, dist)
	const base = "embed/piko/blobs/"
	require.NoError(t, files.MkdirAll(base+"generated", 0700))
	asset := &registry_dto.ArtefactMeta{ID: "widgets/chart.js", Status: registry_dto.VariantStatusReady}
	for _, release := range []string{"older", testBuild().Release} {
		key := "generated/" + release + ".js"
		data := []byte("export default " + strconv.Quote(release))
		require.NoError(t, os.WriteFile(filepath.Join(dist, base, key), data, 0600))
		asset.ActualVariants = append(asset.ActualVariants, registry_dto.Variant{
			VariantID: "compiled_js", BuildRelease: release, Producer: registry_dto.ProducerBuild,
			Status: registry_dto.VariantStatusReady, StorageKey: key, ContentHash: digest(data)})
	}
	registry := &registry_domain.MockRegistryService{
		FindArtefactByVariantStorageKeyFunc: func(_ context.Context, key string) (*registry_dto.ArtefactMeta, error) {
			if asset.SelectVariantByStorageKey(key) == nil {
				return nil, registry_domain.ErrArtefactNotFound
			}
			return asset, nil
		},
	}
	opts := Options{Dist: files, Build: testBuild(), LookupAsset: registry.FindArtefactByVariantStorageKey, AssetPrefix: "/custom/assets", DistPrefix: "/custom/dist"}
	require.NoError(t, Write(t.Context(), opts))
	manifest := readManifest(t, dist)
	for _, entry := range manifest.Entries {
		if entry.Origin == OriginFramework {
			require.True(t, strings.HasPrefix(entry.ImmutableURL, "/custom/dist/"))
			continue
		}
		require.Equal(t, "compiled_js", entry.Variant)
		key := strings.TrimPrefix(entry.Path, base)
		require.Equal(t, "/custom/assets/"+key, entry.ImmutableURL)
		if key == "generated/older.js" {
			require.Empty(t, entry.ServedURL)
		} else {
			require.Equal(t, "/custom/assets/widgets/chart.js?v=compiled_js", entry.ServedURL)
		}
	}
	asset.ActualVariants[0].ContentHash = digest([]byte("replaced"))
	require.ErrorContains(t, Write(t.Context(), opts), "disagrees with its asset registry")
}

// testWasmModule is the smallest valid WebAssembly module: the magic number and
// version 1.
var testWasmModule = []byte{0x00, 'a', 's', 'm', 0x01, 0x00, 0x00, 0x00}

func TestWrite_ListsWasmModulesWithSiblingSidecars(t *testing.T) {
	dist := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dist, "lines.wasm"), testWasmModule, 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dist, "lines.wasm"+aot.WasmABISuffix), []byte("/* abi */\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dist, "lines.wasm"+aot.WasmImportsSuffix), []byte("[]\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dist, "module.wasm.mjs"), []byte("export {};"), 0o600))

	require.NoError(t, Write(t.Context(), Options{Build: testBuild(), Dist: openSandbox(t, dist)}))

	manifest := readManifest(t, dist)
	assert.Equal(t, aot.Schema, manifest.Schema)
	apps := appEntries(manifest)
	require.Len(t, apps, 2)
	module, script := apps[0], apps[1]
	assert.Equal(t, "lines.wasm", module.Path)
	assert.Equal(t, aot.KindWasm, module.Kind)
	assert.Equal(t, aot.MediaTypeWasm, module.MediaType)
	assert.Equal(t, digest(testWasmModule), module.SHA256)
	assert.Equal(t, "lines.wasm.h", module.ABI)
	assert.Equal(t, digest([]byte("/* abi */\n")), module.ABISHA256)
	assert.Equal(t, "lines.wasm.imports.json", module.Imports)
	assert.Equal(t, digest([]byte("[]\n")), module.ImportsSHA256)
	assert.NotEmpty(t, module.Integrity)
	assert.Equal(t, aot.KindScript, script.Kind)
	assert.Equal(t, aot.MediaTypeScript, script.MediaType)
	for _, entry := range manifest.Entries {
		if entry.Origin == OriginFramework {
			assert.Equal(t, aot.KindScript, entry.Kind)
		}
	}
}

func TestWrite_CopiesRecordedWasmSidecarsByModuleHash(t *testing.T) {
	dist, store := t.TempDir(), t.TempDir()
	imports := `[{"kind":"panic","module":"goscript","field":"0","wasmParams":["i32"],"wasmResults":[]}]`
	ctx := sourcedebug.WithDirectory(t.Context(), store)
	require.NoError(t, buildcapture.RecordWasmProduct(ctx, buildcapture.WasmProduct{
		Module: testWasmModule, ABIHeader: "void w2c_lines_0(void);\n", Imports: imports}))
	require.NoError(t, os.WriteFile(filepath.Join(dist, "module.wasm"), testWasmModule, 0o600))

	require.NoError(t, Write(t.Context(), Options{Build: testBuild(), Dist: openSandbox(t, dist), SourceMaps: openSandbox(t, store)}))

	apps := appEntries(readManifest(t, dist))
	require.Len(t, apps, 1)
	hash := digest(testWasmModule)
	assert.Equal(t, path.Join(Dir, wasmDirectory, hash+aot.WasmABISuffix), apps[0].ABI)
	assert.Equal(t, path.Join(Dir, wasmDirectory, hash+aot.WasmImportsSuffix), apps[0].Imports)
	data, err := os.ReadFile(filepath.Join(dist, filepath.FromSlash(apps[0].Imports)))
	require.NoError(t, err)
	assert.Equal(t, imports, string(data))
	assert.Equal(t, digest(data), apps[0].ImportsSHA256)
}

func TestWrite_PrivateWasmMap(t *testing.T) {
	dist, store := t.TempDir(), t.TempDir()
	ctx := sourcedebug.WithDirectory(t.Context(), store)
	const sourceMap = `{"version":3,"file":"module.wasm","sources":["counter.pkc"],"names":[],"mappings":"AAAA"}`
	hash := digest(testWasmModule)
	symbols := `{"version":"goscript-wasm-symbols/1","module":{"sha256":"` + hash + `"},"sourceMap":"module.wasm.map","sourceMapSHA256":"` + digest([]byte(sourceMap)) + `"}`
	// A source rename can leave the module bytes unchanged. The map
	// published with the current symbols must still be unambiguous.
	previousMap := strings.Replace(sourceMap, "counter.pkc", "previous.pkc", 1)
	previousSymbols := strings.Replace(symbols, digest([]byte(sourceMap)), digest([]byte(previousMap)), 1)
	require.NoError(t, buildcapture.RecordWasmProduct(ctx, buildcapture.WasmProduct{
		Module: testWasmModule, Symbols: previousSymbols, SourceMap: previousMap,
	}))
	require.NoError(t, buildcapture.RecordWasmProduct(ctx, buildcapture.WasmProduct{Module: testWasmModule, Symbols: symbols, SourceMap: sourceMap}))
	require.NoError(t, os.WriteFile(filepath.Join(dist, "module.wasm"), testWasmModule, 0o600))
	options := Options{Build: testBuild(), Dist: openSandbox(t, dist), SourceMaps: openSandbox(t, store)}
	require.NoError(t, Write(t.Context(), options))
	apps := appEntries(readManifest(t, dist))
	require.Len(t, apps, 1)
	require.Empty(t, apps[0].SourceMap)
	require.Equal(t, path.Join(Dir, wasmDirectory, hash+aot.WasmSymbolsSuffix), apps[0].Symbols)
	require.Equal(t, digest([]byte(symbols)), apps[0].SymbolsSHA256)
	privateMap := filepath.Join(dist, Dir, wasmDirectory, hash+mapExtension)
	raw, err := os.ReadFile(privateMap)
	require.NoError(t, err)
	require.Equal(t, sourceMap, string(raw))
	options.SourceMaps = nil
	require.NoError(t, Write(t.Context(), options))
	require.NoFileExists(t, privateMap)
	require.NoFileExists(t, filepath.Join(dist, filepath.FromSlash(apps[0].Symbols)))
}

func TestWrite_ListsGoScriptNativeSiblingsIncludingTheSymbolTable(t *testing.T) {
	dist := t.TempDir()
	directory := filepath.Join(dist, "gs", strings.Repeat("a", 64))
	require.NoError(t, os.MkdirAll(directory, 0o755))
	sidecars := map[string]string{
		"module.wasm.h": "/* goscript-native-abi/1 */\n", "module.wasm.imports.json": `{"schema":"goscript-wasm-imports/1"}`,
		"module.wasm.symbols.json": `{"schema":"goscript-wasm-symbols/1"}`,
	}
	require.NoError(t, os.WriteFile(filepath.Join(directory, "module.wasm"), testWasmModule, 0o600))
	for name, data := range sidecars {
		require.NoError(t, os.WriteFile(filepath.Join(directory, name), []byte(data), 0o600))
	}

	require.NoError(t, Write(t.Context(), Options{Build: testBuild(), Dist: openSandbox(t, dist), SourceMaps: openSandbox(t, t.TempDir())}))

	apps := appEntries(readManifest(t, dist))
	require.Len(t, apps, 1)
	module := "gs/" + strings.Repeat("a", 64) + "/module.wasm"
	assert.Equal(t, module, apps[0].Path)
	assert.Equal(t, module+aot.WasmABISuffix, apps[0].ABI)
	assert.Equal(t, module+aot.WasmImportsSuffix, apps[0].Imports)
	assert.Equal(t, module+aot.WasmSymbolsSuffix, apps[0].Symbols)
	assert.Equal(t, digest([]byte(sidecars["module.wasm.symbols.json"])), apps[0].SymbolsSHA256)
}

func TestWrite_ListsAWasmModuleWithoutSidecars(t *testing.T) {
	dist := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dist, "module.wasm"), testWasmModule, 0o600))

	require.NoError(t, Write(t.Context(), Options{Build: testBuild(), Dist: openSandbox(t, dist), SourceMaps: openSandbox(t, t.TempDir())}))

	apps := appEntries(readManifest(t, dist))
	require.Len(t, apps, 1)
	assert.True(t, apps[0].IsWasm())
	assert.Empty(t, apps[0].ABI)
	assert.Empty(t, apps[0].Imports)
}

func TestRecordWasmProduct_IsANoOpWithoutCapture(t *testing.T) {
	assert.NoError(t, buildcapture.RecordWasmProduct(t.Context(), buildcapture.WasmProduct{Module: testWasmModule, Imports: "[]"}))
}
