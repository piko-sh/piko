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

func TestBuildMinifyCompressChain(t *testing.T) {
	t.Parallel()

	profiles := buildMinifyCompressChain(
		capabilities_dto.CapabilityMinifyCSS.String(),
		"source",
		"minified-css",
		"text/css",
		".min.css",
	)

	require.Len(t, profiles, 3)
	assert.Equal(t, "minified", profiles[0].Name)
	assert.Equal(t, registry_dto.PriorityWant, profiles[0].Profile.Priority)
	for _, p := range profiles {
		if p.Name == "gzip" || p.Name == "br" {
			assert.Equal(t, "minified", p.Profile.DependsOn.First())
		}
	}
}

func TestBuildCompressChain(t *testing.T) {
	t.Parallel()

	profiles := buildCompressChain("source", "asset", "image/png", ".png")

	require.Len(t, profiles, 2)
	profileNames := make([]string, len(profiles))
	for i, p := range profiles {
		profileNames[i] = p.Name
	}
	assert.Contains(t, profileNames, "gzip")
	assert.Contains(t, profileNames, "br")
	for _, p := range profiles {
		assert.Equal(t, "source", p.Profile.DependsOn.First())
	}
}

func TestBuildMinifyCompressChainWithPriority(t *testing.T) {
	t.Parallel()

	profiles := buildMinifyCompressChainWithPriority(
		capabilities_dto.CapabilityMinifyJS.String(),
		"source",
		"minified-pk-js",
		"application/javascript",
		".min.js",
		registry_dto.PriorityNeed,
		"compressed-pk-js",
	)

	require.Len(t, profiles, 3)

	for _, p := range profiles {
		if p.Name == "minified" {
			assert.Equal(t, registry_dto.PriorityNeed, p.Profile.Priority)
		}
	}
}
