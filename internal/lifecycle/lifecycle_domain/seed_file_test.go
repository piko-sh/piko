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

package lifecycle_domain

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestSeedFile_UpsertOptions(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name   string
		origin SeedOrigin
		merges bool
	}{
		{name: "source assets merge with profiles templates registered", origin: SeedOriginSource, merges: true},
		{name: "external assets merge too", origin: SeedOriginExternalAsset, merges: true},
		{name: "external components are replaced outright", origin: SeedOriginExternalComponent, merges: false},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			file := SeedFile{Origin: testCase.origin}

			assert.Equal(t, testCase.merges, file.mergesProfiles())
			if testCase.merges {
				assert.Len(t, file.UpsertOptions(), 1)
			} else {
				assert.Empty(t, file.UpsertOptions())
			}
		})
	}
}

func TestSeedFile_RegistryIDLeavesBrowserExtensionsAlone(t *testing.T) {
	t.Parallel()

	assert.Equal(t, "example.org/site/lib/logo.svg", SeedFile{ArtefactID: "example.org/site/lib/logo.svg"}.RegistryID())
	assert.Equal(t, "example.org/site/lib/app.js", SeedFile{ArtefactID: "example.org/site/lib/app.ts"}.RegistryID())
}
