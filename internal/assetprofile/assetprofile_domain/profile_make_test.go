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
	"piko.sh/piko/internal/registry/registry_dto"
)

func Test_MakeProfile(t *testing.T) {
	t.Parallel()

	t.Run("creates profile with all parameters", func(t *testing.T) {
		t.Parallel()

		profile := MakeProfile(
			"test-profile",
			registry_dto.PriorityNeed,
			"test-capability",
			"source",
			map[string]string{"type": "test", "mimeType": "text/plain"},
			map[string]string{"param1": "value1"},
		)

		assert.Equal(t, "test-profile", profile.Name)
		assert.Equal(t, registry_dto.PriorityNeed, profile.Profile.Priority)
		assert.Equal(t, "test-capability", profile.Profile.CapabilityName)
		tagType, ok := profile.Profile.ResultingTags.GetByName("type")
		assert.True(t, ok)
		assert.Equal(t, "test", tagType)
		param1, ok := profile.Profile.Params.GetByName("param1")
		assert.True(t, ok)
		assert.Equal(t, "value1", param1)
	})

	t.Run("handles empty dependsOn", func(t *testing.T) {
		t.Parallel()

		profile := MakeProfile(
			"independent",
			registry_dto.PriorityWant,
			"capability",
			"",
			nil,
			nil,
		)

		assert.Equal(t, "independent", profile.Name)
		assert.Empty(t, profile.Profile.DependsOn)
	})

	t.Run("handles nil maps", func(t *testing.T) {
		t.Parallel()

		profile := MakeProfile(
			"minimal",
			registry_dto.PriorityWant,
			"capability",
			"source",
			nil,
			nil,
		)

		assert.Equal(t, "minimal", profile.Name)
	})
}
