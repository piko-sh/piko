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

//go:build integration

package compiler_browser_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/gs/goscriptc"
	"piko.sh/piko/internal/clientscript"
	"piko.sh/piko/internal/compiler/compiler_domain"
	"piko.sh/piko/internal/compiler/compiler_dto"
	"piko.sh/piko/internal/daemon/daemon_frontend"
	"piko.sh/piko/internal/gsclient"
	"piko.sh/piko/internal/sfcparser"
	browserpkg "piko.sh/piko/wdk/browser"
)

// gsHarnessHTML loads a compiled component with a recording tracer installed before any
// piko bundle, so the test sees the gs.* spans the binding records.
func gsHarnessHTML(artefact *compiler_dto.CompiledArtefact) string {
	return fmt.Sprintf(`<!DOCTYPE html>
<html>
<head>
<title>GoScript component</title>
<script>
window.__spans = [];
window.__changed = [];
globalThis[Symbol.for("piko.debug.trace.runtime/1")] = {active: {
  isEnabled() { return true; },
  recordSpan(name, duration, detail) { window.__spans.push(name + " " + (detail || "")); },
  captureContext() { return undefined; },
  withContext(context, callback) { return callback(); },
  mark() {},
  countDOM() {},
  beginDOM() { return undefined; },
}};
document.addEventListener("changed", (e) => window.__changed.push(e.detail));
</script>
<script type="module" src="/%s"></script>
</head>
<body><%s></%s></body>
</html>`, artefact.BaseJSPath, artefact.TagName, artefact.TagName)
}

// TestCompiler_GoScriptComponent renders a lang="gs" component in a browser and clicks
// it, built as a development server builds it (JavaScript) and as production builds
// it with target="wasm" (wasm-browser).
func TestCompiler_GoScriptComponent(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping GoScript browser tests in short mode")
	}
	require.NotNil(t, pool, "browser pool not initialised")
	source, err := os.ReadFile(filepath.Join("testdata_gs", "gs-counter.pkc"))
	require.NoError(t, err)

	for _, mode := range []struct {
		name        string
		development bool
		target      clientscript.Target
	}{
		{name: "dev", development: true, target: clientscript.TargetJS},
		{name: "prod-wasm", development: false, target: clientscript.TargetWasmBrowser},
	} {
		t.Run(mode.name, func(t *testing.T) {
			store, err := gsclient.OpenStore(filepath.Join(t.TempDir(), "gs"))
			require.NoError(t, err)
			development := mode.development
			backend, err := goscriptc.New(goscriptc.Options{Store: store, Development: func() bool { return development }})
			require.NoError(t, err)
			defer func() { assert.NoError(t, backend.Close()) }()
			registry := clientscript.NewRegistry()
			registry.Register(sfcparser.LangGS, backend)

			compiler := compiler_domain.NewSFCCompiler("", nil, compiler_domain.WithSFCClientScripts(registry))
			artefact, err := compiler.CompileSFC(t.Context(), "components/gs-counter.pkc", source)
			require.NoError(t, err)
			for _, diagnostic := range artefact.Diagnostics {
				require.NotEqual(t, compiler_dto.DiagnosticSeverityError, diagnostic.Severity, "%+v", diagnostic)
			}
			require.NotNil(t, artefact.ClientScriptProduct)
			assert.Equal(t, mode.target, artefact.ClientScriptProduct.Target)
			assert.Equal(t, mode.target == clientscript.TargetWasmBrowser, artefact.ClientScriptProduct.UsesWasm)

			products := gsclient.NewHandler(store)
			actionSource, err := os.ReadFile(filepath.Join("testdata", "actions.gen.js"))
			require.NoError(t, err)
			script, ok := artefact.Files[artefact.BaseJSPath]
			require.True(t, ok, "compiled component is missing")
			var wasmServed atomic.Bool
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				path := daemon_frontend.StripRuntimeVersion(r.URL.Path)
				switch {
				case path == "/harness.html":
					w.Header().Set("Content-Type", "text/html")
					_, writeErr := fmt.Fprint(w, gsHarnessHTML(artefact))
					assert.NoError(t, writeErr)
				case path == "/_piko/dist/ppframework.core.es.js", path == "/_piko/dist/ppframework.components.es.js":
					framework, err := daemon_frontend.EmbeddedFrontendTemplates.ReadFile("built/" + strings.TrimPrefix(path, "/_piko/dist/"))
					if err != nil {
						http.Error(w, err.Error(), http.StatusInternalServerError)
						return
					}
					w.Header().Set("Content-Type", "application/javascript")
					_, writeErr := w.Write(framework)
					assert.NoError(t, writeErr)
				case path == "/_piko/assets/pk-js/pk/actions.gen.js":
					w.Header().Set("Content-Type", "application/javascript")
					_, writeErr := w.Write(actionSource)
					assert.NoError(t, writeErr)
				case path == "/"+artefact.BaseJSPath:
					w.Header().Set("Content-Type", "application/javascript")
					_, writeErr := fmt.Fprint(w, script)
					assert.NoError(t, writeErr)
				case strings.HasPrefix(path, gsclient.ServePath+"/"):
					if strings.HasSuffix(path, ".wasm") {
						wasmServed.Store(true)
					}
					products.ServeHTTP(w, r)
				default:
					http.NotFound(w, r)
				}
			}))
			defer server.Close()

			poolCtx, poolCancel := context.WithTimeoutCause(t.Context(), 90*time.Second, fmt.Errorf("GoScript browser check exceeded 90s"))
			defer poolCancel()
			page, err := pool.NewIncognitoPage(poolCtx)
			require.NoError(t, err)
			defer func() { assert.NoError(t, page.Close()) }()
			helper := browserpkg.NewPageHelper(page.Ctx)
			defer helper.Close()
			ctx := helper.Ctx()
			actions := &browserpkg.ActionContext{Ctx: ctx, PageHelper: helper, ServerURL: server.URL}

			require.NoError(t, helper.Navigate(server.URL+"/harness.html"))
			require.NoError(t, browserpkg.WaitForSelector(actions, "gs-counter", 10*time.Second))

			eventually := func(selector, want string) {
				t.Helper()
				require.EventuallyWithT(t, func(collect *assert.CollectT) {
					value, readErr := browserpkg.GetElementText(ctx, selector)
					require.NoError(collect, readErr)
					assert.Equal(collect, want, strings.TrimSpace(value), selector)
				}, 10*time.Second, 50*time.Millisecond)
			}
			eventually("gs-counter >>> #count", "0")
			require.NoError(t, browserpkg.Click(actions, "gs-counter >>> #increment-btn"))
			eventually("gs-counter >>> #count", "1")
			require.NoError(t, browserpkg.Click(actions, "gs-counter >>> #increment-btn"))
			eventually("gs-counter >>> #count", "2")
			require.NoError(t, browserpkg.Click(actions, "gs-counter >>> #decrement-btn"))
			eventually("gs-counter >>> #count", "1")
			require.NoError(t, browserpkg.Fill(actions, "gs-counter >>> #name", "hello"))
			eventually("gs-counter >>> #label", "hello")

			var debug struct {
				Info struct {
					Lang       string `json:"lang"`
					Target     string `json:"target"`
					Generation string `json:"generation"`
				} `json:"info"`
				State struct {
					Count int    `json:"count"`
					Label string `json:"label"`
				} `json:"state"`
				Schema string `json:"schema"`
				Live   bool   `json:"live"`
			}
			require.NoError(t, chromedp.Run(ctx, chromedp.Evaluate(
				`document.querySelector("gs-counter")[Symbol.for("piko.debug.gs")]()`, &debug)))
			assert.Equal(t, "piko.gs.debug/1", debug.Schema)
			assert.True(t, debug.Live)
			assert.Equal(t, "gs", debug.Info.Lang)
			assert.Equal(t, string(mode.target), debug.Info.Target)
			assert.Equal(t, artefact.ClientScriptProduct.Generation, debug.Info.Generation)
			assert.Equal(t, 1, debug.State.Count)
			assert.Equal(t, "hello", debug.State.Label)

			var spans []string
			require.NoError(t, chromedp.Run(ctx, chromedp.Evaluate(`window.__spans`, &spans)))
			joined := strings.Join(spans, "\n")
			for _, want := range []string{"gs.create gs-counter", "gs.connected gs-counter", "gs.emit gs-counter changed", "gs.increment gs-counter", "gs.decrement gs-counter", "gs.rename gs-counter"} {
				assert.Contains(t, joined, want)
			}
			var changed []string
			require.NoError(t, chromedp.Run(ctx, chromedp.Evaluate(`window.__changed`, &changed)))
			assert.Len(t, changed, 3, "increment, increment and decrement each emit changed")
			assert.Equal(t, mode.target == clientscript.TargetWasmBrowser, wasmServed.Load(), "the page fetches module.wasm only for the wasm target")
		})
	}
}
