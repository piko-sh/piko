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

//go:build !js

package render_domain

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/daemon/daemon_frontend"
	"piko.sh/piko/internal/templater/templater_dto"
)

// TestCoreIntegrityFollowsServedCore checks that the integrity attribute on the core's
// modulepreload and script tags is the hash of the build served at the core's URL.
func TestCoreIntegrityFollowsServedCore(t *testing.T) {
	testCases := []struct {
		name              string
		serveMinifiedCore bool
	}{
		{name: "unminified core", serveMinifiedCore: false},
		{name: "safe minified core", serveMinifiedCore: true},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			assets := daemon_frontend.NewFrameworkAssets(testCase.serveMinifiedCore, daemon_frontend.ContentAddressed)
			require.NoError(t, assets.InitAssetStore(t.Context()))
			assets.SetSRIEnabled(true)

			servedAsset := assets.ServedAssetPath(daemon_frontend.CoreAssetPath)
			assert.Equal(t, testCase.serveMinifiedCore, servedAsset != daemon_frontend.CoreAssetPath)

			served, found := assets.GetAsset(t.Context(), servedAsset)
			require.True(t, found)
			expectedHash := daemon_frontend.ComputeSRIHash(served.Content)

			assert.Equal(t, expectedHash, assets.GetSRIHash(daemon_frontend.CoreAssetPath))

			output := renderCoreIntegrityTestPage(t, assets)
			_, after, found := strings.Cut(output, `<script type="importmap">`)
			require.True(t, found)
			body, _, found := strings.Cut(after, `</script>`)
			require.True(t, found)
			var importMap struct{ Imports map[string]string }
			require.NoError(t, json.Unmarshal([]byte(body), &importMap))
			require.Equal(t, assets.PageURL(daemon_frontend.CoreServeURL), importMap.Imports[daemon_frontend.CoreServeURL])
			for _, bundle := range assets.Selected() {
				require.Equal(t, bundle.ImmutableURL, importMap.Imports[bundle.ServedURL])
			}
			assert.Contains(t, output,
				`<link rel="modulepreload" href="`+assets.PageURL(daemon_frontend.CoreServeURL)+`" integrity="`+expectedHash+`" crossorigin="anonymous">`)
			assert.Contains(t, output,
				`<script type="module" src="`+assets.PageURL(daemon_frontend.CoreServeURL)+`" integrity="`+expectedHash+`" crossorigin="anonymous"></script>`)
		})
	}
}

// renderCoreIntegrityTestPage renders a minimal full page and returns its HTML.
func renderCoreIntegrityTestPage(t *testing.T, assets *daemon_frontend.FrameworkAssets) string {
	t.Helper()

	ro := NewTestOrchestratorBuilder().Build()
	ro.frameworkAssets = assets

	var buffer bytes.Buffer
	recorder := httptest.NewRecorder()
	request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/core-integrity", nil)
	err := ro.RenderAST(t.Context(), &buffer, recorder, request, RenderASTOptions{
		Template: &ast_domain.TemplateAST{
			RootNodes: []*ast_domain.TemplateNode{
				{
					NodeType:    ast_domain.NodeText,
					TextContent: "core integrity",
				},
			},
		},
		Metadata: &templater_dto.InternalMetadata{},
		PageID:   "core-integrity",
	})
	require.NoError(t, err)

	return buffer.String()
}
