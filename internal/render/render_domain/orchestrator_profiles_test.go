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

package render_domain

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/registry/registry_dto"
)

func TestBuildDesiredProfiles_MarksEveryProfileAsRenderRegistered(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		profile *assetProfile
		name    string
	}{
		{name: "density profiles", profile: &assetProfile{Formats: []string{"webp"}, Densities: []string{"x1", "x2"}}},
		{name: "width profiles", profile: &assetProfile{Formats: []string{"webp", "jpg"}, Widths: []int{320, 640}}},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			profiles := buildDesiredProfiles(testCase.profile)

			require.NotEmpty(t, profiles)
			for _, profile := range profiles {
				assert.True(t, registry_dto.IsRenderRegistered(&profile.Profile),
					"%s must be marked so a later build keeps it", profile.Name)
			}
		})
	}
}
