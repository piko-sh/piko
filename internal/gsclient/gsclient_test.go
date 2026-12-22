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

package gsclient

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const counterSource = `package counter

import "piko.sh/pkc"

type State struct {
	Count    int32  ` + "`json:\"count\"`" + `
	Label    string
	URLPath  string
	Big      int64
	internal bool
}

type Counter struct{ ctx pkc.Context; state State }

func Create(ctx pkc.Context, initial State) *Counter { return &Counter{ctx: ctx, state: initial} }
func (c *Counter) State() State { return c.state }
func (c *Counter) Connected() {}
func (c *Counter) SetProps(s State) { c.state = s }
func (c *Counter) Increment() { c.state.Count++ }
func (c *Counter) Rename(e pkc.Event) {}
func (c *Counter) Skipped(n int) {}
func (c *Counter) helper() {}
`

func TestDescribe_Component(t *testing.T) {
	descriptor, err := Describe(counterSource, true)
	require.NoError(t, err)
	assert.Equal(t, "Counter", descriptor.ComponentType)
	assert.Equal(t, "pkc", descriptor.HostImport)
	assert.True(t, descriptor.CreateTakesState)
	assert.True(t, descriptor.HasStateMethod)
	assert.True(t, descriptor.HasLifecycle(LifecycleConnected))
	assert.True(t, descriptor.HasLifecycle(LifecycleSetProps))
	assert.False(t, descriptor.HasLifecycle(LifecycleDisconnected))

	names := map[string]string{}
	for _, field := range descriptor.Fields {
		names[field.Name] = field.JSName + ":" + field.TSType
	}
	assert.Equal(t, map[string]string{"Count": "count:number", "Label": "label:string", "URLPath": "urlPath:string", "Big": "big:bigint"}, names)

	var handlers []string
	for _, handler := range descriptor.Handlers {
		handlers = append(handlers, handler.JSName)
		assert.Equal(t, handler.JSName == "rename", handler.TakesEvent)
	}
	assert.Equal(t, []string{"increment", "rename"}, handlers, "a handler takes nothing or one pkc.Event")
}

func TestDescribe_RejectsAComponentWithoutCreate(t *testing.T) {
	_, err := Describe("package x\nfunc Other() {}\n", true)
	require.ErrorIs(t, err, ErrDescriptor)
	_, err = Describe("package x\ntype State struct{ A int32 }\ntype T struct{}\nfunc Create(ctx int) *T { return nil }\n", true)
	require.ErrorIs(t, err, ErrDescriptor, "a State without State() cannot reach the template")
}

func TestDescribe_Page(t *testing.T) {
	descriptor, err := Describe("package main\nimport p \"piko.sh/pkc\"\nfunc Save(e p.Event) {}\nfunc Reset() {}\nfunc hidden() {}\n", false)
	require.NoError(t, err)
	require.Len(t, descriptor.Handlers, 2)
	assert.Equal(t, "save", descriptor.Handlers[0].JSName)
	assert.True(t, descriptor.Handlers[0].TakesEvent)
	assert.Equal(t, "reset", descriptor.Handlers[1].JSName)
}

func TestLowerCamel(t *testing.T) {
	for in, want := range map[string]string{"Labels": "labels", "SetZone": "setZone", "URL": "url", "HTTPServer": "httpServer", "ErrNotFound": "errNotFound", "already": "already", "ID": "id"} {
		assert.Equal(t, want, LowerCamel(in), in)
	}
}

func TestComponentShim_BindsStateHandlersAndHooks(t *testing.T) {
	descriptor, err := Describe(counterSource, true)
	require.NoError(t, err)
	shim := ComponentShim(descriptor, ShimInfo{SourcePath: "components/x-counter.pkc", Tag: "x-counter", Generation: strings.Repeat("a", 64), Target: "js", EntryURL: "/_piko/gs/a/index.mjs"})
	for _, want := range []string{
		`import { create as $gsCreate } from "/_piko/gs/a/index.mjs";`,
		"count: 0 as number,", "urlPath: \"\" as string,", "big: 0n as bigint,",
		"$gs = $gsCreate($gsContext, $gsProps());",
		`$gsCall("connected", () => $gs.connected());`,
		`$gsCall("setProps", () => $gs.setProps(props));`,
		"function increment(e?: Event): void {",
		`$gsCall("rename", () => $gs.rename($gsEvent(e)));`,
		`Symbol.for("piko.debug.gs")`,
		`"schema: "piko.gs.debug/1"`[1:],
	} {
		assert.Contains(t, shim, want)
	}
	assert.NotContains(t, shim, "skipped", "a method with other parameters is not a handler")
}

func TestStore_PublishIsImmutableAndPruneKeepsReferences(t *testing.T) {
	store, err := OpenStore(filepath.Join(t.TempDir(), "gs"))
	require.NoError(t, err)
	kept, dropped := strings.Repeat("1", 64), strings.Repeat("2", 64)
	big := bytes.Repeat([]byte("export const x = 1;\n"), 100)
	require.NoError(t, store.Publish(kept, map[string][]byte{"products/a/module.mjs": big, "products/a/module.wasm": {0, 'a', 's', 'm'}}))
	require.NoError(t, store.Publish(dropped, map[string][]byte{"module.mjs": []byte("x")}))
	require.NoError(t, store.Publish(kept, map[string][]byte{"other.mjs": []byte("ignored")}), "an existing generation is never rewritten")
	_, err = store.ReadFile(kept, "other.mjs")
	require.Error(t, err)
	assert.FileExists(t, filepath.Join(store.Root(), kept, "products/a/module.mjs.br"))
	require.Error(t, store.Publish(strings.Repeat("5", 64), map[string][]byte{"../escape": nil}))
	require.Error(t, store.Publish("not-a-generation", nil))

	require.NoError(t, store.Record(Entry{SourcePath: "components/a.pkc", Generation: kept, Target: "wasm-browser", UsesWasm: true}))
	assert.True(t, store.UsesWasm())
	reopened, err := OpenStore(store.Root())
	require.NoError(t, err)
	require.Len(t, reopened.Entries(), 1, "the catalogue survives a restart")

	removed, err := store.Prune(time.Now().Add(2*DefaultRetention), DefaultRetention)
	require.NoError(t, err)
	assert.Equal(t, 1, removed)
	assert.True(t, store.Has(kept), "a referenced generation is kept whatever its age")
	assert.False(t, store.Has(dropped))
	removed, err = store.Prune(time.Now(), DefaultRetention)
	require.NoError(t, err)
	assert.Zero(t, removed)
}

func TestProductHandler(t *testing.T) {
	store, err := OpenStore(filepath.Join(t.TempDir(), "gs"))
	require.NoError(t, err)
	generation := strings.Repeat("3", 64)
	module := bytes.Repeat([]byte("export const x = 1;\n"), 100)
	require.NoError(t, store.Publish(generation, map[string][]byte{
		"products/p/module.mjs": module, "products/p/module.wasm": {0, 'a', 's', 'm', 1, 0, 0, 0},
		"products/p/module.d.mts": []byte("export {}"), "scripts/c.pkc%23pkc.ts.mjs": []byte("export {}"),
	}))
	handler := NewHandler(store)
	get := func(url, encoding string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(http.MethodGet, url, nil)
		if encoding != "" {
			request.Header.Set("Accept-Encoding", encoding)
		}
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)
		return recorder
	}

	wasm := get(ServePath+"/"+generation+"/products/p/module.wasm", "")
	assert.Equal(t, http.StatusOK, wasm.Code)
	assert.Equal(t, "application/wasm", wasm.Header().Get("Content-Type"))
	assert.Contains(t, wasm.Header().Get("Cache-Control"), "immutable")

	brotli := get(ServePath+"/"+generation+"/products/p/module.mjs", "gzip, br")
	assert.Equal(t, "br", brotli.Header().Get("Content-Encoding"))
	assert.Less(t, brotli.Body.Len(), len(module))
	plain := get(ServePath+"/"+generation+"/products/p/module.mjs", "")
	assert.Equal(t, module, plain.Body.Bytes())

	escaped := get(EntryURL(generation, "scripts/c.pkc%23pkc.ts.mjs"), "")
	assert.Equal(t, http.StatusOK, escaped.Code, "a product file name with %% is reached through its escaped URL")

	for _, url := range []string{
		ServePath + "/" + generation + "/products/p/module.d.mts",
		ServePath + "/" + strings.Repeat("4", 64) + "/products/p/module.mjs",
		ServePath + "/" + generation + "/missing.mjs",
		ServePath + "/xyz/products/p/module.mjs",
	} {
		assert.Equal(t, http.StatusNotFound, get(url, "").Code, url)
	}
	require.NoError(t, os.RemoveAll(filepath.Join(store.Root(), generation)))
	assert.Equal(t, http.StatusNotFound, get(ServePath+"/"+generation+"/products/p/module.mjs", "br").Code, "a pruned generation is a 404, not a 500")
}

func TestOpenStoreFS_ServesAnEmbeddedPayloadReadOnly(t *testing.T) {
	generation := strings.Repeat("6", 64)
	catalogue := `{"schema":"piko.gs.catalogue/1","entries":{"c.pkc":{"source":"c.pkc","kind":"component","generation":"` + generation + `","target":"wasm-browser","uses_wasm":true,"updated":"2026-12-20T00:00:00Z"}}}`
	store, err := OpenStoreFS(fstest.MapFS{
		"catalogue.json":               {Data: []byte(catalogue)},
		generation + "/module.wasm":    {Data: []byte{0, 'a', 's', 'm'}},
		generation + "/module.wasm.br": {Data: []byte("br")},
		generation + "/packages/x.mjs": {Data: []byte("export {}")},
	})
	require.NoError(t, err)
	assert.True(t, store.Has(generation))
	assert.True(t, store.UsesWasm())
	require.ErrorIs(t, store.Publish(strings.Repeat("7", 64), nil), ErrReadOnly)
	require.ErrorIs(t, store.Record(Entry{SourcePath: "x"}), ErrReadOnly)

	request := httptest.NewRequest(http.MethodGet, ServePath+"/"+generation+"/module.wasm", nil)
	request.Header.Set("Accept-Encoding", "br")
	recorder := httptest.NewRecorder()
	NewHandler(store).ServeHTTP(recorder, request)
	assert.Equal(t, http.StatusOK, recorder.Code)
	assert.Equal(t, "br", recorder.Header().Get("Content-Encoding"))
	assert.Equal(t, "application/wasm", recorder.Header().Get("Content-Type"))
}
