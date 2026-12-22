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

package e2e_browser_test

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/require"
	browserpkg "piko.sh/piko/wdk/browser"
)

// TestStrictCSPFramework checks the preset against a generated site's real SSR and HTTP routes.
func TestStrictCSPFramework(t *testing.T) {
	tc := testCase{Name: "001_basic_page_render", Path: filepath.Join("testdata", "001_basic_page_render")}
	h := NewE2EBrowserHarness(t, tc)
	h.CheckFrameworkCSP = true

	require.NoError(t, h.Setup())
	require.NoError(t, h.BuildServer())
	if browser == nil {
		var err error
		browser, err = browserpkg.NewBrowser(browserpkg.BrowserOptions{Headless: true})
		require.NoError(t, err)
	}
	for _, preset := range []string{"implicit-default", "defaults", "strict"} {
		t.Run(preset, func(t *testing.T) {
			t.Setenv("PIKO_TEST_CSP_PRESET", preset)
			require.NoError(t, h.StartServer())
			t.Cleanup(h.StopServer)
			require.NoError(t, h.SetupBrowser())
			t.Cleanup(h.CloseBrowser)
			checkFrameworkPage(t, h, preset == "strict")
		})
	}
}

func checkFrameworkPage(t *testing.T, h *E2EBrowserHarness, expectNonce bool) {
	t.Helper()
	ctx := h.PageHelper.Ctx()
	require.NoError(t, chromedp.Run(ctx, chromedp.ActionFunc(func(ctx context.Context) error {
		_, err := page.AddScriptToEvaluateOnNewDocument(`globalThis.cspViolations = []; addEventListener('securitypolicyviolation', e => cspViolations.push(e.effectiveDirective + ' ' + e.blockedURI));`).Do(ctx)
		return err
	})))
	require.NoError(t, h.NavigateToPage())
	var result struct {
		Core       bool
		Modals     bool
		Nonce      bool
		Violations []string
	}
	require.NoError(t, chromedp.Run(ctx, chromedp.Evaluate(`(async () => {
  const map = document.querySelector('script[type="importmap"]');
  const imports = JSON.parse(map.textContent).imports;
  const names = ['core','modals'];
  const loaded = [];
  for (const name of names) {
   const specifier = '/_piko/dist/ppframework.' + name + '.es.js';
   const target = imports[specifier];
   loaded.push(target !== specifier && document.querySelector('script[src="' + target + '"]') !== null &&
     await import(specifier) === await import(target));
  }
  return {Core: loaded[0], Modals: loaded[1], Nonce: !!map.nonce &&
    Array.from(document.querySelectorAll('script[type="module"],link[rel="modulepreload"]')).every(node => node.nonce === map.nonce),
    Violations: cspViolations};
 })()`, &result, func(p *runtime.EvaluateParams) *runtime.EvaluateParams { return p.WithAwaitPromise(true) })))
	require.True(t, result.Core)
	require.True(t, result.Modals)
	require.Equal(t, expectNonce, result.Nonce)
	require.Empty(t, result.Violations)
}
