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

package bootstrap

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/daemon/daemon_frontend"
)

func TestFrameworkAssetsFollowTheCoreRuntimeBuild(t *testing.T) {
	testCases := []struct {
		name     string
		build    daemon_frontend.CoreRuntimeBuild
		expected string
	}{
		{name: "production sends the minified core", build: daemon_frontend.CoreRuntimeBuildProduction,
			expected: "built/ppframework.core.min.es.js"},
		{name: "development sends the unminified core", build: daemon_frontend.CoreRuntimeBuildDevelopment,
			expected: daemon_frontend.CoreAssetPath},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			c := NewContainer(WithCoreRuntimeBuild(testCase.build))

			require.NoError(t, c.FrameworkAssets().InitAssetStore(t.Context()))

			assert.Equal(t, testCase.expected, c.FrameworkAssets().ServedAssetPath(daemon_frontend.CoreAssetPath))
			assert.Equal(t, "built/"+testCase.build.CoreFileName(),
				c.FrameworkAssets().ServedAssetPath(daemon_frontend.CoreAssetPath),
				"the content-addressed and stable URLs send what the versioned URL sends")
		})
	}
}
