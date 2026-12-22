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
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/gs/goscriptc"
	"piko.sh/piko/internal/buildcapture"
	"piko.sh/piko/internal/clientscript"
	"piko.sh/piko/internal/esbuild/js_ast"
	"piko.sh/piko/internal/gsclient"
	"piko.sh/piko/internal/sfcparser"
)

// wasmRecorder records the WebAssembly products a native build reports.
type wasmRecorder struct {
	afterRecord func()
	err         error
	products    []buildcapture.WasmProduct
}

func (*wasmRecorder) ComponentTypes(string, string) string { return "" }
func (*wasmRecorder) ScriptTypes(string, *js_ast.AST) buildcapture.ScriptTypes {
	return nil
}
func (*wasmRecorder) MinifyWithMap(_ context.Context, input []byte, minify func(io.Writer, io.Reader) error) (buildcapture.MinifiedOutput, error) {
	return buildcapture.MinifiedOutput{Output: input}, nil
}
func (*wasmRecorder) SourceMap(context.Context, string, string) error   { return nil }
func (*wasmRecorder) Unavailable(context.Context, string, string) error { return nil }
func (*wasmRecorder) Types(context.Context, string, string) error       { return nil }
func (r *wasmRecorder) WasmProduct(_ context.Context, product buildcapture.WasmProduct) error {
	r.products = append(r.products, product)
	if r.afterRecord != nil {
		r.afterRecord()
	}
	return r.err
}

// TestCompile_NativeBuildRecordsTheWasmNativeProduct builds a component as a native AOT
// build does: the browser product as usual, and the wasm-native module written under
// dist/gs with its C ABI header and imports list. Only the private recorder
// receives the symbol table and map for the AOT manifest.
func TestCompile_NativeBuildRecordsTheWasmNativeProduct(t *testing.T) {
	store, err := gsclient.OpenStore(filepath.Join(t.TempDir(), "gs"))
	require.NoError(t, err)
	dist := t.TempDir()
	backend, err := goscriptc.New(goscriptc.Options{Store: store, DistDirectory: dist})
	require.NoError(t, err)
	defer func() { _ = backend.Close() }()

	recorder := &wasmRecorder{}
	ctx := buildcapture.WithRecorder(t.Context(), recorder)
	request := counterRequest(t, nil)
	request.Kind = clientscript.KindComponent
	result, err := backend.Compile(ctx, request)
	require.NoError(t, err)
	require.False(t, result.HasErrors(), "%+v", result.Diagnostics)
	require.NotNil(t, result.Product)
	assert.Equal(t, clientscript.TargetJS, result.Product.Target, "the page keeps its browser target")
	require.NotEmpty(t, result.Product.NativeModule)

	module, err := os.ReadFile(filepath.Join(dist, filepath.FromSlash(result.Product.NativeModule)))
	require.NoError(t, err)
	assert.Equal(t, []byte{0, 'a', 's', 'm'}, module[:4])
	for _, sidecar := range []string{".h", ".imports.json"} {
		assert.FileExists(t, filepath.Join(dist, filepath.FromSlash(result.Product.NativeModule+sidecar)))
	}
	for _, sidecar := range []string{".symbols.json", ".map"} {
		assert.NoFileExists(t, filepath.Join(dist, filepath.FromSlash(result.Product.NativeModule+sidecar)))
	}
	require.Len(t, recorder.products, 1)
	product := recorder.products[0]
	assert.Equal(t, module, product.Module)
	assert.Contains(t, product.ABIHeader, "goscript-native-abi")
	assert.Contains(t, product.Imports, "goscript-wasm-imports/1")
	assert.Contains(t, product.Symbols, "goscript-wasm-symbols/1")
	require.NotEmpty(t, product.SourceMap)
	require.Contains(t, product.Symbols, gsclient.Digest([]byte(product.SourceMap)))

	entries := store.Entries()
	require.Len(t, entries, 1)
	assert.Equal(t, result.Product.NativeModule, entries[0].NativeModule)
}

// TestCompile_WasmComponentTargetsItsHost checks the product the component imports.
// The native manifest must link precisely those bytes.
func TestCompile_WasmComponentTargetsItsHost(t *testing.T) {
	store, err := gsclient.OpenStore(filepath.Join(t.TempDir(), "gs"))
	require.NoError(t, err)
	dist := t.TempDir()
	base := t.TempDir()
	backend, err := goscriptc.New(goscriptc.Options{
		Store: store, DistDirectory: dist, BaseDirectory: base,
		CacheDirectory: filepath.Join(base, "cache"), Explain: true,
	})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, backend.Close()) })
	request := counterRequest(t, func(source string) string {
		return strings.Replace(source, `<script lang="gs">`, `<script lang="gs" target="wasm">`, 1)
	})
	request.Kind = clientscript.KindComponent
	request.SourcePath = filepath.Join(base, request.SourcePath)
	browser, err := backend.Compile(t.Context(), request)
	require.NoError(t, err)
	require.False(t, browser.HasErrors(), "%+v", browser.Diagnostics)
	require.NotNil(t, browser.Product)
	require.Equal(t, clientscript.TargetWasmBrowser, browser.Product.Target)
	require.True(t, browser.Product.UsesWasm)
	require.Empty(t, browser.Product.NativeModule)

	recorder := &wasmRecorder{}
	ctx := buildcapture.WithRecorder(t.Context(), recorder)
	native, err := backend.Compile(ctx, request)
	require.NoError(t, err)
	require.False(t, native.HasErrors(), "%+v", native.Diagnostics)
	require.NotNil(t, native.Product)
	require.Equal(t, clientscript.TargetWasmNative, native.Product.Target)
	require.True(t, native.Product.UsesWasm)
	require.NotEqual(t, browser.Product.Generation, native.Product.Generation)
	require.Equal(t, "piko.sh/app/components/gs-counter", native.Product.Package)
	require.Contains(t, native.Script, native.Product.EntryURL)
	module, ok := strings.CutPrefix(native.Product.NativeModule, "gs/"+native.Product.Generation+"/")
	require.True(t, ok, native.Product.NativeModule)
	require.Len(t, recorder.products, 1)
	recorded := recorder.products[0]
	for suffix, expected := range map[string][]byte{
		"":              recorded.Module,
		".h":            []byte(recorded.ABIHeader),
		".imports.json": []byte(recorded.Imports),
	} {
		published, err := store.ReadFile(native.Product.Generation, module+suffix)
		require.NoError(t, err, module+suffix)
		require.NotEmpty(t, published)
		require.Equal(t, published, expected, suffix)
	}
	for _, suffix := range []string{".symbols.json", ".map"} {
		_, err = store.ReadFile(native.Product.Generation, module+suffix)
		require.ErrorIs(t, err, os.ErrNotExist)
	}
	require.NotEmpty(t, recorded.SourceMap)
	require.Contains(t, recorded.Symbols, gsclient.Digest([]byte(recorded.SourceMap)))
	require.NoDirExists(t, filepath.Join(dist, "gs"), "the embed step takes the module straight from the store")

	deadline := errors.New("native build expired")
	expired, cancel := context.WithTimeoutCause(ctx, 0, deadline)
	defer cancel()
	_, err = backend.Compile(expired, request)
	require.ErrorIs(t, err, deadline)
	require.Len(t, recorder.products, 1)
}

func TestCompile_SealedPublicationRequiresSuccessfulCapture(t *testing.T) {
	store, err := gsclient.OpenStore(t.TempDir())
	require.NoError(t, err)
	backend, err := goscriptc.New(goscriptc.Options{Store: store, DistDirectory: t.TempDir()})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, backend.Close()) })
	request := counterRequest(t, func(source string) string {
		return strings.Replace(source, `<script lang="gs">`, `<script lang="gs" target="wasm">`, 1)
	})
	request.Kind = clientscript.KindComponent
	recorder := &wasmRecorder{err: errors.New("capture rejected")}
	ctx := buildcapture.WithRecorder(t.Context(), recorder)
	_, err = backend.Compile(ctx, request)
	require.ErrorIs(t, err, recorder.err)
	require.Empty(t, store.Entries())

	recorder.err = nil
	cancelled, cancel := context.WithCancelCause(ctx)
	superseded := errors.New("superseded during native capture")
	defer cancel(superseded)
	recorder.afterRecord = func() { cancel(superseded) }
	_, err = backend.Compile(cancelled, request)
	require.ErrorIs(t, err, superseded)
	require.Empty(t, store.Entries())

	recorder.afterRecord = nil
	result, err := backend.Compile(ctx, request)
	require.NoError(t, err)
	require.NotNil(t, result.Product)
	require.Len(t, recorder.products, 3)
	require.True(t, store.Has(result.Product.Generation))
}

func TestCompile_ExplicitBrowserAndDevelopmentTargets(t *testing.T) {
	for _, test := range []struct {
		name, attribute string
		development     bool
		want            clientscript.Target
	}{
		{"explicit browser", "wasm-browser", false, clientscript.TargetWasmBrowser},
		{"development", "wasm", true, clientscript.TargetJS},
	} {
		t.Run(test.name, func(t *testing.T) {
			store, err := gsclient.OpenStore(filepath.Join(t.TempDir(), "gs"))
			require.NoError(t, err)
			backend, err := goscriptc.New(goscriptc.Options{
				Store: store, DistDirectory: t.TempDir(), Development: func() bool { return test.development },
			})
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, backend.Close()) })
			request := counterRequest(t, func(source string) string {
				return strings.Replace(source, `<script lang="gs">`, `<script lang="gs" target="`+test.attribute+`">`, 1)
			})
			request.Kind = clientscript.KindComponent
			result, err := backend.Compile(buildcapture.WithRecorder(t.Context(), &wasmRecorder{}), request)
			require.NoError(t, err)
			require.False(t, result.HasErrors(), "%+v", result.Diagnostics)
			require.NotNil(t, result.Product)
			require.Equal(t, test.want, result.Product.Target)
		})
	}
}

// TestCompile_PageScriptExportsHandlers compiles a page's lang="gs" script: the binding
// imports the product dynamically and exports one handler per exported function.
func TestCompile_PageScriptExportsHandlers(t *testing.T) {
	store, err := gsclient.OpenStore(filepath.Join(t.TempDir(), "gs"))
	require.NoError(t, err)
	backend, err := goscriptc.New(goscriptc.Options{Store: store})
	require.NoError(t, err)
	defer func() { _ = backend.Close() }()

	host := "<template><button p-on:click=\"save()\">Save</button></template>\n<script lang=\"gs\">\npackage main\n\nimport \"piko.sh/pkc\"\n\nvar saves int32\n\nfunc Save() { saves++ }\n\nfunc Typed(e pkc.Event) { _ = e.value }\n</script>\n"
	start := len("<template><button p-on:click=\"save()\">Save</button></template>\n<script lang=\"gs\">")
	content := host[start : len(host)-len("</script>\n")]
	result, err := backend.Compile(t.Context(), &clientscript.Request{
		Attributes: map[string]string{"lang": "gs"}, SourcePath: "pages/main.pk", HostText: host, Content: content,
		ContentLocation: clientscriptLocation(host, start), Kind: clientscript.KindPage,
	})
	require.NoError(t, err)
	require.False(t, result.HasErrors(), "%+v", result.Diagnostics)
	assert.Contains(t, result.Script, "const $gsModule: Promise<any> = import(\"/_piko/gs/")
	assert.Contains(t, result.Script, "export async function save(e?: Event): Promise<void> {")
	assert.Contains(t, result.Script, "product.typed($gsPage.event(e));")
	assert.True(t, store.Has(result.Product.Generation))
}

// clientscriptLocation returns the 1-based line and byte column of offset in text.
func clientscriptLocation(text string, offset int) sfcparser.Location {
	line, column := clientscript.Position(text, offset)
	return sfcparser.Location{Line: line, Column: column}
}
