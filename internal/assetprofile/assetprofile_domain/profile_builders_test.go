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

package assetprofile_domain

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/capabilities/capabilities_dto"
	"piko.sh/piko/internal/registry/registry_dto"
)

func TestBuildComponentProfiles(t *testing.T) {
	t.Parallel()

	profile := profileContext{
		artefactID: "components/my-button.pkc",
		extension:  ".pkc",
	}

	profiles := buildComponentProfiles(profile)

	require.NotEmpty(t, profiles)
	var foundCompiledJS bool
	for _, p := range profiles {
		if p.Name == "compiled_js" {
			foundCompiledJS = true
			tagName, ok := p.Profile.ResultingTags.GetByName("tagName")
			assert.True(t, ok)
			assert.Equal(t, "my-button", tagName)
			sourcePath, ok := p.Profile.Params.GetByName("sourcePath")
			assert.True(t, ok)
			assert.Equal(t, "components/my-button.pkc", sourcePath)
		}
	}
	assert.True(t, foundCompiledJS)
}

func TestBuildStaticAssetProfiles(t *testing.T) {
	t.Parallel()

	profile := profileContext{
		artefactID: "favicon.ico",
		extension:  ".ico",
	}

	profiles := buildStaticAssetProfiles(profile)

	require.Len(t, profiles, 2)

	for _, p := range profiles {

		mimeType, ok := p.Profile.ResultingTags.GetByName("mimeType")
		assert.True(t, ok)
		assert.Equal(t, "image/x-icon", mimeType)
	}
}

func TestBuildSVGProfiles(t *testing.T) {
	t.Parallel()

	profile := profileContext{
		artefactID: "icons/logo.svg",
		extension:  ".svg",
	}

	profiles := buildSVGProfiles(profile)

	require.NotEmpty(t, profiles)

	for _, p := range profiles {
		if p.Name == "minified" {
			assert.Equal(t, capabilities_dto.CapabilityMinifySVG.String(), p.Profile.CapabilityName)

			mimeType, ok := p.Profile.ResultingTags.GetByName("mimeType")
			assert.True(t, ok)
			assert.Equal(t, "image/svg+xml", mimeType)
		}
	}
}

func TestBuildCSSProfiles(t *testing.T) {
	t.Parallel()

	profile := profileContext{
		artefactID: "styles/main.css",
		extension:  ".css",
	}

	profiles := buildCSSProfiles(profile)

	require.NotEmpty(t, profiles)

	for _, p := range profiles {
		if p.Name == "minified" {
			assert.Equal(t, capabilities_dto.CapabilityMinifyCSS.String(), p.Profile.CapabilityName)

			mimeType, ok := p.Profile.ResultingTags.GetByName("mimeType")
			assert.True(t, ok)
			assert.Equal(t, "text/css", mimeType)
		}
	}
}

func TestIsPreMinified(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name     string
		input    string
		expected bool
	}{
		{name: "regular JS", input: "scripts/app.js", expected: false},
		{name: "min.js", input: "lib/vendor.min.js", expected: true},
		{name: "min.es.js", input: "lib/vendor-editor.min.es.js", expected: true},
		{name: "min.umd.js", input: "lib/vendor-editor.min.umd.js", expected: true},
		{name: "es.js not minified", input: "lib/vendor-editor.es.js", expected: false},
		{name: "pk-js regular", input: "pk-js/page-home.js", expected: false},
		{name: "nested min.js", input: "lib/js/react.min.js", expected: true},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.expected, isPreMinified(tc.input))
		})
	}
}

func TestBuildJSProfiles(t *testing.T) {
	t.Parallel()

	t.Run("regular JS file", func(t *testing.T) {
		t.Parallel()

		profile := profileContext{
			artefactID: "scripts/app.js",
			extension:  ".js",
		}

		profiles := buildJSProfiles(profile)

		require.NotEmpty(t, profiles)

		for _, p := range profiles {
			if p.Name == "minified" {
				assert.Equal(t, registry_dto.PriorityWant, p.Profile.Priority)
			}
		}
	})

	t.Run("pk-js file has high priority", func(t *testing.T) {
		t.Parallel()

		profile := profileContext{
			artefactID: "pk-js/page-home.js",
			extension:  ".js",
		}

		profiles := buildJSProfiles(profile)

		require.NotEmpty(t, profiles)

		for _, p := range profiles {
			if p.Name == "minified" {
				assert.Equal(t, registry_dto.PriorityNeed, p.Profile.Priority)
			}
		}
	})

	t.Run("pre-minified JS skips minification", func(t *testing.T) {
		t.Parallel()

		profile := profileContext{
			artefactID: "lib/js/vendor-editor.min.es.js",
			extension:  ".js",
		}

		profiles := buildJSProfiles(profile)

		require.NotEmpty(t, profiles)

		profileNames := make([]string, len(profiles))
		for i, p := range profiles {
			profileNames[i] = p.Name
		}

		assert.NotContains(t, profileNames, "minified")
		assert.Contains(t, profileNames, "gzip")
		assert.Contains(t, profileNames, "br")
	})

	t.Run("pre-minified min.js skips minification", func(t *testing.T) {
		t.Parallel()

		profile := profileContext{
			artefactID: "lib/vendor.min.js",
			extension:  ".js",
		}

		profiles := buildJSProfiles(profile)

		require.NotEmpty(t, profiles)

		profileNames := make([]string, len(profiles))
		for i, p := range profiles {
			profileNames[i] = p.Name
		}

		assert.NotContains(t, profileNames, "minified")
		assert.Contains(t, profileNames, "gzip")
		assert.Contains(t, profileNames, "br")
	})
}

func TestBuildTypeScriptProfiles(t *testing.T) {
	t.Parallel()

	profile := profileContext{
		artefactID: "lib/svg-animations.ts",
		extension:  ".ts",
	}

	profiles := buildTypeScriptProfiles(profile)

	require.Len(t, profiles, 4)

	assert.Equal(t, "transpiled_js", profiles[0].Name)
	assert.Equal(t, capabilities_dto.CapabilityTranspileTypeScript.String(), profiles[0].Profile.CapabilityName)
	assert.Equal(t, registry_dto.PriorityNeed, profiles[0].Profile.Priority)
	assert.Equal(t, "source", profiles[0].Profile.DependsOn.First())

	sourcePath, ok := profiles[0].Profile.Params.GetByName("sourcePath")
	assert.True(t, ok)
	assert.Equal(t, "lib/svg-animations.ts", sourcePath)

	assert.Equal(t, "minified", profiles[1].Name)
	assert.Equal(t, "transpiled_js", profiles[1].Profile.DependsOn.First())
}
