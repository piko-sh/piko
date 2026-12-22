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
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/orchestrator/orchestrator_domain"
	"piko.sh/piko/internal/profiler"
)

func TestDaemon_DevelopmentModeAssemblesFromABuiltProject(t *testing.T) {
	skipFullBuildInShortMode(t)

	testCases := []struct {
		name            string
		options         []Option
		wantDevHandlers bool
	}{
		{name: "plain"},
		{name: "hot reload only", options: []Option{WithDevHotreload()}},
		{
			name:            "dev widget with monitoring",
			options:         []Option{WithDevWidget(), WithDevHotreload(), WithMonitoring()},
			wantDevHandlers: true,
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			directory := writeBuildTestProject(t, map[string]string{"pages/index.pk": buildTestPage})
			container, deps := newBuildTestContainer(t, directory, testCase.options...)
			require.NoError(t, BuildProject(t.Context(), GenerateModeManifest, container))

			daemon, err := Daemon(t.Context(), runModeDev, container, deps)

			require.NoError(t, err)
			require.NotNil(t, daemon)
			require.NoError(t, AwaitInitialTasks(t.Context(), container))
			require.NotNil(t, daemon.GetHandler())
			require.NotNil(t, container.seoProductionMode)
			assert.False(t, *container.seoProductionMode)
			assert.NotNil(t, container.GetEmailTemplateService())
			assert.DirExists(t, filepath.Join(directory, "dist", "ts"))
		})
	}
}

func TestDaemon_DevelopmentModeNeedsAManifest(t *testing.T) {
	directory := writeBuildTestProject(t, map[string]string{"pages/index.pk": buildTestPage})
	container, deps := newBuildTestContainer(t, directory,
		WithOrchestratorService(&orchestrator_domain.MockOrchestratorService{}))

	daemon, err := Daemon(t.Context(), runModeDev, container, deps)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "building dev mode templater")
	assert.Nil(t, daemon)
}

func TestDaemon_DevelopmentModeRejectsUnreadableTLSFiles(t *testing.T) {
	skipFullBuildInShortMode(t)

	directory := writeBuildTestProject(t, map[string]string{"pages/index.pk": buildTestPage})
	container, deps := newBuildTestContainer(t, directory,
		WithTLS(
			WithTLSCertFile(filepath.Join(directory, "missing.crt")),
			WithTLSKeyFile(filepath.Join(directory, "missing.key")),
		),
	)
	require.NoError(t, BuildProject(t.Context(), GenerateModeManifest, container))

	daemon, err := Daemon(t.Context(), runModeDev, container, deps)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "initialising server TLS")
	assert.Nil(t, daemon)
}

func TestEnableDevProfilingPortFallback(t *testing.T) {
	t.Parallel()

	withoutProfiling := NewContainer()
	enableDevProfilingPortFallback(withoutProfiling)
	assert.Nil(t, withoutProfiling.GetProfilingConfig())

	withProfiling := NewContainer()
	withProfiling.profilingConfig = &profiler.Config{AutoNextPort: false}
	enableDevProfilingPortFallback(withProfiling)
	assert.True(t, withProfiling.GetProfilingConfig().AutoNextPort)
}
