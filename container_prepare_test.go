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

package piko

import (
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/bootstrap"
	"piko.sh/piko/internal/daemon/daemon_frontend"
)

func TestApplyModeToContainer(t *testing.T) {
	testCases := []struct {
		name          string
		runMode       string
		options       []bootstrap.Option
		wantDevModule bool
	}{
		{name: "prod adds no dev module", runMode: RunModeProd, options: []bootstrap.Option{bootstrap.WithDevHotreload()}, wantDevModule: false},
		{name: "dev-i with hot reload adds the dev module", runMode: RunModeDevInterpreted, options: []bootstrap.Option{bootstrap.WithDevHotreload()}, wantDevModule: true},
		{name: "dev without hot reload adds none", runMode: RunModeDev, options: nil, wantDevModule: false},
		{name: "a generate mode adds none", runMode: "manifest", options: []bootstrap.Option{bootstrap.WithDevHotreload()}, wantDevModule: false},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			container, err := bootstrap.ConfigAndContainer(t.Context(), &bootstrap.Dependencies{AppRouter: chi.NewRouter()}, testCase.options...)
			require.NoError(t, err)

			applyModeToContainer(container, testCase.runMode)

			hasDevModule := false
			for _, module := range container.GetFrontendModules() {
				if module.Module == daemon_frontend.ModuleDev {
					hasDevModule = true
				}
			}
			assert.Equal(t, testCase.wantDevModule, hasDevModule)
		})
	}
}
