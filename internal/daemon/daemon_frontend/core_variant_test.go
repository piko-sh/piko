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

package daemon_frontend

import (
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// minifiedAssetPaths maps each bundle with a production build to that build.
func minifiedAssetPaths() map[string]string {
	paths := map[string]string{}
	for _, bundle := range []string{CoreAssetPath, ModuleAnalytics.AssetPath(), ModuleModals.AssetPath(),
		ModuleToasts.AssetPath(), ModuleDev.AssetPath(), ModuleComponents.AssetPath(),
		"built/ppframework.animation.es.js"} {
		paths[bundle] = strings.Replace(bundle, ".es.js", ".min.es.js", 1)
	}
	return paths
}

// initCoreVariantTest loads an isolated store with resource integrity enabled.
func initCoreVariantTest(assets *FrameworkAssets, t *testing.T) {
	t.Helper()

	require.NoError(t, assets.InitAssetStore(t.Context()))

	assets.SetSRIEnabled(true)

	t.Cleanup(func() {

		assets.ResetSRIState()
	})
}

func TestMinifiedBundlesAreEmbedded(t *testing.T) {
	assets := &FrameworkAssets{}
	initCoreVariantTest(assets, t)

	for bundlePath, minifiedPath := range minifiedAssetPaths() {
		t.Run(bundlePath, func(t *testing.T) {
			for _, assetPath := range []string{minifiedPath, minifiedPath + ".br", minifiedPath + ".gz", minifiedPath + ".map"} {
				asset, found := assets.GetAsset(t.Context(), assetPath)
				require.True(t, found, "missing embedded asset %s; rebuild the frontend with `npm --prefix frontend run build:core && npm --prefix frontend run build:extensions`", assetPath)
				assert.NotEmpty(t, asset.Content)
				assert.NotContains(t, asset.ETag, "fallback-for-", "missing .etag sidecar for %s", assetPath)
			}

			asset := mustAsset(assets, t, minifiedPath)
			sidecar, err := EmbeddedFrontendTemplates.ReadFile(minifiedPath + ".sri")
			require.NoError(t, err)
			assert.Equal(t, ComputeSRIHash(asset.Content), strings.TrimSpace(string(sidecar)))
		})
	}
}

func TestMinifiedBundlesKeepTheirExports(t *testing.T) {
	assets := &FrameworkAssets{}
	initCoreVariantTest(assets, t)

	for bundlePath, minifiedPath := range minifiedAssetPaths() {
		t.Run(bundlePath, func(t *testing.T) {
			unminified := mustAssetString(assets, t, bundlePath)
			minified := mustAssetString(assets, t, minifiedPath)

			assert.Less(t, len(minified), len(unminified), "the production build is not smaller")
			assert.Equal(t, moduleExportNames(t, unminified), moduleExportNames(t, minified), "the exported names differ")
		})
	}
}

func TestOnlyOneMinifiedModuleSchemeIsEmbedded(t *testing.T) {
	files, err := EmbeddedFrontendTemplates.ReadDir("built")
	require.NoError(t, err)
	for _, file := range files {
		assert.NotContains(t, file.Name(), ".safe.min.",
			"the production build (.min.es.js) is the single minified module scheme")
	}
	for _, asset := range FrameworkVariants() {
		assert.Contains(t, []string{VariantUnminified, VariantMinified, "minified-umd", "minified-script"}, asset.Variant,
			"%s has an unknown variant", asset.Path)
		if asset.Variant == VariantMinified {
			assert.Equal(t, strings.Replace(asset.Path, "built/", DefaultDistPath+"/", 1),
				strings.Replace(asset.ServedURL, ".es.js", ".min.es.js", 1),
				"a production build answers at its unminified twin's URL")
		}
	}
}

func TestServedAssetPath(t *testing.T) {
	testCases := []struct {
		name      string
		assetPath string
		expected  string
		minified  bool
	}{
		{
			name:      "core is unminified outside production",
			assetPath: CoreAssetPath,
			minified:  false,
			expected:  CoreAssetPath,
		},
		{
			name:      "core maps to the production build in production",
			assetPath: CoreAssetPath,
			minified:  true,
			expected:  "built/ppframework.core.min.es.js",
		},
		{
			name:      "compressed core variant is not remapped directly",
			assetPath: CoreAssetPath + ".br",
			minified:  true,
			expected:  CoreAssetPath + ".br",
		},
		{
			name:      "module bundle maps to its production build in production",
			assetPath: ModuleComponents.AssetPath(),
			minified:  true,
			expected:  "built/ppframework.components.min.es.js",
		},
		{
			name:      "module bundle is unminified outside production",
			assetPath: ModuleComponents.AssetPath(),
			minified:  false,
			expected:  ModuleComponents.AssetPath(),
		},
		{
			name:      "the animation extension follows the same build",
			assetPath: "built/ppframework.animation.es.js",
			minified:  true,
			expected:  "built/ppframework.animation.min.es.js",
		},
		{
			name:      "the production core is served as requested",
			assetPath: "built/ppframework.core.min.es.js",
			minified:  false,
			expected:  "built/ppframework.core.min.es.js",
		},
		{
			name:      "the UMD core is served as requested",
			assetPath: "built/ppframework.core.min.umd.js",
			minified:  true,
			expected:  "built/ppframework.core.min.umd.js",
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			assets := NewFrameworkAssets(testCase.minified, ContentAddressed)
			initCoreVariantTest(assets, t)

			assert.Equal(t, testCase.expected, assets.ServedAssetPath(testCase.assetPath))
		})
	}
}

func TestFrameworkSelectionMatchesTheRuntimeBuild(t *testing.T) {
	for _, build := range []CoreRuntimeBuild{CoreRuntimeBuildDevelopment, CoreRuntimeBuildProduction} {
		assets := NewFrameworkAssets(build == CoreRuntimeBuildProduction, ContentAddressed)
		for bundlePath := range minifiedAssetPaths() {
			name := strings.TrimPrefix(bundlePath, "built/")
			assert.Equal(t, "built/"+build.ServedFileName(name), assets.ServedAssetPath(bundlePath),
				"the asset store and the runtime build send the same bytes at %s", name)
		}
	}
}

func TestGetSRIHashFollowsServedCore(t *testing.T) {
	assets := &FrameworkAssets{}
	initCoreVariantTest(assets, t)

	unminified := mustAsset(assets, t, CoreAssetPath)
	minified := mustAsset(assets, t, "built/ppframework.core.min.es.js")

	testCases := []struct {
		name            string
		expectedContent []byte
		minified        bool
	}{
		{
			name:            "unminified core hash outside production",
			minified:        false,
			expectedContent: unminified.Content,
		},
		{
			name:            "production core hash in production",
			minified:        true,
			expectedContent: minified.Content,
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			assets := NewFrameworkAssets(testCase.minified, ContentAddressed)
			initCoreVariantTest(assets, t)
			served := mustAsset(assets, t, assets.ServedAssetPath(CoreAssetPath))
			assert.Equal(t, testCase.expectedContent, served.Content)
			assert.Equal(t, ComputeSRIHash(testCase.expectedContent), assets.GetSRIHash(CoreAssetPath))
		})
	}

	t.Run("empty when SRI is disabled", func(t *testing.T) {

		assets.SetSRIEnabled(false)
		assert.Empty(t, assets.GetSRIHash(CoreAssetPath))
	})
}

// mustAsset returns the embedded asset at assetPath, failing the test when it is missing.
func mustAsset(assets *FrameworkAssets, t *testing.T, assetPath string) *EmbeddedAsset {
	t.Helper()

	asset, found := assets.GetAsset(t.Context(), assetPath)
	require.True(t, found, "missing embedded asset %s", assetPath)
	return asset
}

// mustAssetString returns the content of the embedded asset at assetPath as a string.
func mustAssetString(assets *FrameworkAssets, t *testing.T, assetPath string) string {
	t.Helper()

	return string(mustAsset(assets, t, assetPath).Content)
}

// moduleExportNames returns the sorted exported names of a bundled ES module, read from
// its final `export { local as exported, ... }` clause, or nil when it has no such clause.
func moduleExportNames(t *testing.T, source string) []string {
	t.Helper()

	clause := regexp.MustCompile(`export\s*\{([^}]*)\}\s*;?\s*(//# sourceMappingURL=\S+\s*)?$`).FindStringSubmatch(source)
	if clause == nil {
		return nil
	}

	var names []string
	for specifier := range strings.SplitSeq(clause[1], ",") {
		fields := strings.Fields(specifier)
		if len(fields) == 0 {
			continue
		}
		names = append(names, fields[len(fields)-1])
	}
	slices.Sort(names)
	return names
}
