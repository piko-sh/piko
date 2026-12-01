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

func TestGetProfilesForFile(t *testing.T) {
	t.Parallel()

	t.Run("CSS file gets minify and compress profiles", func(t *testing.T) {
		t.Parallel()

		profiles := GetProfilesForFile("styles/main.css", "")

		require.NotEmpty(t, profiles)
		assert.Len(t, profiles, 3)

		profileNames := make([]string, len(profiles))
		for i, p := range profiles {
			profileNames[i] = p.Name
		}

		assert.Contains(t, profileNames, "minified")
		assert.Contains(t, profileNames, "gzip")
		assert.Contains(t, profileNames, "br")
		for _, p := range profiles {
			if p.Name == "minified" {
				assert.Equal(t, capabilities_dto.CapabilityMinifyCSS.String(), p.Profile.CapabilityName)
			}
		}
	})

	t.Run("JavaScript file gets minify and compress profiles", func(t *testing.T) {
		t.Parallel()

		profiles := GetProfilesForFile("scripts/app.js", "")

		require.NotEmpty(t, profiles)
		assert.Len(t, profiles, 3)
		for _, p := range profiles {
			if p.Name == "minified" {
				assert.Equal(t, capabilities_dto.CapabilityMinifyJS.String(), p.Profile.CapabilityName)
			}
		}
	})

	t.Run("PK JS file gets high priority profiles", func(t *testing.T) {
		t.Parallel()

		profiles := GetProfilesForFile("pk-js/page-home.js", "")

		require.NotEmpty(t, profiles)
		for _, p := range profiles {
			if p.Name == "minified" {
				assert.Equal(t, registry_dto.PriorityNeed, p.Profile.Priority)
			}
		}
	})

	t.Run("SVG file gets minify and compress profiles", func(t *testing.T) {
		t.Parallel()

		profiles := GetProfilesForFile("icons/logo.svg", "")

		require.NotEmpty(t, profiles)
		assert.Len(t, profiles, 3)
		for _, p := range profiles {
			if p.Name == "minified" {
				assert.Equal(t, capabilities_dto.CapabilityMinifySVG.String(), p.Profile.CapabilityName)
			}
		}
	})

	t.Run("PKC component file gets compiled JS profile", func(t *testing.T) {
		t.Parallel()

		profiles := GetProfilesForFile("components/button.pkc", "")

		require.NotEmpty(t, profiles)
		profileNames := make([]string, len(profiles))
		for i, p := range profiles {
			profileNames[i] = p.Name
		}
		assert.Contains(t, profileNames, "compiled_js")
		for _, p := range profiles {
			if p.Name == "compiled_js" {
				assert.Equal(t, capabilities_dto.CapabilityCompileComponent.String(), p.Profile.CapabilityName)
				tagName, ok := p.Profile.ResultingTags.GetByName("tagName")
				assert.True(t, ok)
				assert.Equal(t, "button", tagName)
			}
		}
	})

	t.Run("ICO file gets compress profiles only", func(t *testing.T) {
		t.Parallel()

		profiles := GetProfilesForFile("favicon.ico", "")

		require.NotEmpty(t, profiles)
		assert.Len(t, profiles, 2)

		profileNames := make([]string, len(profiles))
		for i, p := range profiles {
			profileNames[i] = p.Name
		}
		assert.Contains(t, profileNames, "gzip")
		assert.Contains(t, profileNames, "br")
		assert.NotContains(t, profileNames, "minified")
	})

	t.Run("PNG file gets compress profiles only", func(t *testing.T) {
		t.Parallel()

		profiles := GetProfilesForFile("images/logo.png", "")

		require.NotEmpty(t, profiles)
		assert.Len(t, profiles, 2)
	})

	t.Run("webmanifest file gets compress profiles", func(t *testing.T) {
		t.Parallel()

		profiles := GetProfilesForFile("site.webmanifest", "")

		require.NotEmpty(t, profiles)
		assert.Len(t, profiles, 2)
	})

	t.Run("unknown extension returns nil", func(t *testing.T) {
		t.Parallel()

		profiles := GetProfilesForFile("readme.md", "")
		assert.Nil(t, profiles)
	})

	t.Run("TypeScript declaration files get no profiles", func(t *testing.T) {
		t.Parallel()

		assert.Nil(t, GetProfilesForFile("lib/types.d.ts", ""))
		assert.Nil(t, GetProfilesForFile("lib/types.D.TS", ""))
	})

	t.Run("an upper-case component extension keeps the tag name's case", func(t *testing.T) {
		t.Parallel()

		profiles := GetProfilesForFile("components/MyCard.PKC", "")
		require.NotEmpty(t, profiles)
		tagName, ok := profiles[0].Profile.Params.GetByName("tagName")
		require.True(t, ok)
		assert.Equal(t, "MyCard", tagName)
	})

	t.Run("TypeScript file gets transpile, minify, and compress profiles", func(t *testing.T) {
		t.Parallel()

		profiles := GetProfilesForFile("lib/svg-animations.ts", "")

		require.NotEmpty(t, profiles)
		assert.Len(t, profiles, 4)

		profileNames := make([]string, len(profiles))
		for i, p := range profiles {
			profileNames[i] = p.Name
		}

		assert.Contains(t, profileNames, "transpiled_js")
		assert.Contains(t, profileNames, "minified")
		assert.Contains(t, profileNames, "gzip")
		assert.Contains(t, profileNames, "br")

		for _, p := range profiles {
			if p.Name == "transpiled_js" {
				assert.Equal(t, capabilities_dto.CapabilityTranspileTypeScript.String(), p.Profile.CapabilityName)
				assert.Equal(t, registry_dto.PriorityNeed, p.Profile.Priority)
				assert.Equal(t, "source", p.Profile.DependsOn.First())

				mimeType, ok := p.Profile.ResultingTags.GetByName("mimeType")
				assert.True(t, ok)
				assert.Equal(t, "application/javascript", mimeType)

				fileExt, ok := p.Profile.ResultingTags.GetByName("fileExtension")
				assert.True(t, ok)
				assert.Equal(t, ".js", fileExt)
			}
			if p.Name == "minified" {
				assert.Equal(t, capabilities_dto.CapabilityMinifyJS.String(), p.Profile.CapabilityName)
				assert.Equal(t, "transpiled_js", p.Profile.DependsOn.First())
			}
		}
	})

	t.Run("TypeScript transpile profile carries the module name for @/ alias rewriting", func(t *testing.T) {
		t.Parallel()

		profiles := GetProfilesForFile("lib/svg-animations.ts", "example.com/site")
		require.NotEmpty(t, profiles)

		var found bool
		for _, p := range profiles {
			if p.Name != "transpiled_js" {
				continue
			}
			found = true
			moduleName, ok := p.Profile.Params.GetByName("moduleName")
			assert.True(t, ok)
			assert.Equal(t, "example.com/site", moduleName)
		}
		assert.True(t, found)
	})

	t.Run("case insensitive extension matching", func(t *testing.T) {
		t.Parallel()

		profiles := GetProfilesForFile("styles/main.CSS", "")
		require.NotEmpty(t, profiles)

		profiles2 := GetProfilesForFile("icons/logo.SVG", "")
		require.NotEmpty(t, profiles2)
	})
}

func TestGetMimeTypeForExtension(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		ext      string
		expected string
	}{
		{ext: ".png", expected: "image/png"},
		{ext: ".webmanifest", expected: "application/manifest+json"},
		{ext: ".ico", expected: "image/x-icon"},
		{ext: ".unknown", expected: "image/x-icon"},
	}

	for _, tc := range testCases {
		t.Run(tc.ext, func(t *testing.T) {
			t.Parallel()
			result := getMimeTypeForExtension(tc.ext)
			assert.Equal(t, tc.expected, result)
		})
	}
}

func TestNormaliseAssetArtefactID(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name     string
		input    string
		expected string
	}{
		{name: "TypeScript to JavaScript", input: "module/lib/utils.ts", expected: "module/lib/utils.js"},
		{name: "JavaScript unchanged", input: "module/lib/utils.js", expected: "module/lib/utils.js"},
		{name: "CSS unchanged", input: "module/lib/style.css", expected: "module/lib/style.css"},
		{name: "PKC unchanged", input: "module/components/button.pkc", expected: "module/components/button.pkc"},
		{name: "deeply nested TypeScript", input: "module/lib/deeply/nested/file.ts", expected: "module/lib/deeply/nested/file.js"},
		{name: "empty string", input: "", expected: ""},
		{name: "upper-case TypeScript", input: "module/lib/Utils.TS", expected: "module/lib/Utils.js"},
		{name: "declaration file unchanged", input: "module/lib/types.d.ts", expected: "module/lib/types.d.ts"},
		{name: "a name ending in ts without a dot unchanged", input: "module/lib/charts", expected: "module/lib/charts"},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.expected, NormaliseAssetArtefactID(tc.input))
		})
	}
}
